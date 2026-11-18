// Release: is the daemon builds this app server hands out, described in a
// manifest it signs itself with a key derived from its server key (see
// ServerKeyIn). Each app server makes that key at first start and keeps it in
// the data folder; a Device is given the
// public half as it joins, keeps it beside its own key, and takes an update
// only from a manifest that key signed. So a Device updates from the server it
// joined and no other, and nothing about a release depends on anybody else's
// key. The server key is this app server's identity to its Devices, which
// signing its releases is the first use of.

package common

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// Builds are the daemon's builds a release can carry, by the platform a
// Device names itself with, and the file each is in the downloads folder. The
// daemon keeps the same table, and fetches its build by that name.
var Builds = map[string]string{
	"linux-amd64":   "vsmachine-linux-amd64",
	"linux-arm64":   "vsmachine-linux-arm64",
	"windows-amd64": "vsmachine-windows-amd64.exe",
	"windows-arm64": "vsmachine-windows-arm64.exe",
}

// ServerPublicKey is the public half of the server's private key as a Device
// keeps it: standard base64.
func ServerPublicKey(key ed25519.PrivateKey) string {
	return base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey))
}

// MakeRelease describes the builds in downloads as release version and signs
// the description with key. It answers the files a Device fetches, by name:
// manifest.json, manifest.sig and server_public_key.pub, the key's public half, which is
// no secret. They are made at every start and held in memory, never written.
// With no builds it answers none.
func MakeRelease(downloads, version string, key ed25519.PrivateKey) (map[string][]byte, error) {
	type build struct {
		SHA256 string `json:"sha256"`
	}
	manifest := struct {
		Version string           `json:"version"`
		Builds  map[string]build `json:"builds"`
	}{Version: version, Builds: map[string]build{}}
	for platform, name := range Builds {
		sum, err := sha256Of(filepath.Join(downloads, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		// A Device knows the file name of its own platform's build, so the
		// hash is all the manifest says of it.
		manifest.Builds[platform] = build{SHA256: sum}
	}
	if len(manifest.Builds) == 0 {
		return nil, nil
	}
	body, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, err
	}
	body = append(body, '\n')
	return map[string][]byte{
		"manifest.json":         body,
		"manifest.sig":          []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(key, body)) + "\n"),
		"server_public_key.pub": []byte(ServerPublicKey(key) + "\n"),
	}, nil
}

func sha256Of(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
