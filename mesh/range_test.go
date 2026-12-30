package mesh

import (
	"net/http/httptest"
	"testing"
)

func TestSegmentRange(t *testing.T) {
	data := []byte("abcdef")
	key := digest(data)
	s := &Session{cache: map[string][]byte{key: data}}
	r := httptest.NewRequest("GET", "/"+key, nil)
	r.Header.Set("Range", "bytes=1-3")
	w := httptest.NewRecorder()
	s.serve(w, r)
	if w.Code != 206 || w.Body.String() != "bcd" || w.Header().Get("Content-Range") != "bytes 1-3/6" {
		t.Fatal(w.Code, w.Header(), w.Body.String())
	}
}
