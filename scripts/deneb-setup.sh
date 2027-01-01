#!/usr/bin/env bash
# Install the tooling a Meowstro node needs on a Linux (Ubuntu/Debian) box, and
# stop it from suspending. Idempotent: rerun any time.
#
#   scripts/deneb-setup.sh [host]          # default host: deneb (an ssh alias)
#
# sudo: the script needs the sudo password once. It reads it from the vault secret
# DENEB_PASSWORD through `meowstro secret run` (never printed), stores it in a
# 0600 file under /dev/shm on the target for the duration of the run, and removes it
# on exit. Without the secret, run the remote part by hand on the box.
#
# Provider logins (claude, copilot, agy, grok) are interactive and are NOT done here.
set -euo pipefail

HOST="${1:-deneb}"
GO_MIN="$(sed -n 's/^go \([0-9.]*\).*/\1/p' "$(dirname "$0")/../backend/go.mod" | head -1)"

remote_script() {
  cat <<'REMOTE'
set -euo pipefail
export DEBIAN_FRONTEND=noninteractive
PW=/dev/shm/.meowstro-sudo-pw
ASK=/dev/shm/.meowstro-askpass
printf '#!/bin/sh\ncat %s\n' "$PW" > "$ASK"; chmod 700 "$ASK"
trap 'rm -f "$PW" "$ASK"' EXIT
export SUDO_ASKPASS="$ASK"
S="sudo -A"

echo "== apt packages"
$S apt-get update -qq
$S apt-get install -y -qq build-essential git gh ripgrep curl wget unzip xz-utils jq nodejs npm sqlite3 >/dev/null

echo "== go >= $GO_MIN"
have=$(/usr/local/go/bin/go env GOVERSION 2>/dev/null | sed 's/^go//' || true)
if [ "$(printf '%s\n%s\n' "$GO_MIN" "${have:-0}" | sort -V | head -1)" != "$GO_MIN" ]; then
  v=$(curl -fsSL 'https://go.dev/VERSION?m=text' | head -1)
  curl -fsSL "https://go.dev/dl/${v}.linux-amd64.tar.gz" -o /tmp/go.tgz
  $S rm -rf /usr/local/go && $S tar -C /usr/local -xzf /tmp/go.tgz && rm -f /tmp/go.tgz
fi
$S ln -sf /usr/local/go/bin/go /usr/local/bin/go
$S ln -sf /usr/local/go/bin/gofmt /usr/local/bin/gofmt
go version

echo "== flutter (stable)"
if [ ! -d "$HOME/flutter" ]; then
  git clone --depth 1 -b stable https://github.com/flutter/flutter.git "$HOME/flutter"
else
  git -C "$HOME/flutter" pull --ff-only -q || true
fi
$S ln -sf "$HOME/flutter/bin/flutter" /usr/local/bin/flutter
$S ln -sf "$HOME/flutter/bin/dart" /usr/local/bin/dart
flutter --disable-analytics >/dev/null 2>&1 || true
flutter precache --no-android --no-ios --no-web >/dev/null 2>&1 || true
flutter --version | head -1

echo "== npm global prefix (no sudo for CLIs)"
mkdir -p "$HOME/.npm-global"
npm config set prefix "$HOME/.npm-global"
grep -q '.npm-global/bin' "$HOME/.profile" 2>/dev/null || echo 'export PATH="$HOME/.npm-global/bin:$PATH"' >> "$HOME/.profile"
export PATH="$HOME/.npm-global/bin:$PATH"

echo "== provider CLIs"
npm install -g --silent @anthropic-ai/claude-code @github/copilot 2>&1 | tail -2 || true
command -v claude >/dev/null && claude --version || echo "claude: missing"
command -v copilot >/dev/null && copilot --version | head -1 || echo "copilot: missing"
# Grok Build: xAI's vendor installer (checksum-verified by the script itself) into ~/.local/bin, which the node searches.
export PATH="$HOME/.local/bin:$PATH"
command -v grok >/dev/null || curl -fsSL https://x.ai/cli/unified/install.sh | bash 2>&1 | tail -2
command -v grok >/dev/null && grok --version | head -1 || echo "grok: missing"
command -v agy >/dev/null || echo "agy: not installed (no Linux install path known; see docs/providers.md)"

echo "== never suspend (lid, idle, sleep targets)"
$S mkdir -p /etc/systemd/logind.conf.d
printf '[Login]\nHandleLidSwitch=ignore\nHandleLidSwitchExternalPower=ignore\nHandleLidSwitchDocked=ignore\nIdleAction=ignore\nHandleSuspendKey=ignore\nHandleHibernateKey=ignore\n' | $S tee /etc/systemd/logind.conf.d/meowstro-nosleep.conf >/dev/null
$S systemctl mask sleep.target suspend.target hibernate.target hybrid-sleep.target >/dev/null 2>&1
$S systemctl kill -s HUP systemd-logind || true
loginctl show-user "$USER" -p Linger

echo "== meowstro unit"
systemctl --user is-active meowstro || true
echo "setup done"
REMOTE
}

command -v ssh >/dev/null || { echo "ssh missing" >&2; exit 1; }
ssh -o BatchMode=yes "$HOST" true

# push the sudo password into /dev/shm on the target without it ever touching a local
# file or the terminal; meowstro masks the value in any output.
meowstro secret run DENEB_PASSWORD --reason "sudo for $HOST tooling setup (scripts/deneb-setup.sh)" -- \
  sh -c "umask 077; printf '%s\n' \"\$DENEB_PASSWORD\" | ssh -o BatchMode=yes $HOST 'umask 077; cat > /dev/shm/.meowstro-sudo-pw'"

remote_script | sed "s/\$GO_MIN/$GO_MIN/g" | ssh -o BatchMode=yes "$HOST" 'bash -s'
