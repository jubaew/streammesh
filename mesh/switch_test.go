package mesh

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSwitch13(t *testing.T) {
	profile.Lock()
	p, id, m, b, rule, until := profile.platform, profile.id, profile.model, profile.build, profile.rule, profile.until
	profile.Unlock()
	defer func() {
		profile.Lock()
		profile.platform, profile.id, profile.model, profile.build, profile.rule, profile.until = p, id, m, b, rule, until
		profile.Unlock()
	}()
	if e := ConfigureDevice("ios", "device-local-12345678", "test", 13); e != nil {
		t.Fatal(e)
	}
	release := make(chan string, 2)
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Mesh-Device") != "device-local-12345678" {
			t.Error("missing identity")
		}
		if r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/release") {
			release <- r.Header.Get("X-Mesh-Session")
			w.WriteHeader(204)
			return
		}
		if n.Add(1) == 1 {
			w.Header().Set("X-Mesh-Busy", "1")
			w.WriteHeader(403)
			return
		}
		w.WriteHeader(200)
	}))
	defer srv.Close()
	s, e := openSession(fmt.Sprintf("%s/u/%016x%016x%s/live/demo", srv.URL, time.Now().Unix(), time.Now().Unix()+3600, strings.Repeat("a", 200)), "", false, "", "", "", "", "")
	if e != nil {
		t.Fatal(e)
	}
	resp, e := s.pull(context.Background(), "index.m3u8")
	if e != nil {
		t.Fatal(e)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || n.Load() != 2 {
		t.Fatal("switch retry")
	}
	s.Stop()
	s.Stop()
	select {
	case got := <-release:
		if got != s.sid {
			t.Error("wrong release")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no release")
	}
}
