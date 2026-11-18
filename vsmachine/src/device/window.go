package device

import (
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/bridge"
)

// WindowChat is this Device as its chat window reaches it, in this process or
// across a copy's chat link.
func (d *Daemon) WindowChat() bridge.Chat { return windowChat{d} }

type windowChat struct{ d *Daemon }

func (w windowChat) SaidHere(text string)              { w.d.talk.Here(text) }
func (w windowChat) Drain(id int) []wire.ChatMessage { return w.d.chatLog.Drain(id) }
func (w windowChat) Subscribe() int                    { return w.d.chatLog.Subscribe() }
func (w windowChat) Unsubscribe(id int)                { w.d.chatLog.Unsubscribe(id) }
func (w windowChat) People() []wire.PresentOn        { return w.d.onDevice() }
func (w windowChat) Allowed() bool                     { return w.d.AnyApproved() }
func (w windowChat) StopAllowing()                     { w.d.StopAllowing() }
func (w windowChat) SessionNow() bool                  { return w.d.isSession() }
func (w windowChat) EndSession()                       { w.d.endElevatedSession() }
