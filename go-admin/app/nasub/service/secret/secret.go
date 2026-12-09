// Package secret encrypts what the system must read back (站点凭据与登录
// 会话), under a subkey derived from the nasub master key (env
// NASUB_MASTER_KEY). A ciphertext is bound to its field (AAD), so one cannot
// stand in for another. Rotating the master key is not supported.
//
// 子钥标签 "new-api-sub/newapi" 沿用旧站点体系的取值——label 进 KDF 与
// AAD，是承重结构，换了就打不开已落库的密文。
package secret

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"errors"
)

const (
	format   = 1
	idLen    = 4
	nonceLen = 12
	header   = 1 + idLen + nonceLen
)

var (
	// ErrWrongKey means another master key wrote the value.
	ErrWrongKey = errors.New("encrypted under another master key")
	// ErrCorrupt means the value was damaged or belongs to another field.
	ErrCorrupt = errors.New("ciphertext is damaged or belongs to another field")
)

// Key encrypts one kind of value.
type Key struct {
	aead cipher.AEAD
	id   [idLen]byte
}

// New derives the subkey.
func New(master []byte) (*Key, error) {
	if len(master) < 32 {
		return nil, errors.New("master key must be at least 32 bytes")
	}
	return derive(master, "newapi")
}

func derive(master []byte, label string) (*Key, error) {
	raw, err := hkdf.Key(sha256.New, master, nil, "new-api-sub/"+label, 32+idLen)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(raw[:32])
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	k := &Key{aead: aead}
	copy(k.id[:], raw[32:])
	return k, nil
}

func (k *Key) aad(field string) []byte {
	return append(append([]byte{format}, k.id[:]...), field...)
}

// Seal returns format|key id|nonce|ciphertext.
func (k *Key) Seal(field string, plain []byte) []byte {
	out := make([]byte, header, header+len(plain)+k.aead.Overhead())
	out[0] = format
	copy(out[1:], k.id[:])
	rand.Read(out[1+idLen : header]) // never fails: crypto/rand crashes instead
	return k.aead.Seal(out, out[1+idLen:header], plain, k.aad(field))
}

// Open reverses Seal for the same field.
func (k *Key) Open(field string, sealed []byte) ([]byte, error) {
	if len(sealed) < header+k.aead.Overhead() || sealed[0] != format {
		return nil, ErrCorrupt
	}
	if !bytes.Equal(sealed[1:1+idLen], k.id[:]) {
		return nil, ErrWrongKey
	}
	plain, err := k.aead.Open(nil, sealed[1+idLen:header], sealed[header:], k.aad(field))
	if err != nil {
		return nil, ErrCorrupt
	}
	return plain, nil
}
