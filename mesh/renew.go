package mesh

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A playback URL alone never authorizes a refresh. Keep subscriptions in memory only.
var subscriptions = struct {
	sync.Mutex
	refs map[string]string
	fifo []string
}{refs: map[string]string{}}

type lease struct {
	sync.Mutex
	source, current string
	expires         time.Time
	retry           time.Time
	generation      int64
}

func ticketParts(addr string) (id string, exp time.Time) {
	u, e := url.Parse(addr)
	if e != nil {
		return
	}
	a := strings.Split(u.Path, "/")
	if len(a) != 5 || a[1] != "u" || (len(a[2]) != 168 && len(a[2]) != 232) || a[3] != "live" {
		return
	}
	n, e := strconv.ParseInt(a[2][16:32], 16, 64)
	if e != nil {
		return
	}
	return a[4], time.Unix(n, 0)
}
func remember(source string, b []byte) {
	var rows []struct{ Address string }
	if json.Unmarshal(b, &rows) != nil {
		return
	}
	subscriptions.Lock()
	defer subscriptions.Unlock()
	for _, r := range rows {
		if id, _ := ticketParts(r.Address); id == "" {
			continue
		}
		if _, ok := subscriptions.refs[r.Address]; !ok {
			subscriptions.fifo = append(subscriptions.fifo, r.Address)
		}
		subscriptions.refs[r.Address] = source
		for len(subscriptions.fifo) > 16384 {
			delete(subscriptions.refs, subscriptions.fifo[0])
			subscriptions.fifo = subscriptions.fifo[1:]
		}
	}
}
func (s *Session) initLease() {
	subscriptions.Lock()
	s.auth.source = subscriptions.refs[s.base]
	subscriptions.Unlock()
	s.auth.current = s.base
	_, s.auth.expires = ticketParts(s.base)
}
func (s *Session) endpoint(ctx context.Context, failed string) (string, error) {
	a := &s.auth
	a.Lock()
	defer a.Unlock()
	if s.station != "" {
		if now := s.generation.Load(); a.generation != now {
			a.generation = now
			a.current = ""
		}
		if failed != "" {
			// A refused ticket usually means that the IP changed.
			markMoved()
		}
		if a.current != "" && ((failed != "" && failed != a.current) || (failed == "" && time.Until(a.expires) > 2*time.Minute)) {
			return a.current, nil
		}
		v, exp, e := s.resolve(ctx)
		if e != nil {
			return "", e
		}
		a.current = v
		a.expires = exp
		return v, nil
	}
	if a.current == "" {
		return s.base, nil
	}
	if a.source == "" || failed != "" && failed != a.current {
		return a.current, nil
	}
	if failed == "" && (time.Until(a.expires) > 2*time.Minute || time.Now().Before(a.retry)) {
		return a.current, nil
	}
	next, exp, e := renew(ctx, a.source, a.current)
	if e != nil {
		a.retry = time.Now().Add(5 * time.Second)
		if failed == "" && time.Now().Before(a.expires) {
			return a.current, nil
		}
		return "", e
	}
	a.current = next
	a.expires = exp
	a.retry = time.Time{}
	return next, nil
}
func renew(ctx context.Context, source, addr string) (string, time.Time, error) {
	fail := fmt.Errorf("playback renewal failed")
	id, _ := ticketParts(addr)
	req, e := http.NewRequestWithContext(ctx, "GET", source, nil)
	if e != nil || id == "" {
		return "", time.Time{}, fail
	}
	identify(req.Header, "")
	req.Header.Set("X-Mesh-Channel", id)
	cli := clientFor(source)
	defer cli.CloseIdleConnections()
	cli.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, e := cli.Do(req)
	if e != nil {
		return "", time.Time{}, fail
	}
	defer resp.Body.Close()
	var rows []struct{ Address string }
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&rows) != nil {
		return "", time.Time{}, fail
	}
	old, _ := url.Parse(addr)
	for _, v := range rows {
		next, exp := ticketParts(v.Address)
		u, e := url.Parse(v.Address)
		if next == id && e == nil && u.Scheme == "https" && u.Host == old.Host && u.User == nil && u.RawQuery == "" && u.Fragment == "" {
			return v.Address, exp, nil
		}
	}
	return "", time.Time{}, fail
}
func (s *Session) pullOnce(ctx context.Context, k string) (*http.Response, error) {
	base, e := s.endpoint(ctx, "")
	if e != nil {
		return nil, e
	}
	busy := 0
	for i := 0; ; i++ {
		req, e := http.NewRequestWithContext(ctx, "GET", base+"/"+k, nil)
		if e != nil {
			return nil, e
		}
		s.identify(req.Header)
		resp, e := s.client.Do(req)
		if e == nil && resp.StatusCode == 403 && resp.Header.Get("X-Mesh-Busy") == "1" && busy < 2 {
			resp.Body.Close()
			busy++
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(100*busy) * time.Millisecond):
			}
			i--
			continue
		}
		if e != nil || resp.StatusCode != 403 || i != 0 || s.auth.source == "" {
			return resp, e
		}
		resp.Body.Close()
		base, e = s.endpoint(ctx, base)
		if e != nil {
			return nil, e
		}
	}
}

// Release only this device's session. Do not wait on the player/UI thread.
func (s *Session) release() {
	s.auth.Lock()
	base := s.auth.current
	s.auth.Unlock()
	if id, _ := ticketParts(base); id == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, e := http.NewRequestWithContext(ctx, "POST", base+"/release", nil)
	if e != nil {
		return
	}
	s.identify(req.Header)
	if req.Header.Get("X-Mesh-Device") == "" {
		return
	}
	if resp, e := s.client.Do(req); e == nil {
		resp.Body.Close()
	}
}
