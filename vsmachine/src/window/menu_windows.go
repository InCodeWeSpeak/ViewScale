package window

import (
	"unsafe"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/policy"
)

// ---- one menu ---- There were two, in two files, drawn from two copies of the
// same list: one in a person's own session where this process holds the
// connection, one on an install for the whole computer where it does not.

type trayHost interface {
	// switches is what the file holds, and change writes it back.
	switches() policy.File
	change(func(*policy.File))
	// mayChange is whether the person in this session is allowed to work it.
	mayChange() bool
	// chatReady is whether there is a link behind the chat window.
	chatReady() bool
	// canEnd is a temporary session, which is the only thing that ends by a
	// button.
	canEnd() bool
	end()
	openChat()
	openLog()
}

const (
	idPolicyUpdates = 100 + iota
	idGetPolicy
	idChatOpen
	idAuditLog
	idEndSession
)

var procSetMenuDefaultItem = user32.NewProc("SetMenuDefaultItem")

func trayMenu(h trayHost) menu {
	held := h.switches()
	mine := h.mayChange()
	m := newMenu()

	// Two lines that are not items: the installation, in bold, and who is connected,
	// so two installs' icons can be told apart without waiting on a tooltip.
	m.item(0, "ViewScale", false, false)
	m.item(0, trayState(TheChatWindow.chat.present()), false, false)
	procSetMenuDefaultItem.Call(m.handle, 0, 1) // by position
	m.separator()

	// The Policy is the app server's; this Device only decides when it takes a new
	// one. Get Policy is for updates off, and checked while it waits.
	m.item(idPolicyUpdates, "Policy updates", held.AcceptsUpdates, mine)
	m.item(idGetPolicy, "Get Policy", held.GetPolicy, mine && !held.AcceptsUpdates)
	m.separator()

	// Chat is not an administrator's.
	m.item(idChatOpen, "Chat…", false, h.chatReady())
	m.item(idAuditLog, "Local audit log", false, mine)

	// Only a temporary session ends by a button, so only it has one.
	if h.canEnd() {
		m.separator()
		m.item(idEndSession, "End session", false, true)
	}
	return m
}

// trayCommand answers a choice.
func trayCommand(h trayHost, id uintptr) {
	switch id {
	case 0:
		return
	case idChatOpen:
		h.openChat()
		return
	case idEndSession:
		if h.canEnd() {
			h.end()
		}
		return
	}
	// Everything past here changes what this device allows, so it is refused
	// where the menu greys it.
	if !h.mayChange() {
		return
	}
	switch id {
	case idPolicyUpdates:
		h.change(func(f *policy.File) { f.AcceptsUpdates = !f.AcceptsUpdates })
	case idGetPolicy:
		h.change(func(f *policy.File) { f.GetPolicy = true })
	case idAuditLog:
		h.openLog()
	}
}

// openLogFile opens the Device's own log wherever its directory is.
func openLogFile(dir string) {
	procShellExecuteW.Call(0, uintptr(unsafe.Pointer(utf16("open"))),
		uintptr(unsafe.Pointer(utf16(host.Store{Dir: dir}.Path("audit.log")))), 0, 0, 1)
}
