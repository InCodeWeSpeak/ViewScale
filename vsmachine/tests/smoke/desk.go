package main

import (
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// What happens at a Windows VM's desk: in somebody's own session, as the
// person sitting there would do it. ssh lands in session 0, which reaches no
// desktop, so each step is a scheduled task run as that account in its
// interactive session, the way Windows starts a program for a person signed
// in. Nothing here goes through ViewScale: it is the computer's side of a
// check, a person pressing a button or a program started at the keyboard.

// deskDir is where the tasks' scripts and what they print are kept, writable
// by every account, since the tasks run as the person.
const deskDir = `C:\ProgramData\smoke-desk`

// deskPrelude makes deskDir, open to everybody.
const deskPrelude = `$ErrorActionPreference = 'Stop'
$d = '` + deskDir + `'
if (-not (Test-Path $d)) { New-Item -ItemType Directory -Force $d | Out-Null; icacls $d /grant '*S-1-1-0:(OI)(CI)F' /Q | Out-Null }
`

// psQuote is a PowerShell string literal.
func psQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// inSession runs a PowerShell script as account in that account's own
// session, waits for it up to wait, and answers what it printed. The account
// must be signed in: a task for a person who is not never starts.
func (v *vm) inSession(account, script string, wait time.Duration) (string, error) {
	name := "smoke-" + lower(8)
	body := base64.StdEncoding.EncodeToString([]byte("$ErrorActionPreference = 'Continue'\n" + script))
	out, err := v.powershell(deskPrelude + fmt.Sprintf(`
$n = %s
$ps = Join-Path $d "$n.ps1"; $out = Join-Path $d "$n.out"
[IO.File]::WriteAllText($ps, [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('%s')), [Text.Encoding]::UTF8)
$arg = "-NoProfile -NonInteractive -WindowStyle Hidden -ExecutionPolicy Bypass -Command ""& '$ps' *>&1 | Out-File -Encoding utf8 '$out'"""
$a = New-ScheduledTaskAction -Execute 'powershell.exe' -Argument $arg
$p = New-ScheduledTaskPrincipal -UserId %s -LogonType Interactive
$s = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -ExecutionTimeLimit (New-TimeSpan -Minutes 10)
Register-ScheduledTask -TaskName $n -Action $a -Principal $p -Settings $s -Force | Out-Null
Start-ScheduledTask -TaskName $n
$end = (Get-Date).AddSeconds(%d); $ran = $false
while ((Get-Date) -lt $end) {
  Start-Sleep -Milliseconds 300
  $state = (Get-ScheduledTask -TaskName $n).State
  if ($state -eq 'Running') { $ran = $true; continue }
  if ($ran -or (Test-Path $out)) { break }
}
$info = Get-ScheduledTaskInfo -TaskName $n
if ((Get-ScheduledTask -TaskName $n).State -eq 'Running') { Stop-ScheduledTask -TaskName $n }
Unregister-ScheduledTask -TaskName $n -Confirm:$false
Start-Sleep -Milliseconds 200
if (Test-Path $out) { Get-Content -Raw -Encoding utf8 $out }
"SMOKE_TASK $($info.LastTaskResult) $ran"
Remove-Item $ps, $out -ErrorAction SilentlyContinue
exit 0
`, psQuote(name), body, psQuote(account), int(wait.Seconds())))
	if err != nil {
		return out, err
	}
	at := strings.LastIndex(out, "SMOKE_TASK ")
	if at < 0 {
		return out, fmt.Errorf("the task as %s said nothing: %s", account, tail(out, 200))
	}
	said := strings.Fields(out[at+len("SMOKE_TASK "):])
	printed := strings.TrimSpace(strings.TrimPrefix(out[:at], "\ufeff"))
	if len(said) == 2 && said[1] != "True" && printed == "" {
		return "", fmt.Errorf("the task as %s did not run (%s): is %s signed in?", account, said[0], account)
	}
	return printed, nil
}

// startInSession starts a program as account in its own session and returns
// once it runs, leaving it running, with the task's name for endTask.
func (v *vm) startInSession(account, exe, args string) (string, error) {
	name := "smoke-run-" + lower(8)
	out, err := v.powershell(deskPrelude + fmt.Sprintf(`
$n = %s
$a = New-ScheduledTaskAction -Execute %s -Argument %s
$p = New-ScheduledTaskPrincipal -UserId %s -LogonType Interactive
$s = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -ExecutionTimeLimit ([TimeSpan]::Zero)
Register-ScheduledTask -TaskName $n -Action $a -Principal $p -Settings $s -Force | Out-Null
Start-ScheduledTask -TaskName $n
$end = (Get-Date).AddSeconds(20)
while ((Get-Date) -lt $end -and (Get-ScheduledTask -TaskName $n).State -ne 'Running') { Start-Sleep -Milliseconds 300 }
(Get-ScheduledTask -TaskName $n).State
`, psQuote(name), psQuote(exe), psQuote(args), psQuote(account)))
	if err != nil {
		return name, err
	}
	if strings.TrimSpace(out) != "Running" {
		return name, fmt.Errorf("%s did not start as %s: the task is %s", exe, account, strings.TrimSpace(out))
	}
	return name, nil
}

// endTask takes away a task startInSession made, stopping it if it runs.
func (v *vm) endTask(name string) {
	v.powershell(fmt.Sprintf(`Stop-ScheduledTask -TaskName %s -ErrorAction SilentlyContinue; Unregister-ScheduledTask -TaskName %s -Confirm:$false -ErrorAction SilentlyContinue`, psQuote(name), psQuote(name)))
}

// endTasks takes away every task the run left, stopping what still runs.
func (v *vm) endTasks() {
	v.powershell(`Get-ScheduledTask -TaskName 'smoke-*' -ErrorAction SilentlyContinue | ForEach-Object { Stop-ScheduledTask -TaskName $_.TaskName -ErrorAction SilentlyContinue; Unregister-ScheduledTask -TaskName $_.TaskName -Confirm:$false }`)
}

// deskType is the C# a desk script reads ViewScale's windows with: the
// buttons shown on its chat window, which is where the consent and every
// approval card are answered.
const deskType = `Add-Type -TypeDefinition @'
using System; using System.Text; using System.Collections.Generic; using System.Runtime.InteropServices;
public static class SmokeDesk {
  delegate bool Proc(IntPtr h, IntPtr l);
  [DllImport("user32.dll")] static extern bool EnumWindows(Proc f, IntPtr l);
  [DllImport("user32.dll")] static extern bool EnumChildWindows(IntPtr p, Proc f, IntPtr l);
  [DllImport("user32.dll", CharSet=CharSet.Unicode)] static extern int GetClassName(IntPtr h, StringBuilder s, int n);
  [DllImport("user32.dll", CharSet=CharSet.Unicode)] static extern int GetWindowText(IntPtr h, StringBuilder s, int n);
  [DllImport("user32.dll")] static extern bool IsWindowVisible(IntPtr h);
  [DllImport("user32.dll")] static extern IntPtr SendMessage(IntPtr h, uint m, IntPtr w, IntPtr l);
  [DllImport("user32.dll")] static extern IntPtr GetParent(IntPtr h);
  [DllImport("user32.dll")] static extern int GetDlgCtrlID(IntPtr h);
  static string Class(IntPtr h) { var s = new StringBuilder(256); GetClassName(h, s, 256); return s.ToString(); }
  static string Text(IntPtr h) { var s = new StringBuilder(512); GetWindowText(h, s, 512); return s.ToString(); }
  public static List<IntPtr> Buttons() {
    var found = new List<IntPtr>();
    EnumWindows((w, a) => {
      if (Class(w) == "ViewScaleChat" && IsWindowVisible(w))
        EnumChildWindows(w, (c, b) => { if (Class(c) == "Button" && IsWindowVisible(c)) found.Add(c); return true; }, IntPtr.Zero);
      return true;
    }, IntPtr.Zero);
    return found;
  }
  public static string Labels() { var l = new List<string>(); foreach (var b in Buttons()) l.Add(Text(b)); return string.Join("|", l); }
  public static bool Shown(string label) {
    foreach (var b in Buttons()) if (Text(b) == label) return true;
    return false;
  }
  public static bool Press(string label) {
    // The button's click as its window hears it: WM_COMMAND, BN_CLICKED.
    foreach (var b in Buttons()) if (Text(b) == label) { SendMessage(GetParent(b), 0x0111, (IntPtr)(GetDlgCtrlID(b) & 0xFFFF), b); return true; }
    return false;
  }
}
'@
`

// press waits up to wait for a button labelled label on a ViewScale window in
// account's session and presses it, as the person there would. It answers the
// buttons that were shown when none was.
func (v *vm) press(account, label string, wait time.Duration) error {
	out, err := v.inSession(account, deskType+fmt.Sprintf(`
$end = (Get-Date).AddSeconds(%d)
while ($true) {
  # A question takes no click for its first half second, so it is read first.
  if ([SmokeDesk]::Shown(%[2]s)) { Start-Sleep -Milliseconds 900; if ([SmokeDesk]::Press(%[2]s)) { 'PRESSED'; break } }
  if ((Get-Date) -gt $end) { 'SHOWN ' + [SmokeDesk]::Labels(); break }
  Start-Sleep -Milliseconds 250
}`, int(wait.Seconds()), psQuote(label)), wait+30*time.Second)
	if err != nil {
		return err
	}
	if strings.Contains(out, "PRESSED") {
		return nil
	}
	return fmt.Errorf("no %q button on a ViewScale window as %s within %v: shown %q", label, account, wait, strings.TrimPrefix(strings.TrimSpace(out), "SHOWN "))
}

// ---- who is signed in where ----

// winSession is one line of query user: the account, the session's id, and
// whether it is the console's or a remote one.
type winSession struct {
	user, name string
	id         int
	active     bool
}

var queryLine = regexp.MustCompile(`^\s*>?(\S+)\s+(\S+)?\s+(\d+)\s+(Active|Disc)\b`)

// sessions is who is signed in on a Windows VM.
func (v *vm) sessions() ([]winSession, error) {
	out, err := v.ssh("query user")
	// query user ends 1 when it lists nobody.
	if err != nil && !strings.Contains(err.Error(), "No User exists") && out == "" {
		return nil, err
	}
	var list []winSession
	for _, line := range strings.Split(out, "\n") {
		m := queryLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		id, _ := strconv.Atoi(m[3])
		list = append(list, winSession{user: strings.ToLower(m[1]), name: m[2], id: id, active: m[4] == "Active"})
	}
	return list, nil
}

// sessionOf is the session account is signed in to, waiting up to wait for one
// that is active.
func (v *vm) sessionOf(account string, wait time.Duration) (winSession, error) {
	return v.sessionWhere(account, "", wait)
}

// sessionWhere is sessionOf, for a session whose name starts with prefix:
// rdp-tcp for one over RDP, console for the console's.
func (v *vm) sessionWhere(account, prefix string, wait time.Duration) (winSession, error) {
	var last []winSession
	for deadline := time.Now().Add(wait); ; time.Sleep(time.Second) {
		list, err := v.sessions()
		if err == nil {
			last = list
			for _, s := range list {
				if s.user == strings.ToLower(account) && s.active && strings.HasPrefix(strings.ToLower(s.name), prefix) {
					return s, nil
				}
			}
		}
		if time.Now().After(deadline) {
			return winSession{}, fmt.Errorf("%s is not signed in within %v: %v", account, wait, last)
		}
	}
}

// desktopUp waits until explorer runs in a session: until then a session's
// screen is the sign-in animation.
func (v *vm) desktopUp(session int, wait time.Duration) error {
	for deadline := time.Now().Add(wait); ; time.Sleep(2 * time.Second) {
		out, _ := v.powershell(fmt.Sprintf(`@(Get-Process explorer -ErrorAction SilentlyContinue | Where-Object SessionId -eq %d).Count`, session))
		if n, _ := strconv.Atoi(strings.TrimSpace(out)); n > 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("no desktop in session " + strconv.Itoa(session) + " within " + wait.String())
		}
	}
}

// quarantined is, on a Windows VM, Microsoft Defender's word that it took a
// copy of vsmachine away since this install was made (in the last day where
// it is gone), or "": a check that would start one, or restart the install,
// says so rather than lose the VM's install.
func (v *vm) quarantined(install string) string {
	if !v.windows() {
		return ""
	}
	// Since the install was made, or in the last day where there is none.
	out, err := v.powershell(`$since = (Get-Date).AddDays(-1)
$p = 'C:\Program Files\ViewScale\` + install + `\vsmachine.exe'
if ('` + install + `' -and (Test-Path -LiteralPath $p)) { $since = (Get-Item -LiteralPath $p).CreationTime }
$d = Get-MpThreatDetection -ErrorAction SilentlyContinue | Where-Object { $_.InitialDetectionTime -gt $since -and ($_.Resources -join ' ') -like '*vsmachine*' } | Sort-Object InitialDetectionTime -Descending | Select-Object -First 1
if ($d) { $t = Get-MpThreat -ThreatID $d.ThreatID -ErrorAction SilentlyContinue; "$($t.ThreatName) at $($d.InitialDetectionTime.ToString('yyyy-MM-dd HH:mm')): $(@($d.Resources)[0])" }`)
	if err != nil || strings.TrimSpace(out) == "" {
		return ""
	}
	return "Microsoft Defender took vsmachine away as " + strings.TrimSpace(out)
}

// asSystem runs a command line as SYSTEM, in a task of its own, and waits
// for it: what only SYSTEM may do, such as moving a session to the console.
func (v *vm) asSystem(line string) (string, error) {
	return v.powershell(fmt.Sprintf(`$n = 'smoke-system-%s'
$a = New-ScheduledTaskAction -Execute 'cmd.exe' -Argument %s
Register-ScheduledTask -TaskName $n -Action $a -User 'SYSTEM' -RunLevel Highest -Force | Out-Null
Start-ScheduledTask -TaskName $n
$end = (Get-Date).AddSeconds(30)
do { Start-Sleep -Milliseconds 500 } while ((Get-ScheduledTask -TaskName $n).State -eq 'Running' -and (Get-Date) -lt $end)
(Get-ScheduledTaskInfo -TaskName $n).LastTaskResult
Unregister-ScheduledTask -TaskName $n -Confirm:$false`, lower(6), psQuote("/c "+line)))
}
