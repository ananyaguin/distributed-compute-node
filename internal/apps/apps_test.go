package apps

import (
	"reflect"
	"strings"
	"testing"
)

func TestXpraCommand(t *testing.T) {
	got := xpraArgs(105, 40001, []string{"google-chrome", "--new-window"})
	want := []string{"start", ":105", "--daemon=no", "--start-child=google-chrome --new-window", "--exit-with-children=yes",
		"--bind-tcp=127.0.0.1:40001", "--html=on", "--mdns=no", "--pulseaudio=no", "--notifications=no", "--systemd-run=no", "--speaker=off", "--microphone=off"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%q", got)
	}
}

func TestRDPFileOpensOnlyTheApp(t *testing.T) {
	f := rdpFile("127.0.0.1:51000", `C:\Program Files\Google\Chrome\Application\chrome.exe`, "chrome")
	for _, line := range []string{"full address:s:127.0.0.1:51000", "remoteapplicationmode:i:1",
		`remoteapplicationprogram:s:C:\Program Files\Google\Chrome\Application\chrome.exe`, "remoteapplicationname:s:chrome", "drivestoredirect:s:"} {
		if !strings.Contains(f, line+"\r\n") {
			t.Errorf("missing %q in\n%s", line, f)
		}
	}
}

func TestViewerPerOS(t *testing.T) {
	has := func(names ...string) func(string) bool {
		return func(n string) bool {
			for _, x := range names {
				if x == n {
					return true
				}
			}
			return false
		}
	}
	cases := []struct {
		goos, display string
		have          func(string) bool
		want          string
	}{
		{"linux", "xpra", has("xpra"), "xpra attach tcp://127.0.0.1:9/"},
		{"linux", "xpra", has(), "browser http://127.0.0.1:9/"},
		{"windows", "xpra", has(), "browser http://127.0.0.1:9/"},
		{"windows", "rdp", has(), "mstsc FILE"},
		{"linux", "rdp", has("xfreerdp3"), "xfreerdp3 /v:127.0.0.1:9 /app:program:C:\\a.exe /cert:ignore"},
		{"linux", "rdp", has("remmina"), "remmina FILE"},
		{"darwin", "rdp", has(), "open FILE"},
		{"darwin", "vnc", has(), "open vnc://127.0.0.1:9"},
		{"linux", "vnc", has("remmina"), "remmina -c vnc://127.0.0.1:9"},
	}
	for _, c := range cases {
		v, err := viewer(c.goos, c.display, "127.0.0.1:9", `C:\a.exe`, "FILE", c.have)
		if err != nil || strings.Join(v, " ") != c.want {
			t.Errorf("%s %s: got %q %v want %q", c.goos, c.display, v, err, c.want)
		}
	}
	if _, err := viewer("linux", "rdp", "127.0.0.1:9", "", "FILE", has()); err == nil {
		t.Error("no RDP viewer on Linux should be an error that says what to install")
	}
}
