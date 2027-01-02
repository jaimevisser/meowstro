package core

import (
	"strings"
	"testing"
)

func TestInstallerEnvIsCleanAndDropsHooksBin(t *testing.T) {
	t.Parallel()
	env := map[string]string{"HOME": "/Users/c", "USER": "c", "XDG_CONFIG_HOME": "/acct/.config", "CLAUDE_CONFIG_DIR": "/acct"}
	got := installerEnv(func(k string) string { return env[k] }, "/data/hooks-bin:/opt/homebrew/bin:/other/hooks-bin:/usr/bin", "/data/hooks-bin", "/state", "http://127.0.0.1:7777")
	want := []string{"HOME=/Users/c", "USER=c", "LOGNAME=c", "LANG=en_US.UTF-8", "PATH=/opt/homebrew/bin:/usr/bin", "MEOWSTRO_STATE=/state", "MEOWSTRO_URL=http://127.0.0.1:7777"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("env:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if got := installerEnv(func(string) string { return "" }, "/usr/bin", "/h", "", "unix:///sock"); len(got) != 5 {
		t.Fatalf("no state dir / non-http url: %v", got)
	}
}
