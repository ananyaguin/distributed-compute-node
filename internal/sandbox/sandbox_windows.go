package sandbox

import (
	"os/exec"
	"syscall"
	"unsafe"
)

// Windows has no unprivileged file confinement that ordinary programs survive, so tasks run as
// this user at idle priority inside a Job Object: a memory cap, and the whole tree dies together.

const (
	createNewProcessGroup = 0x00000200
	idlePriorityClass     = 0x00000040

	jobObjectExtendedLimitInformation = 9
	limitJobMemory                    = 0x00000200
	limitKillOnJobClose               = 0x00002000
	processSetQuota                   = 0x0100
	processTerminate                  = 0x0001
)

var (
	kernel32                = syscall.NewLazyDLL("kernel32.dll")
	createJobObject         = kernel32.NewProc("CreateJobObjectW")
	setInformationJobObject = kernel32.NewProc("SetInformationJobObject")
	assignProcessToJob      = kernel32.NewProc("AssignProcessToJobObject")
	terminateJobObject      = kernel32.NewProc("TerminateJobObject")
)

type ioCounters struct{ a, b, c, d, e, f uint64 }

type basicLimit struct {
	perProcessUserTimeLimit int64
	perJobUserTimeLimit     int64
	limitFlags              uint32
	minimumWorkingSetSize   uintptr
	maximumWorkingSetSize   uintptr
	activeProcessLimit      uint32
	affinity                uintptr
	priorityClass           uint32
	schedulingClass         uint32
}

type extendedLimit struct {
	basic                 basicLimit
	io                    ioCounters
	processMemoryLimit    uintptr
	jobMemoryLimit        uintptr
	peakProcessMemoryUsed uintptr
	peakJobMemoryUsed     uintptr
}

func Level() string { return "Windows job object (memory cap; files not confined)" }

func command(sp Spec) (*exec.Cmd, error) { return exec.Command(sp.Argv[0], sp.Argv[1:]...), nil }

func prepare(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNewProcessGroup | idlePriorityClass}
}

// afterStart puts the task in a job. A child started in the first instant may escape the job; the
// process itself is still killed on stop.
func afterStart(cmd *exec.Cmd, sp Spec) any {
	job, _, _ := createJobObject.Call(0, 0)
	if job == 0 {
		return nil
	}
	var lim extendedLimit
	lim.basic.limitFlags = limitKillOnJobClose
	if sp.MemMB > 0 {
		lim.basic.limitFlags |= limitJobMemory
		lim.jobMemoryLimit = uintptr(sp.MemMB) << 20
	}
	setInformationJobObject.Call(job, jobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&lim)), unsafe.Sizeof(lim))
	h, err := syscall.OpenProcess(processSetQuota|processTerminate, false, uint32(cmd.Process.Pid))
	if err == nil {
		assignProcessToJob.Call(job, uintptr(h))
		syscall.CloseHandle(h)
	}
	return syscall.Handle(job)
}

func killTree(cmd *exec.Cmd, job any) {
	if h, ok := job.(syscall.Handle); ok && h != 0 {
		terminateJobObject.Call(uintptr(h), 1)
		syscall.CloseHandle(h)
	}
	cmd.Process.Kill()
}

func watchMemory(pid, mb int, over chan struct{}) func() { return func() {} } // the job enforces it
