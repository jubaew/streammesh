// Embeds the server in a Go program, behind an HTTPS reverse proxy.
package main

import (
	"log"
	"net/http"

	"github.com/jubaew/streammesh/server"
)

func main() {
	s, err := server.New(server.Config{
		IPHeader: "X-Real-IP",
		Channels: []server.Channel{{Number: 101, Name: "Test", Group: "Demo", Source: "/var/lib/streammesh/live.m3u8"}},
		Authorize: func(r server.Request) server.Decision {
			if r.Device != "demo-device" { // ask your own user system here
				return server.Deny
			}
			return server.Allow
		},
	})
	if err != nil {
		log.Fatal(err)
	}
	defer s.Close()
	log.Fatal(http.ListenAndServe("127.0.0.1:8090", s.Handler()))
}
