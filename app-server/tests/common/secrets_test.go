package common_test

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
)

// The server key is made once and read back after: a new key at every start
// would open nothing sealed before it, and be one no Device that joined takes
// updates from.
func TestServerKey(t *testing.T) {
	dir := t.TempDir()
	seal, server, err := common.ServerKeyIn(dir)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "server.key")
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := base64.RawURLEncoding.DecodeString(string(raw))
	if err != nil || len(secret) != 32 {
		t.Fatalf("%q is not 32 bytes of base64url: %v", raw, err)
	}
	if info, _ := os.Stat(file); runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", info.Mode().Perm())
	}
	// Two keys, neither of them the file's bytes nor each other.
	if len(seal) != 32 || string(seal) == string(secret) || string(seal) == string(server.Bytes()) || string(server.Bytes()) == string(secret) {
		t.Fatal("the keys are not derived apart")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("%d files in the data folder", len(entries))
	}

	// A later start reads the same one, so what was sealed still opens.
	sealed, err := common.Seal(seal, "a client secret")
	if err != nil {
		t.Fatal(err)
	}
	againSeal, againServer, err := common.ServerKeyIn(dir)
	if err != nil || string(againSeal) != string(seal) || !againServer.Equal(server) {
		t.Fatalf("a second start made new keys: %v", err)
	}
	if plain, err := common.Unseal(againSeal, sealed); err != nil || plain != "a client secret" {
		t.Fatalf("%q, %v", plain, err)
	}

	// A line after it, as an editor leaves, is still the key.
	if err := os.WriteFile(file, append(raw, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if againSeal, _, err := common.ServerKeyIn(dir); err != nil || string(againSeal) != string(seal) {
		t.Fatalf("with a newline: %v", err)
	}

	// Anything else is refused and left alone, never replaced.
	for _, bad := range []string{"", "short", "not base64 at all, not one bit of it, no"} {
		if err := os.WriteFile(file, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := common.ServerKeyIn(dir); err == nil {
			t.Errorf("%q was taken", bad)
		}
		if got, _ := os.ReadFile(file); string(got) != bad {
			t.Errorf("%q was replaced with %q", bad, got)
		}
	}
}
