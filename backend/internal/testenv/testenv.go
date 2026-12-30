// Package testenv strips the environment a cat runs in from a test process, so tests that run git (or
// spawn cats) behave the same inside a cat shell as in a plain terminal. Call Clean from TestMain.
package testenv

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
)

// WrapperMarker is a line every Meowstro git wrapper script contains (see gitx.gitWrapper).
const WrapperMarker = "# Installed by Meowstro: keeps the commit attribution hook active"

// catVars are exact names a cat process inherits that change how git or the node client behave.
var catVars = []string{
	"MEOWSTRO_TRAILER", "MEOWSTRO_HOOKS", "MEOWSTRO_HOOK_CHAIN", "MEOWSTRO_NODE_URL", "MEOWSTRO_CAT_TOKEN",
	"MEOWSTRO_GIT_TOKEN", "GIT_CONFIG_COUNT", "GIT_CONFIG_PARAMETERS", "GIT_DIR", "GIT_WORK_TREE",
	"GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY", "GIT_CEILING_DIRECTORIES",
}

// Clean removes the cat's git config overrides (core.hooksPath, credential helpers), its attribution
// trailer, its node credentials and any Meowstro git wrapper directory on PATH from the process env.
func Clean() {
	for _, k := range catVars {
		os.Unsetenv(k)
	}
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "GIT_CONFIG_KEY_") || strings.HasPrefix(k, "GIT_CONFIG_VALUE_") {
			os.Unsetenv(k)
		}
	}
	os.Setenv("PATH", StripWrappers(os.Getenv("PATH")))
}

// StripWrappers drops every PATH entry whose git is a Meowstro git wrapper.
func StripWrappers(path string) string {
	var keep []string
	for _, p := range filepath.SplitList(path) {
		if p != "" && !IsWrapper(filepath.Join(p, "git")) {
			keep = append(keep, p)
		}
	}
	return strings.Join(keep, string(os.PathListSeparator))
}

// IsWrapper reports whether the file at p is a Meowstro git wrapper script.
func IsWrapper(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 256)
	n, _ := f.Read(head)
	return bytes.Contains(head[:n], []byte(WrapperMarker))
}
