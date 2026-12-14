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

// AskInstall is the first question an install asks at a terminal: whether
// to allow remote access to this computer at all. Nothing asked, as from a
// script or a service, is a yes: the command itself was the ask.
func AskInstall() bool {
	if !window.Interactive() {
		return true
	}
	a := answer("Allow remote access to this computer? [Y/n] ")
	return a != "n" && a != "no"
}

// AskConsole is the second question an install asks at a terminal on a
// desktop when it was not told: whether to set the computer up for console
// access, where that still needs a switch to Xorg and a reboot. Where no
// switch is needed it is set up without asking. It is asked here, not by the
// join script, because the script may be running under sudo, where only a
// process that takes the terminal can read it. asked is false where nothing
// was asked.
func AskConsole() (yes, asked bool) {
	if !window.Interactive() || !host.HasDesktop() || !xorgSwitchNeeded() {
		return true, false
	}
	a := answer("Allow console access? It switches to Xorg and reboots this computer. [Y/n] ")
	return a != "n" && a != "no", true
}

// OfferReboot reboots, after an install that set up console access at the
// person's yes, to finish it.
func OfferReboot() {
	if !switched || !window.Interactive() {
		return
	}
	fmt.Println("Rebooting to finish.")
	exec.Command("systemctl", "reboot").Run()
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
