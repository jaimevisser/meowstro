#!/usr/bin/env bash
# Build the all-in-one macOS app (Flutter UI + Go node with menu-bar tray) from this checkout and install it
# into /Applications, the same way the release workflow packages it.
#   scripts/install-mac.sh [--no-open] [--version X]
# Needs: go, flutter, full Xcode (flutter's macOS build), CocoaPods. `brew install go cocoapods flutter`;
# Xcode comes from the App Store (`brew install mas && mas install 497799835`).
# After relaunching it verifies that both the node and the UI process really started after the script began (a cat
# sandbox cannot always kill the old ones): it retries the kill once, then exits non-zero with a FAILED message and
# manual steps. Tests for that check: scripts/install-mac.test.sh.
set -euo pipefail

# --- restart verification (functions are exercised by scripts/install-mac.test.sh) ---
NODE_PATTERN='/Meowstro.app/Contents/Library/LoginItems/MeowstroNode.app'
UI_PATTERN='/Meowstro.app/Contents/MacOS/Meowstro$'
VERIFY_TIMEOUT="${VERIFY_TIMEOUT:-20}"

ps_lstart() { LC_ALL=C ps -o lstart= -p "$1" 2>/dev/null; }       # e.g. "Thu Dec 17 10:00:00 2026"
find_pids() { pgrep -f "$1" 2>/dev/null || true; }
# epoch seconds a pid started at; empty if it is gone
started_epoch() {
  local ls; ls="$(ps_lstart "$1")"; [ -n "$ls" ] || return 0
  LC_ALL=C date -j -f "%a %b %e %H:%M:%S %Y" "$ls" +%s 2>/dev/null || true
}
# stale_pids <since-epoch> <pid...>: the pids that started before <since> (output: one per line)
stale_pids() {
  local since="$1" pid st; shift
  for pid in "$@"; do
    st="$(started_epoch "$pid")"
    [ -n "$st" ] || continue
    [ "$st" -ge "$since" ] || echo "$pid"
  done
}
# half_state <since> <pattern>: prints "missing" (nothing running), "stale <pids>" or "fresh <pids>"
half_state() {
  local since="$1" pids stale
  pids="$(find_pids "$2" | tr '\n' ' ')"
  [ -n "${pids// /}" ] || { echo missing; return; }
  # shellcheck disable=SC2086
  stale="$(stale_pids "$since" $pids | tr '\n' ' ')"
  if [ -n "${stale// /}" ]; then echo "stale $stale"; else echo "fresh $pids"; fi
}

[ -z "${MEOWSTRO_INSTALL_LIB:-}" ] || return 0 2>/dev/null || exit 0

SCRIPT_START="$(date +%s)"
OPEN=1; VERSION=""
while [ $# -gt 0 ]; do
  case "$1" in
    --no-open) OPEN=0 ;;
    --version) VERSION="${2:?--version needs a value}"; shift ;;
    -h|--help) sed -n '2,6p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) echo "unknown option: $1" >&2; exit 2 ;;
  esac
  shift
done

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DEST="/Applications/Meowstro.app"
APP="$ROOT/frontend/build/macos/Build/Products/Release/Meowstro.app"
[ -n "$VERSION" ] || VERSION="0.0.0-local.$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null || echo dev)"

die() { echo "error: $*" >&2; exit 1; }
for tool in go flutter pod; do
  command -v "$tool" >/dev/null || die "'$tool' not found (brew install $([ "$tool" = pod ] && echo cocoapods || echo "$tool"))"
done
xcodebuild -version >/dev/null 2>&1 \
  || die "full Xcode is required for the Flutter macOS build (found only the command line tools). Install Xcode, then: sudo xcode-select --switch /Applications/Xcode.app/Contents/Developer && sudo xcodebuild -runFirstLaunch"

case "$(uname -m)" in arm64) GOARCH=arm64 ;; *) GOARCH=amd64 ;; esac

echo "==> Building node ($GOARCH, menu-bar tray)"
( cd "$ROOT/backend" && CGO_ENABLED=1 GOARCH=$GOARCH \
    CGO_CFLAGS="-mmacosx-version-min=12.0" CGO_LDFLAGS="-mmacosx-version-min=12.0" \
    go build -tags tray -trimpath -ldflags "-s -w -X main.version=$VERSION" -o "$ROOT/frontend/build/meowstro-node" ./cmd/meowstro ) \
  || die "node build failed"

echo "==> Building Flutter app"
( cd "$ROOT/frontend" && flutter config --enable-macos-desktop >/dev/null && flutter pub get \
    && flutter build macos --release --build-name "0.0.0" --build-number 1 )

echo "==> Embedding node and signing (ad-hoc)"
"$ROOT/ci/package-mac.sh" "$APP" "$ROOT/frontend/build/meowstro-node" "$VERSION"

echo "==> Installing to $DEST"
osascript -e 'tell application "Meowstro" to quit' >/dev/null 2>&1 || true
pkill -f '/Meowstro.app/Contents/Library/LoginItems/MeowstroNode.app' 2>/dev/null || true
# Any other running copy (an old build from another checkout) would be reactivated by `open` instead of the new app.
pkill -x Meowstro 2>/dev/null || true
sleep 2
rm -rf "$DEST"
ditto "$APP" "$DEST"
# Ad-hoc signed and not notarized: clear the quarantine flag so Gatekeeper doesn't complain.
xattr -dr com.apple.quarantine "$DEST" 2>/dev/null || true

# The build output is a second copy of the app with the same bundle id: left registered it shows up in
# Launchpad (and can be launched by mistake, an old build then fights over the node port). Only /Applications stays.
LSREGISTER=/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister
if [ -x "$LSREGISTER" ]; then
  "$LSREGISTER" -u "$APP/Contents/Library/LoginItems/MeowstroNode.app" >/dev/null 2>&1 || true
  "$LSREGISTER" -u "$APP" >/dev/null 2>&1 || true
  "$LSREGISTER" -f "$DEST" >/dev/null 2>&1 || true
fi
rm -rf "$APP"  # regenerated by the next build; Spotlight and Launchpad would list it as a second Meowstro

echo "installed $DEST ($VERSION)"
# -g: open in the background so a reinstall never pulls you to the app (or to its Space)
# start with a clean environment: a cat running this script has XDG_CONFIG_HOME/CLAUDE_* of its account home, and the
# node would inherit them (gh and git would then look for their login in the wrong place)
open_app() {
  env -i HOME="$HOME" USER="$USER" LOGNAME="${LOGNAME:-$USER}" PATH="/usr/bin:/bin:/usr/sbin:/sbin:/opt/homebrew/bin:/usr/local/bin" open -g "$DEST"
}
[ "$OPEN" = 1 ] || exit 0
open_app

# From a cat sandbox the kills above can silently have no effect: verify that both halves really are new.
# Both must be running and started at/after the script began; otherwise retry the kill once, then fail loudly.
verify_restart() {
  local waited=0 retried=0 n u
  while :; do
    n="$(half_state "$SCRIPT_START" "$NODE_PATTERN")"; u="$(half_state "$SCRIPT_START" "$UI_PATTERN")"
    [ "${n%% *}" = fresh ] && [ "${u%% *}" = fresh ] && return 0
    if [ "$waited" -ge "$VERIFY_TIMEOUT" ]; then return 1; fi
    if [ "$retried" = 0 ] && [ "$waited" -ge $((VERIFY_TIMEOUT / 2)) ] && { [ "${n%% *}" = stale ] || [ "${u%% *}" = stale ]; }; then
      retried=1
      echo "==> old process still alive, retrying the kill" >&2
      osascript -e 'tell application "Meowstro" to quit' >/dev/null 2>&1 || true
      # shellcheck disable=SC2086
      kill -TERM ${n#stale} ${u#stale} 2>/dev/null || true
      sleep 2
      # shellcheck disable=SC2086
      kill -KILL ${n#stale} ${u#stale} 2>/dev/null || true
      sleep 1; waited=$((waited + 3))
      open_app
      continue
    fi
    sleep 1; waited=$((waited + 1))
  done
}

if verify_restart; then
  for pat in "$NODE_PATTERN" "$UI_PATTERN"; do
    label=UI; [ "$pat" = "$NODE_PATTERN" ] && label=node
    for pid in $(find_pids "$pat"); do echo "restarted $label: pid $pid, started $(ps_lstart "$pid")"; done
  done
  exit 0
fi

echo "FAILED: the new build is installed in $DEST but the restart did not take:" >&2
for half in node UI; do
  pat="$NODE_PATTERN"; [ "$half" = UI ] && pat="$UI_PATTERN"
  st="$(half_state "$SCRIPT_START" "$pat")"
  case "$st" in
    stale*) echo "  - $half is STALE (old process still running, pid${st#stale}): kill ${st#stale}" >&2 ;;
    missing) echo "  - $half is not running" >&2 ;;
  esac
done
echo "Manual steps: kill the stale pid(s) above (kill -9 if needed), then run: open /Applications/Meowstro.app" >&2
exit 1
