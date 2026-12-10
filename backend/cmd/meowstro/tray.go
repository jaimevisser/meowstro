//go:build tray

package main

import (
	"context"
	_ "embed"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"fyne.io/systray"
)

//go:embed icon.png
var trayIcon []byte

const launchAgentLabel = "nl.meowstro.node"

func launchAgentPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", launchAgentLabel+".plist")
}

func launchAtLoginEnabled() bool { _, err := os.Stat(launchAgentPath()); return err == nil }

func setLaunchAtLogin(on bool) error {
	p := launchAgentPath()
	if !on {
		exec.Command("launchctl", "unload", p).Run()
		return os.Remove(p)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	// Point at the helper bundle's executable; launchd starts it at login.
	plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>%s</string>
<key>ProgramArguments</key><array><string>%s</string><string>serve</string></array>
<key>RunAtLoad</key><true/><key>KeepAlive</key><false/>
</dict></plist>
`, launchAgentLabel, exe)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(plist), 0o644)
}

// uiApp finds the Meowstro.app that contains this helper (Contents/Library/LoginItems/MeowstroNode.app/Contents/MacOS/meowstro).
func uiApp() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if i := strings.Index(exe, ".app/Contents/Library/LoginItems/"); i > 0 {
		return exe[:i+4]
	}
	return ""
}

// runApp runs the node with a menu-bar icon.
func runApp(o options) error {
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	systray.Run(func() {
		systray.SetTemplateIcon(trayIcon, trayIcon)
		systray.SetTooltip("Meowstro node")
		status := systray.AddMenuItem("Starting…", "")
		status.Disable()
		systray.AddSeparator()
		open := systray.AddMenuItem("Open Meowstro", "")
		data := systray.AddMenuItem("Open data folder", "")
		login := systray.AddMenuItemCheckbox("Launch at login", "", launchAtLoginEnabled())
		systray.AddSeparator()
		quit := systray.AddMenuItem("Quit node", "")
		go func() {
			err := serve(o, func(addr string) { status.SetTitle("Running · " + addr) })
			errc <- err
			systray.Quit()
		}()
		go func() {
			for {
				select {
				case <-open.ClickedCh:
					if app := uiApp(); app != "" {
						exec.Command("open", app).Start()
					} else {
						exec.Command("open", "-a", "Meowstro").Start()
					}
				case <-data.ClickedCh:
					exec.Command("open", o.data).Start()
				case <-login.ClickedCh:
					if err := setLaunchAtLogin(!login.Checked()); err != nil {
						slog.Error("launch at login", "err", err)
					} else if login.Checked() {
						login.Uncheck()
					} else {
						login.Check()
					}
				case <-quit.ClickedCh:
					cancel()
					systray.Quit()
					return
				case <-ctx.Done():
					return
				}
			}
		}()
	}, func() {})
	select {
	case err := <-errc:
		return err
	default:
		return nil
	}
}
