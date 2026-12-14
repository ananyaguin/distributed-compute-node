package hwinfo

import (
	"syscall"
	"unsafe"

	"dcn/internal/api"
)

var (
	kernel32          = syscall.NewLazyDLL("kernel32.dll")
	globalMemStatus   = kernel32.NewProc("GlobalMemoryStatusEx")
	systemPowerStatus = kernel32.NewProc("GetSystemPowerStatus")
)

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

func memory() (total, free int) {
	var m memoryStatusEx
	m.Length = uint32(unsafe.Sizeof(m))
	if r, _, _ := globalMemStatus.Call(uintptr(unsafe.Pointer(&m))); r == 0 {
		return 0, 0
	}
	return int(m.TotalPhys >> 20), int(m.AvailPhys >> 20)
}

func gpus() []api.GPU { return nvidia() }

type powerStatus struct {
	ACLineStatus        byte
	BatteryFlag         byte
	BatteryLifePercent  byte
	SystemStatusFlag    byte
	BatteryLifeTime     uint32
	BatteryFullLifeTime uint32
}

func onBattery() bool {
	var p powerStatus
	if r, _, _ := systemPowerStatus.Call(uintptr(unsafe.Pointer(&p))); r == 0 {
		return false
	}
	return p.ACLineStatus == 0
}
