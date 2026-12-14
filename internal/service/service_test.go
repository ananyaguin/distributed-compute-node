package service

import (
	"strings"
	"testing"
)

func TestSystemdUnit(t *testing.T) {
	u := systemdUnit("/home/a b/.local/bin/dcn", []string{"node"})
	for _, want := range []string{`ExecStart="/home/a b/.local/bin/dcn" node`, "Restart=always", "WantedBy=default.target", "Nice=10"} {
		if !strings.Contains(u, want+"\n") {
			t.Errorf("missing %q in\n%s", want, u)
		}
	}
}

func TestLaunchAgent(t *testing.T) {
	p := launchAgent(Label, "/usr/local/bin/dcn", []string{"up"}, "/Users/x/Library/Logs/dcn.log", true)
	for _, want := range []string{"<string>/usr/local/bin/dcn</string>", "<string>up</string>", "<key>KeepAlive</key>", "<string>/Users/x/Library/Logs/dcn.log</string>", "<string>" + Label + "</string>"} {
		if !strings.Contains(p, want) {
			t.Errorf("missing %q in\n%s", want, p)
		}
	}
}

func TestScheduledTask(t *testing.T) {
	a := schtasksArgs(`C:\Users\x\AppData\Local\dcn\dcn.exe`, []string{"node"})
	got := strings.Join(a, "|")
	want := `/Create|/F|/SC|ONLOGON|/RL|LIMITED|/TN|dcn|/TR|conhost.exe --headless "C:\Users\x\AppData\Local\dcn\dcn.exe" node`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestAutostartEntry(t *testing.T) {
	d := desktopEntry("/usr/bin/dcn")
	for _, want := range []string{"Exec=\"/usr/bin/dcn\" app --background", "Name=SWARM AI", "Icon=swarm-ai", "X-GNOME-Autostart-enabled=true"} {
		if !strings.Contains(d, want+"\n") {
			t.Errorf("missing %q in\n%s", want, d)
		}
	}
	got := strings.Join(runKeyArgs(`C:\Users\x\AppData\Local\Programs\SWARM AI\swarm-app.exe`), "|")
	want := `add|HKCU\Software\Microsoft\Windows\CurrentVersion\Run|/v|SWARM AI|/t|REG_SZ|/d|"C:\Users\x\AppData\Local\Programs\SWARM AI\swarm-app.exe" app --background|/f`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}
