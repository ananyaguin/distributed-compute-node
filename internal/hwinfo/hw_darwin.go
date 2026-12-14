package hwinfo

import (
	"encoding/json"
	"runtime"
	"strconv"
	"strings"
	"time"

	"dcn/internal/api"
)

func memory() (total, free int) {
	b, _ := strconv.ParseInt(strings.TrimSpace(run(5*time.Second, "sysctl", "-n", "hw.memsize")), 10, 64)
	total = int(b >> 20)
	page := 16384
	pages := 0
	for _, line := range strings.Split(run(5*time.Second, "vm_stat"), "\n") {
		if strings.Contains(line, "page size of") {
			f := strings.Fields(line)
			for i, w := range f {
				if w == "of" && i+1 < len(f) {
					page, _ = strconv.Atoi(f[i+1])
				}
			}
		}
		for _, k := range []string{"Pages free:", "Pages inactive:", "Pages speculative:"} {
			if strings.HasPrefix(line, k) {
				n, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimSpace(strings.TrimPrefix(line, k)), "."))
				pages += n
			}
		}
	}
	free = pages * page >> 20
	return
}

// gpus reports the Mac's GPU (Apple Silicon or AMD), which Blender can use through Metal.
func gpus() []api.GPU {
	var r struct {
		SP []struct {
			Model  string `json:"sppci_model"`
			Vendor string `json:"spdisplays_vendor"`
		} `json:"SPDisplaysDataType"`
	}
	json.Unmarshal([]byte(run(15*time.Second, "system_profiler", "SPDisplaysDataType", "-json")), &r)
	var gs []api.GPU
	for _, g := range r.SP {
		v := strings.ToLower(g.Vendor)
		if strings.Contains(v, "intel") {
			continue
		}
		vendor := "apple"
		if strings.Contains(v, "amd") || strings.Contains(v, "ati") {
			vendor = "amd"
		}
		gs = append(gs, api.GPU{Name: g.Model, Vendor: vendor})
	}
	return gs
}

func onBattery() bool {
	return strings.Contains(run(5*time.Second, "pmset", "-g", "batt"), "'Battery Power'")
}

// cpuNow adds up every process's CPU use, as ps reports it, over all cores.
func cpuNow() int {
	sum := 0.0
	for _, l := range strings.Fields(run(5*time.Second, "ps", "-A", "-o", "%cpu=")) {
		v, _ := strconv.ParseFloat(l, 64)
		sum += v
	}
	return min(100, int(sum/float64(runtime.NumCPU())))
}
