package seal

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"sync"
)

// ---- the Device's socket ----
//
// The Device's socket to the app server is sealed as a channel is, with the
// same two tools: X25519 to agree a key, AES-GCM to seal each message with
// it. Each end has a long-term X25519 key the other was given when the
// Device joined, and makes a one-time key for each socket. The keys are
// derived from three exchanges: one-time with one-time, the Device's
// one-time with the app server's long-term, and the Device's long-term with
// the app server's one-time. Only the app server can work out the second and
// only the Device the third, so a message that opens is from the other end
// and no one else; the first means a key taken later opens nothing recorded
// before. Nothing is signed and no clock is read.
//
// Every message is numbered by its place on the socket, which is its nonce,
// so one copied, dropped or moved fails to open, and the message's kind
// (text or binary) is sealed in with it. Written twice, here and in
// app-server/src/common/channel_keys.go.

// Socket seals what one end sends on the socket and opens what it reads.
type Socket struct {
	send, read cipher.AEAD
	mu         sync.Mutex
	sent       uint64
	got        uint64
}

// DeviceSocket is the Device's end: its long-term key, its one-time key for
// this socket, and the app server's two public keys.
func DeviceSocket(mine, once *ecdh.PrivateKey, server, serverOnce []byte, deviceID string) (*Socket, error) {
	return socketKeys(true, mine, once, server, serverOnce, deviceID)
}

// ServerSocket is the app server's end: its long-term key, its one-time key
// for this socket, and the Device's two public keys.
func ServerSocket(mine, once *ecdh.PrivateKey, device, deviceOnce []byte, deviceID string) (*Socket, error) {
	return socketKeys(false, mine, once, device, deviceOnce, deviceID)
}

func socketKeys(device bool, mine, once *ecdh.PrivateKey, peer, peerOnce []byte, deviceID string) (*Socket, error) {
	curve := ecdh.X25519()
	peerKey, err := curve.NewPublicKey(peer)
	if err != nil {
		return nil, err
	}
	peerOnceKey, err := curve.NewPublicKey(peerOnce)
	if err != nil {
		return nil, err
	}
	// The same three exchanges in the same order at both ends: one-time with
	// one-time, the Device's one-time with the server's long-term, the
	// Device's long-term with the server's one-time.
	type pair struct {
		private *ecdh.PrivateKey
		public  *ecdh.PublicKey
	}
	pairs := []pair{{once, peerOnceKey}, {once, peerKey}, {mine, peerOnceKey}}
	deviceOnce, serverOnce := once.PublicKey().Bytes(), peerOnce
	if !device {
		pairs = []pair{{once, peerOnceKey}, {mine, peerOnceKey}, {once, peerKey}}
		deviceOnce, serverOnce = peerOnce, once.PublicKey().Bytes()
	}
	var secret []byte
	for _, p := range pairs {
		shared, err := p.private.ECDH(p.public)
		if err != nil {
			return nil, err
		}
		secret = append(secret, shared...)
	}
	side := func(direction string) (cipher.AEAD, error) {
		key, err := hkdf.Key(sha256.New, secret, []byte(deviceID),
			"viewscale-socket-1\n"+direction+"\n"+string(deviceOnce)+string(serverOnce), 32)
		if err != nil {
			return nil, err
		}
		block, err := aes.NewCipher(key)
		if err != nil {
			return nil, err
		}
		return cipher.NewGCM(block)
	}
	toServer, err := side("to-server")
	if err != nil {
		return nil, err
	}
	toDevice, err := side("to-device")
	if err != nil {
		return nil, err
	}
	if device {
		return &Socket{send: toServer, read: toDevice}, nil
	}
	return &Socket{send: toDevice, read: toServer}, nil
}

// Seal is the next message this end sends, of kind opcode.
func (s *Socket) Seal(opcode byte, plain []byte) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sent++
	return s.send.Seal(nil, nonce(s.sent), plain, []byte{opcode})
}

// ErrUnsealed is a message that is not the next one the other end sealed.
var ErrUnsealed = errors.New("message not sealed for this socket")

// Open is the next message read, of kind opcode, opened.
func (s *Socket) Open(opcode byte, sealed []byte) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	plain, err := s.read.Open(nil, nonce(s.got+1), sealed, []byte{opcode})
	if err != nil {
		return nil, ErrUnsealed
	}
	s.got++
	return plain, nil
}

func nonce(n uint64) []byte {
	b := make([]byte, 12)
	binary.BigEndian.PutUint64(b[4:], n)
	return b
}
