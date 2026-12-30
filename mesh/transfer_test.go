package mesh

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestConcurrentAndCorrupt(t *testing.T) {
	var requests atomic.Int32
	data := []byte("one verified segment")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		time.Sleep(time.Millisecond * 20)
		w.Write(data)
	}))
	defer srv.Close()
	s, e := openSession(srv.URL+"/live/demo", "", false, "", "", "", "", "")
	if e != nil {
		t.Fatal(e)
	}
	defer s.Stop()
	url := strings.TrimSuffix(s.URL(), "index.m3u8")
	var g sync.WaitGroup
	for i := 0; i < 8; i++ {
		g.Add(1)
		go func() {
			defer g.Done()
			r, e := http.Get(url + digest(data))
			if e != nil {
				t.Error(e)
				return
			}
			defer r.Body.Close()
			b, _ := io.ReadAll(r.Body)
			if !bytes.Equal(b, data) {
				t.Error("data")
			}
		}()
	}
	g.Wait()
	if requests.Load() != 1 || s.ServerBytes() != int64(len(data)) {
		t.Fatal(requests.Load())
	}
	r, e := http.Get(url + digest([]byte("different")))
	if e != nil {
		t.Fatal(e)
	}
	r.Body.Close()
	if r.StatusCode != 502 {
		t.Fatal(r.StatusCode)
	}
}
func TestBudgets(t *testing.T) {
	s := new(Session)
	list := digest([]byte("a")) + "\n" + digest([]byte("b")) + "\n" + digest([]byte("c"))
	for i, v := range []string{"fast", "", "save"} {
		s.playlist(list, v)
		if len(s.want) != i+1 || s.budget.Load() != []int64{350, 850, 1300}[i] {
			t.Fatal(v)
		}
	}
}
