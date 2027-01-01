#!/usr/bin/env bash
# Build the node for linux/amd64 from this checkout and (re)install it on a remote linux node (default: deneb),
# the linux counterpart of install-mac.sh.
#   scripts/install-linux.sh [host] [--dry-run] [--version X]
# Steps: cross-build (CGO off, version 0.0.0-local.<sha> like install-mac.sh) -> copy as meowstro.new + sha256 check ->
# consistent DB backup (sqlite online backup + integrity_check, last 3 kept) -> keep meowstro.prev, atomic mv,
# `systemctl --user restart meowstro` -> verify (unit active, /api/v1/info answers with the stamped version, every
# built-in migration recorded) -> on a failed verify roll back to meowstro.prev and exit non-zero.
# Needs: go, ssh/scp key login to <host>; on the host python3 (sqlite3 module), curl, sha256sum, a systemd user unit
# `meowstro` with --data and --listen in its ExecStart. Layout on the host: ~/meowstro/meowstro, ~/meowstro/data.
# Re-running with the same build only re-verifies (the running binary is never replaced by itself, .prev is kept).
set -euo pipefail

HOST=deneb; DRY=0; VERSION=""
while [ $# -gt 0 ]; do
  case "$1" in
    --dry-run) DRY=1 ;;
    --version) VERSION="${2:?--version needs a value}"; shift ;;
    -h|--help) sed -n '2,11p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    -*) echo "unknown option: $1" >&2; exit 2 ;;
    *) HOST="$1" ;;
  esac
  shift
done

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
[ -n "$VERSION" ] || VERSION="0.0.0-local.$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null || echo dev)"
VERIFY_TIMEOUT="${VERIFY_TIMEOUT:-40}"
SSH_OPTS=(-o BatchMode=yes -o ConnectTimeout=10)

die() { echo "error: $*" >&2; exit 1; }
step() { echo "==> $*"; }
# shellcheck disable=SC2029  # expanding the command on the client side is the point
rssh() { ssh "${SSH_OPTS[@]}" "$HOST" "$@"; }
# act <description> <command...>: runs the command, or only prints the description with --dry-run
act() { local d="$1"; shift; if [ "$DRY" = 1 ]; then echo "[dry-run] $d"; else "$@"; fi; }

command -v go >/dev/null || die "'go' not found"
TMP="$(mktemp -d)"; trap 'rm -rf "$TMP"' EXIT
BIN="$TMP/meowstro"

# --- build ---
step "Building node (linux/amd64, CGO off, $VERSION)"
( cd "$ROOT/backend" && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o "$BIN" ./cmd/meowstro ) || die "node build failed"
SUM="$(shasum -a 256 "$BIN" | cut -d' ' -f1)"
echo "built $BIN ($SUM)"
find "$ROOT/backend/internal/store/migrations" -name '*.sql' -exec basename {} \; | sort > "$TMP/migrations.want"

if [ "$DRY" = 1 ]; then
  step "Dry run: nothing is copied or changed on $HOST"
  act "check ssh $HOST and read the unit (--data/--listen)" true
  act "scp the binary to $HOST:meowstro/meowstro.new and compare sha256 $SUM" true
  act "back up data/meowstro.db to data/backups/ (sqlite online backup + integrity_check, keep the last 3)" true
  act "ln -f meowstro meowstro.prev; mv -f meowstro.new meowstro (skipped when the running binary already has this sha256)" true
  act "systemctl --user restart meowstro" true
  act "verify: unit active, /api/v1/info version == $VERSION, all $(wc -l < "$TMP/migrations.want" | tr -d ' ') migrations recorded" true
  act "on failure: mv meowstro.prev meowstro, restart, exit 1" true
  exit 0
fi

rssh true || die "cannot ssh to $HOST (key login required)"
UNIT_EXEC="$(rssh 'grep -h "^ExecStart=" ~/.config/systemd/user/meowstro.service')" || die "no meowstro user unit on $HOST"
LISTEN="$(echo "$UNIT_EXEC" | sed -n 's/.*--listen \([^ ]*\).*/\1/p')"
DATA="$(echo "$UNIT_EXEC" | sed -n 's/.*--data \([^ ]*\).*/\1/p')"
[ -n "$LISTEN" ] && [ -n "$DATA" ] || die "cannot read --listen/--data from the unit: $UNIT_EXEC"
DATA="${DATA//%h/\$HOME}"
echo "host $HOST, listening $LISTEN, data $DATA"

# --- copy + checksum ---
step "Copying to $HOST:meowstro/meowstro.new"
scp "${SSH_OPTS[@]}" -q "$BIN" "$HOST:meowstro/meowstro.new" || die "scp failed"
REMOTE_SUM="$(rssh 'sha256sum ~/meowstro/meowstro.new' | cut -d' ' -f1)"
[ "$REMOTE_SUM" = "$SUM" ] || { rssh 'rm -f ~/meowstro/meowstro.new'; die "checksum mismatch after copy ($REMOTE_SUM != $SUM)"; }
echo "checksum ok"

# --- backup (consistent even while the node runs: sqlite online backup, not a file copy) ---
step "Backing up the database"
BACKUP="$(rssh "DATA=$DATA VERSION=$VERSION python3 - <<'PY'
import glob, os, sqlite3, time
data = os.path.expandvars(os.environ['DATA'])
src = os.path.join(data, 'meowstro.db')
if not os.path.exists(src):
    raise SystemExit('no database at ' + src)
d = os.path.join(data, 'backups'); os.makedirs(d, exist_ok=True)
dst = os.path.join(d, 'meowstro.db.pre-%s-%s.bak' % (os.environ['VERSION'].split('.')[-1], time.strftime('%Y%m%d-%H%M%S')))
s = sqlite3.connect('file:' + src + '?mode=ro', uri=True); t = sqlite3.connect(dst)
s.backup(t); t.execute('PRAGMA journal_mode=DELETE'); t.close(); s.close()
c = sqlite3.connect('file:' + dst + '?mode=ro', uri=True)
r = c.execute('PRAGMA integrity_check').fetchone()[0]; c.close()
if r != 'ok':
    os.remove(dst); raise SystemExit('backup integrity_check: ' + r)
for old in sorted(glob.glob(os.path.join(d, 'meowstro.db.pre-*.bak*')), key=os.path.getmtime)[:-3]:
    os.remove(old)
print(dst)
PY")" || die "database backup failed (nothing was changed)"
echo "backup $HOST:$BACKUP"

# --- swap + restart ---
node_sum() { rssh 'sha256sum ~/meowstro/meowstro' | cut -d' ' -f1; }
if [ "$(node_sum)" = "$SUM" ]; then
  step "Running binary already has this build: skipping the swap"
  rssh 'rm -f ~/meowstro/meowstro.new'
else
  step "Swapping the binary (previous kept as meowstro.prev)"
  rssh 'cd ~/meowstro && ln -f meowstro meowstro.prev && chmod +x meowstro.new && mv -f meowstro.new meowstro'
fi
step "Restarting the service"
rssh 'systemctl --user restart meowstro' || echo "restart command failed, verifying anyway" >&2

# --- verify ---
# verify prints the reason of the first failing check on stdout and returns 1
verify() {
  local waited=0 why="" info got missing
  while [ "$waited" -le "$VERIFY_TIMEOUT" ]; do
    why=""
    if ! rssh 'systemctl --user is-active --quiet meowstro'; then why="unit is not active"
    elif ! info="$(rssh "curl -fsS -m 3 -H \"Authorization: Bearer \$(cat $DATA/local-token)\" http://$LISTEN/api/v1/info")"; then why="port $LISTEN does not answer /api/v1/info"
    else
      got="$(echo "$info" | sed -n 's/.*"version":"\([^"]*\)".*/\1/p')"
      if [ "$got" != "$VERSION" ]; then why="node reports version '$got', expected '$VERSION'"
      else
        missing="$(rssh "python3 -c \"
import os,sqlite3
c=sqlite3.connect('file:'+os.path.expandvars('$DATA')+'/meowstro.db?mode=ro',uri=True)
print('\\n'.join(sorted(r[0] for r in c.execute('select name from schema_migrations'))))\"" | comm -23 "$TMP/migrations.want" - | tr '\n' ' ')"
        if [ -n "${missing// /}" ]; then why="migrations not recorded: $missing"; else return 0; fi
      fi
    fi
    sleep 2; waited=$((waited + 2))
  done
  echo "$why"; return 1
}

step "Verifying"
if WHY="$(verify)"; then
  echo "OK: $HOST runs $VERSION on $LISTEN (unit active, migrations current)"
  exit 0
fi

echo "FAILED verification: $WHY" >&2
if rssh 'test -e ~/meowstro/meowstro.prev'; then
  echo "==> Rolling back to meowstro.prev" >&2
  rssh 'cd ~/meowstro && mv -f meowstro.prev meowstro && systemctl --user restart meowstro' || true
  sleep 3
  if rssh 'systemctl --user is-active --quiet meowstro'; then
    echo "ROLLED BACK: $HOST runs the previous binary again. The new one failed: $WHY" >&2
  else
    echo "ROLLBACK FAILED: unit still not active on $HOST. Check: ssh $HOST journalctl --user -u meowstro -n 50" >&2
  fi
else
  echo "no meowstro.prev to roll back to" >&2
fi
echo "Database backup from before the install: $HOST:$BACKUP (restore only if the new binary migrated the schema and the old one cannot read it)" >&2
exit 1
