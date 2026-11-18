// Release: is the daemon builds this app server hands out, described in a
// manifest it signs itself with its server key. Each app server makes that
// key at first start and keeps it in the data folder; a Device is given the
// public half as it joins, keeps it beside its own key, and takes an update
// only from a manifest that key signed. So a Device updates from the server it
// joined and no other, and nothing about a release depends on anybody else's
// key. The server key is this app server's identity to its Devices, which
// signing its releases is the first use of.

package common

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Builds are the daemon's builds a release can carry, by the platform a
// Device names itself with, and the file each is in the downloads folder.
var Builds = map[string]string{
	"linux-amd64":   "vsmachine-linux-amd64",
	"linux-arm64":   "vsmachine-linux-arm64",
	"windows-amd64": "vsmachine-windows-amd64.exe",
	"windows-arm64": "vsmachine-windows-arm64.exe",
}

// ServerKeyIn is the key in dir's server.key, an Ed25519 seed in base64url,
// made the first time. A file that is there and holds no key is refused
// rather than replaced: every Device that joined would refuse what a new key
// signs.
func ServerKeyIn(dir string) (ed25519.PrivateKey, error) {
	path := filepath.Join(dir, "server.key")
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		seed := make([]byte, ed25519.SeedSize)
		rand.Read(seed)
		// Written beside it and moved over it, so a start that dies half way
		// leaves no half a key.
		if err := os.WriteFile(path+".part", []byte(base64.RawURLEncoding.EncodeToString(seed)), 0o600); err != nil {
			return nil, err
		}
		if err := os.Rename(path+".part", path); err != nil {
			return nil, err
		}
		return ed25519.NewKeyFromSeed(seed), nil
	}
	if err != nil {
		return nil, err
	}
	seed, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("%s: not %d bytes of base64url", path, ed25519.SeedSize)
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// ServerPublic is the key's public half as a Device keeps it: standard
// base64.
func ServerPublic(key ed25519.PrivateKey) string {
	return base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey))
}

// WriteRelease describes the builds in downloads as release version, signs
// the description with key, and writes manifest.json and manifest.sig into
// out, with server.pub, the key's public half, which is no secret. It answers how many builds the manifest names; with none, nothing is
// written.
func WriteRelease(downloads, out, version string, key ed25519.PrivateKey) (int, error) {
	type build struct {
		URL    string `json:"url"`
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
			return 0, err
		}
		// A Device fetches the build by this name from the server it updates
		// from, so the name is all the address there is.
		manifest.Builds[platform] = build{URL: name, SHA256: sum}
	}
	if len(manifest.Builds) == 0 {
		return 0, nil
	}
	body, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return 0, err
	}
	body = append(body, '\n')
	signature := base64.StdEncoding.EncodeToString(ed25519.Sign(key, body)) + "\n"
	if err := os.MkdirAll(out, 0o700); err != nil {
		return 0, err
	}
	// The signature is written first and the manifest last, each moved into
	// place, so what is served is never a manifest beside another's signature
	// for longer than one rename.
	for _, f := range []struct{ name, body string }{{"server.pub", ServerPublic(key) + "\n"}, {"manifest.sig", signature}, {"manifest.json", string(body)}} {
		at := filepath.Join(out, f.name)
		if err := os.WriteFile(at+".part", []byte(f.body), 0o644); err != nil {
			return 0, err
		}
		if err := os.Rename(at+".part", at); err != nil {
			return 0, err
		}
	}
	return len(manifest.Builds), nil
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
