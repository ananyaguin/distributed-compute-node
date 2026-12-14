//go:build !linux && !darwin && !windows

package hwinfo

import "dcn/internal/api"

func memory() (int, int) { return 0, 0 }
func gpus() []api.GPU    { return nil }
func onBattery() bool    { return false }
