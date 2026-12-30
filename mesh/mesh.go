package mesh

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/webrtc/v4"
)

type Session struct {
	station                              string
	sid                                  string
	lastRead                             atomic.Int64
	started                              time.Time
	ping                                 time.Duration
	stopped                              atomic.Bool
	firstMS, slow, requests, urgentUntil atomic.Int64
	auth                                 lease
	signalBase                           string
	seed, turn, turnUser, password       string
	gates                                [256]sync.Mutex
	clock                                sync.Mutex
	next                                 time.Time
	limit, budget, splits, report        atomic.Int64
	playhead                             string
	following                            map[string]string
	want, pending                        map[string]bool
	fetching                             atomic.Bool
	ctx                                  context.Context
	cancel                               context.CancelFunc
	local, base, stun                    string
	client                               *http.Client
	server                               *http.Server
	mu                                   sync.Mutex
	net                                  context.Context
	netCancel                            context.CancelFunc
	generation                           atomic.Int64
	cache                                map[string][]byte
	keys                                 []string
	peers                                map[string]*peer
	fallback                             atomic.Bool
	down, up, origin                     atomic.Int64
}
type peer struct {
	seed         bool
	have         []string
	waitForLocal bool
	pc           *webrtc.PeerConnection
	dc           *webrtc.DataChannel
	busy         atomic.Bool
	tx           sync.Mutex
	key          string
	buf          []byte
	done         chan []byte
}
type signal struct {
	Ahead         string `json:",omitempty"`
	Seed          bool
	FirstMS, Slow int64
	Delivered     int64
	ID            string
	SDP           *webrtc.SessionDescription
	Drop          bool
}

var valid = regexp.MustCompile("^[a-f0-9]{64}\\.ts$")

func Open(address, stun string) (*Session, error) {
	return openStation(address, stun, "", "", "", "")
}
func openSession(address, stun string, sharing bool, seed, turn, user, password, signalHost string, station ...string) (*Session, error) {
	u, e := url.Parse(address)
	if e != nil || u.Host == "" || u.RawQuery != "" || u.User != nil || !regexp.MustCompile("^/(u/[a-f0-9]+/)?live/[a-zA-Z0-9_-]+$").MatchString(u.Path) || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, fmt.Errorf("invalid StreamMesh address")
	}
	signalBase := address
	if signalHost != "" {
		if u.Scheme != "https" || !regexp.MustCompile("^[a-zA-Z0-9.-]+(:[0-9]{1,5})?$").MatchString(signalHost) {
			return nil, fmt.Errorf("invalid signal host")
		}
		signalBase = "https://" + signalHost + u.Path
	}
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return nil, e
	}
	ctx, cancel := context.WithCancel(context.Background())
	path := "/play/" + rand.Text()
	s := &Session{signalBase: signalBase, seed: seed, turn: turn, turnUser: user, password: password, ctx: ctx, cancel: cancel, base: address, stun: stun, local: "http://" + l.Addr().String() + path, cache: map[string][]byte{}, peers: map[string]*peer{}, client: clientFor(address)}
	s.started = time.Now()
	s.ping = pingEvery
	s.sid = rand.Text()
	s.initLease()
	if len(station) > 0 {
		s.station = station[0]
		s.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		s.auth.current = ""
		s.auth.source = s.station
	}
	mux := http.NewServeMux()
	mux.HandleFunc(path+"/", s.serve)
	s.server = &http.Server{Handler: mux, ReadHeaderTimeout: 4 * time.Second}
	go s.server.Serve(l)
	s.limit.Store(12000)
	profile.RLock()
	if rule := profile.rule; rule != nil && strings.HasPrefix(profile.policyHost, u.Host+"/") {
		sharing = sharing && rule.Sharing
		s.SetUploadKbps(rule.Upload)
	}
	profile.RUnlock()
	if sharing {
		go s.connect()
	} else {
		s.fallback.Store(true)
	}
	return s, nil
}
func (s *Session) URL() string { return s.local + "/index.m3u8" }
func (s *Session) Stop() {
	if !s.stopped.CompareAndSwap(false, true) {
		return
	}
	s.cancel()
	s.server.Close()
	go s.release()
}
func (s *Session) Fallback()          { s.fallback.Store(true); s.cancel(); s.closePeers() }
func (s *Session) PeerBytes() int64   { return s.down.Load() }
func (s *Session) UploadBytes() int64 { return s.up.Load() }
func (s *Session) ServerBytes() int64 { return s.origin.Load() }
func (s *Session) PeerCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, p := range s.peers {
		if p.dc != nil && p.dc.ReadyState() == webrtc.DataChannelStateOpen {
			n++
		}
	}
	return n
}
func (s *Session) cached(k string) []byte { s.mu.Lock(); defer s.mu.Unlock(); return s.cache[k] }
func (s *Session) put(k string, b []byte) {
	s.mu.Lock()
	defer func() { s.mu.Unlock(); s.announce(k) }()
	if s.cache[k] != nil {
		return
	}
	s.cache[k] = b
	s.keys = append(s.keys, k)
	if len(s.keys) > 10 {
		delete(s.cache, s.keys[0])
		delete(s.pending, s.keys[0])
		s.keys = s.keys[1:]
	}
}
func digest(b []byte) string { return fmt.Sprintf("%x.ts", sha256.Sum256(b)) }
func (s *Session) serve(w http.ResponseWriter, r *http.Request) {
	k := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	list := k == "index.m3u8"
	if !list && !valid.MatchString(k) {
		http.NotFound(w, r)
		return
	}
	began := time.Now()
	if !list {
		g := s.gate(k)
		g.Lock()
		defer g.Unlock()
	}
	b := s.cached(k)
	if b != nil {
		s.mu.Lock()
		if s.pending[k] {
			delete(s.pending, k)
			s.down.Add(int64(len(b)))
			s.report.Add(int64(len(b)))
		}
		s.mu.Unlock()
	}
	if !list && b == nil && !s.fallback.Load() {
		s.requests.Add(1)
		b = s.obtain(k, false)
		if b != nil {
			s.down.Add(int64(len(b)))
			s.report.Add(int64(len(b)))
		}
	}
	if b == nil {
		ctx := r.Context()
		startup := list && s.firstMS.Load() == 0
		if startup {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, 38*time.Second)
			defer cancel()
		}
		seen := s.generation.Load()
		resp, e := s.pull(ctx, k)
		for retry := 0; startup && retry < 3 && ctx.Err() == nil && !s.stopped.Load(); retry++ {
			if e == nil {
				switch resp.StatusCode {
				case 502, 503, 504:
				default:
					goto complete
				}
				resp.Body.Close()
			} else if !strings.Contains(e.Error(), "timeout") && !strings.Contains(e.Error(), "deadline exceeded") {
				break
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Duration(150*(retry+1)) * time.Millisecond):
			}
			resp, e = s.pull(ctx, k)
		}
	complete:
		if e != nil {
			w.WriteHeader(502)
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			w.WriteHeader(resp.StatusCode)
			return
		}
		b, e = io.ReadAll(io.LimitReader(resp.Body, 8<<20+1))
		if now := s.generation.Load(); e != nil && now != seen && ctx.Err() == nil && !s.stopped.Load() {
			// The network changed while the body was being read.
			seen = now
			resp, e = s.pull(ctx, k)
			goto complete
		}
		if e != nil || len(b) > 8<<20 || (!list && digest(b) != k) {
			w.WriteHeader(502)
			return
		}
		if !list {
			s.origin.Add(int64(len(b)))
		} else {
			s.playlist(string(b), resp.Header.Get("X-Mesh-Policy"))
		}
	}
	if list {
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		w.Header().Set("Cache-Control", "no-store")
	} else {
		s.lastRead.Store(time.Now().UnixMilli())
		s.firstMS.CompareAndSwap(0, max(1, time.Since(s.started).Milliseconds()))
		if time.Since(began) > 1500*time.Millisecond {
			s.slow.Add(1)
			s.urgentUntil.Store(time.Now().Add(6 * time.Second).UnixMilli())
		}
		if s.cached(k) == nil {
			s.put(k, b)
		}
		w.Header().Set("Content-Type", "video/mp2t")
	}
	http.ServeContent(w, r, k, time.Time{}, bytes.NewReader(b))
	if !list && !s.fallback.Load() {
		s.lookAhead(k)
	}
}
func (s *Session) gate(k string) *sync.Mutex { return &s.gates[(k[0]<<4)^k[1]] }
func (s *Session) bind(p *peer, d *webrtc.DataChannel) {
	d.OnOpen(func() {
		s.mu.Lock()
		keys := append([]string(nil), s.keys...)
		s.mu.Unlock()
		for _, k := range keys {
			d.SendText("+" + k)
		}
	})
	d.OnMessage(func(m webrtc.DataChannelMessage) {
		if m.IsString {
			k := string(m.Data)
			if strings.HasPrefix(k, "+") {
				s.inventory(p, k[1:])
				return
			}
			part := ""
			if len(k) == 68 && (k[0] == 'L' || k[0] == 'R') {
				part = k[:1]
				k = k[1:]
			}
			if !valid.MatchString(k) || !p.busy.CompareAndSwap(false, true) {
				return
			}
			go func() {
				defer p.busy.Store(false)
				b := s.cached(k)
				// Only the older side waits for its local download. Never wait on both sides.
				if b == nil && p.waitForLocal {
					for i := 0; i < 30 && b == nil; i++ {
						select {
						case <-s.ctx.Done():
							return
						case <-time.After(20 * time.Millisecond):
						}
						b = s.cached(k)
					}
				}
				wire := k
				if part != "" {
					wire = part + k[1:]
					if part == "L" {
						b = b[:len(b)/2]
					} else {
						b = b[len(b)/2:]
					}
				}
				for len(b) > 0 {
					if d.BufferedAmount() > 512<<10 {
						select {
						case <-time.After(5 * time.Millisecond):
						case <-s.ctx.Done():
							return
						}
						if d.ReadyState() != webrtc.DataChannelStateOpen {
							return
						}
						continue
					}
					n := min(len(b), 15000)
					if !s.pace(n) {
						return
					}
					if d.Send(append([]byte(wire), b[:n]...)) != nil {
						return
					}
					s.up.Add(int64(n))
					b = b[n:]
				}
				d.Send([]byte(wire))
			}()
			return
		}
		if len(m.Data) < 67 {
			return
		}
		p.tx.Lock()
		defer p.tx.Unlock()
		if p.key != string(m.Data[:67]) {
			return
		}
		if len(m.Data) == 67 || len(p.buf)+len(m.Data)-67 > 8<<20 {
			p.done <- p.buf
			p.buf = nil
			p.key = ""
			return
		}
		p.buf = append(p.buf, m.Data[67:]...)
	})
	s.mu.Lock()
	if p.dc == nil {
		p.dc = d
	}
	s.mu.Unlock()
}
func (s *Session) closePeers() {
	s.mu.Lock()
	old := s.peers
	s.peers = map[string]*peer{}
	s.mu.Unlock()
	for _, p := range old {
		p.pc.Close()
	}
}

// pingEvery keeps the signal connection open through NATs and proxies.
var pingEvery = 15 * time.Second

func (s *Session) connect() {
	for s.ctx.Err() == nil && !s.fallback.Load() {
		s.signal()
		s.closePeers()
		select {
		case <-time.After(3 * time.Second):
		case <-s.ctx.Done():
			return
		}
	}
}
func (s *Session) signal() {
	ctx, cancel := s.onNetwork(s.ctx)
	defer cancel()
	headers := http.Header{}
	s.identify(headers)
	headers.Set("X-Mesh-Hints", "1")
	if global6() {
		headers.Set("X-Mesh-V6", "1")
	}
	capacity := 4
	if s.seed != "" {
		headers.Set("X-Mesh-Seed", s.seed)
		capacity = 16
	}
	base, err := s.endpoint(ctx, "")
	if err != nil {
		return
	}
	signalURL, _ := url.Parse(s.signalBase)
	media, _ := url.Parse(base)
	if s.station != "" && s.signalBase == s.base {
		signalURL.Host = media.Host
	}
	signalURL.Path = media.Path
	ws, response, e := signalDialer.DialContext(ctx, "ws"+strings.TrimPrefix(signalURL.String(), "http")+"/signal", headers)
	if e != nil {
		return
	}
	defer ws.Close()
	stun := s.stun
	if stun == "" && strings.HasPrefix(s.base, "https://") {
		stun = response.Header.Get("X-Mesh-Stun")
	}
	cfg := iceConfig(stun, s.turn, s.turnUser, s.password)
	stop := context.AfterFunc(ctx, func() { ws.Close() })
	defer stop()
	// Without this a connection that died silently would never be replaced.
	alive := func() { ws.SetReadDeadline(time.Now().Add(3 * s.ping)) }
	alive()
	ws.SetReadLimit(64 << 10)
	ws.SetPongHandler(func(string) error { alive(); return nil })
	var lock sync.Mutex
	quit := make(chan struct{})
	defer close(quit)
	go func() {
		reported := false
		t := time.NewTicker(3 * time.Second)
		defer t.Stop()
		ping := time.NewTicker(s.ping)
		defer ping.Stop()
		for {
			select {
			case <-quit:
				return
			case <-ping.C:
				if ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(3*time.Second)) != nil {
					ws.Close()
					return
				}
			case <-t.C:
				first := s.firstMS.Load()
				if reported {
					first = 0
				}
				slow := s.slow.Swap(0)
				if n := s.report.Swap(0); n > 0 || first > 0 || slow > 0 {
					lock.Lock()
					ws.SetWriteDeadline(time.Now().Add(3 * time.Second))
					err := ws.WriteJSON(signal{Delivered: n, FirstMS: first, Slow: slow})
					lock.Unlock()
					if err != nil {
						s.slow.Add(slow)
						s.report.Add(n)
						return
					}
					if first > 0 {
						reported = true
					}
				}
			}
		}
	}()
	for !s.fallback.Load() {
		var m signal
		if ws.ReadJSON(&m) != nil {
			return
		}
		alive()
		if m.Ahead != "" {
			s.hint(m.Ahead)
			continue
		}
		s.mu.Lock()
		p := s.peers[m.ID]
		if m.Drop {
			delete(s.peers, m.ID)
		}
		s.mu.Unlock()
		if m.Drop {
			if p != nil {
				p.pc.Close()
			}
			continue
		}
		if p != nil {
			if m.SDP != nil && m.SDP.Type == webrtc.SDPTypeAnswer {
				p.pc.SetRemoteDescription(*m.SDP)
			}
			continue
		}
		pc, err := newPC(cfg)
		if err != nil {
			continue
		}
		p = &peer{pc: pc, seed: m.Seed, waitForLocal: m.SDP != nil}
		s.mu.Lock()
		if len(s.peers) >= capacity || s.fallback.Load() {
			s.mu.Unlock()
			pc.Close()
			continue
		}
		s.peers[m.ID] = p
		s.mu.Unlock()
		pc.OnDataChannel(func(dc *webrtc.DataChannel) { s.bind(p, dc) })
		go func() {
			var desc webrtc.SessionDescription
			var err error
			if m.SDP == nil {
				dc, e := pc.CreateDataChannel("mesh1", nil)
				if e != nil {
					return
				}
				s.bind(p, dc)
				desc, err = pc.CreateOffer(nil)
			} else {
				if pc.SetRemoteDescription(*m.SDP) != nil {
					return
				}
				desc, err = pc.CreateAnswer(nil)
			}
			if err != nil {
				return
			}
			ready := webrtc.GatheringCompletePromise(pc)
			if pc.SetLocalDescription(desc) != nil {
				return
			}
			select {
			case <-ready:
			case <-time.After(1600 * time.Millisecond):
			case <-s.ctx.Done():
				return
			}
			lock.Lock()
			defer lock.Unlock()
			ws.SetWriteDeadline(time.Now().Add(3 * time.Second))
			ws.WriteJSON(signal{ID: m.ID, SDP: pc.LocalDescription()})
		}()
	}
}
