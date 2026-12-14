// Package apps runs desktop apps for other machines and shows them there. A Linux machine with
// Xpra shows single app windows; a Windows Pro machine with Remote Desktop on shows single windows
// through RDP RemoteApp; a Mac with Screen Sharing on shows its whole screen.
package apps

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"

	"dcn/internal/node"
)

// catalog: app name -> per OS, commands (Linux: names in PATH) or paths (globs) to try in order.
var catalog = map[string]map[string][]string{
	"chrome": {"linux": {"google-chrome", "google-chrome-stable", "chromium", "chromium-browser"},
		"windows": {`C:\Program Files\Google\Chrome\Application\chrome.exe`, `C:\Program Files (x86)\Google\Chrome\Application\chrome.exe`},
		"darwin":  {"/Applications/Google Chrome.app"}},
	"firefox": {"linux": {"firefox"}, "windows": {`C:\Program Files\Mozilla Firefox\firefox.exe`}, "darwin": {"/Applications/Firefox.app"}},
	"edge":    {"linux": {"microsoft-edge"}, "windows": {`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`}, "darwin": {"/Applications/Microsoft Edge.app"}},
	"code": {"linux": {"code"}, "windows": {`%LOCALAPPDATA%\Programs\Microsoft VS Code\Code.exe`, `C:\Program Files\Microsoft VS Code\Code.exe`},
		"darwin": {"/Applications/Visual Studio Code.app"}},
	"idea": {"linux": {"idea", "intellij-idea-community", "intellij-idea-ultimate"},
		"windows": {`C:\Program Files\JetBrains\IntelliJ*\bin\idea64.exe`}, "darwin": {"/Applications/IntelliJ IDEA*.app"}},
	"pycharm": {"linux": {"pycharm", "pycharm-community", "pycharm-professional"},
		"windows": {`C:\Program Files\JetBrains\PyCharm*\bin\pycharm64.exe`}, "darwin": {"/Applications/PyCharm*.app"}},
	"libreoffice": {"linux": {"libreoffice"}, "windows": {`C:\Program Files\LibreOffice\program\soffice.exe`}, "darwin": {"/Applications/LibreOffice.app"}},
	"gimp":        {"linux": {"gimp"}, "windows": {`C:\Program Files\GIMP 2\bin\gimp-2.10.exe`, `C:\Program Files\GIMP 3\bin\gimp-3.exe`}, "darwin": {"/Applications/GIMP*.app"}},
	"blender":     {"linux": {"blender"}, "windows": {`C:\Program Files\Blender Foundation\Blender*\blender.exe`}, "darwin": {"/Applications/Blender.app"}},
	"excel":       {"windows": {`C:\Program Files\Microsoft Office\root\Office16\EXCEL.EXE`}, "darwin": {"/Applications/Microsoft Excel.app"}},
	"word":        {"windows": {`C:\Program Files\Microsoft Office\root\Office16\WINWORD.EXE`}, "darwin": {"/Applications/Microsoft Word.app"}},
	"terminal":    {"linux": {"gnome-terminal", "konsole", "xfce4-terminal", "xterm"}, "windows": {`C:\Windows\System32\cmd.exe`}, "darwin": {"/System/Applications/Utilities/Terminal.app"}},
	"files":       {"linux": {"nautilus", "dolphin", "thunar"}, "windows": {`C:\Windows\explorer.exe`}, "darwin": {"/System/Library/CoreServices/Finder.app"}},
}

// Find returns the command or path of an app on this machine, or "".
func Find(app string) string {
	for _, c := range catalog[app][runtime.GOOS] {
		if runtime.GOOS == "linux" {
			if p, err := exec.LookPath(c); err == nil {
				return p
			}
			continue
		}
		m, _ := filepath.Glob(os.ExpandEnv(strings.ReplaceAll(c, "%LOCALAPPDATA%", "${LOCALAPPDATA}")))
		if len(m) > 0 {
			sort.Strings(m)
			return m[len(m)-1] // the newest version
		}
	}
	return ""
}

// Installed lists the catalogue apps found on this machine.
func Installed() []string {
	var out []string
	for name := range catalog {
		if Find(name) != "" {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// Display says how this machine can show its apps to others, or "" if it cannot.
func Display() string {
	switch runtime.GOOS {
	case "linux":
		if _, err := exec.LookPath("xpra"); err == nil {
			return "xpra"
		}
	case "windows":
		out, _ := exec.Command("reg", "query", `HKLM\System\CurrentControlSet\Control\Terminal Server`, "/v", "fDenyTSConnections").Output()
		if strings.Contains(string(out), "0x0") {
			return "rdp"
		}
	case "darwin":
		if c, err := net.DialTimeout("tcp", "127.0.0.1:5900", time.Second); err == nil {
			c.Close()
			return "vnc"
		}
	}
	return ""
}

// Why explains, for `swarm info`, what this machine needs to host apps.
func Why() string {
	switch runtime.GOOS {
	case "linux":
		return "install Xpra (https://xpra.org) to show single app windows on other machines"
	case "windows":
		return "turn on Remote Desktop (Settings > System > Remote Desktop; Windows Pro) to show apps on other machines"
	case "darwin":
		return "turn on Screen Sharing (System Settings > General > Sharing) to show this Mac's screen on other machines"
	}
	return "this OS cannot host apps"
}

func xpraArgs(display, port int, argv []string) []string {
	return []string{"start", fmt.Sprintf(":%d", display), "--daemon=no", "--start-child=" + strings.Join(argv, " "), "--exit-with-children=yes",
		fmt.Sprintf("--bind-tcp=127.0.0.1:%d", port), "--html=on", "--mdns=no", "--pulseaudio=no", "--notifications=no", "--systemd-run=no",
		"--speaker=off", "--microphone=off"}
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

func waitPort(ctx context.Context, addr string, done <-chan error) error {
	for i := 0; i < 100; i++ {
		if c, err := net.DialTimeout("tcp", addr, 200*time.Millisecond); err == nil {
			c.Close()
			return nil
		}
		select {
		case err := <-done:
			if err == nil {
				err = errors.New("exited")
			}
			return fmt.Errorf("the display server stopped while starting: %w", err)
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	return errors.New("the display server did not start within 20 seconds")
}

var nextDisplay = 100

// Starter returns the function a node uses to open apps for others. Apps get their own profile
// folder under home, so a remote Chrome never opens this machine's own logged-in profile.
func Starter(display, home string) func(context.Context, string) (*node.App, error) {
	return func(ctx context.Context, app string) (*node.App, error) {
		path := Find(app)
		if path == "" {
			return nil, fmt.Errorf("%s is not installed here", app)
		}
		switch display {
		case "xpra":
			port, err := freePort()
			if err != nil {
				return nil, err
			}
			nextDisplay++
			profile := filepath.Join(home, app)
			os.MkdirAll(profile, 0o700)
			cmd := exec.Command("xpra", xpraArgs(nextDisplay, port, []string{path})...)
			cmd.Env = append(os.Environ(), "HOME="+profile)
			newGroup(cmd)
			if err := cmd.Start(); err != nil {
				return nil, err
			}
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			stop := func() {
				signalGroup(cmd, syscall.SIGTERM)
				time.AfterFunc(5*time.Second, func() { signalGroup(cmd, syscall.SIGKILL) })
			}
			addr := fmt.Sprintf("127.0.0.1:%d", port)
			if err := waitPort(ctx, addr, done); err != nil {
				signalGroup(cmd, syscall.SIGKILL)
				return nil, err
			}
			return &node.App{Target: addr, Display: "xpra", Done: done, Stop: stop}, nil
		case "rdp":
			// Remote Desktop starts the app itself when the viewer connects (RemoteApp).
			return &node.App{Target: "127.0.0.1:3389", Display: "rdp", Program: path, Done: make(chan error), Stop: func() {}}, nil
		case "vnc":
			exec.Command("open", "-a", path).Run()
			return &node.App{Target: "127.0.0.1:5900", Display: "vnc", Done: make(chan error), Stop: func() {}}, nil
		}
		return nil, errors.New("this machine cannot show apps to others: " + Why())
	}
}

func rdpFile(addr, program, name string) string {
	lines := []string{"full address:s:" + addr, "remoteapplicationmode:i:1", "remoteapplicationprogram:s:" + program,
		"remoteapplicationname:s:" + name, "disableremoteappcapscheck:i:1", "prompt for credentials:i:1",
		"authentication level:i:0", "drivestoredirect:s:", "redirectclipboard:i:1", "screen mode id:i:1"}
	return strings.Join(lines, "\r\n") + "\r\n"
}

// viewer picks the program that shows a session on this machine. rdpPath is the .rdp file to use.
func viewer(goos, display, addr, program, rdpPath string, have func(string) bool) ([]string, error) {
	switch display {
	case "xpra":
		if have("xpra") {
			return []string{"xpra", "attach", "tcp://" + addr + "/"}, nil
		}
		return []string{"browser", "http://" + addr + "/"}, nil // Xpra's own HTML5 client
	case "rdp":
		switch {
		case goos == "windows":
			return []string{"mstsc", rdpPath}, nil
		case goos == "darwin":
			return []string{"open", rdpPath}, nil // Windows App (Microsoft Remote Desktop)
		}
		for _, x := range []string{"xfreerdp3", "xfreerdp", "sdl-freerdp3"} {
			if have(x) {
				return []string{x, "/v:" + addr, "/app:program:" + program, "/cert:ignore"}, nil
			}
		}
		if have("remmina") {
			return []string{"remmina", rdpPath}, nil
		}
		return nil, errors.New("install an RDP viewer to show Windows apps: sudo apt install freerdp3-x11 (or Remmina)")
	case "vnc":
		switch {
		case goos == "darwin":
			return []string{"open", "vnc://" + addr}, nil
		case have("remmina"):
			return []string{"remmina", "-c", "vnc://" + addr}, nil
		}
		return nil, errors.New("install a VNC viewer (Remmina, TigerVNC) and connect it to vnc://" + addr)
	}
	return nil, fmt.Errorf("unknown display %q", display)
}

// Viewer starts the program that shows the session. The returned command has started; for viewers
// that hand off to another program (a browser, `open`), it exits at once.
func Viewer(display, addr, program, app string) (*exec.Cmd, error) {
	rdp := filepath.Join(os.TempDir(), "dcn-"+app+".rdp")
	if display == "rdp" {
		if err := os.WriteFile(rdp, []byte(rdpFile(addr, program, app)), 0o600); err != nil {
			return nil, err
		}
	}
	have := func(n string) bool { _, err := exec.LookPath(n); return err == nil }
	argv, err := viewer(runtime.GOOS, display, addr, program, rdp, have)
	if err != nil {
		return nil, err
	}
	if argv[0] == "browser" {
		argv = OpenURL(argv[1])
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	return cmd, cmd.Start()
}

// OpenURL is the command that opens a web address in the default browser.
func OpenURL(u string) []string {
	switch runtime.GOOS {
	case "windows":
		return []string{"rundll32", "url.dll,FileProtocolHandler", u}
	case "darwin":
		return []string{"open", u}
	}
	return []string{"xdg-open", u}
}
