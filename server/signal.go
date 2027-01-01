package server

import (
	"crypto/rand"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	maxLinks  = 4 // the SDK refuses more
	wantLinks = 2 // a newcomer starts with this many, so there is always room
	pingEvery = 15 * time.Second
)

// message is what the SDK reads and writes on /signal.
type message struct {
	Ahead     string          `json:",omitempty"` // server: this segment is new
	ID        string          `json:",omitempty"` // one link between two viewers
	SDP       json.RawMessage `json:",omitempty"`
	Drop      bool            `json:",omitempty"` // server: the other side left
	Delivered int64           `json:",omitempty"` // viewer: bytes from others
}

type viewer struct {
	order int64 // join order: the older side of a link answers
	out   chan message
	hints bool
	links map[string]*viewer
}

// send never blocks. A viewer that does not read is disconnected.
func (v *viewer) send(m message) bool {
	select {
	case v.out <- m:
		return true
	default:
		return false
	}
}

type swarm struct {
	sync.Mutex
	next    int64
	viewers map[*viewer]struct{}
}

func (s *swarm) count() (viewers, links int) {
	s.Lock()
	defer s.Unlock()
	for v := range s.viewers {
		links += len(v.links)
	}
	return len(s.viewers), links / 2
}
func (s *swarm) join(hints bool) *viewer {
	v := &viewer{out: make(chan message, 64), hints: hints, links: map[string]*viewer{}}
	s.Lock()
	defer s.Unlock()
	if s.viewers == nil {
		s.viewers = map[*viewer]struct{}{}
	}
	s.next++
	v.order = s.next
	s.viewers[v] = struct{}{}
	s.fill(v)
	return v
}

// fill links v to the viewers with the fewest links. Map order is random, so
// newcomers do not all pile up on the same viewers.
func (s *swarm) fill(v *viewer) {
	for len(v.links) < wantLinks {
		var best *viewer
		for o := range s.viewers {
			if o == v || len(o.links) >= maxLinks || linked(v, o) {
				continue
			}
			if best == nil || len(o.links) < len(best.links) {
				best = o
			}
		}
		if best == nil {
			return
		}
		id := rand.Text()
		v.links[id], best.links[id] = best, v
		// The younger side offers. The older one waits for its own download
		// before it answers a request, so two viewers never wait in a circle.
		young := v
		if best.order > v.order {
			young = best
		}
		young.send(message{ID: id})
	}
}
func linked(a, b *viewer) bool {
	for _, o := range a.links {
		if o == b {
			return true
		}
	}
	return false
}
func (s *swarm) leave(v *viewer) {
	s.Lock()
	defer s.Unlock()
	delete(s.viewers, v)
	left := v.links
	v.links = map[string]*viewer{}
	for id, o := range left {
		delete(o.links, id)
		o.send(message{ID: id, Drop: true})
	}
	for _, o := range left {
		s.fill(o)
	}
}
func (s *swarm) forward(from *viewer, m message) {
	s.Lock()
	defer s.Unlock()
	// Only the two ends of a link know its ID.
	if to := from.links[m.ID]; to != nil {
		to.send(message{ID: m.ID, SDP: m.SDP})
	}
}
func (s *swarm) ahead(name string) {
	s.Lock()
	defer s.Unlock()
	for v := range s.viewers {
		if v.hints {
			v.send(message{Ahead: name})
		}
	}
}

var upgrader = websocket.Upgrader{HandshakeTimeout: 10 * time.Second, ReadBufferSize: 4096, WriteBufferSize: 4096}

func (s *Server) signal(w http.ResponseWriter, r *http.Request, ch *channel) {
	h := http.Header{}
	if s.cfg.Stun != "" {
		h.Set("X-Mesh-Stun", s.cfg.Stun)
	}
	ws, err := upgrader.Upgrade(w, r, h)
	if err != nil {
		return
	}
	defer ws.Close()
	device, sid := r.Header.Get("X-Mesh-Device"), r.Header.Get("X-Mesh-Session")
	v := ch.swarm.join(r.Header.Get("X-Mesh-Hints") == "1")
	defer ch.swarm.leave(v)
	done := make(chan struct{})
	defer close(done)
	go func() {
		defer ws.Close()
		ping := time.NewTicker(pingEvery)
		defer ping.Stop()
		// Without this a changed client could stop renewing its ticket and still
		// receive the channel from other viewers.
		key := accessKey(r)
		end := time.NewTimer(s.access.left(key))
		defer end.Stop()
		for {
			var err error
			select {
			case <-done:
				return
			case <-ch.ctx.Done():
				return
			case <-end.C:
				left := s.access.left(key)
				if left <= 0 {
					return
				}
				end.Reset(left)
			case m := <-v.out:
				if len(v.out) == cap(v.out)-1 {
					return // too slow, messages were probably lost
				}
				ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
				err = ws.WriteJSON(m)
			case <-ping.C:
				err = ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second))
			}
			if err != nil {
				return
			}
		}
	}()
	alive := func(string) error { return ws.SetReadDeadline(time.Now().Add(3 * pingEvery)) }
	alive("")
	ws.SetReadLimit(64 << 10)
	ws.SetPongHandler(alive)
	allowed, since := 0, time.Now()
	for {
		var m message
		if ws.ReadJSON(&m) != nil {
			return
		}
		if time.Since(since) > 10*time.Second {
			allowed, since = 0, time.Now()
		}
		if allowed++; allowed > 60 {
			return
		}
		alive("")
		if m.Delivered > 0 && m.Delivered < 1<<30 {
			ch.peers.Add(m.Delivered)
		}
		if m.ID != "" && len(m.SDP) > 0 && string(m.SDP) != "null" {
			ch.swarm.forward(v, m)
		}
		s.sessions.enter(device, sid, s.cfg.MaxPerDevice, time.Now())
	}
}
