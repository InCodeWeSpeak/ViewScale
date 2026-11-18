// Seal: is how what the app server has to read back is kept: the single
// sign-on client secret and each person's TOTP secret, sealed with its own key
// before they are written and opened only to be used. The key is made at first
// start and kept in the data folder.

package common

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// sealKeySize is how many bytes the key is: AES-256.
const sealKeySize = 32

// SealKeyIn is the key in dir's seal.key, base64url, made the first time. A file
// that is there and holds no key is refused rather than replaced: what was
// sealed with it would never open again.
func SealKeyIn(dir string) (string, error) {
	path := filepath.Join(dir, "seal.key")
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		key := make([]byte, sealKeySize)
		rand.Read(key)
		made := base64.RawURLEncoding.EncodeToString(key)
		// Written beside it and moved over it, so a start that dies half way
		// leaves no half a key.
		if err := os.WriteFile(path+".part", []byte(made), 0o600); err != nil {
			return "", err
		}
		return made, os.Rename(path+".part", path)
	}
	if err != nil {
		return "", err
	}
	key := strings.TrimSpace(string(raw))
	if decoded, err := base64.RawURLEncoding.DecodeString(key); err != nil || len(decoded) != sealKeySize {
		return "", fmt.Errorf("%s: not %d bytes of base64url", path, sealKeySize)
	}
	return key, nil
}

func aead(key string) (cipher.AEAD, error) {
	raw, err := base64.RawURLEncoding.DecodeString(key)
	if err != nil {
		return nil, errors.New("the sealing key is not base64url")
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// Seal is plain sealed: a random nonce, then the box, base64url.
func Seal(key, plain string) (string, error) {
	g, err := aead(key)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, g.NonceSize())
	rand.Read(nonce)
	return base64.RawURLEncoding.EncodeToString(g.Seal(nonce, nonce, []byte(plain), nil)), nil
}

// Unseal is what Seal sealed.
func Unseal(key, sealed string) (string, error) {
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
