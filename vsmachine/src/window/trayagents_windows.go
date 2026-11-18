package window

import (
	"context"
	"strconv"
	"sync"
	"unsafe"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/audit"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/bridge"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/host"
	"golang.org/x/sys/windows"
)

// ---- a tray in every session somebody is signed in to ---- The console helper
// draws one, and for a long time that was the only one there was: the service
// follows the physical console and nothing else, because what an Operator
// watches is the device's own screen rather than whichever session happens to
// be active.

type trayCrew struct {
	mu    sync.Mutex
	drawn map[uint32]windows.Handle
}

var trays = trayCrew{drawn: map[uint32]windows.Handle{}}

// FollowTrays is called wherever the helper is followed: at start, and on
// every logon, logoff and remote connect the service is told about. A tray
// dials link and says secret, the helper's (bridge.Helper.TrayLink).
func FollowTrays(link, secret string) { trays.follow(link, secret) }

func (c *trayCrew) follow(link, secret string) {
	// An elevated session is the one session's, not everybody's.
	if host.ElevatedInstall.Load() {
		return
	}
	self, err := host.SelfPath()
	if err != nil {
		return
	}
	console := windows.WTSGetActiveConsoleSessionId()
	for _, session := range activeSessions() {
		// The console's own helper draws that one.
		if session == console {
			continue
		}
		c.mu.Lock()
		_, already := c.drawn[session]
		c.mu.Unlock()
		if already {
			continue
		}
		// Default, always.
		line := `"` + self + `" tray`
		if link != "" {
			line += " --link " + link
		}
		process, err := host.LaunchAsSystemIn(session, `winsta0\default`, line, secret)
		if err != nil {
			continue
		}
		c.mu.Lock()
		c.drawn[session] = process
		c.mu.Unlock()
		go c.watch(session, process)
	}
}

// watch lets go of a copy that ended with its session.
func (c *trayCrew) watch(session uint32, process windows.Handle) {
	windows.WaitForSingleObject(process, windows.INFINITE)
	c.mu.Lock()
	if c.drawn[session] == process {
		delete(c.drawn, session)
	}
	c.mu.Unlock()
	windows.CloseHandle(process)
}

// DropTrays ends them all, which is what stopping the service does.
func DropTrays() {
	trays.mu.Lock()
	held := trays.drawn
	trays.drawn = map[uint32]windows.Handle{}
	trays.mu.Unlock()
	for _, process := range held {
		windows.TerminateProcess(process, 0)
		windows.CloseHandle(process)
	}
}

// activeSessions is every session with somebody signed in to it, the console
// included; the caller decides what to do about that one.
func activeSessions() []uint32 {
	var first *windows.WTS_SESSION_INFO
	var count uint32
	if err := windows.WTSEnumerateSessions(0, 0, 1, &first, &count); err != nil {
		return nil
	}
	defer windows.WTSFreeMemory(uintptr(unsafe.Pointer(first)))

	found := make([]uint32, 0, count)
	sessions := unsafe.Slice(first, count)
	for _, session := range sessions {
		if session.State != windows.WTSActive {
			continue
		}
		// Signed in, rather than sitting at a sign-in screen: the token is what says
		// the difference, the same test the console regime is decided by.
		var token windows.Token
		if windows.WTSQueryUserToken(session.SessionID, &token) != nil {
			continue
		}
		token.Close()
		found = append(found, session.SessionID)
	}
	return found
}

// RunTrayOnly is the copy those launches run: a tray, and the window behind
// one of its items, which the questions put to this session come up in too.
func RunTrayOnly(address string) {
	ctx, end := context.WithCancel(context.Background())
	defer end()
	audit.Use(audit.Open(host.SystemDir(), nil))
	secret := ""
	if address != "" {
		secret = bridge.LaunchSecret()
	}
	if secret != "" {
		var here uint32
		windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &here)
		said := " " + strconv.Itoa(int(here))
		ChatDraws = true
		if chat, err := bridge.Dial(address, secret, bridge.RoleChat); err == nil {
			bridge.ChatUp = chat
			go WatchChat(ctx)
		} else {
			audit.System("Error: Chat window not started.")
		}
		// Asked here as readily as in the console session.
		if approve, err := bridge.Dial(address, secret, bridge.RoleApprove+said); err == nil {
			go AnswerApprove(approve)
		} else {
			audit.System("Error: Approval prompt not started.")
		}
	}
	WatchSystemTray()
}
