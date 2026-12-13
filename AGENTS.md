# AGENTS.md

Guidance for AI coding agents working in this repo. (`CLAUDE.md` imports this file.)

## Project

Meowstro: agent orchestration tool. Go backend ("node"), Flutter frontend. Read [README.md](README.md) and [docs/architecture.md](docs/architecture.md) before making structural changes. Planned work lives in [docs/features.md](docs/features.md) and [docs/roadmap.md](docs/roadmap.md) — tick boxes there when you finish something.

## Layout

- `backend/` — Go module. `cmd/meowstro` entrypoint, `internal/*` packages. Schema in `backend/internal/store/migrations/*.sql`.
- `frontend/` — Flutter app (macOS first; keep code platform-neutral, no `dart:io` in UI layers where avoidable).
- `docs/` — design docs and UI storyboard/prototype.

## Conventions

- **Go**: stdlib first (`net/http`, `log/slog`, `database/sql`). SQLite via pure-Go `modernc.org/sqlite` (no CGO). `gofmt` + `go vet` + `go test ./...` must pass.
- **Schema changes**: add a new numbered migration; never edit an applied one. Update `docs/data-model.md` if semantics change.
- **IDs** are ULIDs, timestamps are unix ms. All persistent state goes in SQLite — no side JSON files (config aside).
- **Dart**: `dart format`, `flutter analyze` clean. State management: Riverpod. Talk to the backend only through the generated/typed client in `frontend/lib/api`.
- **Isolation rules** (important): every provider account has its own home dir; agents only ever run inside their worktree; never give an agent access to the host Docker socket unless the node capability says `docker: host`.
- **Naming**: supervisors are "Purrvisors" in UI and docs; code may use `purrvisor` for the agent kind.
- **UI**: changes to screens should update `docs/ui/storyboard.md` and the prototype in `docs/ui/prototype/`.
- Don't commit secrets, tokens, or provider home directories.

## Commands

- Local macOS build + install to /Applications: `scripts/install-mac.sh` (needs full Xcode, CocoaPods).
- Backend: `cd backend && gofmt -l . && go vet ./... && go test -race ./...`; run with `go run ./cmd/meowstro serve`; menu-bar build with `-tags tray` (macOS, cgo).
- Frontend: `cd frontend && flutter analyze && flutter test`; `flutter build web` is the compile check when Xcode is unavailable.
- API contract: [docs/api.md](docs/api.md). Backend and frontend must stay in sync with it; add an e2e test in `backend/internal/api/e2e_test.go` for new endpoints. The `fake` provider (`provider.Fake`) scripts agent behaviour for tests.

## Workflow

- Small, focused commits; conventional-commit style messages (`feat:`, `fix:`, `docs:`).
- Several AI agents may work in this repo at once (e.g. backend/docs vs. frontend). For anything that crosses the `backend/` ↔ `frontend/` boundary, leave a short note in [docs/handoff/](docs/handoff/README.md), check that folder at the start of a task and before shipping, and delete notes you have handled. Pull with rebase before pushing.
- Ask before large architectural deviations from `docs/architecture.md`; if you change the design, update the doc in the same commit.
- Verify claims: run the build/tests you touch and report real output.
