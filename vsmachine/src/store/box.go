package store

import (
	"crypto/ecdh"
	"crypto/rand"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
)

// Identity is the Device's one secret, generated on first run: its X25519
// key, whose public half the app server is given as the Device joins, and
// which the Device's socket is sealed with.
type Identity struct {
	Key *ecdh.PrivateKey
}

func NewSeed() ([]byte, error) {
	seed := make([]byte, 32)
	_, err := rand.Read(seed)
	return seed, err
}

func IdentityFrom(seed []byte) (*Identity, error) {
	key, err := ecdh.X25519().NewPrivateKey(seed)
	if err != nil {
		return nil, err
	}
	return &Identity{Key: key}, nil
}

// Public is what POST /api/daemon enrols.
func (i *Identity) Public() string {
	return wire.B64.EncodeToString(i.Key.PublicKey().Bytes())
}
