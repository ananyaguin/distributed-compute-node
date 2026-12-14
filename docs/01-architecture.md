# 1. System architecture and feasibility

## 1.1 What the product is

A program you install on every computer you control (a lab, an office, your own PCs). Machines link
over the local network or the internet. When someone has a heavy job, such as rendering an
animation, transcoding a video or reading a box of scanned pages, the job is cut into tasks and the
tasks run on whichever linked machines have spare capacity. Results come back to the person who
asked.

Decisions already made:

- **Jobs, not running programs.** No operating system can move a running program to another
  machine: its memory, open files, GPU state and system calls only exist on that computer, and a
  network round trip (0.2 ms on a LAN, 20 to 80 ms over the internet) is 2,000 to 800,000 times
  slower than reading memory (about 100 ns). Every working system (HTCondor, BOINC, Flamenco,
  Incredibuild, Ray) moves jobs: a program, its input files and its settings, and returns output
  files.
- **Ready-made app jobs first.** The product ships "runners" for heavy everyday tools: Blender frame
  rendering, ffmpeg video transcoding and Tesseract OCR. The user picks a file and a runner; they
  write no code.
- **Machines you control.** Every machine joins with an invite from the cluster's admin and every
  connection checks both sides' certificates. Jobs are still sandboxed, because the person sitting
  at a lab PC is often not the person who sent the job, and input files (a `.blend`, a video) can
  be malicious or simply broken.

Prior art to be honest about: HTCondor has used idle university lab machines since 1988 and runs on
all three OSes. What this project adds is the experience: one installer, an invite code instead of a
config file, runners that know how to split and merge real jobs, and a scheduler that learns each
machine's speed and habits. Section 2 compares building on HTCondor against building our own core.

## 1.2 What is realistic and what is not

A task is worth sending to another machine when the time it saves is larger than the time it costs
to move:

```
send if   W / s_local  >  (D_in + D_out) / B  +  k * RTT  +  W / s_remote  +  queue wait
W = work, s = machine speed, D = bytes moved, B = bandwidth, k = round trips per task
```

Measured or typical values for the three first runners:

| Task | Compute on 1 machine | Moves in / out | LAN, 1 Gbit/s (~110 MB/s) | Internet, 20 Mbit/s up (~2.5 MB/s) |
|---|---|---|---|---|
| Blender frame, 1080p Cycles | 30 s to 5 min | 50 to 500 MB scene once (cached), 5 to 30 MB image | Excellent: scene 0.5 to 5 s once, image 0.1 s | Good: scene 20 s to 3 min once, image 2 to 12 s per frame |
| ffmpeg, 1 min of 1080p H.264 to H.265 | 1 to 4 min | about 100 MB in, 30 MB out | Good: about 1 s each way | Poor: 40 s up, 12 s down; worth it only for slow presets |
| OCR, 1 page | 2 to 5 s | 100 to 500 KB in, 5 KB out | Excellent | Excellent: 0.2 s |
| C/C++ compile, 1 file (later, not MVP) | 0.3 to 3 s | 1 to 5 MB preprocessed | Good (distcc works) | Poor |

Bottlenecks that decide the design:

- **Bytes moved per second of compute.** Rendering and OCR are cheap to move; video is borderline on
  the internet. The scheduler knows each runner's bytes-per-second-of-work and keeps borderline
  tasks local or on LAN peers when the uplink is slow.
- **The sender's uplink.** If 20 machines download a 500 MB scene from one laptop on Wi-Fi, the
  laptop's link is the limit (500 MB x 20 = 10 GB, about 3 minutes even at 60 MB/s). Content-addressed
  caching means each machine downloads it once per job; in phase 3, machines fetch from each other.
- **Serialization.** Control messages are tiny protobufs. Bulk data travels as raw bytes over HTTP/2
  streams, never inside JSON or base64 (ComputeLink pays a 33% base64 tax on every result; this does
  not).
- **Start-up cost per task.** Starting a process costs 5 to 50 ms (more on Windows, where Defender
  scans every new executable and file). Tasks shorter than about 1 s are batched (several OCR pages
  per task) so this stays under 5%.
- **Split and merge are serial.** Cutting a video into segments and joining the results, or packing a
  scene, runs on one machine. Amdahl's law caps the speed-up: if 5% of a job is serial, 20 machines
  give at most 10.3x.
- **Stragglers.** The job is done when its slowest task is done. One laptop that throttles on
  battery can double a job's time. Section 3 covers backup copies of slow tasks.
- **What the OS will not give you.** No OS gives a hard guarantee that a background process will not
  slow the foreground at all: shared caches, memory bandwidth, the second hyper-thread of a core and
  heat all leak. The design limits the damage (section 1.5); it cannot reach zero.

Not realistic, and out of scope: sharing a running game or IDE, GPU sharing with a hard limit on
consumer GPUs, splitting one ffmpeg or Blender process's threads across machines, and any task that
needs a reply in under about 10 ms.

## 1.3 Node topology

Every machine runs the same program, `dcnd`. One of them also has the **hub** role.

```
            +-------------------- hub (any node, or a small VPS) --------------------+
            | node registry | job queue | scheduler | leases | blob cache | SQLite    |
            +-------^-----------------^-----------------^-------------------^-------+
                    | mTLS gRPC stream (node always dials out)              |
        +-----------+---+         +---+-----------+         +--------------+---+
        | node: lab PC  |  <----> | node: laptop  |  <----> | node: home PC    |
        | governor,     |  blobs  | (also submits |  blobs  | over internet,   |
        | sandbox,      |  on LAN | jobs)         |  phase 3| through hub      |
        | runners       |         |               |         |                  |
        +---------------+         +---------------+         +------------------+
```

**Coordinator-assisted, not peer-to-peer.** A cluster of 2 to 100 machines gains nothing from a
DHT or gossip protocol, and loses a single, consistent answer to "who is running task 17 right now".
A central queue gives exactly-once result commit, fair sharing and a global view for the scheduler,
at the cost of one important process, which is handled by persistence and fast restart (below), not
by distributed consensus.

**Nodes always dial the hub.** This is the single decision that makes the internet work: a node
behind home NAT, a college firewall or a phone hotspot can always open an outbound connection, so
it never needs an open port. The hub needs one reachable address: its LAN IP, a public VPS, or a
tailnet address (section 2).

**Discovery.**

1. LAN: the hub advertises `_dcn._tcp` over mDNS/DNS-SD with its cluster ID and certificate
   fingerprint in the TXT record. Nodes with an invite find it without typing an address.
2. Fallback: the invite contains the hub's addresses. College and office Wi-Fi often blocks
   multicast, and some access points block traffic between clients entirely ("client isolation");
   then only a hub on a wired machine or a VPS works, and the UI says so plainly.
3. Internet: the invite contains the hub's public or tailnet address.

**Work flow: pull, with leases.** A node with free slots asks for work; the hub answers with tasks
and a lease (30 s, renewed by heartbeats every 3 s). This is ComputeLink's model, proven: slow
machines take less, fast ones take more, and nobody has to predict capacity up front. Work stealing
between nodes is unnecessary with a central queue; the hub re-hands tasks instead.

**Heartbeats and failure.**

- A node that misses 3 heartbeats (9 s) is suspect; after a grace period of 30 s its leases expire
  and its tasks return to the queue. A laptop whose lid closed comes back with stale attempt numbers
  and its late results are rejected (attempt IDs, exactly as in ComputeLink).
- Results are committed exactly once: the first valid result for the current attempt wins, and
  duplicates are acknowledged and dropped. Every message that changes state carries an idempotency
  key, so a retry after a timeout is safe.
- A task that fails on 3 different machines is marked failed with its logs, so one poison file
  cannot loop forever (ComputeLink's `failedBy` rule).
- Infrastructure errors (disk full, tool download failed, node shut down) are retried elsewhere and
  never count against the job.
- Only the hub's own monotonic clock decides lease expiry. Wall clocks on different machines are
  never compared; laptops drift by seconds and sometimes by hours.

**Hub restart.** The hub writes every state change to SQLite (write-ahead log) before answering.
After a crash it reloads, gives every lease a fresh grace period, and nodes reconnect and report
what they hold (the same "held" report ComputeLink sends in heartbeats). Running tasks are not lost.
A standby hub with automatic takeover is phase 5, not MVP; for a lab, "restart within a minute and
lose nothing" is the right first goal.

**Blob transfer.** Input and output files are stored by their SHA-256 hash. A task names the hashes
it needs; a node downloads only what it lacks, with resumable HTTP range requests over the same
mTLS connection, and checks the hash on arrival. In phase 3, nodes on the same LAN may also open one
listening port (allowed only on the LAN firewall profile) so neighbours can fetch blobs from each
other; nodes on the internet never listen.

**Where job data and split/merge live.** The submitter is just a node. It uploads the job's inputs to
the hub's blob store and may then go offline; results wait on the hub until it fetches them. Plan
(split) and Merge are tasks of the job like any other, scheduled on a node that has the tool,
preferring the submitter's node because it already holds the inputs. So the hub needs no tools, but
it does need disk for the inputs and outputs of the jobs in flight: per-job and total caps apply,
and a small VPS hub suits OCR and renders, while big video jobs belong on a LAN hub.

## 1.4 Local structure of one node

```
dcnd (system service)                                   dcn tray (user session)
+--------------------------------------------------+    +------------------------+
| identity + mTLS   | hub client (lease loop)      |    | pause / resume         |
| governor: caps, idle, battery, pressure, heat    |<-->| status, caps           |
| executor: sandbox + runner per task              |IPC | opens web dashboard    |
| tool manager: pinned Blender/ffmpeg/Tesseract    |    | reports user activity  |
| blob cache (LRU, size cap)                       |    +------------------------+
| local API (Unix socket / named pipe)             |
+--------------------------------------------------+
```

The service runs at boot without anyone logged in (a lab PC at night is the best worker). The tray
helper runs in the user's session because only that session can see keyboard and mouse activity and
show a window. They talk over local IPC:

- Linux and macOS: a Unix domain socket, mode 0660, owned by a `dcn` group; the daemon checks the
  caller with `SO_PEERCRED` / `getpeereid`.
- Windows: a named pipe whose ACL allows the interactive user and administrators only.

The control API is never on a TCP port. The web dashboard is served on `127.0.0.1` only, behind a
random token, with `Host` and `Origin` checks against DNS-rebinding and cross-site requests.

## 1.5 Keeping the machine responsive

Rules, in order of strength:

1. **The person at the keyboard wins.** When the tray reports activity, the governor drops to the
   "in use" cap (default: 1 thread, lowest priority, no GPU). After N minutes idle (default 5) it
   rises to the "idle" cap (default: all cores but one). Lab admins can set "share only when idle".
2. **Lowest priority everywhere**, so the OS scheduler gives the CPU back instantly:
   - Linux: the task's cgroup has `cpu.idle = 1` (kernel 5.15+; makes the whole group SCHED_IDLE),
     plus `nice 19` as a fallback on older kernels.
   - macOS: background QoS (`setpriority(PRIO_DARWIN_PROCESS, pid, PRIO_DARWIN_BG)`), which also
     throttles disk I/O and, on Apple Silicon, keeps the task on efficiency cores.
   - Windows: `IDLE_PRIORITY_CLASS`, plus EcoQoS (`SetProcessInformation`, ProcessPowerThrottling)
     on Windows 11, which prefers efficiency cores on hybrid CPUs.
3. **Hard caps**, so even an idle-priority task cannot take everything:
   - CPU: Linux `cpu.max` (quota/period); Windows Job Object `CpuRateControl` with `HARD_CAP`;
     macOS has no CPU quota, so the governor limits the thread count it gives the tool (`-t` for
     Blender, `-threads` for ffmpeg, `OMP_THREAD_LIMIT` for Tesseract) and pauses the process
     (SIGSTOP/SIGCONT) when over budget.
   - Memory: Linux `memory.max` and `memory.high`; Windows Job Object `JobMemoryLimit`; macOS has no
     hard limit, so a watchdog reads `phys_footprint` every 500 ms and kills the task above its cap.
   - Processes: Linux `pids.max`; Windows `ActiveProcessLimit`; macOS `RLIMIT_NPROC` for the slot's
     user.
   - Disk: each task gets its own directory with a quota (Linux: a size-limited tmpfs or an XFS/ext4
     project quota where available; elsewhere a watchdog), and the blob cache has its own LRU cap.
4. **Back off under pressure.** The governor watches system signals every second and removes slots
   before the user feels it:
   - Linux: PSI (`/proc/pressure/cpu`, `/memory`, `/io`; `some avg10` above a threshold).
   - macOS: memory pressure level (`kern.memorystatus_vm_pressure_level`) and thermal state.
   - Windows: `QueryMemoryResourceNotification` and processor utilisation of foreground processes.
5. **Power and heat.** Pause on battery (UPower over D-Bus, `IOPSCopyPowerSourcesInfo`,
   `GetSystemPowerStatus`) and when the OS reports serious thermal pressure. Optionally hold a
   "do not sleep while working" lock (`systemd-inhibit`, `IOPMAssertionCreateWithName`,
   `SetThreadExecutionState`), off by default.

Quirks to plan for:

- Hyper-threading: a task on a core's second thread slows the user's thread on the same core by
  roughly 15 to 30%. In "in use" mode on Linux, the governor pins tasks with `cpuset` to whole cores
  the user is not on; elsewhere it simply uses fewer threads.
- Linux I/O priority (`ioprio` idle class) does nothing with the `none` or `mq-deadline` schedulers
  that most NVMe disks use. Use cgroup `io.weight` (needs BFQ or `io.cost`) or rate limits with
  `io.max`.
- Containers and VMs: `nproc` reports the host's cores inside a container. Read the cgroup's
  `cpu.max` for the real limit.
- Hybrid CPUs: core counts mislead. Read performance-core counts (`hw.perflevel0.logicalcpu` on
  macOS, `EfficiencyClass` from `GetLogicalProcessorInformationEx` on Windows, `cpu_core`/`cpu_atom`
  in `/sys/devices` on Linux) and benchmark rather than trust them.
- Idle detection is uneven: Windows `GetLastInputInfo` only works in the user's session (hence the
  tray helper); macOS `HIDIdleTime` from IOKit; Linux X11 has XScreenSaver, Wayland has
  `ext-idle-notify-v1` on some compositors only, and logind's `IdleHint` depends on the desktop. With
  no signal, the node treats a logged-in session as "in use".

## 1.6 Sandboxing

Threat model for "machines you control": the job sender is an authenticated member of the cluster.
The realistic threats are a malicious or broken input file attacking a tool (ffmpeg and Blender
parse complex formats and have had memory-safety bugs), a mistaken job eating the machine, and a
curious member trying to read the worker's files. A compromised cluster member is in scope; a
compromised hub is not: it holds the CA key (`docs/security.md`, written in phase 4).

Wrong results from a compromised node are a separate question from what it can read. For machines
you control, results are trusted by default. A job can turn on spot checks: a share of its tasks run
twice on different nodes and are compared by a per-runner comparator (exact bytes for OCR from the
same build, a pixel tolerance for renders, decoded-frame PSNR for video). A mismatch sends the task to
a third node and flags the node that disagreed, as ComputeLink's referee does. Spot checks cost
compute in direct proportion to their rate, so they are off unless asked for.

Each task slot has its own unprivileged user (`dcn-job-1` to `dcn-job-N`). Per-user limits then apply
per slot, and every process of a slot can be found and killed by its user ID. The task runs in a
fresh directory, with no network, seeing only its inputs, its tool and its output directory:

| | Linux | macOS | Windows |
|---|---|---|---|
| Process isolation | user, mount, PID, IPC, network namespaces (no network) | `sandbox-exec` profile: deny network, deny file reads outside tool and task dirs | AppContainer (no network capability), restricted token |
| File access | Landlock (5.13+) rules plus a private mount tree | sandbox profile | ACLs granting the AppContainer SID only the task dir and tool dir |
| System calls | seccomp-bpf allow-list (blocks `ptrace`, `mount`, `bpf`, `perf_event_open`, kernel keyring) | sandbox profile | AppContainer limits |
| Resources | cgroup v2 (`cpu.*`, `memory.*`, `pids.max`, `io.*`) | QoS, watchdog, rlimits | Job Object (CPU, memory, process count, kill on close) |
| Kill switch | `cgroup.kill` (5.14+) kills the whole tree at once | kill every process of the slot's user: a helper running as that user calls `kill(-1, SIGKILL)`; process groups are not enough, since a task can `setsid()` or double-fork | close the Job Object handle (breakaway not allowed) |

Runner-specific hardening: Blender runs with `--disable-autoexec` (`-Y`) and `--factory-startup` so a
scene cannot run its embedded Python; archives are never extracted by the tools themselves (inputs
arrive as content-addressed blobs with a manifest, which blocks zip-slip paths); output size is
capped.

Quirks:

- Ubuntu 23.10 and later restrict unprivileged user namespaces through AppArmor. Because `dcnd` runs
  as root and drops privileges inside the child, this does not affect it, but a "run without
  installing the service" developer mode would need an AppArmor profile.
- Go's runtime is multi-threaded, which makes `unshare` in-process unsafe, and Go cannot run code
  between fork and exec. Namespaces and the cgroup are set at spawn time (`SysProcAttr.Cloneflags`,
  `UseCgroupFD`/`CgroupFD`, which puts the child straight into its cgroup), but Landlock and seccomp
  must be applied by the child itself. So every task starts as `dcnd sandbox-init`, a re-exec of our
  own binary as the first process inside the namespaces, which applies Landlock and seccomp, drops to
  the slot's user and then execs the tool. This is the runc pattern, and it is required, not
  optional.
- `sandbox-exec` is marked deprecated by Apple but is still what Bazel, Nix and Chromium's helper
  tools rely on. Keep the profile small and test it on every macOS release.
- AppContainer processes cannot read files unless the ACL names their SID; the tool cache needs an
  ACL entry once at install. Windows paths over 260 characters need the long-path manifest setting.
- GPU tasks cannot be sandboxed well on any OS: they talk to the kernel driver directly. GPU use is
  off by default and allowed per node by its admin.

Stronger options, for a later "any container" mode: Firecracker or Cloud Hypervisor micro-VMs on
Linux with KVM, Virtualization.framework on macOS, and Hyper-V isolation on Windows. They cost 100 to
300 ms to boot and need a guest image; not worth it for trusted tools on trusted machines.

## 1.7 Runners

A runner is code inside `dcnd` that knows one tool. Each implements the same interface:

```
Plan(job) -> tasks + merge step     e.g. frames 1-240 in chunks of 4; video cut into 30 s segments
Estimate(task) -> cost features     resolution x samples x frames; duration x pixels x preset; page bytes
Run(task, sandbox, caps) -> outputs the exact command line, thread count from the governor
Merge(job, outputs) -> result       image sequence to zip or video; segments concatenated; text joined
Benchmark() -> speed per node       a tiny standard scene, 2 s of video, one page
```

Runner details that bite:

- **Tool versions and sources.** A scene rendered with Blender 4.2 and 4.3 can differ, so each job
  names a tool and version, and nodes only take tasks whose tool build they have. Not every tool has
  official binaries, so the source is chosen per tool and recorded with a SHA-256 in
  `tools.lock.json`:
  - Blender: official builds from blender.org (Linux x86-64, macOS ARM64 and x86-64, Windows). There
    is no official Linux ARM64 build, so those nodes take no Blender tasks.
  - ffmpeg: the project publishes source only. Use named, widely used static builds (BtbN's
    FFmpeg-Builds for Linux and Windows, a named static build for macOS), pinned by checksum and
    downloaded by each node from that source. H.264/H.265 encoders need the GPL builds; that is fine
    inside your own cluster, but a public release must review the licences.
  - Tesseract: releases are source only. Phase 1 uses the OS package (`apt install tesseract-ocr`,
    Homebrew, the UB Mannheim installer on Windows) and the node reports its exact build. Phase 2
    builds Tesseract for every target from one recipe in CI (cross-compiling with `zig cc`), so every
    node runs the same code.
  Nothing is bundled in the installer.
- **Blender:** pack textures into the `.blend` before sending (`File > External Data > Pack`); the
  runner refuses scenes with missing external files instead of rendering pink frames. CPU and GPU
  Cycles renders differ slightly, so a job is rendered all on CPU or all on one GPU vendor.
- **ffmpeg:** cut the video at keyframes with `-f segment -c copy`, encode segments with a
  constant-quality mode (CRF, not a bitrate target, so no rate control needs the whole file), and
  never split the audio: encode video segments only, then mux the original audio once. Splitting
  AAC audio produces clicks and drift at every join (encoder priming samples).
- **OCR:** batch 5 to 10 pages per task. ComputeLink got byte-identical text everywhere because every
  browser ran the same WebAssembly build; native builds per OS can differ in compiler, SIMD paths and
  image decoders. To narrow that: convert pages to lossless PNG once at submit time (no JPEG decoder
  differences), ship our own integer language model (`best_int`, the same file on every node), and
  compare text exactly only between nodes with the same Tesseract build. Across builds, small
  character differences are expected and reported, not treated as errors.

## 1.8 OS integration summary

| Concern | Linux | macOS | Windows |
|---|---|---|---|
| Service | systemd unit, `Delegate=yes` for cgroups | launchd LaunchDaemon (root) + LaunchAgent for tray | Windows service (`golang.org/x/sys/windows/svc`), tray in user session |
| Hardware info | `/proc/cpuinfo`, `/sys/devices/system/cpu`, `/proc/meminfo`, `/sys/class/drm`, `nvidia-smi` if present | `sysctl hw.*`, IOKit, Metal device list | `GetLogicalProcessorInformationEx`, `GlobalMemoryStatusEx`, DXGI adapters (WMI's `AdapterRAM` is 32-bit and wrong above 4 GB) |
| Local IPC | Unix socket | Unix socket | named pipe |
| Firewall | usually none; ufw/firewalld rule in package | app firewall prompt for incoming; nodes dial out, so only the hub (and, from phase 3, LAN peers sharing blobs) listens | installer adds a rule (hub; LAN profile only for peers); otherwise a prompt on first listen |
| Install trust | packages from our repo, signed | notarized `.pkg` (Apple Developer account, $99 a year) or Gatekeeper blocks it | signed `.msi`; unsigned shows a SmartScreen warning |
| Network privacy | none | macOS 15 asks before an app uses the local network; plan for the prompt in the tray app and test whether the launch daemon is exempt on each release | none |
| Sleep | `systemd-inhibit` | `IOPMAssertionCreateWithName` | `SetThreadExecutionState` |
| File names | case-sensitive | case-insensitive by default, NFD Unicode | case-insensitive, 260-character limit without opt-in |

Content-addressed blobs and normalised output names (`frame_0001.png`) keep file-name differences out
of the protocol entirely.
