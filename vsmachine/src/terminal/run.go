package terminal

// ---- a command run for an agent ----
// terminal.run is terminal.type and terminal.read in one: the command is typed
// into the same shared shell, between two lines it prints, and the answer is
// what came between them and the exit code. It is no session of its own: a
// person watching sees it typed and run, as they would see terminal.type.

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/audit"
	"github.com/Kevin-Duarte/viewscale-cloud/vsmachine/src/wire"
)

// runWait is how long a run waits for its command to end: under the app
// server's wait for any one ask. A command still running is left running.
const runWait = 20 * time.Second

// runKept is the most of a run's output held while it runs, from its end.
const runKept = 1 << 20

// Run is an agent running cmd in a Terminal, as Type types into it: this
// Device's, starting it if none runs, or an SSH Jump Device's login. It
// answers once cmd ends, or after runWait with what it printed so far.
func (t *Terminal) Run(who string, r *wire.JumpDevice, p wire.TerminalRunParams) (any, error) {
	cmd := strings.TrimSpace(p.Command)
	if cmd == "" {
		return nil, wire.RefusedBy(wire.Required("no_command", "command"))
	}
	if len(cmd) > typeMost {
		return nil, wire.RefusedBy(wire.Exceeds("too_long", "command", wire.Size(typeMost)))
	}
	h, err := t.terminalOf(r)
	if err != nil {
		return nil, err
	}
	if r == nil {
		if err := h.Ensure(Shell()); err != nil {
			return nil, wire.RefusedBy(err)
		}
	}
	nonce := newNonce()
	end := endMarker(nonce)
	var (
		mu   sync.Mutex
		raw  []byte
		done = make(chan struct{})
		once sync.Once
	)
	untap := h.Tap(func(b []byte) {
		mu.Lock()
		defer mu.Unlock()
		raw = append(raw, b...)
		if over := len(raw) - runKept; over > 0 {
			raw = append(raw[:0], raw[over:]...)
		}
		// The end line is short: look for it only where b could finish it.
		from := max(0, len(raw)-len(b)-64)
		if end.Match(raw[from:]) {
			once.Do(func() { close(done) })
		}
	})
	defer untap()
	if err := h.Write([]byte(Wrap(cmd, nonce, r == nil && runtime.GOOS == "windows") + "\r")); err != nil {
		return nil, wire.RefusedBy(err)
	}
	shown := audit.OneLine(cmd, 300)
	audit.Line(who, onJumpDevice(r)+"Ran: "+shown)
	if r == nil {
		t.chat.Note(wire.ChatMessage{Text: "Ran: " + shown, Outcome: "ok", Command: cmd})
	}
	timer := time.NewTimer(runWait)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}
	mu.Lock()
	output, code, ended := Ran(string(raw), nonce)
	mu.Unlock()
	if over := len(output) - readMost; over > 0 {
		output = output[over:]
	}
	result := wire.TerminalRunResult{Output: output}
	if ended {
		result.ExitCode = &code
	} else {
		result.Running = true
	}
	return result, nil
}

func newNonce() string {
	b := make([]byte, 4)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// Wrap is cmd as typed: a line printed before it and one after it with its
// exit code, each spelled so the command as echoed never shows either.
func Wrap(cmd, nonce string, powershell bool) string {
	if powershell {
		return fmt.Sprintf(`Write-Host ('VS{0}S' -f '%[1]s'); $global:LASTEXITCODE=0; %[2]s; $vsRun=if($?){0}elseif($LASTEXITCODE){$LASTEXITCODE}else{1}; Write-Host ('VS{0}E{1}' -f '%[1]s',$vsRun)`, nonce, cmd)
	}
	// A command sent to the background ends in &, which takes no ; after it.
	sep := "; "
	if strings.HasSuffix(cmd, "&") && !strings.HasSuffix(cmd, "&&") {
		sep = " "
	}
	return fmt.Sprintf(`printf 'VS%%sS\n' %[1]s; %[2]s%[3]sprintf 'VS%%sE%%d\n' %[1]s $?`, nonce, cmd, sep)
}

func endMarker(nonce string) *regexp.Regexp {
	return regexp.MustCompile(`VS` + nonce + `E-?[0-9]+\r?\n`)
}

// Ran reads a run's output from what the shell printed while it ran: the
// lines between the two Wrap prints, and the exit code the second one says.
// ended is false while the second has not come; output is then everything
// after the first.
func Ran(raw, nonce string) (output string, code int, ended bool) {
	text := Plain(raw)
	if at := strings.Index(text, "VS"+nonce+"S"); at >= 0 {
		text = text[at:]
		if nl := strings.IndexByte(text, '\n'); nl >= 0 {
			text = text[nl+1:]
		} else {
			text = ""
		}
	}
	m := regexp.MustCompile(`VS` + nonce + `E(-?[0-9]+)`).FindStringSubmatchIndex(text)
	if m == nil {
		return strings.TrimRight(text, "\n"), 0, false
	}
	code, _ = strconv.Atoi(text[m[2]:m[3]])
	return strings.TrimRight(text[:m[0]], "\n"), code, true
}
