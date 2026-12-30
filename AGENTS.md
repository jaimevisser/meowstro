# AGENTS.md

Meowstro: agent orchestration. Go backend ("node", `backend/`), Flutter frontend (`frontend/`, macOS first), docs in `docs/`. Read `docs/architecture.md` before structural changes; ask before big deviations and update it in the same commit. Plans: `docs/features.md`, `docs/roadmap.md` (tick boxes when done).

- Go: stdlib first, pure-Go SQLite (`modernc.org/sqlite`, no CGO). Schema changes = new migration `YYYYMMDDHHMM_slug.sql` in `backend/internal/store/migrations/` (applied by name, tracked in `schema_migrations`; `0001`..`0036` are frozen), never edit an applied one (startup fails on a changed checksum); update `docs/data-model.md`. IDs ULIDs, times unix ms, all state in SQLite (no side JSON files); the one exception is the memory repo (`<data>/memory`, markdown content), where SQLite holds only the search index.
- Dart: Riverpod; talk to the backend only via the typed client in `frontend/lib/api`; avoid `dart:io` in UI layers. Frontend folder map, where to look, and conventions: `docs/ui/code-map.md`.
- Isolation: one home dir per provider account; agents run only in their worktree; no host Docker socket unless the node says `docker: host`.
- Naming: "Purrvisor" in UI/docs (`purrvisor` kind in code); cats are "retired", tools are "toys".
- UI changes update `docs/ui/storyboard.md` and `docs/ui/prototype/`.
- API contract: `docs/api.md`; keep backend and frontend in sync; new endpoints get an e2e test in the matching `backend/internal/api/e2e_<area>_test.go` (shared helpers in `e2e_helpers_test.go`; `provider.Fake` scripts agents).
- Cross-boundary (backend ↔ frontend) changes: note in `docs/handoff/` (check it at task start and before shipping; delete handled notes).
- Checks: `scripts/gate.sh` (gofmt, go vet, go test -race with a 20m timeout, flutter analyze, flutter test; `backend`/`frontend` for one side; exits non-zero on any failure, works from a cat shell). Report real output. Go tests that run git call `testenv.Clean()` in `TestMain`, so a cat's git env cannot leak in; never skip a failing test.
- Landing: Purrvisors land kittens with the `land_work` tool (merge in a temp worktree, gate, fast-forward local main only when green; never pushes), not by merging and pushing by hand.
- Install locally: `scripts/install-mac.sh`.
- Generated doc sections (between `<!-- BEGIN GENERATED: … -->` and `<!-- END GENERATED -->` in `docs/mcp-tools.md`, `api.md`, `data-model.md`, `sync.md`): never hand-edit; regenerate with `cd backend && go run ./cmd/gendocs` (staleness tests fail until you do).
- Memory: log decisions, gotchas and "this failed because…" with `log_note` (one short line each; kittens before finishing). Search before rediscovering; `read_manual` for shared manuals.
- Small commits, conventional style. Pull with rebase before pushing. Never commit secrets, tokens or provider home dirs.
