package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	maxSegment = 8 << 20
	// Segments stay available for a while after they left the playlist.
	extraSegments = 6
)

var segmentName = regexp.MustCompile(`^[a-f0-9]{64}\.ts$`)

type segment struct {
	name     string
	data     []byte
	duration time.Duration
	cut      bool // timestamps start again here
}

type channel struct {
	info   Channel // guarded by Server.mu
	window int
	ctx    context.Context
	close  context.CancelFunc

	mu       sync.RWMutex
	segments []segment
	sequence int // number of segments[0]
	cuts     int // discontinuities dropped before segments[0]
	problem  string
	pushed   time.Time

	swarm         swarm
	served, peers atomic.Int64
}

func newChannel(ctx context.Context, c Channel, window int) *channel {
	ch := &channel{info: c, window: window}
	ch.ctx, ch.close = context.WithCancel(ctx)
	return ch
}

func (c *channel) push(data []byte, duration time.Duration, cut bool) error {
	if len(data) < 188 || len(data) > maxSegment || data[0] != 0x47 {
		return ErrSegment
	}
	if duration < 100*time.Millisecond || duration > 30*time.Second {
		return fmt.Errorf("segment duration must be 0.1 to 30 seconds")
	}
	h := sha256.Sum256(data)
	name := hex.EncodeToString(h[:]) + ".ts"
	c.mu.Lock()
	for _, v := range c.segments {
		if v.name == name {
			c.mu.Unlock()
			return nil // the same segment again
		}
	}
	c.segments = append(c.segments, segment{name, data, duration, cut && len(c.segments) > 0})
	for len(c.segments) > c.window+extraSegments {
		if c.segments[0].cut {
			c.cuts++
		}
		c.segments[0] = segment{}
		c.segments = c.segments[1:]
		c.sequence++
	}
	c.problem = ""
	c.pushed = time.Now()
	c.mu.Unlock()
	c.swarm.ahead(name)
	return nil
}
func (c *channel) fail(err error) {
	c.mu.Lock()
	c.problem = err.Error()
	c.mu.Unlock()
}

// playlist is empty until there is something to play.
func (c *channel) playlist() []byte {
	c.mu.RLock()
	defer c.mu.RUnlock()
	first := max(0, len(c.segments)-c.window)
	list := c.segments[first:]
	if len(list) == 0 {
		return nil
	}
	longest := 0.0
	cuts := c.cuts
	for _, v := range c.segments {
		longest = max(longest, v.duration.Seconds())
	}
	for _, v := range c.segments[:first] {
		if v.cut {
			cuts++
		}
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:%d\n#EXT-X-MEDIA-SEQUENCE:%d\n", int(math.Ceil(longest)), c.sequence+first)
	if cuts > 0 {
		fmt.Fprintf(&b, "#EXT-X-DISCONTINUITY-SEQUENCE:%d\n", cuts)
	}
	for _, v := range list {
		if v.cut {
			b.WriteString("#EXT-X-DISCONTINUITY\n")
		}
		fmt.Fprintf(&b, "#EXTINF:%.3f,\n%s\n", v.duration.Seconds(), v.name)
	}
	return b.Bytes()
}
func (c *channel) find(name string) []byte {
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, v := range c.segments {
		if v.name == name {
			return v.data
		}
	}
	return nil
}
func (c *channel) stats() ChannelStats {
	viewers, links := c.swarm.count()
	c.mu.RLock()
	defer c.mu.RUnlock()
	return ChannelStats{Number: c.info.Number, Viewers: viewers, Links: links, Ready: len(c.segments) > 0, Error: c.problem, ServerBytes: c.served.Load(), PeerBytes: c.peers.Load()}
}

func (s *Server) media(w http.ResponseWriter, r *http.Request) {
	ch := s.admit(w, r)
	if ch == nil {
		return
	}
	device, sid := r.Header.Get("X-Mesh-Device"), r.Header.Get("X-Mesh-Session")
	if !s.sessions.enter(device, sid, s.cfg.MaxPerDevice, time.Now()) {
		// The SDK asks for a new ticket after 403 and gets the final answer there.
		w.WriteHeader(http.StatusForbidden)
		return
	}
	switch file := r.PathValue("file"); {
	case file == "index.m3u8":
		b := ch.playlist()
		if b == nil {
			// The SDK repeats 503 while a channel is starting.
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(b)
	case file == "signal":
		if !s.policy.Sharing {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		s.signal(w, r, ch)
	case segmentName.MatchString(file):
		b := ch.find(file)
		if b == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "video/mp2t")
		w.Header().Set("Cache-Control", "private, max-age=60")
		w.Header().Set("Content-Length", fmt.Sprint(len(b)))
		n, _ := w.Write(b)
		ch.served.Add(int64(n))
	default:
		http.NotFound(w, r)
	}
}

func isURL(s string) bool {
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}
