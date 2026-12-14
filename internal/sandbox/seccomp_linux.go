package sandbox

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

// Landlock only covers TCP. Without Net a seccomp filter also refuses new IPv4 and IPv6 sockets
// (UDP), stream and datagram Unix sockets (D-Bus, the systemd user manager, X11, journald), and
// io_uring, which can open sockets without the socket syscall. socketpair stays allowed: it reaches
// nothing outside the task.
// ponytail: seqpacket Unix sockets stay allowed because CUDA's cuInit makes them (MPS control); a
// local service listening on one is reachable. Landlock's Unix-socket rights can close that.
type sockFilter struct {
	code   uint16
	jt, jf uint8
	k      uint32
}

type sockFprog struct {
	len    uint16
	filter *sockFilter
}

const (
	bpfLd   = 0x20 // BPF_LD|BPF_W|BPF_ABS
	bpfJeq  = 0x15 // BPF_JMP|BPF_JEQ|BPF_K
	bpfJge  = 0x35 // BPF_JMP|BPF_JGE|BPF_K
	bpfRet  = 0x06 // BPF_RET|BPF_K
	bpfAnd  = 0x54 // BPF_ALU|BPF_AND|BPF_K
	retOK   = 0x7fff0000
	retDeny = 0x00050000 | uint32(syscall.EACCES)

	prSetSeccomp      = 22
	seccompModeFilter = 2
	sysIOUringSetup   = 425 // same on amd64 and arm64
)

func filterFor() (arch, socketNr uint32, x32 bool, ok bool) {
	switch runtime.GOARCH {
	case "amd64":
		return 0xC000003E, 41, true, true
	case "arm64":
		return 0xC00000B7, 198, false, true
	}
	return 0, 0, false, false
}

func denySockets() error {
	arch, socketNr, x32, ok := filterFor()
	if !ok {
		return nil // ponytail: other architectures keep only Landlock's TCP rule
	}
	// Built back to front so every jump lands on allow or deny, the last two instructions.
	type ins = sockFilter
	prog := []ins{
		{bpfLd, 0, 0, 4}, // arch
		{bpfJeq, 1, 0, arch},
		{bpfRet, 0, 0, retDeny}, // foreign ABI (32-bit): refuse every call
		{bpfLd, 0, 0, 0},        // syscall number
	}
	if x32 {
		prog = append(prog, ins{bpfJge, 0, 1, 0x40000000}, ins{bpfRet, 0, 0, retDeny})
	}
	prog = append(prog,
		ins{bpfJeq, 0, 1, sysIOUringSetup}, ins{bpfRet, 0, 0, retDeny},
		ins{bpfJeq, 1, 0, socketNr}, ins{bpfRet, 0, 0, retOK},
		ins{bpfLd, 0, 0, 16}, // socket's domain
		ins{bpfJeq, 7, 0, syscall.AF_INET},
		ins{bpfJeq, 6, 0, syscall.AF_INET6},
		ins{bpfJeq, 1, 0, syscall.AF_UNIX},
		ins{bpfRet, 0, 0, retOK},
		ins{bpfLd, 0, 0, 24}, // socket's type
		ins{bpfAnd, 0, 0, 0xf},
		ins{bpfJeq, 0, 1, syscall.SOCK_SEQPACKET},
		ins{bpfRet, 0, 0, retOK},
		ins{bpfRet, 0, 0, retDeny},
	)
	if _, _, e := syscall.Syscall6(syscall.SYS_PRCTL, prSetNoNewPrivs, 1, 0, 0, 0, 0); e != 0 {
		return fmt.Errorf("prctl(no_new_privs): %w", e)
	}
	fp := sockFprog{len: uint16(len(prog)), filter: &prog[0]}
	if _, _, e := syscall.Syscall(syscall.SYS_PRCTL, prSetSeccomp, seccompModeFilter, uintptr(unsafe.Pointer(&fp))); e != 0 {
		return fmt.Errorf("seccomp: %w", e)
	}
	return nil
}
