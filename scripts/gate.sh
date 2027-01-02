#!/usr/bin/env bash
# The full check gate: gofmt, go vet, go test -race, flutter analyze, flutter test.
# Runs every step (so one run shows all failures) and exits non-zero if any failed.
# Works from a plain terminal and from a cat shell (Go tests scrub the cat's git env themselves, see
# backend/internal/testenv).
#
#   scripts/gate.sh             # everything (the gate before reporting done; land_work runs it too)
#   scripts/gate.sh backend     # Go steps only
#   scripts/gate.sh frontend    # Flutter steps only
#   scripts/gate.sh docs        # docs-only landings (~1 min): just the tests that check the generated docs and the
#                               # contract are current (no gofmt, vet, -race, flutter); the full gate is still
#                               # needed when docs/contract/api.json changes
#   scripts/gate.sh quick       # while working (a few minutes): gofmt, go vet, go test -race -short (skips the
#                               # slowest e2e tests, see slowTest in backend/internal/api), flutter analyze
#
# GATE_GO_TIMEOUT (default 20m) is go test's -timeout; GATE_GO_P sets go test -p (default: Go's, one
# package per CPU). Extra go test flags can go in GATE_GO_FLAGS (e.g. "-run TestFoo -count=1").
set -uo pipefail

# macOS: keep the machine from idle-sleeping during the run. Go's timers (and so -timeout) use the monotonic
# clock, which stops while the Mac sleeps, so a sleeping run neither progresses nor times out.
if [ -z "${GATE_CAFFEINATED:-}" ] && command -v caffeinate >/dev/null 2>&1; then
	GATE_CAFFEINATED=1 exec caffeinate -i "$0" "$@"
fi

root=$(cd "$(dirname "$0")/.." && pwd)
what=${1:-all}
case $what in all|backend|frontend|quick|docs) ;; *) echo "usage: $0 [all|backend|frontend|quick|docs]" >&2; exit 2;; esac

failed=()
step() { # step <name> <dir> <cmd...>
	local name=$1 dir=$2; shift 2
	local start=$SECONDS
	echo "==> $name"
	if (cd "$root/$dir" && "$@"); then
		echo "<== $name: ok ($((SECONDS - start))s)"
	else
		echo "<== $name: FAILED ($((SECONDS - start))s)"
		failed+=("$name")
	fi
}

gofmt_clean() {
	local out
	out=$(gofmt -l .) || return 1
	if [ -n "$out" ]; then
		echo "gofmt: files need formatting:"
		echo "$out"
		return 1
	fi
}

go_test() {
	local args=(-race -count=1 -timeout "${GATE_GO_TIMEOUT:-20m}")
	[ "$what" = quick ] && args+=(-short)
	[ -n "${GATE_GO_P:-}" ] && args+=(-p "$GATE_GO_P")
	# shellcheck disable=SC2086 # GATE_GO_FLAGS is a flag list on purpose
	go test "${args[@]}" ${GATE_GO_FLAGS:-} ./...
}

# Freshness tests of the generated docs: api.md routes + contract/api.json (internal/api), mcp-tools.md (internal/mcp),
# data-model.md + sync.md (internal/store). No markdown or link checker exists in the repo.
docs_test() {
	go test -count=1 -timeout "${GATE_GO_TIMEOUT:-20m}" -run 'TestRoutesDocFresh|TestContractFresh|TestToolsDocFresh|TestSchemaDocFresh|TestSyncDocFresh' \
		./internal/api/ ./internal/mcp/ ./internal/store/
}

if [ "$what" = docs ]; then
	step "docs freshness" backend docs_test
elif [ "$what" != frontend ]; then
	step "gofmt -l" backend gofmt_clean
	step "go vet" backend go vet ./...
	step "go test -race" backend go_test
fi
if [ "$what" != backend ] && [ "$what" != docs ]; then
	step "flutter analyze" frontend flutter analyze
	[ "$what" != quick ] && step "flutter test" frontend flutter test
fi

if [ ${#failed[@]} -gt 0 ]; then
	echo "GATE FAILED: ${failed[*]} ($((SECONDS))s)"
	exit 1
fi
if [ "$what" = quick ]; then
	echo "GATE OK (quick, ${SECONDS}s): run the full scripts/gate.sh before reporting done"
else
	echo "GATE OK (${SECONDS}s)"
fi
