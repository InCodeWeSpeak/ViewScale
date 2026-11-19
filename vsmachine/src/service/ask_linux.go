package service

import (
	"bufio"
	"fmt"
	"os/exec"
	"strings"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/window"
)

// switched is an install that set the computer up for console access, which
// takes effect at the next boot.
var switched bool

// AskConsole is the question an install asks at a terminal on a desktop when
// it was not told: whether to set the computer up for console access. It is
// asked here, not by the join script, because the script may be running
// under sudo, where only a process that takes the terminal can read it.
// asked is false where nothing was asked.
func AskConsole() (yes, asked bool) {
	if !window.Interactive() || !host.HasDesktop() || !host.HasX11() {
		return true, false
	}
	a := answer("Allow remote access to this computer (switches to Xorg, needs a reboot)? [Y/n] ")
	return a != "n" && a != "no", true
}

// OfferReboot asks, after an install that set up console access, whether to
// reboot now to finish.
func OfferReboot() {
	if !switched || !window.Interactive() {
		return
	}
	if a := answer("Reboot now to finish? [y/N] "); a == "y" || a == "yes" {
		exec.Command("systemctl", "reboot").Run()
	}
}

func answer(question string) string {
	t := host.Terminal()
	if t == nil {
		return ""
	}
	fmt.Print(question)
	line, err := bufio.NewReader(t).ReadString('\n')
	if err != nil {
		fmt.Println()
		return ""
	}
	return strings.ToLower(strings.TrimSpace(line))
}
