package core

import (
	"context"
	"os/exec"
	"testing"
)

// A login item starts with a minimal PATH; tools installed by Homebrew (gh, docker) must still be found.
func TestCLIToolsFoundOutsideProcessPath(t *testing.T) {
	want, err := exec.LookPath("gh")
	if err != nil {
		t.Skip("gh not installed on this machine")
	}
	t.Setenv("PATH", "/usr/bin:/bin:/usr/sbin:/sbin")
	if !has("gh") {
		t.Fatalf("has(gh) is false with a minimal PATH (gh is at %s)", want)
	}
	if out, err := cliCommand(context.Background(), "gh", "--version").Output(); err != nil || len(out) == 0 {
		t.Fatalf("cliCommand gh --version: %q %v", out, err)
	}
}
