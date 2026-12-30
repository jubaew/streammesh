// Command play watches one channel on a computer, to test a server without an app:
//
//	go run ./examples/play -share rtmp://tv.example.com:443/my-computer/101
//
// It prints a local address for VLC, ffplay or another player and shows how much
// came from other viewers.
package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/jubaew/streammesh/mesh"
)

// signer keeps the key of this computer in the user's configuration directory.
// Phones keep theirs in the Android Keystore or the iOS Keychain.
type signer struct{ key *ecdsa.PrivateKey }

func (s signer) PublicBytes() []byte {
	b, _ := s.key.PublicKey.Bytes()
	return b
}
func (s signer) SignMessage(data []byte) []byte {
	sum := sha256.Sum256(data)
	b, _ := ecdsa.SignASN1(rand.Reader, s.key, sum[:])
	return b
}
func loadSigner(path string) (signer, error) {
	b, err := os.ReadFile(path)
	if err == nil {
		k, err := x509.ParseECPrivateKey(b)
		return signer{k}, err
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return signer{}, err
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return signer{}, err
	}
	if b, err = x509.MarshalECPrivateKey(k); err != nil {
		return signer{}, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return signer{}, err
	}
	return signer{k}, os.WriteFile(path, b, 0o600)
}

func main() {
	log.SetFlags(0)
	config, _ := os.UserConfigDir()
	share := flag.Bool("share", false, "exchange segments with other viewers; they see your IP address")
	key := flag.String("key", filepath.Join(config, "streammesh", "key"), "file with the key of this device")
	flag.Parse()
	if flag.NArg() != 1 {
		log.Fatal("usage: play [-share] rtmp://tv.example.com:443/my-computer/101")
	}
	s, err := loadSigner(*key)
	if err != nil {
		log.Fatal(err)
	}
	if _, err := mesh.InstallSigner(s); err != nil {
		log.Fatal(err)
	}
	session, err := mesh.OpenWithSharing(flag.Arg(0), "", *share)
	if err != nil {
		log.Fatal(err)
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()

	ready, hinted, last := false, false, ""
	for {
		if !ready {
			resp, err := http.Get(session.URL())
			if err == nil {
				resp.Body.Close()
				ready = resp.StatusCode == http.StatusOK
			}
			if ready {
				fmt.Printf("\nOpen this address in VLC or ffplay:\n\n\t%s\n\n", session.URL())
			} else if !hinted {
				hinted = true
				device := strings.Split(flag.Arg(0), "/")[3]
				fmt.Printf("The server does not let this device in yet, or cannot be reached.\nOn the server run: sudo streammesh-device allow %s\nTrying again...\n", device)
			}
		}
		select {
		case <-stop:
			session.Stop()
			time.Sleep(300 * time.Millisecond) // tell the server
			return
		case <-tick.C:
		}
		if now := fmt.Sprintf("viewers connected: %d, from viewers: %d KB, from the server: %d KB, sent: %d KB",
			session.PeerCount(), session.PeerBytes()>>10, session.ServerBytes()>>10, session.UploadBytes()>>10); ready && now != last {
			last = now
			fmt.Println(now)
		}
	}
}
