package common_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
)

// The manifest names the builds that are there, by platform and hash, and
// ReleaseBuilds holds the same hashes, which each Device is told.
func TestMakeRelease(t *testing.T) {
	downloads := t.TempDir()
	if files, err := common.MakeRelease(downloads, "1.2.3"); err != nil || files != nil {
		t.Fatalf("no builds: %v %v", files, err)
	}
	os.WriteFile(filepath.Join(downloads, "vsmachine-linux-amd64"), []byte("linux"), 0o755)
	os.WriteFile(filepath.Join(downloads, "vsmachine-windows-arm64.exe"), []byte("windows"), 0o755)
	files, err := common.MakeRelease(downloads, "1.2.3")
	if err != nil || len(files) != 1 {
		t.Fatalf("two builds: %v %v", files, err)
	}
	// Nothing is written: the downloads folder holds the builds alone.
	if entries, _ := os.ReadDir(downloads); len(entries) != 2 {
		t.Fatalf("%d files in the downloads folder", len(entries))
	}
	body := files["manifest.json"]
	var m struct {
		Version string
		Builds  map[string]map[string]string
	}
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatal(err)
	}
	linux := m.Builds["linux-amd64"]
	sum := sha256.Sum256([]byte("linux"))
	if m.Version != "1.2.3" || len(m.Builds) != 2 || len(linux) != 1 || linux["sha256"] != hex.EncodeToString(sum[:]) {
		t.Fatalf("manifest %s", body)
	}
	if common.ReleaseBuilds["linux-amd64"] != hex.EncodeToString(sum[:]) {
		t.Fatalf("ReleaseBuilds %v", common.ReleaseBuilds)
	}
}
