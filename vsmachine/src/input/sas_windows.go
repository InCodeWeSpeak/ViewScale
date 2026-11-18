package input

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// Ctrl+Alt+Delete is the one sequence Windows keeps for itself: no program can
// press it, because the whole point of it is that nothing but Windows can be
// behind it.

const (
	sasKey   = `SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System`
	sasValue = "SoftwareSASGeneration"

	sasNone     = 0 // nothing may raise it
	sasServices = 1 // services may
	sasEase     = 2 // accessibility applications may
	sasBoth     = 3
)

func secureAttentionSetting() uint32 {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, sasKey, registry.QUERY_VALUE)
	if err != nil {
		return sasNone
	}
	defer key.Close()
	value, _, err := key.GetIntegerValue(sasValue)
	if err != nil {
		return sasNone
	}
	return uint32(value)
}

func secureAttentionAllowed() bool {
	held := secureAttentionSetting()
	return held == sasServices || held == sasBoth
}

// sendSAS raises the secure attention sequence.
func sendSAS() error {
	if !secureAttentionAllowed() {
		return wire.FeatureUnavailable("sas_off", "Ctrl+Alt+Delete",
			"SoftwareSASGeneration does not allow services; run 'vsmachine secure-attention on' as an administrator")
	}
	if err := scrSendSAS.Find(); err != nil {
		return wire.FeatureUnavailable(wire.CodeFailed, "Ctrl+Alt+Delete", "SendSAS not found")
	}
	scrSendSAS.Call(0)
	return nil
}

// RaiseSecureAttention takes Ctrl+Alt+Delete out of what goes to the helper
// and raises it here, in the service: the helper cannot. Down, up and the
// plain form all name the same sequence, so it is raised once a batch, which
// is what a person pressing it once means.
func RaiseSecureAttention(events []wire.InputEvent) ([]wire.InputEvent, error) {
	pass := make([]wire.InputEvent, 0, len(events))
	var raised error
	var asked bool
	for _, e := range events {
		if (e.Type == "key" || e.Type == "key_down" || e.Type == "key_up") && secureAttention(e.Key) {
			if !asked {
				asked, raised = true, sendSAS()
			}
			continue
		}
		pass = append(pass, e)
	}
	return pass, raised
}

// SecureAttentionCommand reads or writes that setting.
func SecureAttentionCommand(words []string) error {
	held := secureAttentionSetting()
	say := func() {
		fmt.Println("SoftwareSASGeneration is " + fmt.Sprint(held) +
			" — Ctrl+Alt+Delete from this service is " +
			map[bool]string{true: "allowed", false: "not allowed"}[secureAttentionAllowed()] + ".")
	}
	if len(words) == 0 {
		say()
		return nil
	}
	var want uint32
	switch strings.ToLower(words[0]) {
	case "on":
		// Kept alongside whatever accessibility tools were already allowed.
		want = sasServices
		if held == sasEase || held == sasBoth {
			want = sasBoth
		}
	case "off":
		want = sasNone
		if held == sasEase || held == sasBoth {
			want = sasEase
		}
	default:
		return errors.New("vsmachine secure-attention: say on or off")
	}
	key, _, err := registry.CreateKey(registry.LOCAL_MACHINE, sasKey, registry.SET_VALUE)
	if err != nil {
		return wire.Coded("needs_administrator", "Changing this needs an administrator: "+err.Error())
	}
	defer key.Close()
	if err := key.SetDWordValue(sasValue, want); err != nil {
		return wire.Coded("needs_administrator", "Changing this needs an administrator: "+err.Error())
	}
	held = want
	say()
	return nil
}
