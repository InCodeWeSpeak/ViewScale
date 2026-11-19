package install

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/ws"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/audit"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
)

// buildFiles is the file each platform's build is served as under
// /api/daemon/downloads, the same table as the app server's common.Builds: the manifest
// names a build by platform and hash alone.
var buildFiles = map[string]string{
	"linux-amd64":   "vsmachine-linux-amd64",
	"linux-arm64":   "vsmachine-linux-arm64",
	"windows-amd64": "vsmachine-windows-amd64.exe",
	"windows-arm64": "vsmachine-windows-arm64.exe",
}

type build struct {
	SHA256 string `json:"sha256"`
	// What the manifest calls this release, carried down from the manifest so the
	// line saying a Device updated can say what it updated to.
	Version string `json:"-"`
}

type manifest struct {
	Version string           `json:"version"`
	Builds  map[string]build `json:"builds"`
}

// UpdateTo brings this build to the release the app server runs, which it
// says as it takes the Device's connect: only when that differs from this
// build is the manifest asked for, and it answers true once the new build is
// in place of this one, for the process to end and run it. The manifest's
// signature, with serverPublicKey -- the key of the app server this Device joined
// -- and the build's hash are both checked, since the app server's
// certificate is not.
func UpdateTo(appServer, version, serverPublicKey string) bool {
	if version == "" || version == BuildVersion {
		return false
	}
	updated, err := updateOnce(appServer, serverPublicKey)
	if err == nil {
		updateFailed = ""
		return updated
	}
	if err.Error() != updateFailed {
		updateFailed = err.Error()
		audit.System("Error: Update failed: " + audit.OneLine(err.Error(), 200) + ".")
	}
	return false
}

// The last failure written, so an update that keeps failing the same way at
// every connect is one line rather than one each time.
var updateFailed string

// updateOnce takes the build the signed manifest names, unless the manifest
// names this build's own version.
func updateOnce(appServer, serverPublicKey string) (bool, error) {
	described, err := describedBuild(appServer, serverPublicKey)
	if err != nil {
		return false, fmt.Errorf("asking the app server what the release is: %w", err)
	}
	if described.Version == BuildVersion {
		return false, nil
	}
	self, err := host.SelfPath()
	if err != nil {
		return false, fmt.Errorf("finding the file this is running: %w", err)
	}

	// The build comes from the app server this Device updates from, by its
	// platform's file name. The hash, which is what is trusted, is the signed
	// manifest's.
	name, ok := buildFiles[runtime.GOOS+"-"+runtime.GOARCH]
	if !ok {
		return false, errors.New("no build is made for this platform")
	}
	temporary := self + ".new"
	if err := download(appServer+"/api/daemon/downloads/"+name, temporary, described.SHA256); err != nil {
		os.Remove(temporary)
		return false, fmt.Errorf("downloading the new build: %w", err)
	}
	if err := swapBinary(self, temporary); err != nil {
		os.Remove(temporary)
		return false, err
	}
	audit.System("Updated to " + described.Version + ".")
	return true, nil
}

// swapBinary puts the downloaded build where the running one was.
func swapBinary(self, temporary string) error {
	old := self + ".old"
	os.Remove(old)
	standDownChildren()

	// Three tries, a moment apart: a session that started a copy of this between
	// the stand-down and now is rare but real, and a lock is not distinguishable
	// from a permission problem by its error alone.
	var moved error
	for attempt := 0; attempt < 3; attempt++ {
		if moved = os.Rename(self, old); moved == nil {
			break
		}
		audit.System("Error: Update waiting: the program file is locked.")
		standDownChildren()
		time.Sleep(time.Second)
	}
	if moved != nil {
		return fmt.Errorf("moving the running file aside: %w", moved)
	}
	if err := os.Rename(temporary, self); err != nil {
		os.Rename(old, self)
		return fmt.Errorf("putting the new build in place: %w", err)
	}
	return nil
}

// describedBuild refuses any manifest it cannot show to be genuine.
func describedBuild(appServer, serverPublicKey string) (build, error) {
	var none build
	body, err := fetch(appServer + "/api/daemon/downloads/manifest.json")
	if err != nil {
		return none, err
	}
	signature, err := fetch(appServer + "/api/daemon/downloads/manifest.sig")
	if err != nil {
		return none, fmt.Errorf("%w: %v", errUnsigned, err)
	}
	// Verified before it is parsed, and on the bytes themselves rather than on a
	// re-encoding of them: everything after this acts on what the manifest says,
	// so whether it is ours is settled first.
	if err := verifyManifest(serverPublicKey, body, signature); err != nil {
		return none, err
	}

	var described manifest
	if err := json.Unmarshal(body, &described); err != nil {
		return none, err
	}
	wanted, ok := described.Builds[runtime.GOOS+"-"+runtime.GOARCH]
	if !ok {
		return none, errors.New("the manifest names no build for this platform")
	}
	wanted.Version = described.Version
	return wanted, nil
}

// errUnsigned is what a manifest that cannot be shown to be ours gets.
var errUnsigned = errors.New("that manifest is not signed by the server key")

// verifyManifest checks the signature covering the manifest's exact bytes,
// with the key of the app server this Device joined.
func verifyManifest(serverPublicKey string, body, signature []byte) error {
	if serverPublicKey == "" {
		return fmt.Errorf("%w: this Device holds no server key", errUnsigned)
	}
	key, err := base64.StdEncoding.DecodeString(serverPublicKey)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: the server key this Device holds is unreadable", errUnsigned)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(signature)))
	if err != nil {
		return fmt.Errorf("%w: the signature is not base64", errUnsigned)
	}
	if !ed25519.Verify(key, body, raw) {
		return errUnsigned
	}
	return nil
}

// A manifest is small; a binary is megabytes on whatever line this Device
// has. Either one that stalls ends, and the next connect tries again.
var (
	manifestClient = &http.Client{Timeout: 30 * time.Second, Transport: ws.AnyCertificateTransport}
	binaryClient   = &http.Client{Timeout: 10 * time.Minute, Transport: ws.AnyCertificateTransport}
)

func fetch(url string) ([]byte, error) {
	response, err := manifestClient.Get(url)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, errors.New(response.Status)
	}
	return io.ReadAll(io.LimitReader(response.Body, 64<<20))
}

// download writes beside the running file, so the swap is a rename on one
// volume, and hashes the bytes as they arrive rather than holding a whole
// binary -- eight megabytes and growing -- in memory to do it.
func download(url, path, want string) error {
	response, err := binaryClient.Get(url)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return errors.New(response.Status)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	digest := sha256.New()
	if _, err := io.Copy(io.MultiWriter(file, digest), response.Body); err != nil {
		file.Close()
		os.Remove(path)
		return err
	}
	if err := file.Close(); err != nil {
		os.Remove(path)
		return err
	}
	if got := hex.EncodeToString(digest.Sum(nil)); !strings.EqualFold(got, want) {
		os.Remove(path)
		return errors.New("the download is not the build the manifest named")
	}
	return nil
}
