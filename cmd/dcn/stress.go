package main

import (
	"flag"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"time"

	"dcn/internal/api"
	"dcn/internal/hwinfo"
)

// cmdStress keeps this machine's CPU and memory busy for a while, like a heavy program its owner
// opened: on the dashboard the machine's CPU climbs and the swarm moves new work to the others.
func cmdStress(args []string) error {
	fs := flag.NewFlagSet("stress", flag.ExitOnError)
	cpu := fs.Int("cpu", 100, "percent of this machine's cores to keep busy")
	mem := fs.String("mem", "1G", "memory to fill, like 512M or 2G")
	dur := fs.Duration("time", time.Minute, "how long")
	fs.Parse(args)
	mb, err := parseMB(*mem)
	if err != nil {
		return err
	}
	workers := max(1, runtime.NumCPU()**cpu/100)
	ctx, stop := signalContext()
	defer stop()
	for range workers {
		go func() {
			x := 1.0
			for ctx.Err() == nil {
				for i := 0; i < 1e6; i++ {
					x = x*1.0000001 + 1e-9
				}
			}
			_ = x
		}()
	}
	block := make([]byte, mb<<20)
	for i := 0; i < len(block); i += 4096 { // touch every page so it really takes memory
		block[i] = 1
	}
	fmt.Printf("busy: %d of %d cores and %d MB of memory for %s (Ctrl+C stops it)\n", workers, runtime.NumCPU(), mb, *dur)
	var info api.NodeInfo
	hwinfo.Refresh(&info)
	end := time.After(*dur)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			fmt.Println("\nstopped")
			return nil
		case <-end:
			fmt.Println("\ndone")
			runtime.KeepAlive(block)
			return nil
		case <-tick.C:
			hwinfo.Refresh(&info)
			fmt.Printf("\rCPU %3d%%   memory free %5.1f GB ", info.CPUPct, float64(info.FreeMemMB)/1024)
		}
	}
}

func parseMB(s string) (int, error) {
	s = strings.ToUpper(strings.TrimSpace(s))
	mult := 1
	switch {
	case strings.HasSuffix(s, "G"):
		mult, s = 1024, strings.TrimSuffix(s, "G")
	case strings.HasSuffix(s, "M"):
		s = strings.TrimSuffix(s, "M")
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f < 0 {
		return 0, fmt.Errorf("memory %q: use a size like 512M or 2G", s)
	}
	return int(f * float64(mult)), nil
}
