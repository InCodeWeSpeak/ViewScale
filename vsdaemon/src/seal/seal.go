// The end-to-end encryption of a channel between a person's client and the
// Device it is open to.

package seal

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
)


// A screen and a file are streams, not messages, and sealing each frame to a
// fresh ephemeral key would spend an X25519 exchange on every JPEG and every
// chunk. So each channel makes one exchange, between two keys made for it
// alone: the client's viewer key and a key the Device makes when the channel
// opens. Neither is kept past the channel, so a recording of one stays sealed
// even to whoever later takes a Device's own keys.
type ChannelKeys struct {
	toViewer cipher.AEAD
	toDevice cipher.AEAD
}

// ChannelKeysFor derives both directions from one end's private key for the
// channel and the other end's public key for it.
func ChannelKeysFor(private *ecdh.PrivateKey, peerPublic []byte, channelID string) (*ChannelKeys, error) {
	peer, err := ecdh.X25519().NewPublicKey(peerPublic)
	if err != nil {
		return nil, err
	}
	shared, err := private.ECDH(peer)
	if err != nil {
		return nil, err
	}

	side := func(direction string) (cipher.AEAD, error) {
		key, err := hkdf.Key(sha256.New, shared, []byte(channelID),
			"viewscale-channel-2\n"+direction, 32)
		if err != nil {
			return nil, err
		}
		block, err := aes.NewCipher(key)
		if err != nil {
			return nil, err
		}
		return cipher.NewGCM(block)
	}

	toViewer, err := side("to-viewer")
	if err != nil {
		return nil, err
	}
	toDevice, err := side("to-device")
	if err != nil {
		return nil, err
	}
	return &ChannelKeys{toViewer: toViewer, toDevice: toDevice}, nil
}

// Which key a frame uses is decided by which way it is going, and the two ends
// name the direction rather than the key.

// OpenFromViewerBytes is a frame the device has received, as bytes.
func (k *ChannelKeys) OpenFromViewerBytes(sealed []byte) ([]byte, error) {
	return openBytes(k.toDevice, sealed)
}

// SealToDeviceBytes is a frame the operator is sending, as bytes.
func (k *ChannelKeys) SealToDeviceBytes(plaintext []byte) ([]byte, error) {
	return sealBytes(k.toDevice, plaintext)
}

// SealToViewerBytes is a frame, sealed but not spelled out.
func (k *ChannelKeys) SealToViewerBytes(plaintext []byte) ([]byte, error) {
	return sealBytes(k.toViewer, plaintext)
}

// OpenFromDeviceBytes is that frame, at the other end.
func (k *ChannelKeys) OpenFromDeviceBytes(sealed []byte) ([]byte, error) {
	return openBytes(k.toViewer, sealed)
}

func sealBytes(aead cipher.AEAD, plaintext []byte) ([]byte, error) {
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return aead.Seal(nonce, nonce, plaintext, nil), nil
}

func openBytes(aead cipher.AEAD, raw []byte) ([]byte, error) {
	size := aead.NonceSize()
	if len(raw) < size {
		return nil, fmt.Errorf("that frame is too short to be one")
	}
	return aead.Open(nil, raw[:size], raw[size:], nil)
}
