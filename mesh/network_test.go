package mesh

import (
	"bytes"
	"context"
	"fmt"
	"github.com/jubaew/streammesh/internal/testkey"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Authorization and media live on different hosts, the ticket is bound to the
// network, and the old slot blocks /tune with 429 for a while after a switch.
func TestNetworkChanged(t *testing.T) {
	InstallSigner(testkey.New())
	wait := moveRetry
	moveRetry = 50 * time.Millisecond
	defer func() { moveRetry = wait; moved.Store(0) }()

	const auth, media = "auth.example.com:443", "media.example.com"
	segment := bytes.Repeat([]byte{71}, 188*400)
	key := digest(segment)
	var network, slotFree atomic.Int64
	var tunes, busy atomic.Int32
	var hang atomic.Bool
	var mu sync.Mutex
	tickets := map[string]int64{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Header.Get("X-Test-Host")
		at := network.Load()
		if r.URL.Path == "/tune" {
			if host != auth {
				t.Error("tune on wrong host", host)
			}
			if time.Now().UnixMilli() < slotFree.Load() {
				busy.Add(1)
				w.WriteHeader(429)
				return
			}
			n := tunes.Add(1)
			ticket := fmt.Sprintf("%016x%016x%0200x", time.Now().Unix(), time.Now().Unix()+3600, n)
			mu.Lock()
			tickets[ticket] = at
			mu.Unlock()
			fmt.Fprintf(w, "https://%s/u/%s/live/ch", media, ticket)
			return
		}
		if host != media {
			t.Error("media on wrong host", host)
		}
		mu.Lock()
		owner, ok := tickets[strings.Split(r.URL.Path, "/")[2]]
		mu.Unlock()
		if !ok || owner != at {
			w.WriteHeader(403)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/index.m3u8") {
			fmt.Fprintf(w, "#EXTM3U\n#EXTINF:2,\n%s\n", key)
			return
		}
		if hang.CompareAndSwap(true, false) {
			// Half a segment, then the old network is gone.
			w.Header().Set("Content-Length", fmt.Sprint(len(segment)))
			w.Write(segment[:len(segment)/2])
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		w.Write(segment)
	}))
	defer srv.Close()
	inner := srv.Client().Transport.(*http.Transport).Clone()
	inner.DialContext = dialMesh
	route := renewalTransport(func(r *http.Request) (*http.Response, error) {
		x := r.Clone(r.Context())
		x.Header.Set("X-Test-Host", r.URL.Host)
		x.URL.Host = strings.TrimPrefix(srv.URL, "https://")
		return inner.RoundTrip(x)
	})

	s, e := openSession("https://"+auth+"/live/bootstrap", "", false, "", "", "", "", "", "rtmp://"+auth+"/ABC-123/7")
	if e != nil {
		t.Fatal(e)
	}
	s.client = &http.Client{Timeout: 12 * time.Second, Transport: route}
	defer s.Stop()
	get := func(name string) (int, []byte) {
		r, e := http.Get(strings.TrimSuffix(s.URL(), "index.m3u8") + name)
		if e != nil {
			t.Fatal(e)
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		return r.StatusCode, b
	}
	if code, _ := get("index.m3u8"); code != 200 || tunes.Load() != 1 {
		t.Fatal("start", code, tunes.Load())
	}

	// Switch in the middle of a segment.
	hang.Store(true)
	time.AfterFunc(200*time.Millisecond, func() {
		network.Store(1)
		slotFree.Store(time.Now().Add(400 * time.Millisecond).UnixMilli())
		s.NetworkChanged()
	})
	if code, b := get(key); code != 200 || !bytes.Equal(b, segment) {
		t.Fatal("segment lost", code, len(b))
	}
	if tunes.Load() != 2 || busy.Load() == 0 {
		t.Fatal("no new ticket", tunes.Load(), busy.Load())
	}

	// The IP can also change without any notice from the system.
	network.Store(2)
	slotFree.Store(time.Now().Add(300 * time.Millisecond).UnixMilli())
	if code, _ := get("index.m3u8"); code != 200 || tunes.Load() != 3 {
		t.Fatal("silent change", code, tunes.Load())
	}

	// Outside a move 429 must not be repeated.
	moved.Store(0)
	slotFree.Store(time.Now().Add(time.Hour).UnixMilli())
	n := busy.Load()
	if _, _, e := s.resolve(context.Background()); e == nil || busy.Load() != n+1 {
		t.Fatal("repeated 429", busy.Load()-n)
	}
}

func TestForceIPv4(t *testing.T) {
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	c, e := dialMesh(context.Background(), "tcp", l.Addr().String())
	if e != nil {
		t.Fatal("ipv4", e)
	}
	if _, ok := c.(*trackedConn); !ok {
		t.Fatal("connection not tracked")
	}
	c.Close()

	// A host that answers on IPv6 only must not be reached over native IPv6.
	l6, e := net.Listen("tcp6", "[::1]:0")
	if e == nil {
		defer l6.Close()
		_, port, _ := net.SplitHostPort(l6.Addr().String())
		for _, host := range []string{"localhost", "::1"} {
			if c, e := dialMesh(context.Background(), "tcp", net.JoinHostPort(host, port)); e == nil {
				t.Fatal("used native ipv6", c.RemoteAddr())
			}
		}
	}

	nat64 := func(_ context.Context, family, host string) ([]netip.Addr, error) {
		if family == "ip6" && host == "ipv4only.arpa" {
			return []netip.Addr{netip.MustParseAddr("64:ff9b::c000:aa")}, nil
		}
		if family == "ip4" && host == "auth.example.com" {
			return []netip.Addr{netip.MustParseAddr("188.114.96.3")}, nil
		}
		return nil, fmt.Errorf("unexpected %s %s", family, host)
	}
	if got := throughNAT64(context.Background(), "auth.example.com:443", nat64); len(got) != 1 || got[0] != "[64:ff9b::bc72:6003]:443" {
		t.Fatal("NAT64", got)
	}
	none := func(context.Context, string, string) ([]netip.Addr, error) { return nil, fmt.Errorf("no NAT64") }
	if got := throughNAT64(context.Background(), "auth.example.com:443", none); len(got) != 0 {
		t.Fatal("no NAT64", got)
	}
}
