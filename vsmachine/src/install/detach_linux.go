//go:build linux

package install

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/bridge"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/role"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/window"
)

// ---- a temporary session let go of its terminal ---- A session started from
// a terminal on a desktop is its window, so closing the terminal must not end
// it. A process cannot leave the terminal's session itself -- it leads the
// terminal's process group, and the shell waits on it -- so once consent is
// given and the Device joined, the session is handed to a copy of this
// program started in a session of its own, with no terminal: the Device's
// identity goes to it on its standard input, as an elevated copy's goes in a
// file (elevate.go), and it says on a pipe of its own when its window is up.
// Only then does the terminal print that it can be closed, and stop. Ctrl+C
// until then ends the session there; after it, the window's close box does.
// Where no window opens -- no GTK, a display it cannot open -- the copy goes
// before it has reached the app server, and the terminal is the session, as it was.

// HandToWindow hands the session to its own copy, and answers whether that
// copy took it.
func HandToWindow(r role.Role, held *host.Config, seed []byte) bool {
	if r.System || !bridge.HasDisplay() {
		return false
	}
	self, err := host.SelfPath()
	if err != nil {
		return false
	}
	handed := *held
	handed.DevicePrivateKey = ""
	raw, err := json.Marshal(AdoptData{Held: handed, DevicePrivateKey: wire.B64.EncodeToString(seed)})
	if err != nil {
		return false
	}
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		return false
	}
	defer null.Close()
	up, report, err := os.Pipe()
	if err != nil {
		return false
	}
	defer up.Close()
	cmd := exec.Command(self, "--detached")
	cmd.Stdin = bytes.NewReader(raw)
	cmd.Stdout, cmd.Stderr = null, null
	cmd.ExtraFiles = []*os.File{report}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = cmd.Start()
	// The copy holds the only end that writes now, so its going is the end of
	// the pipe.
	report.Close()
	if err != nil {
		return false
	}
	if n, _ := up.Read(make([]byte, 1)); n == 1 {
		fmt.Println("Running in its window. This terminal can be closed.")
		return true
	}
	cmd.Wait()
	return false
}

// RunDetached is the copy a session is handed to: its window first, and the
// terminal told, then the session as the terminal would have run it.
func RunDetached(serve Serve) int {
	// Nothing hangs up on a process with no terminal, but a hang-up sent by
	// hand does not end the session either: its window does.
	signal.Ignore(syscall.SIGHUP)
	raw, err := io.ReadAll(os.Stdin)
	if err != nil {
		return 1
	}
	handed, seed, err := ParseAdopt(raw)
	if err != nil {
		return 1
	}
	held := &handed.Held
	host.SetInstance(held.DeviceID)
	report := os.NewFile(3, "report")
	if report == nil || !window.TheChatWindow.Open(true) {
		return 1
	}
	// A terminal that went first, Ctrl+C, ended the session there.
	_, err = report.Write([]byte{1})
	report.Close()
	if err != nil {
		return 1
	}
	return serve(host.Store{Logs: host.SessionLogDir(held.DeviceID)}, held, seed, held.AppServer, false, "window-closed")
}
