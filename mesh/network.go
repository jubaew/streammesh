package mesh

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

// A server may bind playback tickets to the client IP seen by /tune, and media
// may come from another host. With IPv6 on only one of them the server would see
// two addresses of the same device, so every connection to a server is forced to
// IPv4. Native IPv6 is only used between viewers.
var baseDialer = &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}

// The engine has its own transport and dialer. The defaults of the process
// belong to the app that embeds it.
var transport http.RoundTripper = func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = dialMesh
	return t
}()
var signalDialer = websocket.Dialer{
	Proxy:            http.ProxyFromEnvironment,
	HandshakeTimeout: 10 * time.Second,
	NetDialContext:   dialMesh,
}

// Pooled connections of the old network look alive until they time out, so
// they are tracked and closed explicitly after a network change.
var conns = struct {
	sync.Mutex
	open map[*trackedConn]struct{}
}{open: map[*trackedConn]struct{}{}}

type trackedConn struct{ net.Conn }

func (c *trackedConn) Close() error {
	conns.Lock()
	delete(conns.open, c)
	conns.Unlock()
	return c.Conn.Close()
}
func openConns() []*trackedConn {
	conns.Lock()
	defer conns.Unlock()
	list := make([]*trackedConn, 0, len(conns.open))
	for c := range conns.open {
		list = append(list, c)
	}
	return list
}

func dialMesh(ctx context.Context, network, addr string) (net.Conn, error) {
	c, e := dialIPv4(ctx, network, addr)
	if e != nil {
		return nil, e
	}
	t := &trackedConn{c}
	conns.Lock()
	conns.open[t] = struct{}{}
	conns.Unlock()
	return t, nil
}

func dialIPv4(ctx context.Context, network, addr string) (net.Conn, error) {
	if network != "tcp" {
		return baseDialer.DialContext(ctx, network, addr)
	}
	c, e := baseDialer.DialContext(ctx, "tcp4", addr)
	if e == nil || ctx.Err() != nil {
		return c, e
	}
	// IPv6-only carriers reach IPv4 hosts through a NAT64 gateway. The server
	// still sees an IPv4 address there.
	for _, a := range throughNAT64(ctx, addr, net.DefaultResolver.LookupNetIP) {
		if c, e2 := baseDialer.DialContext(ctx, "tcp6", a); e2 == nil {
			return c, nil
		}
	}
	return nil, e
}

type lookup func(ctx context.Context, network, host string) ([]netip.Addr, error)

// throughNAT64 finds the gateway prefix as described in RFC 7050 and maps the
// IPv4 addresses of the host into it. Empty on networks without NAT64.
func throughNAT64(ctx context.Context, addr string, lookupIP lookup) (out []string) {
	host, port, e := net.SplitHostPort(addr)
	if e != nil {
		return nil
	}
	known, e := lookupIP(ctx, "ip6", "ipv4only.arpa")
	if e != nil {
		return nil
	}
	targets, e := lookupIP(ctx, "ip4", host)
	if e != nil {
		return nil
	}
	for _, k := range known {
		p := k.As16()
		// The two well-known addresses are 192.0.0.170 and 192.0.0.171.
		// Carriers use /96 prefixes: the IPv4 address is in the last 4 bytes.
		if !k.Is6() || k.Is4In6() || p[12] != 192 || p[13] != 0 || p[14] != 0 || (p[15] != 170 && p[15] != 171) {
			continue
		}
		for _, t := range targets {
			v4 := t.Unmap().As4()
			copy(p[12:], v4[:])
			out = append(out, net.JoinHostPort(netip.AddrFrom16(p).String(), port))
		}
		return out
	}
	return nil
}

// After an IP change the server keeps the slot of the old address for 35
// seconds and answers /tune with 429 until it expires.
const moveWindow = 45 * time.Second

var moveRetry = 2 * time.Second
var moved atomic.Int64

func markMoved() { moved.Store(time.Now().UnixMilli()) }
func recentlyMoved() bool {
	at := moved.Load()
	return at != 0 && time.Since(time.UnixMilli(at)) < moveWindow
}

// NetworkChanged must be called when the device switches networks. It drops
// the connections of the old network and asks /tune for a new ticket. The local
// playback address stays the same, so the player does not have to restart.
func (s *Session) NetworkChanged() {
	if s.stopped.Load() {
		return
	}
	markMoved()
	stale := openConns()
	next, cancel := context.WithCancel(context.Background())
	s.mu.Lock()
	old := s.netCancel
	s.net, s.netCancel = next, cancel
	s.generation.Add(1)
	s.mu.Unlock()
	if old != nil {
		old()
	}
	for _, c := range stale {
		c.Close()
	}
}

func (s *Session) network() context.Context {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.net == nil {
		s.net, s.netCancel = context.WithCancel(context.Background())
	}
	return s.net
}

// onNetwork also ends ctx when the network it started on goes away.
func (s *Session) onNetwork(ctx context.Context) (context.Context, context.CancelFunc) {
	joined, cancel := context.WithCancel(ctx)
	off := context.AfterFunc(s.network(), cancel)
	context.AfterFunc(joined, func() { off() })
	return joined, cancel
}

// pull repeats a request that was cut off by a network change.
func (s *Session) pull(ctx context.Context, k string) (*http.Response, error) {
	for {
		seen := s.generation.Load()
		// The response body is read after this returns. The joined context ends
		// together with ctx, which every caller cancels when it is done.
		joined, cancel := s.onNetwork(ctx)
		resp, e := s.pullOnce(joined, k)
		if e == nil {
			return resp, nil
		}
		cancel()
		if ctx.Err() != nil || s.stopped.Load() || s.generation.Load() == seen {
			return nil, e
		}
	}
}
