//go:build linux

package window

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"bytes"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wayland"
)

// A Device running as a service has no terminal to ask in, so a command that
// waits for somebody at the computer, or a connection waiting to be let in, is
// asked in the window of whoever is signed in on the seat (presence_linux.go).
// Where no window is linked -- no GTK, no display it could open -- it is asked
// on their desktop instead: a zenity question, shown as them, that runs out
// with the question's own wait. Its buttons are the answers the question
// offers: Deny, the second as OK, and a third, where there is one, as an extra
// button. They are answers from that account. The wait running out and no
// zenity are no answer, and nobody signed in is said as itself; each refuses.
func askDesktop(q wire.Question, wait time.Duration, gone <-chan struct{}) (wire.Choice, string) {
	text := Asking(q)
	if q.Command != "" {
		text += "\n\n" + q.Command
	}
	second, third := CardAnswer(q, 1), CardAnswer(q, 2)
	buttons := []string{"--ok-label=" + second.Label(), "--cancel-label=" + wire.ChoiceDeny.Label()}
	if third != wire.ChoiceNone {
		buttons = append(buttons, "--extra-button="+third.Label())
	}
	cmd, by, err := desktopQuestion(text, wait, buttons...)
	if errors.Is(err, host.ErrNobodyOnSeat) {
		return wire.ChoiceNobody, ""
	}
	if err != nil {
		return wire.ChoiceNone, ""
	}
	// An extra button answers as Deny does, and says its own label.
	var said bytes.Buffer
	cmd.Stdout = &said
	if cmd.Start() != nil {
		return wire.ChoiceNone, ""
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err = <-done:
	case <-gone:
		// Whoever asked has gone: the question is put away.
		cmd.Process.Signal(syscall.SIGTERM)
		<-done
		return wire.ChoiceNone, ""
	}
	var exit *exec.ExitError
	switch {
	case err == nil && second != wire.ChoiceNone:
		return second, by
	case errors.As(err, &exit) && exit.ExitCode() == 1 && third != wire.ChoiceNone && strings.TrimSpace(said.String()) == third.Label():
		return third, by
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		return wire.ChoiceDeny, by
	}
	// 5 is zenity running out of time; anything else never reached anybody.
	return wire.ChoiceNone, ""
}

// desktopQuestion is the zenity question for the person on the seat, with
// these buttons, and the account that is. The computer's Device runs as root
// with no session of its own, so it is run as them, on their display and their
// session bus; a Device a person runs in their own session asks in it
// directly.
func desktopQuestion(text string, wait time.Duration, buttons ...string) (*exec.Cmd, string, error) {
	if _, err := exec.LookPath("zenity"); err != nil {
		return nil, "", errors.New("no zenity")
	}
	args := append([]string{"--question", "--title=" + "ViewScale", "--no-markup", "--width=460"}, buttons...)
	args = append(args, "--timeout="+strconv.Itoa(max(1, int(wait/time.Second))), "--text="+text)
	if !theUI.role.Outside() {
		wayland.EnsureSessionEnv()
		return exec.Command("zenity", args...), os.Getenv("USER"), nil
	}
	return host.SeatCommand(host.SeatBus|host.SeatDisplay, "zenity", args...)
}
