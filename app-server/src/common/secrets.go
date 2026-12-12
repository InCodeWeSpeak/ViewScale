// Seal: is how what the app server has to read back is kept: the single
// sign-on client secret, the mail password and each person's TOTP secret,
// sealed before they are written and opened only to be used. The sealing key
// is derived from the server key, the one key the app server keeps: it is
// made at first start in the data folder, and the key the daemon's releases
// are signed with is derived from it too.

package common

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// serverKeySize is how many random bytes the server key is.
const serverKeySize = 32

// ServerKeyIn derives the sealing key, for AES-256, and the server key, an
// X25519 key, from dir's server.key: 32 random bytes in base64url, made the
// first time. A file that is there and holds no key is refused rather than
// replaced: what was sealed with it would never open again, and no Device
// that joined could open its socket.
func ServerKeyIn(dir string) (seal []byte, server *ecdh.PrivateKey, err error) {
	path := filepath.Join(dir, "server.key")
	raw, err := os.ReadFile(path)
	var secret []byte
	switch {
	case errors.Is(err, os.ErrNotExist):
		secret = make([]byte, serverKeySize)
		rand.Read(secret)
		// Written beside it and moved over it, so a start that dies half way
		// leaves no half a key.
		if err := os.WriteFile(path+".part", []byte(base64.RawURLEncoding.EncodeToString(secret)), 0o600); err != nil {
			return nil, nil, err
		}
		if err := os.Rename(path+".part", path); err != nil {
			return nil, nil, err
		}
	case err != nil:
		return nil, nil, err
	default:
		secret, err = base64.RawURLEncoding.DecodeString(strings.TrimSpace(string(raw)))
		if err != nil || len(secret) != serverKeySize {
			return nil, nil, fmt.Errorf("%s: not %d bytes of base64url", path, serverKeySize)
		}
	}
	// Each key has its own label, so neither says anything about the other.
	if seal, err = hkdf.Key(sha256.New, secret, nil, "viewscale seal", 32); err != nil {
		return nil, nil, err
	}
	private, err := hkdf.Key(sha256.New, secret, nil, "viewscale server x25519", 32)
	if err != nil {
		return nil, nil, err
	}
	server, err = ecdh.X25519().NewPrivateKey(private)
	return seal, server, err
}

func aead(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// Seal is plain sealed: a random nonce, then the box, base64url.
func Seal(key []byte, plain string) (string, error) {
	g, err := aead(key)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, g.NonceSize())
	rand.Read(nonce)
	return base64.RawURLEncoding.EncodeToString(g.Seal(nonce, nonce, []byte(plain), nil)), nil
}

// Unseal is what Seal sealed.
func Unseal(key []byte, sealed string) (string, error) {
	g, err := aead(key)
	if err != nil {
		return "", err
	}
	raw, err := base64.RawURLEncoding.DecodeString(sealed)
	if err != nil || len(raw) < g.NonceSize() {
		return "", errors.New("not a sealed secret")
	}
	plain, err := g.Open(nil, raw[:g.NonceSize()], raw[g.NonceSize():], nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}
