// Package testkey provides ephemeral keys for local integration tests.
package testkey

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"sync/atomic"
)

type Signer struct {
	key   *ecdsa.PrivateKey
	Calls atomic.Int32
}

func New() *Signer {
	k, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		panic(e)
	}
	return &Signer{key: k}
}
func (s *Signer) PublicBytes() []byte { b, _ := s.key.PublicKey.Bytes(); return b }
func (s *Signer) SignMessage(b []byte) []byte {
	s.Calls.Add(1)
	h := sha256.Sum256(b)
	v, _ := ecdsa.SignASN1(rand.Reader, s.key, h[:])
	return v
}
