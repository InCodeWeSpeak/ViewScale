#!/bin/sh
# Joins this device to ViewScale. One command, run as anyone:
#
#   curl -fsSLk https://app.view-scale.com/api/daemon/downloads/join.sh?code=123456 | sh
#
# The code decides what it does. A temporary code (six digits) starts a
# temporary session as whoever ran this -- until it is closed, nothing changed
# on the computer. Run as root (sudo, or after su -), the session keeps root,
# so Install from the Connect page needs no further step. A permanent code
# (nine digits) installs a service that starts at boot for unattended access:
# that needs root, and this asks for it -- sudo where this account may use it,
# else su -- unless it is root already. Skip the console-access question an
# install asks with VSMACHINE_CONSOLE=yes|no.
set -eu

APP_SERVER="${VSMACHINE_APP_SERVER:-https://app.view-scale.com}"
CODE="${VSMACHINE_CODE:-${1:-}}"
CONSOLE="${VSMACHINE_CONSOLE:-}"

# A terminal to read from, even though the script itself is on stdin (piped).
has_tty() { ( : </dev/tty ) 2>/dev/null; }

if [ -z "$CODE" ]; then
  printf 'Join code: '
  read -r CODE </dev/tty
fi
[ -n "$CODE" ] || { echo "code is required." >&2; exit 1; }

case "$(uname -s)" in
  Linux) OS=linux ;;
  *) echo "Unsupported system: $(uname -s)." >&2; exit 1 ;;
esac
case "$(uname -m)" in
  x86_64|amd64) ARCH=amd64 ;;
  arm64|aarch64) ARCH=arm64 ;;
  *) echo "Unsupported architecture: $(uname -m)." >&2; exit 1 ;;
esac

# Nine digits are a permanent code, which installs; anything else starts a
# session, and the daemon refuses what is not a code at all.
case "$(printf '%s' "$CODE" | tr -cd '0-9' | wc -c | tr -d ' ')" in
  9) MODE=install ;;
  *) MODE=temp ;;
esac

# How this account becomes root for an install. sudo where it may be used:
# without a password, or as a member of the group that sudo is given to on
# Debian and Ubuntu (sudo), Arch and Fedora (wheel) or older Ubuntu (admin).
# Otherwise su, which asks for root's own password. Asked before anything is
# downloaded, so a computer with neither ends here.
RAISE=""
if [ "$MODE" = install ] && [ "$(id -u)" != 0 ]; then
  if command -v sudo >/dev/null 2>&1 &&
    { sudo -n true 2>/dev/null || id -Gn | tr ' ' '\n' | grep -qxE 'sudo|wheel|admin'; }; then
    RAISE=sudo
  elif command -v su >/dev/null 2>&1; then
    RAISE=su
  elif command -v sudo >/dev/null 2>&1; then
    RAISE=sudo
  else
    echo "Install requires root." >&2
    exit 1
  fi
fi

# Where the program goes. As root, a folder of its own in /tmp, readable by
# everybody: a session run as root starts a copy as whoever is signed in on
# the seat, to reach a Wayland screen, and that person must be able to run it.
# /tmp, not /run, which is mounted noexec. Anybody else keeps it in their own
# ~/.local/bin, which an install as root reads from to copy it.
if [ "$(id -u)" = 0 ]; then
  DIR="$(mktemp -d "${TMPDIR:-/tmp}/viewscale.XXXXXX")"
  chmod 755 "$DIR"
else
  DIR="${HOME}/.local/bin"
  mkdir -p "$DIR"
fi
BIN="${DIR}/vsmachine"

# Fetched beside it and moved over it: a copy that is running cannot be written
# to, but it can be replaced.
echo "Downloading vsmachine for ${OS}/${ARCH}"
curl -fsSLk "${APP_SERVER}/api/daemon/downloads/vsmachine-${OS}-${ARCH}" -o "${BIN}.part"
chmod 755 "${BIN}.part"
mv -f "${BIN}.part" "$BIN"

# Piped into sh, this script is the program's stdin, so the terminal answers
# its questions instead. Every question is asked by the program, never here:
# under sudo the script may run in the background of sudo's own terminal,
# where only a process that takes the terminal can read it.
run() {
  if has_tty; then
    "$@" </dev/tty
  else
    "$@"
  fi
}

# Root's own folder goes once the program is done with it, Ctrl+C included.
# A trap, not an ignored signal: a signal ignored here is ignored by the
# program too, and Ctrl+C at its consent question would do nothing.
tidy() { [ "$(id -u)" = 0 ] && rm -rf "$DIR" || true; }
trap 'tidy; exit 130' INT

if [ "$MODE" = install ]; then
  set -- install --code "$CODE" --app-server "$APP_SERVER"
  case "$CONSOLE" in
    yes) set -- "$@" --console=true ;;
    no) set -- "$@" --console=false ;;
  esac
  rc=0
  case "$RAISE" in
    "") run "$BIN" "$@" || rc=$? ;;
    sudo) run sudo "$BIN" "$@" || rc=$? ;;
    su)
      # su hands its command to root's shell as one line, so each word is
      # quoted for it.
      line="exec"
      for word in "$BIN" "$@"; do
        line="$line '$(printf '%s' "$word" | sed "s/'/'\\\\''/g")'"
      done
      run su - root -c "$line" || rc=$?
      ;;
  esac
  tidy
  exit "$rc"
fi

echo "Starting a temporary session. Ctrl+C to stop."
rc=0
run "$BIN" --code "$CODE" --app-server "$APP_SERVER" || rc=$?
tidy
exit "$rc"
