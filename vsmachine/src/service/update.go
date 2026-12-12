package service

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/ws"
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
// /api/daemon/downloads, the same table as the app server's common.Builds: the
// app server names a build by its hash alone.
var buildFiles = map[string]string{
	"linux-amd64":   "vsmachine-linux-amd64",
	"linux-arm64":   "vsmachine-linux-arm64",
	"windows-amd64": "vsmachine-windows-amd64.exe",
	"windows-arm64": "vsmachine-windows-arm64.exe",
}

// UpdateTo brings this build to version, the release the app server said it
// runs on the Device's sealed socket, with sum, the SHA-256 of this
// platform's build of it. It answers true once the new build is in place of
// this one, for the process to end and run it. The socket proves the app
// server, so the hash is all that is trusted: the file is downloaded over a
// certificate nobody checks and taken only if it has that hash.
func UpdateTo(appServer, version, sum string) bool {
	if version == "" || version == BuildVersion {
		return false
	}
	err := updateOnce(appServer, version, sum)
	if err == nil {
		updateFailed = ""
		return true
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

// updateOnce takes the build with hash sum.
func updateOnce(appServer, version, sum string) error {
	if len(sum) != 64 {
		return errors.New("the app server named no build for this platform")
	}
	self, err := host.SelfPath()
	if err != nil {
		return fmt.Errorf("finding the file this is running: %w", err)
	}
	name, ok := buildFiles[runtime.GOOS+"-"+runtime.GOARCH]
	if !ok {
		return errors.New("no build is made for this platform")
	}
	temporary := self + ".new"
	if err := download(appServer+"/api/daemon/downloads/"+name, temporary, sum); err != nil {
		os.Remove(temporary)
		return fmt.Errorf("downloading the new build: %w", err)
	}
	if err := swapBinary(self, temporary); err != nil {
		os.Remove(temporary)
		return err
	}
	audit.System("Updated to " + version + ".")
	return nil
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

// A binary is megabytes on whatever line this Device has. A download that
// stalls ends, and the next connect tries again.
var binaryClient = &http.Client{Timeout: 10 * time.Minute, Transport: ws.AnyCertificateTransport}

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
		return errors.New("the download is not the build the app server named")
	}
	return nil
}
