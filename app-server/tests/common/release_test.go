package common_test

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
)

// The server key is made once and read back after: a new key at every start
// would be one no Device that joined takes updates from.
func TestServerKeyIsKept(t *testing.T) {
	dir := t.TempDir()
	made, err := common.ServerKeyIn(dir)
	if err != nil {
		t.Fatal(err)
	}
	again, err := common.ServerKeyIn(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !made.Equal(again) {
		t.Fatal("a second start made a new server key")
	}
	if info, err := os.Stat(filepath.Join(dir, "server.key")); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("server.key: %v %v", info, err)
	}
	// One that does not read is refused, not replaced.
	os.WriteFile(filepath.Join(dir, "server.key"), []byte("not a key"), 0o600)
	if _, err := common.ServerKeyIn(dir); err == nil {
		t.Fatal("an unreadable server.key was taken")
	}
}

// The manifest names the builds that are there, by file name and hash, and
// the signature over its exact bytes verifies with the key's public half.
func TestWriteRelease(t *testing.T) {
	key, err := common.ServerKeyIn(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	downloads, out := t.TempDir(), t.TempDir()
	if n, err := common.WriteRelease(downloads, out, "1.2.3", key); err != nil || n != 0 {
		t.Fatalf("no builds: %d %v", n, err)
	}
	if _, err := os.Stat(filepath.Join(out, "manifest.json")); !os.IsNotExist(err) {
		t.Fatal("a manifest was written with no builds")
	}
	os.WriteFile(filepath.Join(downloads, "vsmachine-linux-amd64"), []byte("linux"), 0o755)
	os.WriteFile(filepath.Join(downloads, "vsmachine-windows-arm64.exe"), []byte("windows"), 0o755)
	if n, err := common.WriteRelease(downloads, out, "1.2.3", key); err != nil || n != 2 {
		t.Fatalf("two builds: %d %v", n, err)
	}
	body, _ := os.ReadFile(filepath.Join(out, "manifest.json"))
	sig, _ := os.ReadFile(filepath.Join(out, "manifest.sig"))
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sig)))
	if err != nil {
		t.Fatal(err)
	}
	pub, _ := os.ReadFile(filepath.Join(out, "server.pub"))
	if strings.TrimSpace(string(pub)) != common.ServerPublic(key) {
		t.Fatalf("server.pub %q", pub)
	}
	public, _ := base64.StdEncoding.DecodeString(common.ServerPublic(key))
	if !ed25519.Verify(public, body, raw) {
		t.Fatal("manifest.sig does not verify with the server key")
	}
	var m struct {
		Version string
		Builds  map[string]struct{ URL, SHA256 string }
	}
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatal(err)
	}
	linux := m.Builds["linux-amd64"]
	sum := sha256.Sum256([]byte("linux"))
	if m.Version != "1.2.3" || len(m.Builds) != 2 || linux.URL != "vsmachine-linux-amd64" || linux.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("manifest %+v", m)
	}
}
