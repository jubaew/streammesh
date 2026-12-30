package mesh

import (
	"github.com/jubaew/streammesh/internal/proof"
	"github.com/jubaew/streammesh/internal/testkey"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestPerLaunch19(t *testing.T) {
	s := testkey.New()
	fp, e := InstallSigner(s)
	if e != nil {
		t.Fatal(e)
	}
	var lost atomic.Bool
	var full atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Mesh-Tag") != "" {
			if lost.Swap(false) {
				w.Header().Set("X-Mesh-Reauth", "1")
				w.WriteHeader(401)
				return
			}
			if proof.Tag(strings.Repeat("a", 40), r.Header, "catalog") != r.Header.Get("X-Mesh-Tag") {
				t.Error("tag")
			}
		} else {
			full.Add(1)
			w.Header().Set("X-Mesh-Launch", strings.Repeat("a", 40))
		}
	}))
	defer server.Close()
	call := func() {
		r, _ := http.NewRequest("POST", server.URL+"/tune", strings.NewReader("catalog"))
		r.Header.Set("X-Mesh-Device", "test")
		v, e := sendTune(server.Client(), r, "catalog")
		if e != nil {
			t.Fatal(e)
		}
		v.Body.Close()
		if v.StatusCode != 200 {
			t.Fatal(v.StatusCode)
		}
	}
	for i := 0; i < 50; i++ {
		call()
	}
	if s.Calls.Load() != 1 {
		t.Fatal("switch signed with private key")
	}
	launches.Delete(strings.TrimPrefix(server.URL, "https://") + "|test|" + fp)
	call()
	call()
	if full.Load() != 2 {
		t.Fatal("restart")
	}
	lost.Store(true)
	call()
	call()
	if full.Load() != 3 || s.Calls.Load() != 3 {
		t.Fatal("lost session")
	}
}
