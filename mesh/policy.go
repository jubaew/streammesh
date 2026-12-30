package mesh

import (
	"encoding/base64"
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

type remoteRule struct {
	Minimum, Latest         int
	Force                   bool
	URL, Notice             string
	Buffer, Timeout, Upload int
	Sharing                 bool
}

var profile struct {
	sync.RWMutex

	platform, id, model string
	build               int
	policyHost, raw     string
	until               time.Time
	rule                *remoteRule
}

func ConfigureDevice(platform, id, model string, build int) error {
	if platform != "android" && platform != "ios" || len(id) < 1 || len(id) > 128 || strings.ContainsAny(id, "\r\n") || build < 0 {
		return fmt.Errorf("invalid device")
	}
	profile.Lock()
	defer profile.Unlock()
	if profile.platform != platform {
		profile.rule = nil
		profile.until = time.Time{}
	}
	profile.platform = platform
	profile.id = id
	profile.model = model
	profile.build = build
	return nil
}
func identify(h http.Header, sid string) {
	profile.RLock()
	defer profile.RUnlock()
	if sid != "" {
		h.Set("X-Mesh-Session", sid)
	}
	if profile.id != "" {
		h.Set("X-Mesh-Platform", profile.platform)
		h.Set("X-Mesh-Device", profile.id)
		h.Set("X-Mesh-Build", strconv.Itoa(profile.build))
		h.Set("X-Mesh-Model", base64.RawURLEncoding.EncodeToString([]byte(profile.model)))
	}
}
func ClientPolicy(subscription string) (string, error) {
	m, err := parseStation(subscription, true)
	if err != nil {
		return "", err
	}
	subscription = "https://" + m[1]
	u, e := url.Parse(subscription)
	profile.RLock()
	p := profile.platform
	profile.RUnlock()
	if e != nil || u.Scheme != "https" || u.Host == "" || p == "" || u.User != nil {
		return "", fmt.Errorf("configure device first")
	}
	profile.RLock()
	if profile.policyHost == u.Host+"/"+p && time.Now().Before(profile.until) {
		raw := profile.raw
		profile.RUnlock()
		return raw, nil
	}
	profile.RUnlock()
	c := clientFor(subscription)
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	c.Timeout = 2500 * time.Millisecond
	defer c.CloseIdleConnections()
	r, e := c.Get("https://" + u.Host + "/client/" + p)
	if e != nil {
		return "", fmt.Errorf("policy unavailable")
	}
	defer r.Body.Close()
	b, e := io.ReadAll(io.LimitReader(r.Body, 65536))
	var rule remoteRule
	if e != nil || r.StatusCode != 200 || json.Unmarshal(b, &rule) != nil || rule.Buffer < 1 {
		return "", fmt.Errorf("policy unavailable")
	}
	profile.Lock()
	profile.policyHost = u.Host + "/" + p
	profile.raw = string(b)
	profile.until = time.Now().Add(60 * time.Second)
	profile.rule = &rule
	profile.Unlock()
	return string(b), nil
}
func BufferSeconds() int {
	profile.RLock()
	defer profile.RUnlock()
	if profile.rule != nil {
		return profile.rule.Buffer
	}
	return 12
}
func TimeoutSeconds() int {
	profile.RLock()
	defer profile.RUnlock()
	if profile.rule != nil {
		return profile.rule.Timeout
	}
	return 25
}
