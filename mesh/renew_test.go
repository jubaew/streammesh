package mesh

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type renewalTransport func(*http.Request) (*http.Response, error)

func (f renewalTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestRenew(t *testing.T) {
	for _, late := range []bool{true, false} {
		now := time.Now().Unix()
		exp := now + 3600
		if late {
			exp = now - 2
		}
		addr := func(end int64) string {
			return fmt.Sprintf("https://media.invalid/u/%016x%016x%s/live/abc", now-5, end, strings.Repeat("a", 136))
		}
		first, next := addr(exp), addr(now+86400)
		source := "https://control.invalid/u/secret/list.json"
		var calls atomic.Int32
		prev := transport
		transport = renewalTransport(func(r *http.Request) (*http.Response, error) {
			code := 200
			body := "ok"
			switch r.URL.String() {
			case source:
				if r.Header.Get("X-Mesh-Channel") != "abc" {
					t.Error("wrong scope")
				}
				calls.Add(1)
				body = `[{"Address":"` + next + `"}]`
			case first + "/index.m3u8":
				code = 403
			case next + "/index.m3u8":
			default:
				t.Error("unexpected address")
			}
			return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
		})
		remember(source, []byte(`[{"Address":"`+first+`"}]`))
		s := &Session{base: first, client: clientFor(first)}
		s.initLease()
		for i := 0; i < 2; i++ {
			resp, e := s.pull(context.Background(), "index.m3u8")
			if e != nil || resp.StatusCode != 200 {
				t.Fatal("renewal", e)
			}
			resp.Body.Close()
		}
		transport = prev
		if calls.Load() != 1 {
			t.Fatal("duplicate renewal")
		}
	}
}
