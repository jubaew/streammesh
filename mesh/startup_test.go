package mesh

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestStartup24(t *testing.T) {
	for _, status := range []int{503, 403} {
		var calls atomic.Int32
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if calls.Add(1) == 1 {
				w.WriteHeader(status)
				return
			}
			fmt.Fprint(w, "#EXTM3U\n")
		}))
		s, e := openSession(up.URL+"/live/demo", "", false, "", "", "", "", "")
		if e != nil {
			t.Fatal(e)
		}
		r, e := http.Get(s.URL())
		if e != nil {
			t.Fatal(e)
		}
		r.Body.Close()
		s.Stop()
		up.Close()
		if (status == 503 && (calls.Load() != 2 || r.StatusCode != 200)) || (status == 403 && (calls.Load() != 1 || r.StatusCode != 403)) {
			t.Fatal(status, calls.Load(), r.StatusCode)
		}
	}
}
