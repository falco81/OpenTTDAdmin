package main

import (
	"crypto/ecdh"
	"crypto/rand"
	"errors"

	"golang.org/x/crypto/blake2b"
	"golang.org/x/crypto/chacha20"
	"golang.org/x/crypto/chacha20poly1305"
)

// ratchet implements the incremental XChaCha20-Poly1305 stream used by OpenTTD
// (monocypher's crypto_aead_write/read): the key changes after every packet.
type ratchet struct {
	key   [32]byte
	nonce [12]byte
}

func newRatchet(key, nonce24 []byte) (*ratchet, error) {
	sub, err := chacha20.HChaCha20(key, nonce24[:16])
	if err != nil {
		return nil, err
	}
	r := &ratchet{}
	copy(r.key[:], sub)
	copy(r.nonce[4:], nonce24[16:24])
	return r, nil
}

func (r *ratchet) advance() error {
	c, err := chacha20.NewUnauthenticatedCipher(r.key[:], r.nonce[:])
	if err != nil {
		return err
	}
	var block [64]byte
	c.XORKeyStream(block[:], block[:])
	copy(r.key[:], block[32:])
	return nil
}

// seal returns mac || ciphertext, the order used on the wire.
func (r *ratchet) seal(plain, ad []byte) ([]byte, error) {
	a, err := chacha20poly1305.New(r.key[:])
	if err != nil {
		return nil, err
	}
	s := a.Seal(nil, r.nonce[:], plain, ad)
	n := len(s) - 16
	out := append(append(make([]byte, 0, len(s)), s[n:]...), s[:n]...)
	return out, r.advance()
}

func (r *ratchet) open(macAndText []byte) ([]byte, error) {
	if len(macAndText) < 16 {
		return nil, errors.New("encrypted packet too short")
	}
	a, err := chacha20poly1305.New(r.key[:])
	if err != nil {
		return nil, err
	}
	buf := append(append(make([]byte, 0, len(macAndText)), macAndText[16:]...), macAndText[:16]...)
	plain, err := a.Open(nil, r.nonce[:], buf, nil)
	if err != nil {
		return nil, err
	}
	return plain, r.advance()
}

type pake struct {
	response   []byte
	toServer   []byte
	fromServer []byte
}

// newPake answers an X25519 password-authenticated key exchange request.
func newPake(serverKey, nonce []byte, password string) (*pake, error) {
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	peer, err := ecdh.X25519().NewPublicKey(serverKey)
	if err != nil {
		return nil, err
	}
	shared, err := priv.ECDH(peer)
	if err != nil {
		return nil, err
	}
	pub := priv.PublicKey().Bytes()
	h, _ := blake2b.New512(nil)
	h.Write(shared)
	h.Write(serverKey)
	h.Write(pub)
	h.Write([]byte(password))
	keys := h.Sum(nil)

	msg := make([]byte, 8)
	if _, err := rand.Read(msg); err != nil {
		return nil, err
	}
	r, err := newRatchet(keys[:32], nonce)
	if err != nil {
		return nil, err
	}
	sealed, err := r.seal(msg, pub)
	if err != nil {
		return nil, err
	}
	return &pake{response: append(append([]byte{}, pub...), sealed...), toServer: keys[:32], fromServer: keys[32:]}, nil
}
