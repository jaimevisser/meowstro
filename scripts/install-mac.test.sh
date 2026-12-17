#!/usr/bin/env bash
# Tests for the restart verification in install-mac.sh, with fake pids (touches no real process).
#   scripts/install-mac.test.sh
set -euo pipefail
export MEOWSTRO_INSTALL_LIB=1
# shellcheck source=install-mac.sh
. "$(dirname "$0")/install-mac.sh"

fail=0
check() { if [ "$2" = "$3" ]; then echo "ok   $1"; else echo "FAIL $1: got '$2', want '$3'"; fail=1; fi; }

ps_lstart() { case "$1" in 100) echo "Thu Dec 17 09:00:00 2026" ;; 200) echo "Thu Dec 17 10:00:05 2026" ;; esac; }
find_pids() { case "$1" in node) echo "100 200" ;; ui) echo 200 ;; old) echo 100 ;; esac; }
since="$(LC_ALL=C date -j -f "%a %b %e %H:%M:%S %Y" "Thu Dec 17 10:00:00 2026" +%s)"

check "stale pid detected" "$(stale_pids "$since" 100 200 999)" "100"
check "mixed is stale" "$(half_state "$since" node)" "stale 100 "
check "fresh" "$(half_state "$since" ui)" "fresh 200 "
check "old only is stale" "$(half_state "$since" old)" "stale 100 "
check "nothing running" "$(half_state "$since" none)" "missing"
exit "$fail"
