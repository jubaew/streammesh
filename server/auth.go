package server

import (
	"container/list"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jubaew/streammesh/internal/proof"
	"github.com/jubaew/streammesh/internal/station"
)

const (
	clockSkew  = 60 * time.Second
	launchLife = 12 * time.Hour
	maxLogins  = 100000
	// A session without any request for this long gives its place back.
	sessionIdle = 35 * time.Second
)

func loadPair(cert, key string) (*tls.Config, error) {
	p, err := tls.LoadX509KeyPair(cert, key)
	if err != nil {
		return nil, err
	}
	return &tls.Config{Certificates: []tls.Certificate{p}, MinVersion: tls.VersionTLS12}, nil
}

// logins remembers the launch secrets and the used nonces, oldest first.
type login struct {
	device, fingerprint, secret string
	until                       time.Time
}
type logins struct {
	sync.Mutex
	order  *list.List
	device map[string][]*list.Element
	nonces map[string]time.Time
	swept  time.Time
}

// fresh reports whether a nonce was not used before. It is called only after
// the signature or tag was verified, so strangers cannot fill the table.
func (l *logins) fresh(nonce string, now time.Time) bool {
	l.Lock()
	defer l.Unlock()
	if l.nonces == nil {
		l.nonces = map[string]time.Time{}
	}
	if now.Sub(l.swept) > clockSkew {
		l.swept = now
		for k, t := range l.nonces {
			if now.After(t) {
				delete(l.nonces, k)
			}
		}
	}
	if _, used := l.nonces[nonce]; used {
		return false
	}
	l.nonces[nonce] = now.Add(2*clockSkew + time.Second)
	return true
}
func (l *logins) remove(e *list.Element) {
	v := l.order.Remove(e).(*login)
	var keep []*list.Element
	for _, x := range l.device[v.device] {
		if x != e {
			keep = append(keep, x)
		}
	}
	if len(keep) == 0 {
		delete(l.device, v.device)
	} else {
		l.device[v.device] = keep
	}
}
func (l *logins) add(device, fingerprint string, now time.Time) string {
	secret := make([]byte, 20)
	rand.Read(secret)
	v := &login{device, fingerprint, hex.EncodeToString(secret), now.Add(launchLife)}
	l.Lock()
	defer l.Unlock()
	if l.order == nil {
		l.order = list.New()
		l.device = map[string][]*list.Element{}
	}
	for l.order.Len() > 0 && (l.order.Len() >= maxLogins || now.After(l.order.Front().Value.(*login).until)) {
		l.remove(l.order.Front())
	}
	if old := l.device[device]; len(old) >= 4 {
		l.remove(old[0])
	}
	l.device[device] = append(l.device[device], l.order.PushBack(v))
	return v.secret
}
func (l *logins) find(device string, match func(secret string) bool, now time.Time) string {
	l.Lock()
	defer l.Unlock()
	for _, e := range l.device[device] {
		if v := e.Value.(*login); now.Before(v.until) && match(v.secret) {
			return v.fingerprint
		}
	}
	return ""
}

// sessions counts running sessions per device.
type sessions struct {
	sync.Mutex
	device map[string]map[string]time.Time
	swept  time.Time
}

func (s *sessions) enter(device, sid string, limit int, now time.Time) bool {
	if limit == 0 {
		return true
	}
	s.Lock()
	defer s.Unlock()
	if s.device == nil {
		s.device = map[string]map[string]time.Time{}
	}
	if now.Sub(s.swept) > time.Minute {
		s.swept = now
		for d, m := range s.device {
			for k, t := range m {
				if now.Sub(t) > sessionIdle {
					delete(m, k)
				}
			}
			if len(m) == 0 {
				delete(s.device, d)
			}
		}
	}
	m := s.device[device]
	if m == nil {
		m = map[string]time.Time{}
		s.device[device] = m
	}
	for k, t := range m {
		if now.Sub(t) > sessionIdle {
			delete(m, k)
		}
	}
	if _, running := m[sid]; !running && len(m) >= limit {
		return false
	}
	m[sid] = now
	return true
}
func (s *sessions) leave(device, sid string) {
	s.Lock()
	defer s.Unlock()
	if m := s.device[device]; m != nil {
		delete(m, sid)
		if len(m) == 0 {
			delete(s.device, device)
		}
	}
}

// access remembers how long each session may watch a channel, taken from the
// tickets it shows. Signal connections end with it.
type access struct {
	sync.Mutex
	until map[string]time.Time
	swept time.Time
}

func accessKey(r *http.Request) string {
	return r.Header.Get("X-Mesh-Device") + "\n" + r.Header.Get("X-Mesh-Session") + "\n" + r.PathValue("channel")
}
func (a *access) extend(key string, until, now time.Time) {
	a.Lock()
	defer a.Unlock()
	if a.until == nil {
		a.until = map[string]time.Time{}
	}
	if now.Sub(a.swept) > time.Minute {
		a.swept = now
		for k, t := range a.until {
			if now.After(t) {
				delete(a.until, k)
			}
		}
	}
	if until.After(a.until[key]) {
		a.until[key] = until
	}
}
func (a *access) left(key string) time.Duration {
	a.Lock()
	defer a.Unlock()
	return time.Until(a.until[key])
}

func (s *Server) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	ip = ip.Unmap()
	if s.cfg.IPHeader != "" && (ip.IsLoopback() || ip.IsPrivate()) {
		// Proxies append to a list, so only the last entry is trustworthy.
		v := r.Header.Values(s.cfg.IPHeader)
		if len(v) > 0 {
			last := v[len(v)-1]
			last = strings.TrimSpace(last[strings.LastIndex(last, ",")+1:])
			if real, err := netip.ParseAddr(last); err == nil {
				return real.Unmap().String()
			}
		}
	}
	return ip.String()
}

// verify returns the fingerprint of the installation that sent the request.
func (s *Server) verify(r *http.Request, body string) string {
	h := r.Header
	now := time.Now()
	sec, err := strconv.ParseInt(h.Get("X-Mesh-Time"), 10, 64)
	nonce, device := h.Get("X-Mesh-Nonce"), h.Get("X-Mesh-Device")
	if err != nil || now.Sub(time.Unix(sec, 0)).Abs() > clockSkew || len(nonce) < 16 || len(nonce) > 64 {
		return ""
	}
	fp := ""
	if tag := h.Get("X-Mesh-Tag"); tag != "" {
		fp = s.logins.find(device, func(secret string) bool {
			return hmac.Equal([]byte(tag), []byte(proof.Tag(secret, h, body)))
		}, now)
	} else {
		raw, e1 := base64.RawURLEncoding.DecodeString(h.Get("X-Mesh-Key"))
		sig, e2 := base64.RawURLEncoding.DecodeString(h.Get("X-Mesh-Signature"))
		if e1 != nil || e2 != nil {
			return ""
		}
		pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), raw)
		sum := sha256.Sum256(proof.Message(h, body))
		if err != nil || !ecdsa.VerifyASN1(pub, sum[:], sig) {
			return ""
		}
		fp = proof.Fingerprint(raw)
	}
	if fp == "" || !s.logins.fresh(fp+nonce, now) {
		return ""
	}
	return fp
}

func (s *Server) tune(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	raw, err := io.ReadAll(io.LimitReader(r.Body, 541))
	body := string(raw)
	m, e := station.Parse(body, true)
	if err != nil || e != nil || m[2] != r.Header.Get("X-Mesh-Device") {
		http.Error(w, "bad address", http.StatusBadRequest)
		return
	}
	fp := s.verify(r, body)
	if fp == "" {
		w.Header().Set("X-Mesh-Reauth", "1")
		http.Error(w, "sign again", http.StatusUnauthorized)
		return
	}
	number, _ := strconv.Atoi(m[3])
	device, ip := m[2], s.clientIP(r)
	if s.cfg.Authorize != nil {
		model, _ := base64.RawURLEncoding.DecodeString(r.Header.Get("X-Mesh-Model"))
		if len(model) > 128 {
			model = model[:128]
		}
		d := s.cfg.Authorize(Request{Device: device, Fingerprint: fp, IP: ip, Platform: r.Header.Get("X-Mesh-Platform"), Build: r.Header.Get("X-Mesh-Build"), Model: strings.ToValidUTF8(string(model), ""), Channel: number})
		switch d {
		case Allow:
		case Upgrade, Unverified, Busy:
			w.WriteHeader(int(d))
			return
		default:
			w.WriteHeader(int(Deny))
			return
		}
	}
	reply := []byte(nil)
	if number == 0 {
		reply = s.catalog(m[1], device)
		w.Header().Set("Content-Type", "application/json")
	} else {
		if s.channel(number) == nil {
			http.Error(w, "unknown channel", http.StatusNotFound)
			return
		}
		sid := r.Header.Get("X-Mesh-Session")
		if sid == "" || len(sid) > 64 {
			http.Error(w, "session missing", http.StatusBadRequest)
			return
		}
		if !s.sessions.enter(device, sid, s.cfg.MaxPerDevice, time.Now()) {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		host := s.cfg.MediaHost
		if host == "" {
			host = m[1]
		}
		reply = fmt.Appendf(nil, "https://%s/u/%s/live/%d", host, s.ticket(device, sid, ip, number, time.Now()), number)
		w.Header().Set("Content-Type", "text/plain")
	}
	if r.Header.Get("X-Mesh-Tag") == "" {
		w.Header().Set("X-Mesh-Launch", s.logins.add(device, fp, time.Now()))
	}
	w.Write(reply)
}

func (s *Server) numbers() []int {
	list := make([]int, 0, len(s.channels))
	for n := range s.channels {
		list = append(list, n)
	}
	sort.Ints(list)
	return list
}
func (s *Server) catalog(host, device string) []byte {
	type row struct{ Name, Group, Logo, Address string }
	s.mu.RLock()
	rows := make([]row, 0, len(s.channels))
	for _, n := range s.numbers() {
		c := s.channels[n].info
		rows = append(rows, row{c.Name, c.Group, c.Logo, fmt.Sprintf("rtmp://%s/%s/%d", host, device, n)})
	}
	s.mu.RUnlock()
	b, _ := json.Marshal(rows)
	return b
}

func (s *Server) client(w http.ResponseWriter, r *http.Request) {
	if p := r.PathValue("platform"); p != "ios" && p != "android" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(struct {
		Minimum, Latest         int
		Force                   bool
		URL, Notice             string
		Buffer, Timeout, Upload int
		Sharing                 bool
	}{Buffer: s.policy.BufferSeconds, Timeout: s.policy.Timeout, Upload: s.policy.UploadKbps, Sharing: s.policy.Sharing})
}

// A ticket is 84 bytes in hex: issued (8), expires (8), random (20),
// binding (16), signature (32). The first 32 hex digits are read by the SDK.
func (s *Server) binding(device, sid, ip string) []byte {
	if !s.cfg.BindIP {
		ip = ""
	}
	b, _ := json.Marshal([]string{device, sid, ip})
	h := sha256.Sum256(b)
	return h[:16]
}
func (s *Server) sign(b []byte, number int) []byte {
	m := hmac.New(sha256.New, s.secret)
	m.Write([]byte("StreamMesh ticket 1\n"))
	m.Write(b)
	m.Write(binary.BigEndian.AppendUint64(nil, uint64(number)))
	return m.Sum(nil)
}
func (s *Server) ticket(device, sid, ip string, number int, now time.Time) string {
	b := binary.BigEndian.AppendUint64(nil, uint64(now.Unix()))
	b = binary.BigEndian.AppendUint64(b, uint64(now.Unix()+int64(s.cfg.TicketSeconds)))
	salt := make([]byte, 20)
	rand.Read(salt)
	b = append(append(b, salt...), s.binding(device, sid, ip)...)
	return hex.EncodeToString(append(b, s.sign(b, number)...))
}

// admit checks the ticket of a media request and returns its channel.
func (s *Server) admit(w http.ResponseWriter, r *http.Request) *channel {
	number, e1 := strconv.Atoi(r.PathValue("channel"))
	b, e2 := hex.DecodeString(r.PathValue("ticket"))
	device, sid := r.Header.Get("X-Mesh-Device"), r.Header.Get("X-Mesh-Session")
	now := time.Now()
	if e1 != nil || e2 != nil || len(b) != 84 || !hmac.Equal(b[52:], s.sign(b[:52], number)) ||
		now.Unix() >= int64(binary.BigEndian.Uint64(b[8:16])) ||
		!hmac.Equal(b[36:52], s.binding(device, sid, s.clientIP(r))) {
		w.WriteHeader(http.StatusForbidden)
		return nil
	}
	s.access.extend(accessKey(r), time.Unix(int64(binary.BigEndian.Uint64(b[8:16])), 0), now)
	ch := s.channel(number)
	if ch == nil {
		w.WriteHeader(http.StatusNotFound)
	}
	return ch
}
func (s *Server) release(w http.ResponseWriter, r *http.Request) {
	if s.admit(w, r) != nil {
		s.sessions.leave(r.Header.Get("X-Mesh-Device"), r.Header.Get("X-Mesh-Session"))
		w.WriteHeader(http.StatusNoContent)
	}
}
