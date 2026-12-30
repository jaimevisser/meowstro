package gitx

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// DefaultAttributionEmail is the trailer email used when the node has none configured.
const DefaultAttributionEmail = "cats@meowstro.app"

// cleanTrailerPart strips characters that could break out of the trailer or the hook script.
func cleanTrailerPart(s string) string {
	s = strings.Map(func(r rune) rune {
		switch r {
		case '<', '>', '\'', '"', '\\', '`', '$', '\n', '\r', '\t':
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// AttributionTrailer returns "Co-Authored-By: <name> (Meowstro) <email>" with name and email sanitized.
func AttributionTrailer(name, email string) string {
	name = cleanTrailerPart(name)
	if name == "" {
		name = "Cat"
	}
	email = strings.ReplaceAll(cleanTrailerPart(email), " ", "")
	if email == "" {
		email = DefaultAttributionEmail
	}
	return "Co-Authored-By: " + name + " (Meowstro) <" + email + ">"
}

// attributionHook adds the cat's trailer. The trailer comes from $MEOWSTRO_TRAILER (set in every cat process,
// see AttributionEnv) and falls back to a file in the worktree's own git dir (so merge scratch trees
// without either get nothing). Because the env route overrides core.hooksPath, the hook first chains to the
// repo's own commit-msg (previous core.hooksPath, else <git dir>/hooks); a failing repo hook fails the commit.
// Our own step never fails the commit.
const attributionHook = `#!/bin/sh
# Installed by Meowstro: adds a Co-Authored-By trailer naming the cat.
if [ -z "$MEOWSTRO_HOOK_CHAIN" ]; then
  export MEOWSTRO_HOOK_CHAIN=1
  self=$(cd "$(dirname "$0")" 2>/dev/null && pwd -P)
  d=$(GIT_CONFIG_COUNT=0 git config --get core.hooksPath 2>/dev/null)
  [ -n "$d" ] || d="$(git rev-parse --git-common-dir 2>/dev/null)/hooks"
  d=$(cd "$d" 2>/dev/null && pwd -P)
  if [ -n "$d" ] && [ "$d" != "$self" ] && [ "$(basename "$d")" != meowstro-hooks ] && [ -x "$d/commit-msg" ]; then
    "$d/commit-msg" "$@" || exit $?
  fi
fi
case "$2" in merge|squash) exit 0;; esac
t=$MEOWSTRO_TRAILER
[ -n "$t" ] || t=$(cat "$(git rev-parse --absolute-git-dir 2>/dev/null)/meowstro-trailer" 2>/dev/null) || exit 0
[ -n "$t" ] || exit 0
grep -q '^[^#[:space:]]' "$1" 2>/dev/null || exit 0
git interpret-trailers --in-place --if-exists addIfDifferent --trailer "$t" "$1" >/dev/null 2>&1
exit 0
`

// writeHook installs the commit-msg hook in dir when missing or outdated.
func writeHook(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	hook := filepath.Join(dir, "commit-msg")
	if old, err := os.ReadFile(hook); err != nil || string(old) != attributionHook {
		return os.WriteFile(hook, []byte(attributionHook), 0o755)
	}
	return nil
}

// gitWrapper is installed as <binDir>/git and put first on the cat's PATH. It re-adds core.hooksPath
// (from $MEOWSTRO_HOOKS) after whatever GIT_CONFIG_* the cat exported itself, so a cat replacing
// GIT_CONFIG_COUNT/KEY_0 cannot drop the attribution hook. The hook sets MEOWSTRO_HOOK_CHAIN before it
// calls git, so the wrapper stays out of the way there (the hook reads the repo's own hooksPath).
// The real git is the first git on PATH that is not a Meowstro wrapper: skipping only itself would let two
// stacked wrappers (another node's hooks dir, or a cat that starts a node) exec each other forever.
const gitWrapper = `#!/bin/sh
` + wrapperMarker + ` whatever GIT_CONFIG_* the caller set.
real=""
oldifs=$IFS; IFS=:
for p in $PATH; do
  [ -n "$p" ] && [ -f "$p/git" ] && [ -x "$p/git" ] || continue
  if head -c 256 "$p/git" 2>/dev/null | grep -qF '` + wrapperMarker + `'; then continue; fi
  real=$p/git; break
done
IFS=$oldifs
[ -n "$real" ] || { echo "git: not found" >&2; exit 127; }
if [ -n "$MEOWSTRO_HOOKS" ] && [ -z "$MEOWSTRO_HOOK_CHAIN" ]; then
  n=${GIT_CONFIG_COUNT:-0}
  case $n in ''|*[!0-9]*) n=0;; esac
  eval "export GIT_CONFIG_KEY_$n=core.hooksPath GIT_CONFIG_VALUE_$n=\"\$MEOWSTRO_HOOKS\""
  export GIT_CONFIG_COUNT=$((n+1))
fi
exec "$real" "$@"
`

// wrapperMarker starts the second line of every git wrapper we ever installed (testenv.WrapperMarker).
const wrapperMarker = "# Installed by Meowstro: keeps the commit attribution hook active"

// WrapperDir is the directory (next to hooksDir) holding the git wrapper.
func WrapperDir(hooksDir string) string { return hooksDir + "-bin" }

func writeWrapper(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	p := filepath.Join(dir, "git")
	if old, err := os.ReadFile(p); err != nil || string(old) != gitWrapper {
		tmp := p + ".tmp"
		if err := os.WriteFile(tmp, []byte(gitWrapper), 0o755); err != nil {
			return err
		}
		return os.Rename(tmp, p)
	}
	return nil
}

// AttributionEnv returns env extended so any git commit made by the process gets the cat's trailer, in any
// repo: core.hooksPath=hooksDir via GIT_CONFIG_COUNT/KEY_n/VALUE_n (appended to existing entries) and
// MEOWSTRO_TRAILER. The hook in hooksDir is (re)written; on error env is returned unchanged.
func AttributionEnv(hooksDir, name, email string, env []string) ([]string, error) {
	if err := writeHook(hooksDir); err != nil {
		return env, err
	}
	bin := WrapperDir(hooksDir)
	if err := writeWrapper(bin); err != nil {
		return env, err
	}
	out := AppendConfig(env, [2]string{"core.hooksPath", hooksDir})
	var kept []string
	path := os.Getenv("PATH")
	for _, kv := range out {
		switch {
		case strings.HasPrefix(kv, "MEOWSTRO_TRAILER="), strings.HasPrefix(kv, "MEOWSTRO_HOOKS="):
		case strings.HasPrefix(kv, "PATH="):
			path = strings.TrimPrefix(kv, "PATH=")
		default:
			kept = append(kept, kv)
		}
	}
	if path != "" {
		bin += string(os.PathListSeparator) + path
	}
	return append(kept, "PATH="+bin, "MEOWSTRO_HOOKS="+hooksDir, "MEOWSTRO_TRAILER="+AttributionTrailer(name, email)), nil
}

// AppendConfig adds git config pairs to env through GIT_CONFIG_COUNT/KEY_n/VALUE_n, after any entries already there.
func AppendConfig(env []string, pairs ...[2]string) []string {
	n := 0
	out := make([]string, 0, len(env)+1+2*len(pairs))
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "GIT_CONFIG_COUNT="); ok {
			n, _ = strconv.Atoi(strings.TrimSpace(v))
			continue
		}
		out = append(out, kv)
	}
	if n < 0 {
		n = 0
	}
	cnt := n + len(pairs)
	for i, p := range pairs {
		out = append(out, "GIT_CONFIG_KEY_"+strconv.Itoa(n+i)+"="+p[0], "GIT_CONFIG_VALUE_"+strconv.Itoa(n+i)+"="+p[1])
	}
	return append(out, "GIT_CONFIG_COUNT="+strconv.Itoa(cnt))
}

// InstallAttribution makes commits in the linked worktree wt carry the cat's Co-Authored-By trailer.
// The commit-msg hook lives in <common git dir>/meowstro-hooks, wired by core.hooksPath in the
// node-owned replica's config (the user's checkouts and global git config are untouched); the trailer
// is stored per worktree. Safe to call repeatedly (updates name/email).
func InstallAttribution(ctx context.Context, wt, name, email string) error {
	common, err := Run(ctx, wt, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return err
	}
	gitDir, err := Run(ctx, wt, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return err
	}
	hooks := filepath.Join(common, "meowstro-hooks")
	if err := writeHook(hooks); err != nil {
		return err
	}
	if v, _ := Run(ctx, wt, "config", "--get", "core.hooksPath"); v != hooks {
		if _, err := Run(ctx, wt, "config", "core.hooksPath", hooks); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(gitDir, "meowstro-trailer"), []byte(AttributionTrailer(name, email)+"\n"), 0o644)
}
