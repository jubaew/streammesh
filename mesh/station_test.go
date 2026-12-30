package mesh

import (
	"bytes"
	"fmt"
	"github.com/jubaew/streammesh/internal/testkey"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const prefix14 = "rtmp://tv.example.com:8443/ABC-123/"

func TestOnlyStation14(t *testing.T) {
	for _, v := range []string{"http://tv.example.com/live/a", "https://tv.example.com/u/af/live/abc", "https://tv.example.com/index.m3u8", "rtmp://ABC:code/12", "rtmp://tv.example.com/ABC:code/12", "rtmp://tv.example.com/live/name", "rtmp://tv.example.com/ABC-123/12", "rtmp://tv.example.com:0/ABC-123/12", "rtmp://tv.example.com:65536/ABC-123/12", "rtmp://tv.example.com:443/ABC-123:code/12", "rtmp://1.2.3.4/abc/1", "rtmp://tv.example.com//12", prefix14 + "0", prefix14 + "-1", prefix14 + "1?token=test", prefix14 + "1#fragment", prefix14 + "%31", prefix14 + "1/", "smt://a", "tvbus://abc", "file:///local.ts"} {
		_, a := Open(v, "")
		_, b := OpenWithICE(v, "", "", "", "")
		_, c := OpenWithHosts(v, "", "", "", "", "")
		if a == nil || b == nil || c == nil {
			t.Fatal("accepted invalid input", v)
		}
	}
	if _, e := FetchChannels("https://tv.example.com/list.json"); e == nil {
		t.Fatal("legacy subscription")
	}
	if _, e := ClientPolicy("http://tv.example.com"); e == nil {
		t.Fatal("legacy policy")
	}
}
func TestTune14(t *testing.T) {
	InstallSigner(testkey.New())
	prev := transport
	defer func() { transport = prev }()
	var count atomic.Int32
	var bad atomic.Bool
	b := bytes.Repeat([]byte{71}, 188)
	uri := prefix14 + "101"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Mesh-Device") != "ABC-123" {
			t.Error("device missing")
		}
		switch {
		case r.URL.Path == "/tune":
			data, _ := io.ReadAll(r.Body)
			if r.Method != "POST" || r.URL.RawQuery != "" {
				t.Error("wrong method or query")
			}
			if string(data) == prefix14+"0" {
				addr := uri
				if bad.Load() {
					addr = "http://origin.example.org/1.ts"
				}
				fmt.Fprintf(w, `[{"Address":%q}]`, addr)
				return
			}
			if string(data) != uri {
				t.Error("wire mismatch")
			}
			count.Add(1)
			fmt.Fprintf(w, "https://tv.example.com:8443/u/%016x%016x%s/live/ch", time.Now().Unix(), time.Now().Unix()+3600, strings.Repeat("a", 200))
		case strings.HasSuffix(r.URL.Path, "/index.m3u8"):
			fmt.Fprintf(w, "#EXTM3U\n#EXTINF:2,\n%s\n", digest(b))
		case strings.HasSuffix(r.URL.Path, "/"+digest(b)):
			w.Write(b)
		case strings.HasSuffix(r.URL.Path, "/release"):
			w.WriteHeader(204)
		default:
			t.Error("unexpected path")
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	inner := srv.Client().Transport
	transport = renewalTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Scheme == "http" && r.URL.Hostname() == "127.0.0.1" {
			return prev.RoundTrip(r)
		}
		if r.URL.Scheme != "https" || r.URL.Host != "tv.example.com:8443" {
			return nil, fmt.Errorf("wrong authority")
		}
		x := r.Clone(r.Context())
		x.URL.Host = strings.TrimPrefix(srv.URL, "https://")
		return inner.RoundTrip(x)
	})
	if _, e := FetchChannels(prefix14 + "0"); e != nil {
		t.Fatal(e)
	}
	bad.Store(true)
	if _, e := FetchChannels(prefix14 + "0"); e == nil {
		t.Fatal("accepted raw url")
	}
	s, e := Open(uri, "")
	if e != nil {
		t.Fatal(e)
	}
	get := func(link string) []byte {
		r, e := http.Get(link)
		if e != nil {
			t.Fatal(e)
		}
		defer r.Body.Close()
		v, _ := io.ReadAll(r.Body)
		if r.StatusCode != 200 {
			t.Fatal(r.StatusCode)
		}
		return v
	}
	if !bytes.Contains(get(s.URL()), []byte("#EXTM3U")) || !bytes.Equal(b, get(strings.TrimSuffix(s.URL(), "index.m3u8")+digest(b))) {
		t.Fatal("HLS")
	}
	if count.Load() != 1 {
		t.Fatal("repeated tune")
	}
	s.auth.Lock()
	s.auth.expires = time.Now()
	s.auth.Unlock()
	get(s.URL())
	if count.Load() != 2 {
		t.Fatal("renew")
	}
	s.server.Close()
	s.cancel()
	s.release()
}
