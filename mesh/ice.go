package mesh

import (
	"github.com/pion/webrtc/v4"
	"net"
	"net/netip"
	"strings"
)

func global6() bool {
	addrs, _ := net.InterfaceAddrs()
	for _, v := range addrs {
		if p, e := netip.ParsePrefix(v.String()); e == nil && p.Addr().Is6() && p.Addr().IsGlobalUnicast() && !p.Addr().IsPrivate() {
			return true
		}
	}
	return false
}
func iceConfig(stun, turn, user, password string) webrtc.Configuration {
	var cfg webrtc.Configuration
	for _, s := range strings.Split(stun, ",") {
		s = strings.TrimSpace(s)
		if strings.HasPrefix(s, "stun:") {
			cfg.ICEServers = append(cfg.ICEServers, webrtc.ICEServer{URLs: []string{s}})
		}
	}
	if (strings.HasPrefix(turn, "turn:") || strings.HasPrefix(turn, "turns:")) && user != "" && password != "" {
		cfg.ICEServers = append(cfg.ICEServers, webrtc.ICEServer{URLs: []string{turn}, Username: user, Credential: password})
	}
	return cfg
}
func newPC(cfg webrtc.Configuration) (*webrtc.PeerConnection, error) {
	var se webrtc.SettingEngine
	se.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP6, webrtc.NetworkTypeUDP4})
	return webrtc.NewAPI(webrtc.WithSettingEngine(se)).NewPeerConnection(cfg)
}
func OpenWithICE(address, stun, turn, user, password string) (*Session, error) {
	return openStation(address, stun, turn, user, password, "")
}
func OpenWithHosts(address, signalHost, stun, turn, user, password string) (*Session, error) {
	return openStation(address, stun, turn, user, password, signalHost)
}
