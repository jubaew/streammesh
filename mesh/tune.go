package mesh

import (
	"context"
	"fmt"
	"github.com/jubaew/streammesh/internal/station"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var ticketPath = regexp.MustCompile(`^/u/([a-f0-9]{168}|[a-f0-9]{232})/live/[a-zA-Z0-9_-]+$`)

func parseStation(addr string, list bool) ([]string, error) {
	m, e := station.Parse(addr, list)
	if e != nil {
		return nil, e
	}
	profile.RLock()
	device := profile.id
	profile.RUnlock()
	if device != "" && m[2] != device {
		return nil, fmt.Errorf("device mismatch")
	}
	return m, nil
}

func openStation(address, stun string, turn, user, password, signalHost string) (*Session, error) {
	m, e := parseStation(address, false)
	if e != nil {
		return nil, e
	}
	return openSession("https://"+m[1]+"/live/bootstrap", stun, true, "", turn, user, password, signalHost, address)
}

// OpenWithSharing opens a channel. Without sharing the session never contacts
// other viewers and plays from the server only.
func OpenWithSharing(address, stun string, sharing bool) (*Session, error) {
	m, e := parseStation(address, false)
	if e != nil {
		return nil, e
	}
	return openSession("https://"+m[1]+"/live/bootstrap", stun, sharing, "", "", "", "", "", address)
}
func (s *Session) identify(h http.Header) {
	identify(h, s.sid)
	if s.station != "" {
		m, _ := station.Parse(s.station, false)
		h.Set("X-Mesh-Device", m[2])
	}
}
func (s *Session) resolve(ctx context.Context) (string, time.Time, error) {
	for {
		v, exp, status, e := s.resolveOnce(ctx)
		if e == nil || status != http.StatusTooManyRequests || !recentlyMoved() || s.stopped.Load() {
			return v, exp, e
		}
		select {
		case <-ctx.Done():
			return "", time.Time{}, e
		case <-time.After(moveRetry):
		}
	}
}
func (s *Session) resolveOnce(ctx context.Context) (string, time.Time, int, error) {
	fail := fmt.Errorf("channel authorization failed")
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(s.base, "/live/bootstrap")+"/tune", strings.NewReader(s.station))
	if e != nil {
		return "", time.Time{}, 0, fail
	}
	req.Header.Set("Content-Type", "text/plain")
	s.identify(req.Header)
	req.Header.Set("X-Mesh-Startup", "retry")
	if _, e := parseStation(s.station, false); e != nil {
		return "", time.Time{}, 0, fail
	}
	cli := *s.client
	cli.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	r, e := sendTune(&cli, req, s.station)
	if e != nil {
		return "", time.Time{}, 0, fail
	}
	defer r.Body.Close()
	b, e := io.ReadAll(io.LimitReader(r.Body, 2049))
	if e != nil || len(b) > 2048 || r.StatusCode != 200 {
		return "", time.Time{}, r.StatusCode, fail
	}
	v := string(b)
	id, exp := ticketParts(v)
	u, e := url.Parse(v)
	if e != nil || id == "" || u.Scheme != "https" || u.Hostname() == "" || !ticketPath.MatchString(u.EscapedPath()) || u.ForceQuery || u.User != nil || u.RawQuery != "" || u.Fragment != "" || !exp.After(time.Now()) {
		return "", time.Time{}, 0, fail
	}
	return v, exp, r.StatusCode, nil
}
