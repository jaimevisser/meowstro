package deploy

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// startDetached starts the installer in its own session (Setsid) with exactly spec.Env, stdin from /dev/null and
// stdout/stderr appended to spec.LogPath, so it survives this node stopping (the script shuts the node down). The
// script path is executed directly: no shell, nothing interpolated.
func startDetached(spec InstallSpec) (Process, error) {
	f, err := os.OpenFile(spec.LogPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return Process{}, err
	}
	defer f.Close()
	cmd := exec.Command(spec.Script)
	cmd.Dir = spec.Dir
	cmd.Env = spec.Env
	cmd.Stdout, cmd.Stderr = f, f
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return Process{}, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	return Process{PID: cmd.Process.Pid, Done: done}, nil
}

// ghAuthStatus runs `gh auth status` with the node's environment minus XDG_CONFIG_HOME (a cat's account home must
// not decide where gh looks for its login). A missing gh is not a failure of the deploy.
func ghAuthStatus(ctx context.Context) (string, error) {
	gh, err := exec.LookPath("gh")
	if err != nil {
		for _, p := range []string{"/opt/homebrew/bin/gh", "/usr/local/bin/gh"} {
			if st, e := os.Stat(p); e == nil && !st.IsDir() {
				gh, err = p, nil
				break
			}
		}
	}
	if err != nil {
		return "gh not installed (skipped)", nil
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, gh, "auth", "status")
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "XDG_CONFIG_HOME=") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// pidAlive reports whether pid runs (signal 0; EPERM means it exists but is someone else's).
func pidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
