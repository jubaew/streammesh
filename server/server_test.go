package server

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jubaew/streammesh/internal/proof"
	"github.com/jubaew/streammesh/internal/testkey"

	"github.com/gorilla/websocket"
	"github.com/pion/stun/v4"
)

func start(t *testing.T, c Config) (*Server, *httptest.Server) {
	t.Helper()
	s, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	h := httptest.NewServer(s.Handler())
	t.Cleanup(func() { h.CloseClientConnections(); h.Close(); s.Close() })
	return s, h
}
func ts() []byte {
	b := make([]byte, 188*4)
	rand.Read(b)
	b[0] = 0x47
	return b
}

type caller struct {
	base, device, sid string
	key               *testkey.Signer
	secret            string
}

func (c *caller) request(channel string, change func(http.Header)) *http.Request {
	body := "rtmp://tv.example.com:443/" + c.device + "/" + channel
	r, _ := http.NewRequest("POST", c.base+"/tune", strings.NewReader(body))
	r.Header.Set("X-Mesh-Device", c.device)
	r.Header.Set("X-Mesh-Session", c.sid)
	r.Header.Set("X-Mesh-Model", base64.RawURLEncoding.EncodeToString([]byte("Model")))
	if c.secret != "" {
		proof.Fast(r.Header, body, c.secret)
	} else {
		proof.Sign(r.Header, body, c.key)
	}
	if change != nil {
		change(r.Header)
	}
	return r
}
func do(t *testing.T, r *http.Request) (int, string, http.Header) {
	t.Helper()
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Header
}
func (c *caller) media(ticket, file string) *http.Request {
	i := strings.Index(ticket, "/u/")
	r, _ := http.NewRequest("GET", c.base+ticket[i:]+"/"+file, nil)
	r.Header.Set("X-Mesh-Device", c.device)
	r.Header.Set("X-Mesh-Session", c.sid)
	return r
}

func TestAuthorization(t *testing.T) {
	var last Request
	answer := Allow
	_, h := start(t, Config{Channels: []Channel{{Number: 1, Name: "One"}}, MediaHost: "media.example.com",
		Authorize: func(r Request) Decision { last = r; return answer }})
	c := &caller{base: h.URL, device: "dev-1", sid: "s1", key: testkey.New()}

	first := c.request("1", nil)
	code, ticket, head := do(t, first)
	if code != 200 || !strings.HasPrefix(ticket, "https://media.example.com/u/") || len(head.Get("X-Mesh-Launch")) != 40 {
		t.Fatal(code, ticket)
	}
	if last.Device != "dev-1" || last.Channel != 1 || last.Model != "Model" || last.IP != "127.0.0.1" || last.Fingerprint != proof.Fingerprint(c.key.PublicBytes()) {
		t.Fatalf("%+v", last)
	}
	// The same signed request again.
	again := first.Clone(t.Context())
	again.Body, _ = first.GetBody()
	if code, _, h := do(t, again); code != 401 || h.Get("X-Mesh-Reauth") != "1" {
		t.Fatal("replay", code)
	}
	for name, change := range map[string]func(http.Header){
		"signature": func(h http.Header) { h.Set("X-Mesh-Session", "other") },
		"time":      func(h http.Header) { h.Set("X-Mesh-Time", fmt.Sprint(time.Now().Unix()-61)) },
		"key":       func(h http.Header) { h.Set("X-Mesh-Key", "AAAA") },
		"unsigned":  func(h http.Header) { h.Del("X-Mesh-Signature") },
	} {
		if code, _, _ := do(t, c.request("1", change)); code != 401 {
			t.Error(name, code)
		}
	}
	if code, _, _ := do(t, c.request("1", func(h http.Header) { h.Set("X-Mesh-Device", "dev-2") })); code != 400 {
		t.Error("foreign device", code)
	}

	c.secret = head.Get("X-Mesh-Launch")
	last = Request{}
	code, list, head := do(t, c.request("0", nil))
	if code != 200 || head.Get("X-Mesh-Launch") != "" || last.Fingerprint == "" {
		t.Fatal("launch secret", code, last)
	}
	var rows []struct{ Name, Address string }
	if json.Unmarshal([]byte(list), &rows) != nil || len(rows) != 1 || rows[0].Address != "rtmp://tv.example.com:443/dev-1/1" {
		t.Fatal(list)
	}
	// The secret of one device is useless for another.
	thief := &caller{base: h.URL, device: "dev-2", sid: "s", secret: c.secret}
	if code, _, _ := do(t, thief.request("1", nil)); code != 401 {
		t.Fatal("secret moved", code)
	}
	if code, _, _ := do(t, c.request("9", nil)); code != 404 {
		t.Fatal("unknown channel", code)
	}
	for _, d := range []Decision{Deny, Upgrade, Unverified, Busy} {
		answer = d
		if code, body, _ := do(t, c.request("1", nil)); code != int(d) || body != "" {
			t.Error(d, code)
		}
	}
	for _, d := range []Decision{1, -1, 200, 500} {
		answer = d
		if code, _, _ := do(t, c.request("1", nil)); code != 403 {
			t.Error("unknown answer must deny", d, code)
		}
	}
}

func TestTickets(t *testing.T) {
	s, h := start(t, Config{AllowAll: true, MaxPerDevice: 1, Channels: []Channel{{Number: 1, Name: "One"}, {Number: 2, Name: "Two"}}})
	c := &caller{base: h.URL, device: "dev-1", sid: "s1", key: testkey.New()}
	_, ticket, _ := do(t, c.request("1", nil))
	if code, _, _ := do(t, c.media(ticket, "index.m3u8")); code != 503 {
		t.Fatal("empty channel", code)
	}
	data := ts()
	if err := s.Push(1, data, 2*time.Second); err != nil {
		t.Fatal(err)
	}
	code, list, _ := do(t, c.media(ticket, "index.m3u8"))
	if code != 200 || !strings.Contains(list, "#EXTINF:2.000,") {
		t.Fatal(code, list)
	}
	name := strings.TrimSpace(list[strings.LastIndex(strings.TrimSpace(list), "\n")+1:])
	if code, b, _ := do(t, c.media(ticket, name)); code != 200 || b != string(data) {
		t.Fatal("segment", code)
	}
	denied := func(what string, r *http.Request) {
		t.Helper()
		if code, _, _ := do(t, r); code != 403 {
			t.Error(what, code)
		}
	}
	denied("other channel", c.media(strings.TrimSuffix(ticket, "1")+"2", "index.m3u8"))
	flip := []byte(ticket)
	i := strings.Index(ticket, "/u/") + 3 + 31
	flip[i] = "10"[flip[i]&1]
	denied("longer life", c.media(string(flip), "index.m3u8"))
	r := c.media(ticket, "index.m3u8")
	r.Header.Set("X-Mesh-Device", "dev-2")
	denied("other device", r)
	r = c.media(ticket, "index.m3u8")
	r.Header.Del("X-Mesh-Session")
	denied("bare link", r)
	old := s.ticket("dev-1", "s1", "", 1, time.Now().Add(-time.Hour))
	denied("expired", c.media("https://x/u/"+old+"/live/1", "index.m3u8"))

	// One session per device: a second one waits for the release of the first.
	second := &caller{base: h.URL, device: "dev-1", sid: "s2", key: c.key}
	if code, _, _ := do(t, second.request("1", nil)); code != 429 {
		t.Fatal("limit", code)
	}
	if code, _, _ := do(t, c.request("1", nil)); code != 200 {
		t.Fatal("renewal of the running session", code)
	}
	r = c.media(ticket, "release")
	r.Method = "POST"
	if code, _, _ := do(t, r); code != 204 {
		t.Fatal("release", code)
	}
	if code, _, _ := do(t, second.request("1", nil)); code != 200 {
		t.Fatal("after release", code)
	}
}

func TestClientIP(t *testing.T) {
	s := &Server{cfg: Config{IPHeader: "X-Forwarded-For"}}
	for _, v := range [][3]string{
		{"127.0.0.1:1", "6.6.6.6, 203.0.113.5", "203.0.113.5"},
		{"203.0.113.9:1", "6.6.6.6", "203.0.113.9"}, // not from a proxy
		{"127.0.0.1:1", "", "127.0.0.1"},
		{"[::ffff:203.0.113.9]:1", "", "203.0.113.9"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = v[0]
		if v[1] != "" {
			r.Header.Set("X-Forwarded-For", v[1])
		}
		if got := s.clientIP(r); got != v[2] {
			t.Error(v, got)
		}
	}
}

func TestConfig(t *testing.T) {
	for name, text := range map[string]string{
		"nobody decides": `{}`,
		"typo":           `{"allow_all":true,"chanels":[]}`,
		"secret":         `{"allow_all":true,"secret":"short"}`,
		"half TLS":       `{"allow_all":true,"cert":"a"}`,
		"lifetime":       `{"allow_all":true,"ticket_seconds":60}`,
		"channel":        `{"allow_all":true,"channels":[{"number":0,"name":"x"}]}`,
		"source":         `{"allow_all":true,"channels":[{"number":1,"name":"x","source":"live.m3u8"}]}`,
		"protocol":       `{"allow_all":true,"channels":[{"number":1,"name":"x","source":"gopher://x/a"}]}`,
	} {
		c, err := Parse([]byte(text))
		if err == nil {
			_, err = New(c)
		}
		if err == nil {
			t.Error("accepted", name)
		}
	}
	b, err := os.ReadFile("../examples/config.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(b); err != nil {
		t.Error(err)
	}
}

func TestWindow(t *testing.T) {
	c := newChannel(t.Context(), Channel{Number: 1}, 3)
	for i := range 20 {
		if err := c.push(ts(), 1900*time.Millisecond, i == 10); err != nil {
			t.Fatal(err)
		}
	}
	list := string(c.playlist())
	for _, v := range []string{"#EXT-X-MEDIA-SEQUENCE:17\n", "#EXT-X-DISCONTINUITY-SEQUENCE:1\n", "#EXT-X-TARGETDURATION:2\n"} {
		if !strings.Contains(list, v) {
			t.Error("missing", v, list)
		}
	}
	if strings.Count(list, "#EXTINF") != 3 || strings.Contains(list, "DISCONTINUITY\n") || len(c.segments) != 9 {
		t.Error(list)
	}
	if c.push([]byte("<html>"), time.Second, false) == nil || c.push(make([]byte, 376), time.Second, false) == nil {
		t.Error("accepted something else than MPEG-TS")
	}
}

func TestSource(t *testing.T) {
	dir := t.TempDir()
	write := func(first, n int) {
		var b strings.Builder
		fmt.Fprintf(&b, "#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:%d\n", first)
		for i := first; i < first+n; i++ {
			name := fmt.Sprintf("a%d.ts", i)
			if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
				os.WriteFile(filepath.Join(dir, name), ts(), 0o600)
			}
			fmt.Fprintf(&b, "#EXTINF:1.0,\n%s\n", name)
		}
		tmp := filepath.Join(dir, "tmp")
		os.WriteFile(tmp, []byte(b.String()), 0o600)
		os.Rename(tmp, filepath.Join(dir, "live.m3u8"))
	}
	write(5, 5)
	files := httptest.NewServer(http.FileServer(http.Dir(dir)))
	defer files.Close()
	os.WriteFile(filepath.Join(dir, "master.m3u8"), []byte("#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1\nlive.m3u8\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "bad.m3u8"), []byte("#EXTM3U\n#EXTINF:1,\n../secret.ts\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "key.m3u8"), []byte("#EXTM3U\n#EXT-X-KEY:METHOD=AES-128,URI=\"k\"\n#EXTINF:1,\na5.ts\n"), 0o600)
	s, err := New(Config{AllowAll: true, Channels: []Channel{
		{Number: 1, Name: "file", Source: filepath.Join(dir, "live.m3u8")},
		{Number: 2, Name: "web", Source: files.URL + "/master.m3u8"},
		{Number: 3, Name: "outside", Source: filepath.Join(dir, "bad.m3u8")},
		{Number: 4, Name: "encrypted", Source: filepath.Join(dir, "key.m3u8")},
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	count := func(n int) int {
		c := s.channel(n)
		c.mu.RLock()
		defer c.mu.RUnlock()
		return len(c.segments)
	}
	wait := func(what string, ok func() bool) {
		t.Helper()
		for range 80 {
			if ok() {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal(what, s.Stats())
	}
	wait("start", func() bool { return count(1) == 3 && count(2) == 3 })
	write(8, 5)
	wait("follow", func() bool { return count(1) == 6 && count(2) == 6 })
	// The encoder starts again from zero.
	os.RemoveAll(filepath.Join(dir, "a0.ts"))
	write(0, 2)
	wait("restart", func() bool {
		return count(1) == 8 && strings.Count(string(s.channel(1).playlist()), "#EXT-X-DISCONTINUITY\n") == 1
	})
	for _, v := range s.Stats() {
		if v.Number > 2 && (v.Ready || v.Error == "") {
			t.Errorf("%+v", v)
		}
	}
}

func TestSwarmShape(t *testing.T) {
	var s swarm
	var all []*viewer
	check := func() {
		t.Helper()
		for i, v := range all {
			if len(v.links) > maxLinks || (len(all) > 2 && len(v.links) < 1) {
				t.Fatalf("viewer %d of %d has %d links", i, len(all), len(v.links))
			}
			for id, o := range v.links {
				if o.links[id] != v || o == v {
					t.Fatal("one-sided link")
				}
			}
		}
	}
	drain := func() {
		for _, v := range all {
			for len(v.out) > 0 {
				<-v.out
			}
		}
	}
	for range 200 {
		all = append(all, s.join(true))
		check()
		drain()
	}
	for len(all) > 3 {
		i := len(all) / 2
		s.leave(all[i])
		all = append(all[:i], all[i+1:]...)
		check()
		drain()
	}
	// A stranger cannot send into a link it is not part of.
	a, b := all[0], s.join(false)
	drain()
	s.forward(b, message{ID: "guess", SDP: json.RawMessage(`{}`)})
	for id := range a.links {
		if _, own := b.links[id]; !own {
			s.forward(b, message{ID: id, SDP: json.RawMessage(`{}`)})
		}
	}
	if len(a.out) != 0 {
		t.Fatal("foreign link used")
	}
}

func TestStun(t *testing.T) {
	s, err := New(Config{AllowAll: true, StunListen: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	probe, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := probe.LocalAddr().String()
	probe.Close()
	if s, err = New(Config{AllowAll: true, StunListen: address}); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c, err := net.Dial("udp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.Write([]byte("noise"))
	c.Write(stun.MustBuild(stun.TransactionID, stun.BindingRequest).Raw)
	c.SetReadDeadline(time.Now().Add(3 * time.Second))
	b := make([]byte, 1500)
	n, err := c.Read(b)
	if err != nil {
		t.Fatal(err)
	}
	m := stun.Message{Raw: b[:n]}
	var a stun.XORMappedAddress
	if m.Decode() != nil || a.GetFrom(&m) != nil || a.String() != c.LocalAddr().String() {
		t.Fatal(a)
	}
}

// Access ends with the ticket, also for a client that stops renewing and only
// keeps the signal connection to receive from other viewers.
func TestSignalEndsWithTicket(t *testing.T) {
	s, h := start(t, Config{AllowAll: true, Channels: []Channel{{Number: 1, Name: "One"}}})
	s.Push(1, ts(), time.Second)
	const life = 2 * time.Second
	soon := func(sid string) string {
		issued := time.Now().Add(life - time.Duration(s.cfg.TicketSeconds)*time.Second)
		return "/u/" + s.ticket("dev", sid, "", 1, issued) + "/live/1"
	}
	connect := func(sid string) *websocket.Conn {
		t.Helper()
		head := http.Header{"X-Mesh-Device": {"dev"}, "X-Mesh-Session": {sid}}
		ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(h.URL, "http")+soon(sid)+"/signal", head)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ws.Close() })
		return ws
	}
	closed := func(ws *websocket.Conn, wait time.Duration) bool {
		ws.SetReadDeadline(time.Now().Add(wait))
		for {
			if _, _, err := ws.ReadMessage(); err != nil {
				timeout, ok := err.(net.Error)
				return !ok || !timeout.Timeout()
			}
		}
	}
	revoked, renewed := connect("revoked"), connect("renewed")
	// The second viewer gets a new ticket and uses it for the playlist.
	c := &caller{base: h.URL, device: "dev", sid: "renewed"}
	if code, _, _ := do(t, c.media("https://x/u/"+s.ticket("dev", "renewed", "", 1, time.Now())+"/live/1", "index.m3u8")); code != 200 {
		t.Fatal(code)
	}
	if !closed(revoked, life+2*time.Second) {
		t.Error("still connected after the ticket ended")
	}
	if closed(renewed, time.Second) {
		t.Error("a renewed viewer was disconnected")
	}
}
