// Release: is the daemon builds this app server hands out. Each Device is
// told the release and its own build's hash on its sealed socket as it
// connects, and takes an update only when the file it downloads has that
// hash: the socket is what proves the app server, so the download needs no
// proof of its own. The manifest is also served, for the web app to say
// which release the Devices take.

package common

import (
	"crypto/ecdh"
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

// ServerPublicKey is the public half of the server key as a Device keeps it:
// standard base64; empty with no key, as in a test that gives none.
func ServerPublicKey(key *ecdh.PrivateKey) string {
	if key == nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(key.PublicKey().Bytes())
}

// ReleaseBuilds is the hash of each platform's build in the release, which a
// Device of that platform is told as it connects.
var ReleaseBuilds = map[string]string{}

// MakeRelease describes the builds in downloads as release version, keeps
// their hashes in ReleaseBuilds, and answers manifest.json, made at every
// start and held in memory, never written. With no builds it answers none.
func MakeRelease(downloads, version string) (map[string][]byte, error) {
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
		ReleaseBuilds[platform] = sum
	}
	if len(manifest.Builds) == 0 {
		return nil, nil
	}
	body, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, err
	}
	body = append(body, '\n')
	return map[string][]byte{"manifest.json": body}, nil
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
