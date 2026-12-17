//go:build !windows

package main

import (
	"runtime"

	"github.com/jaimevisser/meowstro/backend/internal/core"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// appBundle finds the Meowstro.app that contains this helper (…/Meowstro.app/Contents/Library/LoginItems/MeowstroNode.app/…).
func appBundle() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if i := strings.Index(exe, ".app/Contents/Library/LoginItems/"); i > 0 {
		return exe[:i+4]
	}
	return ""
}

// appControl is the desktop app control on macOS; elsewhere (and in Docker) a shutdown only ends the node.
func appControl() core.AppControl {
	if runtime.GOOS != "darwin" {
		return nil
	}
	return macApp{app: appBundle()}
}

const uiPattern = `/Meowstro.app/Contents/MacOS/Meowstro$`

// macApp quits and relaunches the Meowstro UI app (macOS). The UI starts the node helper itself at launch
// (ensureLocalNode), and never restarts a node that died while it runs, so quitting the UI first means nothing
// races the node's exit.
type macApp struct{ app string } // app = path of Meowstro.app

func (a macApp) uiPids() []string {
	out, _ := exec.Command("pgrep", "-f", uiPattern).Output()
	return strings.Fields(string(out))
}

func (a macApp) QuitUI() {
	if len(a.uiPids()) == 0 {
		return
	}
	_ = exec.Command("osascript", "-e", `tell application "Meowstro" to quit`).Run()
	for i := 0; i < 10; i++ { // up to ~5s for a clean quit
		time.Sleep(500 * time.Millisecond)
		if len(a.uiPids()) == 0 {
			return
		}
	}
	slog.Warn("UI did not quit, killing it")
	_ = exec.Command("pkill", "-TERM", "-f", uiPattern).Run()
	time.Sleep(2 * time.Second)
	_ = exec.Command("pkill", "-KILL", "-f", uiPattern).Run()
}

// Relaunch runs `open -g <app>` after a pause (so this node has released its port) from a detached shell in its own
// session, with a scrubbed environment: a cat's XDG_CONFIG_HOME/CLAUDE_* would otherwise leak into the new node.
func (a macApp) Relaunch() {
	app := a.app
	if app == "" {
		app = "/Applications/Meowstro.app"
	}
	cmd := exec.Command("/bin/sh", "-c", `sleep 3; exec open -g "$1"`, "sh", app)
	cmd.Env = []string{"HOME=" + os.Getenv("HOME"), "USER=" + os.Getenv("USER"), "LOGNAME=" + os.Getenv("USER"),
		"PATH=/usr/bin:/bin:/usr/sbin:/sbin:/opt/homebrew/bin:/usr/local/bin"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		slog.Error("relaunch helper", "err", err)
		return
	}
	_ = cmd.Process.Release()
}
