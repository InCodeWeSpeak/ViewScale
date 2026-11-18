package common_test

import (
	"encoding/base64"
	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSealKey(t *testing.T) {
	dir := t.TempDir()
	key, err := common.SealKeyIn(dir)
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := base64.RawURLEncoding.DecodeString(key); err != nil || len(raw) != 32 {
		t.Fatalf("%q is not 32 bytes of base64url: %v", key, err)
	}
	file := filepath.Join(dir, "seal.key")
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", info.Mode().Perm())
	}

	// A later start reads the same one, so what was sealed still opens.
	sealed, err := common.Seal(key, "a client secret")
	if err != nil {
		t.Fatal(err)
	}
	again, err := common.SealKeyIn(dir)
	if err != nil || again != key {
		t.Fatalf("%q, %v, want %q", again, err, key)
	}
	if plain, err := common.Unseal(again, sealed); err != nil || plain != "a client secret" {
		t.Fatalf("%q, %v", plain, err)
	}

	// A line after it, as an editor leaves, is still the key.
	if err := os.WriteFile(file, []byte(key+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if again, err := common.SealKeyIn(dir); err != nil || again != key {
		t.Fatalf("%q, %v, want %q", again, err, key)
	}

	// Anything else is refused and left alone, never replaced.
	for _, bad := range []string{"", "short", "not base64 at all, not one bit of it, no"} {
		if err := os.WriteFile(file, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := common.SealKeyIn(dir); err == nil {
			t.Errorf("%q was taken", bad)
		}
		if got, _ := os.ReadFile(file); string(got) != bad {
			t.Errorf("%q was replaced with %q", bad, got)
		}
	}
}
