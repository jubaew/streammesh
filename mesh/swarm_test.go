package mesh

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jubaew/streammesh/internal/testkey"
	"github.com/jubaew/streammesh/server"

	"github.com/gorilla/websocket"
)

var wsUpgrader websocket.Upgrader

// connectTo sends every request of the engine to a local test server.
func connectTo(t *testing.T, h http.Handler) {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })
	connectAddress(t, srv.Listener.Addr().String())
}
func connectAddress(t *testing.T, address string) {
	dial := func(ctx context.Context, network, _ string) (net.Conn, error) {
		return dialMesh(ctx, network, address)
	}
	oldTransport, oldDialer := transport, signalDialer
	trust := &tls.Config{InsecureSkipVerify: true} // the test certificate is for another name
	transport = &http.Transport{DialContext: dial, TLSClientConfig: trust}
	signalDialer.NetDialContext = dial
	signalDialer.TLSClientConfig = trust
	signalDialer.Proxy = nil
	t.Cleanup(func() { transport, signalDialer = oldTransport, oldDialer })
}

func fetch(address string) (int, []byte, error) {
	r, err := http.Get(address)
	if err != nil {
		return 0, nil, err
	}
	defer r.Body.Close()
	b, err := io.ReadAll(r.Body)
	return r.StatusCode, b, err
}

// watch behaves like a player: it follows the playlist and reads each segment
// once. Every byte must be what the server published.
func watch(ctx context.Context, s *Session) (int, error) {
	root := strings.TrimSuffix(s.URL(), "index.m3u8")
	seen := map[string]bool{}
	for ctx.Err() == nil {
		code, list, err := fetch(s.URL())
		if err != nil || code != 200 {
			return len(seen), fmt.Errorf("playlist %d %v", code, err)
		}
		var names []string
		for _, v := range strings.Fields(string(list)) {
			if valid.MatchString(v) {
				names = append(names, v)
			}
		}
		// Players stay about three segments behind the newest one.
		names = names[:max(0, len(names)-2)]
		if len(seen) == 0 && len(names) > 1 {
			names = names[len(names)-1:]
		}
		for _, k := range names {
			if seen[k] {
				continue
			}
			code, b, err := fetch(root + k)
			if err != nil || code != 200 || digest(b) != k {
				return len(seen), fmt.Errorf("segment %d %v", code, err)
			}
			seen[k] = true
		}
		select {
		case <-ctx.Done():
		case <-time.After(250 * time.Millisecond):
		}
	}
	return len(seen), nil
}

// The real engine against the real server: viewers find each other and most
// segments travel between them.
func TestSwarm(t *testing.T) {
	if testing.Short() {
		t.Skip("takes 15 seconds")
	}
	InstallSigner(testkey.New())
	var asked atomic.Int32
	srv, err := server.New(server.Config{
		Channels:     []server.Channel{{Number: 7, Name: "Test"}},
		MaxPerDevice: 1,
		Authorize: func(r server.Request) server.Decision {
			asked.Add(1)
			if r.Fingerprint == "" || r.Channel != 7 || !strings.HasPrefix(r.Device, "viewer-") {
				return server.Deny
			}
			return server.Allow
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	connectTo(t, srv.Handler())

	stop := make(chan struct{})
	defer close(stop)
	publish := func() {
		b := make([]byte, 188*2000)
		rand.Read(b)
		b[0] = 0x47
		if err := srv.Push(7, b, time.Second); err != nil {
			t.Error(err)
		}
	}
	for range 4 {
		publish()
	}
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(time.Second):
				publish()
			}
		}
	}()

	const viewers = 5
	ctx, cancel := context.WithTimeout(context.Background(), 14*time.Second)
	defer cancel()
	var g sync.WaitGroup
	list := make([]*Session, viewers)
	for i := range list {
		s, err := OpenWithSharing(fmt.Sprintf("rtmp://tv.example.com:443/viewer-%d/7", i), "", true)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Stop()
		list[i] = s
		g.Go(func() {
			if n, err := watch(ctx, s); err != nil || n < 8 {
				t.Errorf("viewer %d stopped after %d segments: %v", i, n, err)
			}
		})
		time.Sleep(200 * time.Millisecond)
	}
	time.Sleep(6 * time.Second)
	stats := srv.Stats()[0]
	if stats.Viewers != viewers || stats.Links < viewers-1 {
		t.Errorf("not connected: %+v", stats)
	}
	g.Wait()
	var peer, origin, up int64
	for i, s := range list {
		t.Logf("viewer %d: peers %d, from peers %d KB, from server %d KB, sent %d KB", i, s.PeerCount(), s.PeerBytes()>>10, s.ServerBytes()>>10, s.UploadBytes()>>10)
		peer += s.PeerBytes()
		origin += s.ServerBytes()
		up += s.UploadBytes()
	}
	t.Logf("%d%% of the traffic came from viewers", peer*100/(peer+origin))
	if peer == 0 || up == 0 {
		t.Error("nothing was shared")
	}
	if n := asked.Load(); n != viewers {
		t.Errorf("authorized %d times", n)
	}
}

// Failure of sharing must not interrupt playback.
func TestFallback(t *testing.T) {
	InstallSigner(testkey.New())
	srv, err := server.New(server.Config{AllowAll: true, Channels: []server.Channel{{Number: 1, Name: "Test"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	connectTo(t, srv.Handler())
	data := append([]byte{0x47}, bytes.Repeat([]byte{1}, 187)...)
	srv.Push(1, data, time.Second)
	s, err := Open("rtmp://tv.example.com:443/viewer/1", "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Stop()
	s.Fallback()
	if code, b, _ := fetch(s.URL()); code != 200 || !bytes.Contains(b, []byte(digest(data))) {
		t.Fatal(code)
	}
	if code, b, _ := fetch(strings.TrimSuffix(s.URL(), "index.m3u8") + digest(data)); code != 200 || !bytes.Equal(b, data) {
		t.Fatal(code)
	}
	if rows, err := FetchChannels("rtmp://tv.example.com:443/viewer/0"); err != nil || !strings.Contains(rows, `"rtmp://tv.example.com:443/viewer/1"`) {
		t.Fatal(rows, err)
	}
}

// A connection that stops answering is replaced instead of kept forever.
func TestSignalTimeout(t *testing.T) {
	InstallSigner(testkey.New())
	old := pingEvery
	pingEvery = 100 * time.Millisecond
	srv, err := server.New(server.Config{AllowAll: true, Channels: []server.Channel{{Number: 1, Name: "Test"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	var silent atomic.Int32
	connectTo(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/signal") && silent.Add(1) == 1 {
			// Accept, then never read again.
			ws, err := (&wsUpgrader).Upgrade(w, r, nil)
			if err == nil {
				time.Sleep(6 * time.Second)
				ws.Close()
			}
			return
		}
		srv.Handler().ServeHTTP(w, r)
	}))
	s, err := Open("rtmp://tv.example.com:443/viewer/1", "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Stop()
	pingEvery = old
	for range 50 {
		if silent.Load() > 1 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("still waiting for a dead connection")
}
