package mesh

import (
	"github.com/pion/webrtc/v4"
	"testing"
)

func TestIce09(t *testing.T) {
	cfg := iceConfig("stun:[2001:db8::1]:3478,stun:example.org:3478", "turn:relay.example.org:3478?transport=tcp", "test", "temp")
	if len(cfg.ICEServers) != 3 {
		t.Fatal("missing ICE options")
	}
	p, e := newPC(cfg)
	if e != nil {
		t.Fatal(e)
	}
	defer p.Close()
	if p.GetConfiguration().ICETransportPolicy != webrtc.ICETransportPolicyAll {
		t.Fatal("direct routes disabled")
	}
}
func TestSplitHost(t *testing.T) {
	s, e := openSession("https://media.example.org/u/af/live/abc", "", false, "", "", "", "", "signal.example.org")
	if e != nil {
		t.Fatal(e)
	}
	defer s.Stop()
	if s.signalBase != "https://signal.example.org/u/af/live/abc" || s.signalBase == s.base {
		t.Fatal("route")
	}
	if _, e = openSession(s.base, "", false, "", "", "", "", "bad@host"); e == nil {
		t.Fatal("unsafe host")
	}
}
