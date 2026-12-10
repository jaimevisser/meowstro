package core

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var (
	pathOnce sync.Once
	cliPATH  string
)

// CLIPath returns the PATH used to find and run provider CLIs. Apps started from Finder/launchd get a minimal
// PATH, so it is merged with the user's login-shell PATH and the usual install locations.
func CLIPath() string {
	pathOnce.Do(func() {
		seen := map[string]bool{}
		var dirs []string
		add := func(list string) {
			for _, d := range filepath.SplitList(list) {
				if d != "" && !seen[d] {
					seen[d] = true
					dirs = append(dirs, d)
				}
			}
		}
		add(os.Getenv("PATH"))
		if sh := os.Getenv("SHELL"); sh != "" {
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			out, err := exec.CommandContext(ctx, sh, "-ilc", `printf '__PATH__%s__PATH__' "$PATH"`).Output()
			cancel()
			if err == nil {
				if i := strings.Index(string(out), "__PATH__"); i >= 0 {
					rest := string(out)[i+8:]
					if j := strings.Index(rest, "__PATH__"); j >= 0 {
						add(rest[:j])
					}
				}
			}
		}
		home, _ := os.UserHomeDir()
		for _, d := range []string{filepath.Join(home, ".local", "bin"), filepath.Join(home, ".claude", "local"), filepath.Join(home, ".npm-global", "bin"),
			filepath.Join(home, ".bun", "bin"), "/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin"} {
			add(d)
		}
		cliPATH = strings.Join(dirs, string(os.PathListSeparator))
	})
	return cliPATH
}

// LookCLI finds an executable by name on CLIPath ("" if missing). Names containing a slash are checked directly.
func LookCLI(name string) string {
	if name == "" {
		return ""
	}
	if strings.Contains(name, "/") {
		if st, err := os.Stat(name); err == nil && !st.IsDir() {
			return name
		}
		return ""
	}
	for _, d := range filepath.SplitList(CLIPath()) {
		p := filepath.Join(d, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}
