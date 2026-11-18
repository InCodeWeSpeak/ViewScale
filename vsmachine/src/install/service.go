package install

import (
	"io"
	"os"
	"path/filepath"
)

// What each platform answers for the ways this runs: install(console)
// registers it to start again, as the computer's service, which needs an
// administrator and runs as SYSTEM; uninstall() removes that registration;
// RunAsService(work) is true when the platform's service manager started this
// process and is now running work, and false when nobody did and the caller
// should run in the foreground; restart() is what the updater calls once it
// has swapped the binary.

// BuildVersion is what this copy was built as, as main has it.
var BuildVersion = "dev"

// copyBinary puts this program where a system install keeps it, beside the
// file and then over it, so a half-written copy is never the one that runs.
func copyBinary(from, to string) error {
	if from == to {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	temporary := to + ".new"
	out, err := os.OpenFile(temporary, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Rename(temporary, to)
}
