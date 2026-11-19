package window

import (
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/helper"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
)

// approvals is the window's end of the service's questions: each goes in the
// window's bar, and what was chosen goes back under its id. A connection that
// closes takes its questions with it.
type approvals struct{}

func (approvals) Ask(ask helper.ApproveAsk, answer func(wire.Choice)) {
	standing := theBar.Put(ask.ID, ask.Question, time.Duration(ask.WaitMS)*time.Millisecond)
	go func() { answer(theBar.Wait(standing, nil)) }()
}

func (approvals) Withdraw(id string) { theBar.Withdraw(id) }
func (approvals) WithdrawAll()       { theBar.withdrawAll() }
