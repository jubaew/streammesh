// Package server is the StreamMesh server side: it authorizes devices, hands
// out playback tickets, serves the live playlist and introduces viewers to each
// other. It has no user interface and stores nothing on disk.
package server

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Version of the server and plugin.
const Version = "1.0.1"

// Channel is one entry of the catalog. Number is the last part of the address
// that players open (rtmp://host:port/device/Number); 0 is the catalog itself.
type Channel struct {
	Number int    `json:"number"`
	Name   string `json:"name"`
	Group  string `json:"group"`
	Logo   string `json:"logo,omitempty"`
	// Source is an optional HLS playlist (URL or local file) to pull from.
	// Leave it empty and call Push to feed the channel yourself.
	Source string `json:"source,omitempty"`
}

// Policy is sent to the SDK by GET /client/{platform}.
type Policy struct {
	Sharing       bool `json:"sharing"`        // viewers may exchange segments
	UploadKbps    int  `json:"upload_kbps"`    // limit per viewer, 0 is unlimited
	BufferSeconds int  `json:"buffer_seconds"` // player buffer
	Timeout       int  `json:"timeout_seconds"`
}

type Config struct {
	// Listen is the address of the built-in listener, for example
	// "127.0.0.1:8090". Empty: no listener, mount Handler yourself (Go only).
	Listen string `json:"listen"`
	// Cert and Key enable TLS on the listener. Without them put an HTTPS proxy
	// in front: players only speak HTTPS with a publicly trusted certificate.
	Cert string `json:"cert"`
	Key  string `json:"key"`
	// MediaHost is the host[:port] written into tickets. Empty: the host the
	// player used.
	MediaHost string `json:"media_host"`
	// Secret signs tickets. Empty: random, tickets end when the server restarts.
	// Give all servers behind one name the same secret.
	Secret string `json:"secret"`
	// AllowAll accepts every device when there is no Authorize callback.
	AllowAll bool `json:"allow_all"`
	// TicketSeconds is the ticket lifetime. Access is checked again on renewal;
	// a device that is no longer allowed is cut off at the latest after this time.
	TicketSeconds int `json:"ticket_seconds"`
	// MaxPerDevice limits concurrent sessions of one device. 0 is unlimited.
	MaxPerDevice int `json:"max_per_device"`
	// IPHeader names the header with the client IP (for example "X-Real-IP").
	// It is only believed when the connection comes from this machine or a
	// private network.
	IPHeader string `json:"ip_header"`
	// BindIP makes a ticket valid only for the IP that asked for it.
	BindIP bool `json:"bind_ip"`
	// Window is the number of segments in the playlist.
	Window int `json:"window"`
	// Stun is sent to viewers, for example "stun:stun.example.org:3478". Without
	// it only viewers in one local network or with IPv6 find each other.
	Stun string `json:"stun"`
	// StunListen answers STUN on this UDP address, for example ":3478". The port
	// must be reachable directly: proxies do not forward UDP.
	StunListen string `json:"stun_listen"`

	Policy   *Policy   `json:"policy"`
	Channels []Channel `json:"channels"`

	// Authorize decides every catalog and playback request.
	Authorize func(Request) Decision `json:"-"`
}

// Request describes who asks for what. Channel 0 is the catalog.
type Request struct {
	Device string `json:"device"`
	// Fingerprint identifies the private key of the installation. Store it on
	// first use: the device number alone is not a secret and can be copied.
	Fingerprint string `json:"fingerprint"`
	IP          string `json:"ip"`
	Platform    string `json:"platform"`
	Build       string `json:"build"`
	Model       string `json:"model"`
	Channel     int    `json:"channel"`
}

type Decision int

const (
	Allow      Decision = 0
	Deny       Decision = http.StatusForbidden            // 403: not authorized
	Upgrade    Decision = http.StatusUpgradeRequired      // 426: app too old
	Unverified Decision = http.StatusPreconditionRequired // 428: confirm fingerprint first
	Busy       Decision = http.StatusTooManyRequests      // 429: too many sessions
)

var (
	ErrChannel = errors.New("unknown channel")
	ErrSegment = errors.New("segment must be 1 byte to 8 MiB of MPEG-TS")
)

type Server struct {
	cfg    Config
	policy Policy
	secret []byte
	mux    *http.ServeMux
	http   *http.Server
	addr   net.Addr
	ctx    context.Context
	cancel context.CancelFunc

	mu       sync.RWMutex
	channels map[int]*channel
	logins   logins
	sessions sessions
	access   access
}

// Parse reads a JSON configuration.
func Parse(text []byte) (Config, error) {
	var c Config
	d := json.NewDecoder(strings.NewReader(string(text)))
	d.DisallowUnknownFields()
	err := d.Decode(&c)
	return c, err
}

var hostPattern = regexp.MustCompile(`^[A-Za-z0-9.-]+(:[1-9][0-9]{0,4})?$`)

// New checks the configuration, starts the sources and the listener.
func New(c Config) (*Server, error) {
	if c.Authorize == nil && !c.AllowAll {
		return nil, errors.New("set an authorize callback, or allow_all for an open server")
	}
	if c.MediaHost != "" && !hostPattern.MatchString(c.MediaHost) {
		return nil, errors.New("media_host must be host or host:port")
	}
	if (c.Cert == "") != (c.Key == "") {
		return nil, errors.New("cert and key belong together")
	}
	if c.Secret != "" && len(c.Secret) < 16 {
		return nil, errors.New("secret must have at least 16 characters")
	}
	if c.TicketSeconds == 0 {
		c.TicketSeconds = 600
	}
	// The SDK renews two minutes before the end.
	if c.TicketSeconds < 180 || c.TicketSeconds > 86400 {
		return nil, errors.New("ticket_seconds must be 180 to 86400")
	}
	if c.Window == 0 {
		c.Window = 6
	}
	if c.Window < 3 || c.Window > 10 {
		return nil, errors.New("window must be 3 to 10")
	}
	if c.MaxPerDevice < 0 {
		return nil, errors.New("max_per_device must not be negative")
	}
	p := Policy{Sharing: true, UploadKbps: 12000, BufferSeconds: 12, Timeout: 25}
	if c.Policy != nil {
		p = *c.Policy
		if p.BufferSeconds < 1 || p.Timeout < 1 || p.UploadKbps < 0 {
			return nil, errors.New("policy needs buffer_seconds and timeout_seconds")
		}
	}
	s := &Server{cfg: c, policy: p, secret: []byte(c.Secret), channels: map[int]*channel{}}
	if len(s.secret) == 0 {
		s.secret = make([]byte, 32)
		rand.Read(s.secret)
	}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	for _, ch := range c.Channels {
		if err := s.SetChannel(ch); err != nil {
			s.cancel()
			return nil, err
		}
	}
	s.mux = http.NewServeMux()
	s.mux.HandleFunc("POST /tune", s.tune)
	s.mux.HandleFunc("GET /client/{platform}", s.client)
	s.mux.HandleFunc("GET /u/{ticket}/live/{channel}/{file}", s.media)
	s.mux.HandleFunc("POST /u/{ticket}/live/{channel}/release", s.release)
	if c.StunListen != "" {
		if err := s.stun(c.StunListen); err != nil {
			s.cancel()
			return nil, err
		}
	}
	if c.Listen != "" {
		l, err := net.Listen("tcp", c.Listen)
		if err != nil {
			s.cancel()
			return nil, err
		}
		s.addr = l.Addr()
		s.http = &http.Server{Handler: s.mux, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 90 * time.Second, MaxHeaderBytes: 32 << 10}
		if c.Cert != "" {
			// Read the files now, so that a wrong path is reported here.
			cert, err := loadPair(c.Cert, c.Key)
			if err != nil {
				l.Close()
				s.cancel()
				return nil, err
			}
			s.http.TLSConfig = cert
			go s.http.ServeTLS(l, "", "")
		} else {
			go s.http.Serve(l)
		}
	}
	return s, nil
}

// Handler serves the protocol. Mount it at the root of its host name.
func (s *Server) Handler() http.Handler { return s.mux }

// Addr is the address of the built-in listener, nil without one.
func (s *Server) Addr() net.Addr { return s.addr }

// Close stops the listener, all sources and all viewer connections.
func (s *Server) Close() error {
	s.cancel()
	if s.http != nil {
		return s.http.Close()
	}
	return nil
}

// SetChannel adds or replaces a channel. Viewers keep watching when only the
// name, group or logo changed.
func (s *Server) SetChannel(c Channel) error {
	if c.Number < 1 || c.Number > 999999999 || c.Name == "" {
		return errors.New("a channel needs a number from 1 to 999999999 and a name")
	}
	if c.Source != "" {
		if err := checkSource(c.Source); err != nil {
			return fmt.Errorf("channel %d: %w", c.Number, err)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		return errors.New("server is closed")
	}
	old := s.channels[c.Number]
	if old != nil && old.info.Source == c.Source {
		old.info = c
		return nil
	}
	if old != nil {
		old.close()
	}
	ch := newChannel(s.ctx, c, s.cfg.Window)
	s.channels[c.Number] = ch
	if c.Source != "" {
		go ch.pull(c.Source)
	}
	return nil
}

// RemoveChannel stops a channel and disconnects its viewers.
func (s *Server) RemoveChannel(number int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := s.channels[number]
	if ch == nil {
		return ErrChannel
	}
	ch.close()
	delete(s.channels, number)
	return nil
}

func (s *Server) channel(number int) *channel {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.channels[number]
}

// Push adds one MPEG-TS segment. Each segment must start with a keyframe.
func (s *Server) Push(number int, segment []byte, duration time.Duration) error {
	ch := s.channel(number)
	if ch == nil {
		return ErrChannel
	}
	return ch.push(append([]byte(nil), segment...), duration, false)
}

// ChannelStats counts what one channel did since it was added.
type ChannelStats struct {
	Number  int    `json:"number"`
	Viewers int    `json:"viewers"` // connected for sharing
	Links   int    `json:"links"`   // viewer pairs introduced to each other
	Ready   bool   `json:"ready"`
	Error   string `json:"error,omitempty"` // last problem of the source
	// ServerBytes left this server, PeerBytes were reported as received from
	// other viewers. PeerBytes comes from the players and is not verified.
	ServerBytes int64 `json:"server_bytes"`
	PeerBytes   int64 `json:"peer_bytes"`
}

func (s *Server) Stats() []ChannelStats {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]ChannelStats, 0, len(s.channels))
	for _, n := range s.numbers() {
		out = append(out, s.channels[n].stats())
	}
	return out
}
