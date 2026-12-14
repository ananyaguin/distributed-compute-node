package hwinfo

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"dcn/internal/api"
)

func memory() (total, free int) {
	b, _ := os.ReadFile("/proc/meminfo")
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		kb, _ := strconv.Atoi(f[1])
		switch f[0] {
		case "MemTotal:":
			total = kb / 1024
		case "MemAvailable:":
			free = kb / 1024
		}
	}
	return
}

func gpus() []api.GPU { return nvidia() }

func onBattery() bool {
	dirs, _ := filepath.Glob("/sys/class/power_supply/*")
	for _, d := range dirs {
		t, _ := os.ReadFile(filepath.Join(d, "type"))
		s, _ := os.ReadFile(filepath.Join(d, "status"))
		if strings.TrimSpace(string(t)) == "Battery" && strings.TrimSpace(string(s)) == "Discharging" {
			return true
		}
	}
	return false
}
