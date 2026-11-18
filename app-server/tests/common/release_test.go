package common_test

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
)

// The manifest names the builds that are there, by platform and hash, and
// the signature over its exact bytes verifies with the key's public half.
func TestMakeRelease(t *testing.T) {
	_, key, err := common.ServerKeyIn(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	downloads := t.TempDir()
	if files, err := common.MakeRelease(downloads, "1.2.3", key); err != nil || files != nil {
		t.Fatalf("no builds: %v %v", files, err)
	}
	os.WriteFile(filepath.Join(downloads, "vsmachine-linux-amd64"), []byte("linux"), 0o755)
	os.WriteFile(filepath.Join(downloads, "vsmachine-windows-arm64.exe"), []byte("windows"), 0o755)
	files, err := common.MakeRelease(downloads, "1.2.3", key)
	if err != nil || len(files) != 3 {
		t.Fatalf("two builds: %v %v", files, err)
	}
	// Nothing is written: the downloads folder holds the builds alone.
	if entries, _ := os.ReadDir(downloads); len(entries) != 2 {
		t.Fatalf("%d files in the downloads folder", len(entries))
	}
	body := files["manifest.json"]
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(files["manifest.sig"])))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(files["server_public_key.pub"])) != common.ServerPublicKey(key) {
		t.Fatalf("server_public_key.pub %q", files["server_public_key.pub"])
	}
	public, _ := base64.StdEncoding.DecodeString(common.ServerPublicKey(key))
	if !ed25519.Verify(public, body, raw) {
		t.Fatal("manifest.sig does not verify with the server key")
	}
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
}
