package sandbox

// Landlock (Linux 5.13+) lets an unprivileged process give up access to the file system and, from
// ABI 4 (Linux 6.7), to TCP. dcn re-runs itself as a launcher (DCN_SANDBOX set), which restricts
// itself and then execs the task, so the task and all its children are confined.

import (
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"syscall"
	"unsafe"
)

const (
	sysCreateRuleset = 444 // same number on every Linux architecture
	sysAddRule       = 445
	sysRestrictSelf  = 446

	createRulesetVersion = 1
	rulePathBeneath      = 1
	prSetNoNewPrivs      = 38
	oPath                = 0x200000

	fsExecute   = 1 << 0
	fsWriteFile = 1 << 1
	fsReadFile  = 1 << 2
	fsReadDir   = 1 << 3
	fsRefer     = 1 << 13
	fsTruncate  = 1 << 14
	fsIoctlDev  = 1 << 15

	netBindTCP    = 1 << 0
	netConnectTCP = 1 << 1
)

var abiOnce = sync.OnceValue(func() int {
	v, _, e := syscall.Syscall(sysCreateRuleset, 0, 0, createRulesetVersion)
	if e != 0 {
		return 0
	}
	return int(v)
})

func landlockABI() int { return abiOnce() }

// Level says how tasks are confined on this machine.
func Level() string {
	if v := landlockABI(); v > 0 {
		return fmt.Sprintf("landlock v%d (files) and seccomp (network and local sockets)", v)
	}
	return "seccomp only (kernel without Landlock): tasks can read your files"
}

func fsAll(abi int) uint64 {
	all := uint64(1<<13 - 1) // ABI 1: execute .. make_sym
	if abi >= 2 {
		all |= fsRefer
	}
	if abi >= 3 {
		all |= fsTruncate
	}
	if abi >= 5 {
		all |= fsIoctlDev
	}
	return all
}

const fileRights = fsExecute | fsWriteFile | fsReadFile | fsTruncate | fsIoctlDev

// rules is what the launcher receives from the node.
type rules struct {
	Exe   string   `json:"exe"`
	Read  []string `json:"read"`
	Write []string `json:"write"`
	Net   bool     `json:"net"`
}

// systemRead are the folders programs need to load themselves and their libraries. Home folders,
// /tmp, /mnt and /media are not among them.
var systemRead = []string{"/usr", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/libx32", "/etc", "/opt",
	"/proc", "/sys", "/run", "/snap", "/var/lib/snapd", "/nix", "/gnu", "/var/lib/flatpak"}

// systemWrite: /dev for /dev/null, /dev/shm and GPU devices; /proc/self (resolved when the rule is
// made, so it is the task's own /proc/<pid>) because CUDA writes there.
// ponytail: children get no /proc write rule; a GPU program started by a task's child may fail.
var systemWrite = []string{"/dev", "/proc/self"}

type rulesetAttr struct {
	fs, net uint64
}

type pathBeneath struct {
	allowed uint64
	fd      int32
} // the kernel reads the first 12 bytes (a packed struct)

func restrict(r rules) error {
	abi := landlockABI()
	if abi == 0 {
		return nil
	}
	attr := rulesetAttr{fs: fsAll(abi)}
	size := uintptr(8)
	if abi >= 4 {
		size = 16
		if !r.Net {
			attr.net = netBindTCP | netConnectTCP // handled with no rule: denied
		}
	}
	fd, _, e := syscall.Syscall(sysCreateRuleset, uintptr(unsafe.Pointer(&attr)), size, 0)
	if e != 0 {
		return fmt.Errorf("landlock_create_ruleset: %w", e)
	}
	defer syscall.Close(int(fd))
	add := func(path string, rights uint64) error {
		st, err := os.Stat(path)
		if err != nil {
			return nil // missing folders need no rule
		}
		if !st.IsDir() {
			rights &= fileRights
		}
		pfd, err := syscall.Open(path, oPath|syscall.O_CLOEXEC, 0)
		if err != nil {
			return nil
		}
		defer syscall.Close(pfd)
		pb := pathBeneath{allowed: rights & attr.fs, fd: int32(pfd)}
		if _, _, e := syscall.Syscall6(sysAddRule, fd, rulePathBeneath, uintptr(unsafe.Pointer(&pb)), 0, 0, 0); e != 0 {
			return fmt.Errorf("landlock_add_rule %s: %w", path, e)
		}
		return nil
	}
	read := uint64(fsExecute | fsReadFile | fsReadDir)
	for _, p := range append(append([]string{}, systemRead...), r.Read...) {
		if err := add(p, read); err != nil {
			return err
		}
	}
	for _, p := range append(append([]string{}, systemWrite...), r.Write...) {
		if err := add(p, attr.fs); err != nil {
			return err
		}
	}
	if _, _, e := syscall.Syscall6(syscall.SYS_PRCTL, prSetNoNewPrivs, 1, 0, 0, 0, 0); e != 0 {
		return fmt.Errorf("prctl(no_new_privs): %w", e)
	}
	if _, _, e := syscall.Syscall(sysRestrictSelf, fd, 0, 0); e != 0 {
		return fmt.Errorf("landlock_restrict_self: %w", e)
	}
	return nil
}

const envKey = "DCN_SANDBOX"

// The launcher runs before main (or tests) in any program that links this package.
func init() {
	spec := os.Getenv(envKey)
	if spec == "" {
		return
	}
	var r rules
	if err := json.Unmarshal([]byte(spec), &r); err != nil {
		fmt.Fprintln(os.Stderr, "dcn sandbox:", err)
		os.Exit(126)
	}
	if err := restrict(r); err != nil {
		fmt.Fprintln(os.Stderr, "dcn sandbox:", err)
		os.Exit(126)
	}
	if !r.Net {
		if err := denySockets(); err != nil {
			fmt.Fprintln(os.Stderr, "dcn sandbox:", err)
			os.Exit(126)
		}
	}
	env := []string{}
	for _, kv := range os.Environ() {
		if len(kv) < len(envKey)+1 || kv[:len(envKey)+1] != envKey+"=" {
			env = append(env, kv)
		}
	}
	args := os.Args[1:]
	err := syscall.Exec(r.Exe, args, env)
	fmt.Fprintf(os.Stderr, "dcn sandbox: cannot run %s: %v\n", r.Exe, err)
	os.Exit(127)
}
