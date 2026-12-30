//go:build !android && !ios

package mesh

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

func OpenSeed(address, stun, key string) (*Session, error) {
	return openSession(address, stun, true, key, "", "", "", "")
}

func FetchSeedChannels(address string) (string, error) {
	u, e := url.Parse(address)
	if e != nil || u.Scheme != "https" || u.Host == "" {
		return "", fmt.Errorf("invalid subscription")
	}
	c := clientFor(address)
	defer c.CloseIdleConnections()
	profile.RLock()
	configured := profile.id != ""
	profile.RUnlock()
	if configured {
		return "", fmt.Errorf("unexpected client profile")
	}
	req, e := http.NewRequest("GET", address, nil)
	if e != nil {
		return "", e
	}
	identify(req.Header, "")
	r, e := c.Do(req)
	if e != nil {
		return "", fmt.Errorf("subscription connection failed")
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return "", fmt.Errorf("subscription HTTP %d", r.StatusCode)
	}
	b, e := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if e != nil || !json.Valid(b) {
		return "", fmt.Errorf("invalid channel list")
	}
	remember(address, b)
	return string(b), nil
}
