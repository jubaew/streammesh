package mesh

import (
	"fmt"
	"github.com/jubaew/streammesh/internal/proof"
	"net/http"
	"strings"
	"sync"
)

// LoginStore persists only trial codes, scoped to an HTTPS authority and machine.
type LoginStore interface {
	ReadLogin(origin, device string) string
	SaveLogin(origin, device, code string)
}

func SetLoginStore(store LoginStore) {
	signer.Lock()
	signer.store = store
	signer.Unlock()
}

type RecoveryProvider interface {
	RecoveryToken(origin, device string) string
}

func SetRecoveryProvider(p RecoveryProvider) {
	signer.Lock()
	signer.recovery = p
	signer.Unlock()
}

type DeviceSigner interface {
	PublicBytes() []byte
	SignMessage(data []byte) []byte
}

var signer struct {
	sync.RWMutex
	recovery RecoveryProvider
	s        DeviceSigner
	fp       string
	legacy   string
	store    LoginStore
}

func InstallSigner(s DeviceSigner) (string, error) {
	if s == nil {
		return "", fmt.Errorf("missing signer")
	}
	p := s.PublicBytes()
	if len(p) != 65 || p[0] != 4 {
		return "", fmt.Errorf("invalid P256 key")
	}
	signer.Lock()
	signer.s = s
	signer.fp = proof.Fingerprint(p)
	signer.Unlock()
	return proof.Fingerprint(p), nil
}

// SetLegacyLoginCode sets the previously issued login code for signed device recovery.
func SetLegacyLoginCode(code string) error {
	if code != "" {
		if len(code) != 12 {
			return fmt.Errorf("invalid legacy code")
		}
		for _, v := range code {
			if v < '0' || v > '9' {
				return fmt.Errorf("invalid legacy code")
			}
		}
	}
	signer.Lock()
	signer.legacy = code
	signer.Unlock()
	return nil
}

// Only the first successful /tune for an installation and origin uses the platform key.
type launch struct {
	sync.Mutex
	secret string
}

var launches sync.Map

func sendTune(c *http.Client, r *http.Request, address string) (*http.Response, error) {
	signer.RLock()
	provider := signer.recovery
	s, fp, legacy, store := signer.s, signer.fp, signer.legacy, signer.store
	signer.RUnlock()
	if s == nil {
		return nil, fmt.Errorf("install device signer first")
	}
	key := r.URL.Host + "|" + r.Header.Get("X-Mesh-Device") + "|" + fp
	v, _ := launches.LoadOrStore(key, &launch{})
	l := v.(*launch)
	l.Lock()
	if secret := l.secret; secret != "" {
		l.Unlock()
		fast := r.Clone(r.Context())
		proof.Fast(fast.Header, address, secret)
		resp, err := c.Do(fast)
		if err != nil || resp.StatusCode != 401 || resp.Header.Get("X-Mesh-Reauth") != "1" {
			return resp, err
		}
		resp.Body.Close()
		r.Body, err = r.GetBody()
		if err != nil {
			return nil, err
		}
		l.Lock()
		if l.secret != secret && l.secret != "" {
			proof.Fast(r.Header, address, l.secret)
			l.Unlock()
			return c.Do(r)
		}
		l.secret = ""
	}
	defer l.Unlock()
	origin, id := strings.ToLower(r.URL.Host), r.Header.Get("X-Mesh-Device")
	if store != nil && r.URL.Scheme == "https" && id != "" {
		if code := store.ReadLogin(origin, id); len(code) == 12 && strings.Trim(code, "0123456789") == "" {
			legacy = code
		}
	}
	if provider != nil && r.URL.Scheme == "https" && id != "" {
		if token := provider.RecoveryToken(origin, id); len(token) == 64 {
			r.Header.Set("X-Mesh-Recovery", token)
		}
	}
	if legacy != "" {
		r.Header.Set("X-Mesh-Legacy", legacy)
	}
	if err := proof.Sign(r.Header, address, s); err != nil {
		return nil, err
	}
	resp, err := c.Do(r)
	if err == nil && resp.StatusCode == 200 {
		code := resp.Header.Get("X-Mesh-Login")
		resp.Header.Del("X-Mesh-Login")
		if store != nil && id != "" && resp.TLS != nil && r.URL.Scheme == "https" && resp.Request != nil && strings.EqualFold(resp.Request.URL.Host, origin) && len(code) == 12 && strings.Trim(code, "0123456789") == "" {
			store.SaveLogin(origin, id, code)
		}
		if secret := resp.Header.Get("X-Mesh-Launch"); len(secret) == 40 {
			l.secret = secret
		}
		resp.Header.Del("X-Mesh-Launch")
	}
	return resp, err
}
