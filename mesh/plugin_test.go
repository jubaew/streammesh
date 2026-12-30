package mesh

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jubaew/streammesh/internal/testkey"
)

// TestPlugin plays a real channel from a host program that loaded
// libstreammesh.so. Started by examples/check.sh.
func TestPlugin(t *testing.T) {
	address := os.Getenv("STREAMMESH_TEST")
	if address == "" {
		t.Skip("run examples/check.sh")
	}
	InstallSigner(testkey.New())
	connectAddress(t, address)
	var list []*Session
	for range 2 {
		s, err := Open("rtmp://tv.example.com:443/demo-device/101", "")
		if err != nil {
			t.Fatal(err)
		}
		defer s.Stop()
		list = append(list, s)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	results := make(chan string, len(list))
	for _, s := range list {
		go func() {
			out, err := exec.CommandContext(ctx, "ffmpeg", "-v", "error", "-xerror", "-re", "-i", s.URL(), "-t", "14", "-f", "null", "-").CombinedOutput()
			text := strings.TrimSpace(string(out))
			if err != nil {
				text += " " + err.Error()
			}
			results <- text
		}()
	}
	for range list {
		if text := <-results; text != "" {
			t.Error("player:", text)
		}
	}
	shared := int64(0)
	for i, s := range list {
		t.Logf("player %d: from peers %d KB, from server %d KB", i, s.PeerBytes()>>10, s.ServerBytes()>>10)
		shared += s.PeerBytes()
	}
	if shared == 0 {
		t.Error("nothing was shared")
	}
	s, err := Open("rtmp://tv.example.com:443/stranger/101", "")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Stop()
	code, _, _ := fetch(s.URL())
	if want := os.Getenv("STREAMMESH_STRANGER"); want == "deny" && code == 200 || want == "allow" && code != 200 {
		t.Error("stranger", code)
	}
}
