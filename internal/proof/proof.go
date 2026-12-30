package proof

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

type Signer interface {
	PublicBytes() []byte
	SignMessage(data []byte) []byte
}

func Fingerprint(pub []byte) string { h := sha256.Sum256(pub); return hex.EncodeToString(h[:16]) }
func Message(h http.Header, body string) []byte {
	fields := []string{"StreamMesh/19", "POST", "/tune", body, h.Get("X-Mesh-Device"), h.Get("X-Mesh-Session"), h.Get("X-Mesh-Platform"), h.Get("X-Mesh-Build"), h.Get("X-Mesh-Key"), h.Get("X-Mesh-Time"), h.Get("X-Mesh-Nonce")}
	if legacy := h.Get("X-Mesh-Legacy"); legacy != "" {
		fields = append(fields, legacy)
	}
	if v := h.Get("X-Mesh-Recovery"); v != "" {
		fields = append(fields, "recovery-v1", v)
	}
	b, _ := json.Marshal(fields)
	return b
}
func Sign(h http.Header, body string, s Signer) error {
	if s == nil {
		return fmt.Errorf("device key required")
	}
	p := s.PublicBytes()
	if len(p) != 65 {
		return fmt.Errorf("missing device key")
	}
	h.Set("X-Mesh-Key", base64.RawURLEncoding.EncodeToString(p))
	h.Set("X-Mesh-Time", strconv.FormatInt(time.Now().Unix(), 10))
	h.Set("X-Mesh-Nonce", rand.Text())
	sig := s.SignMessage(Message(h, body))
	if len(sig) == 0 {
		return fmt.Errorf("device signature failed")
	}
	h.Set("X-Mesh-Signature", base64.RawURLEncoding.EncodeToString(sig))
	return nil
}

func Tag(secret string, h http.Header, body string) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(Message(h, body))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}
func Fast(h http.Header, body, secret string) {
	h.Set("X-Mesh-Time", strconv.FormatInt(time.Now().Unix(), 10))
	h.Set("X-Mesh-Nonce", rand.Text())
	h.Set("X-Mesh-Tag", Tag(secret, h, body))
}
