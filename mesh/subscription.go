package mesh

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"strings"
	"time"
)

func clientFor(_ string) *http.Client {
	return &http.Client{Timeout: 12 * time.Second, Transport: transport}
}

// FetchChannels reserves station zero for the catalog.
func FetchChannels(address string) (string, error) {
	m, e := parseStation(address, true)
	if e != nil || m[3] != "0" {
		return "", fmt.Errorf("expected station zero for catalog")
	}
	origin := "https://" + m[1]
	c := clientFor(origin)
	defer c.CloseIdleConnections()
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	ClientPolicy(address)
	req, e := http.NewRequest("POST", origin+"/tune", strings.NewReader(address))
	if e != nil {
		return "", fmt.Errorf("invalid catalog")
	}
	identify(req.Header, "")
	req.Header.Set("X-Mesh-Device", m[2])
	req.Header.Set("Content-Type", "text/plain")
	r, e := sendTune(c, req, address)
	if e != nil {
		return "", fmt.Errorf("catalog unavailable")
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return "", fmt.Errorf("catalog HTTP %d", r.StatusCode)
	}
	b, e := io.ReadAll(io.LimitReader(r.Body, 4<<20+1))
	var rows []struct{ Address string }
	if e != nil || len(b) > 4<<20 || json.Unmarshal(b, &rows) != nil || rows == nil {
		return "", fmt.Errorf("invalid catalog")
	}
	for _, v := range rows {
		x, e := parseStation(v.Address, false)
		if e != nil || x[1] != m[1] || x[2] != m[2] {
			return "", fmt.Errorf("invalid catalog address")
		}
	}
	return string(b), nil
}
