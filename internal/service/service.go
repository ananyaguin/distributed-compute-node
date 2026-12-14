// Package service starts dcn when the user logs in: a systemd user unit on Linux, a LaunchAgent on
// macOS, a logon scheduled task on Windows. None needs administrator rights.
package service

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const Label = "net.dcn.node"

func systemdUnit(exe string, args []string) string {
	return fmt.Sprintf(`[Unit]
Description=dcn: share this machine's CPU and GPU with your cluster
After=network-online.target

[Service]
ExecStart=%s %s
Restart=always
RestartSec=5
Nice=10

[Install]
WantedBy=default.target
`, strconv.Quote(exe), strings.Join(args, " "))
}

func launchAgent(label, exe string, args []string, logPath string, keepAlive bool) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>` + label + `</string>
  <key>ProgramArguments</key>
  <array>
`)
	for _, a := range append([]string{exe}, args...) {
		fmt.Fprintf(&b, "    <string>%s</string>\n", xmlEscape(a))
	}
	b.WriteString(`  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><` + strconv.FormatBool(keepAlive) + `/>
  <key>ProcessType</key><string>Background</string>
  <key>StandardOutPath</key><string>` + xmlEscape(logPath) + `</string>
  <key>StandardErrorPath</key><string>` + xmlEscape(logPath) + `</string>
</dict>
</plist>
`)
	return b.String()
}

func xmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

func schtasksArgs(exe string, args []string) []string {
	return []string{"/Create", "/F", "/SC", "ONLOGON", "/RL", "LIMITED", "/TN", "dcn", "/TR",
		fmt.Sprintf(`conhost.exe --headless "%s" %s`, exe, strings.Join(args, " "))}
}

func run(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Install makes `swarm <args>` start at login now and from now on.
func Install(args []string) (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return "", err
	}
	home, _ := os.UserHomeDir()
	switch runtime.GOOS {
	case "linux":
		p := filepath.Join(home, ".config", "systemd", "user", "dcn.service")
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(systemdUnit(exe, args)), 0o644); err != nil {
			return "", err
		}
		if err := run("systemctl", "--user", "daemon-reload"); err != nil {
			return "", err
		}
		if err := run("systemctl", "--user", "enable", "--now", "dcn.service"); err != nil {
			return "", err
		}
		run("loginctl", "enable-linger") // keep running after logout; fine if refused
		return "started; logs: journalctl --user -u dcn -f", nil
	case "darwin":
		p := filepath.Join(home, "Library", "LaunchAgents", Label+".plist")
		logPath := filepath.Join(home, "Library", "Logs", "dcn.log")
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(launchAgent(Label, exe, args, logPath, true)), 0o644); err != nil {
			return "", err
		}
		run("launchctl", "unload", p)
		if err := run("launchctl", "load", "-w", p); err != nil {
			return "", err
		}
		return "started; logs: " + logPath, nil
	case "windows":
		if err := run("schtasks", schtasksArgs(exe, args)...); err != nil {
			return "", err
		}
		if err := run("schtasks", "/Run", "/TN", "dcn"); err != nil {
			return "", err
		}
		return "started; it runs in the background at every login (Task Scheduler, task \"dcn\")", nil
	}
	return "", errors.New("starting at login is not supported on " + runtime.GOOS)
}

// Remove stops dcn and stops it starting at login.
func Remove() error {
	home, _ := os.UserHomeDir()
	switch runtime.GOOS {
	case "linux":
		run("systemctl", "--user", "disable", "--now", "dcn.service")
		return os.Remove(filepath.Join(home, ".config", "systemd", "user", "dcn.service"))
	case "darwin":
		p := filepath.Join(home, "Library", "LaunchAgents", Label+".plist")
		run("launchctl", "unload", "-w", p)
		return os.Remove(p)
	case "windows":
		run("schtasks", "/End", "/TN", "dcn")
		return run("schtasks", "/Delete", "/F", "/TN", "dcn")
	}
	return errors.New("not supported on " + runtime.GOOS)
}

func desktopEntry(exe string) string {
	return fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=SWARM AI
Comment=Share this computer's CPU and GPU with your other computers
Exec=%s app --background
Icon=swarm-ai
Terminal=false
X-GNOME-Autostart-enabled=true
`, strconv.Quote(exe))
}

func runKeyArgs(exe string) []string {
	return []string{"add", `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`, "/v", "SWARM AI", "/t", "REG_SZ", "/d", `"` + exe + `" app --background`, "/f"}
}

// Autostart makes the swarm app (this executable) start in the background at every login. It takes
// effect at the next login: the app calling it is already running.
func Autostart() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return err
	}
	home, _ := os.UserHomeDir()
	switch runtime.GOOS {
	case "linux":
		p := filepath.Join(home, ".config", "autostart", "swarm-ai.desktop")
		os.MkdirAll(filepath.Dir(p), 0o755)
		return os.WriteFile(p, []byte(desktopEntry(exe)), 0o644)
	case "darwin":
		p := filepath.Join(home, "Library", "LaunchAgents", "net.swarm-ai.app.plist")
		os.MkdirAll(filepath.Dir(p), 0o755)
		return os.WriteFile(p, []byte(launchAgent("net.swarm-ai.app", exe, []string{"app", "--background"}, filepath.Join(home, "Library", "Logs", "dcn.log"), false)), 0o644)
	case "windows":
		return run("reg", runKeyArgs(exe)...)
	}
	return nil
}
