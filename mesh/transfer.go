package mesh

import (
	"context"
	"github.com/pion/webrtc/v4"
	"io"
	"strings"
	"time"
)

// SetUploadKbps sets a session-wide payload limit. Zero removes the limit.
func (s *Session) SetUploadKbps(kbps int) {
	if kbps >= 0 && kbps <= 1000000 {
		s.limit.Store(int64(kbps))
	}
}
func (s *Session) pace(n int) bool {
	rate := s.limit.Load()
	if rate == 0 {
		return !s.fallback.Load()
	}
	s.clock.Lock()
	now := time.Now()
	if s.next.Before(now) {
		s.next = now
	}
	wait := s.next.Sub(now)
	s.next = s.next.Add(time.Duration(n) * 8 * time.Millisecond / time.Duration(rate))
	s.clock.Unlock()
	select {
	case <-time.After(wait):
		return true
	case <-s.ctx.Done():
		return false
	}
}
func (s *Session) announce(k string) {
	s.mu.Lock()
	var ds []*webrtc.DataChannel
	for _, p := range s.peers {
		if p.dc != nil {
			ds = append(ds, p.dc)
		}
	}
	s.mu.Unlock()
	for _, d := range ds {
		d.SendText("+" + k)
	}
}
func (s *Session) inventory(p *peer, k string) {
	if !valid.MatchString(k) {
		return
	}
	s.mu.Lock()
	p.have = append(p.have, k)
	if len(p.have) > 12 {
		p.have = p.have[1:]
	}
	want := (s.following[s.playhead] == k || s.want[k] && s.following[s.playhead] == "") && s.cache[k] == nil && !s.fallback.Load()
	s.mu.Unlock()
	if want && s.fetching.CompareAndSwap(false, true) {
		go func() { defer s.fetching.Store(false); s.prefetch(k) }()
	}
}
func (s *Session) playlist(text, policy string) {
	n := 2
	budget := 850
	switch policy {
	case "fast":
		n = 1
		budget = 350
	case "save":
		n = 3
		budget = 1300
	}
	s.budget.Store(int64(budget))
	if s.fallback.Load() {
		return
	}
	fields := strings.Fields(text)
	s.mu.Lock()
	var next []string
	s.want = map[string]bool{}
	s.following = make(map[string]string)
	prev := ""
	for _, v := range fields {
		if !valid.MatchString(v) {
			continue
		}
		if prev != "" {
			s.following[prev] = v
		}
		prev = v
	}
	for i := len(fields) - 1; i >= 0 && n > 0; i-- {
		if valid.MatchString(fields[i]) {
			s.want[fields[i]] = true
			if s.cache[fields[i]] == nil {
				next = append(next, fields[i])
			}
			n--
		}
	}
	s.mu.Unlock()
	s.planAhead(next)
}
func (s *Session) hint(k string) {
	if !valid.MatchString(k) || s.fallback.Load() || time.Now().UnixMilli()-s.lastRead.Load() > 5000 {
		return
	}
	s.mu.Lock()
	if s.want == nil || len(s.want) > 6 {
		s.want = map[string]bool{}
	}
	s.want[k] = true
	s.mu.Unlock()
	s.planAhead([]string{k})
}
func (s *Session) planAhead(next []string) {
	s.mu.Lock()
	// Inventory can arrive before the next manifest. Check it again when the manifest catches up.
	if k := s.following[s.playhead]; k != "" {
		if s.cache[k] != nil {
			s.mu.Unlock()
			return
		}
		next = []string{k}
	}
	lead, connected := true, false
	for _, p := range s.peers {
		if p.dc == nil || p.dc.ReadyState() != webrtc.DataChannelStateOpen {
			continue
		}
		connected = true
		if !p.waitForLocal || p.seed {
			lead = false
		}
	}
	s.mu.Unlock()
	if connected && len(next) > 0 && time.Now().UnixMilli()-s.lastRead.Load() < 5000 && s.fetching.CompareAndSwap(false, true) {
		go func() {
			defer s.fetching.Store(false)
			if lead && s.seed == "" && len(next) == 1 {
				s.prime(next[0])
				return
			}
			for i := len(next) - 1; i >= 0; i-- {
				s.prefetch(next[i])
			}
		}()
	}
}

// Only the oldest connected viewer primes one live-edge segment. Count even unused origin bytes.
func (s *Session) prime(k string) {
	if !s.gate(k).TryLock() {
		return
	}
	defer s.gate(k).Unlock()
	if s.cached(k) != nil || s.fallback.Load() {
		return
	}
	ctx, cancel := context.WithTimeout(s.ctx, 900*time.Millisecond)
	defer cancel()
	resp, err := s.pull(ctx, k)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20+1))
	s.origin.Add(int64(len(b)))
	if err == nil && len(b) <= 8<<20 && digest(b) == k {
		s.put(k, b)
	}
}
func (s *Session) prefetch(k string) {
	if !s.gate(k).TryLock() {
		return
	}
	defer s.gate(k).Unlock()
	if s.cached(k) != nil {
		return
	}
	if b := s.obtain(k, true); b != nil {
		s.mu.Lock()
		if s.pending == nil {
			s.pending = map[string]bool{}
		}
		s.pending[k] = true
		s.mu.Unlock()
		s.put(k, b)
	}
}
func (s *Session) obtain(k string, pre bool) []byte {
	// Allow in-flight inventory messages to arrive, without waiting on an unconfirmed peer at startup.
	if !pre && s.requests.Load() <= 2 && s.PeerCount() > 0 {
		select {
		case <-s.ctx.Done():
			return nil
		case <-time.After(20 * time.Millisecond):
		}
	}
	s.mu.Lock()
	var known, unknown []*peer
	for _, p := range s.peers {
		if p.dc == nil || p.dc.ReadyState() != webrtc.DataChannelStateOpen {
			continue
		}
		found := false
		for _, v := range p.have {
			if v == k {
				found = true
				break
			}
		}
		if found {
			if p.seed {
				known = append([]*peer{p}, known...)
			} else {
				known = append(known, p)
			}
		} else if !pre {
			unknown = append(unknown, p)
		}
	}
	s.mu.Unlock()
	if len(known)+len(unknown) == 0 {
		return nil
	}
	ms := s.budget.Load()
	if ms == 0 {
		ms = 850
	}
	if s.requests.Load() <= 2 && !pre {
		if len(known) == 0 {
			return nil
		}
		ms = min(ms, 480)
	} else if pre {
		ms = min(ms, 750)
	} else if s.urgentUntil.Load() > time.Now().UnixMilli() {
		ms = min(ms, 100)
	} else if len(known) == 0 {
		ms = min(ms, 220)
	} else {
		ms = min(ms, 950)
	}
	ctx, cancel := context.WithTimeout(s.ctx, time.Duration(ms)*time.Millisecond)
	defer cancel()
	if len(known) >= 2 && !known[0].seed {
		ch := make(chan []byte, 1)
		go func() { ch <- known[0].request(ctx, k, "L") }()
		right := known[1].request(ctx, k, "R")
		left := <-ch
		if len(left) > 0 && len(right) > 0 && len(left)+len(right) <= 8<<20 {
			b := append(left, right...)
			if digest(b) == k {
				s.splits.Add(1)
				return b
			}
		}
		return nil
	}
	for _, p := range append(known, unknown...) {
		if ctx.Err() != nil {
			break
		}
		if b := p.request(ctx, k, ""); len(b) > 0 && digest(b) == k {
			return b
		}
	}
	return nil
}
func (s *Session) SplitCount() int64 { return s.splits.Load() }
func (p *peer) request(ctx context.Context, k, part string) []byte {
	done := make(chan []byte, 1)
	p.tx.Lock()
	if p.key != "" {
		p.tx.Unlock()
		return nil
	}
	wire := k
	if part != "" {
		wire = part + k[1:]
	}
	p.key = wire
	p.done = done
	p.tx.Unlock()
	if p.dc.SendText(part+k) == nil {
		select {
		case b := <-done:
			return b
		case <-ctx.Done():
		}
	}
	p.tx.Lock()
	if p.done == done {
		p.key = ""
		p.buf = nil
	}
	p.tx.Unlock()
	return nil
}

// Follow the viewer's actual playhead rather than assuming the player uses
// the last two manifest items. Never start an origin request from this hint.
func (s *Session) lookAhead(k string) {
	s.mu.Lock()
	s.playhead = k
	next := s.following[k]
	if next == "" || s.cache[next] != nil || len(s.peers) == 0 {
		s.mu.Unlock()
		return
	}
	if len(s.want) < 8 {
		s.want[next] = true
	}
	s.mu.Unlock()
	s.planAhead([]string{next})
}
