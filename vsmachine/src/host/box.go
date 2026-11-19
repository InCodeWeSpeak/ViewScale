package host

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"crypto/ed25519"
	"crypto/rand"

)

// One secret, generated on first run.
type Identity struct {
	Sign ed25519.PrivateKey
}

func NewSeed() ([]byte, error) {
	seed := make([]byte, ed25519.SeedSize)
	_, err := rand.Read(seed)
	return seed, err
}

func IdentityFrom(seed []byte) (*Identity, error) {
	return &Identity{Sign: ed25519.NewKeyFromSeed(seed)}, nil
}

// SigningPublic is what POST /api/daemon enrols.
func (i *Identity) SigningPublic() string {
	return wire.B64.EncodeToString(i.Sign.Public().(ed25519.PublicKey))
}
