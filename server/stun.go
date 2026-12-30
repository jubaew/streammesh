package server

import (
	"context"
	"net"
	"time"

	"github.com/pion/stun/v4"
)

// stun tells viewers their public address, so that they can reach each other
// through NAT. Answers are limited, forged senders get little out of it.
func (s *Server) stun(address string) error {
	c, err := net.ListenPacket("udp", address)
	if err != nil {
		return err
	}
	context.AfterFunc(s.ctx, func() { c.Close() })
	go func() {
		buf := make([]byte, 1500)
		count, since := 0, time.Now()
		for {
			n, from, err := c.ReadFrom(buf)
			if err != nil {
				if s.ctx.Err() != nil {
					return
				}
				time.Sleep(10 * time.Millisecond)
				continue
			}
			if time.Since(since) > time.Second {
				count, since = 0, time.Now()
			}
			m := stun.Message{Raw: buf[:n]}
			a, ok := from.(*net.UDPAddr)
			if count >= 200 || !ok || !stun.IsMessage(buf[:n]) || m.Decode() != nil || m.Type != stun.BindingRequest {
				continue
			}
			r, err := stun.Build(stun.NewTransactionIDSetter(m.TransactionID), stun.BindingSuccess, &stun.XORMappedAddress{IP: a.IP, Port: a.Port}, stun.Fingerprint)
			if err == nil {
				count++
				c.WriteTo(r.Raw, from)
			}
		}
	}()
	return nil
}
