# 2. Technology stack and trade-offs

The deciding constraints: one builder, three operating systems, a native service that touches OS
internals, and installers people can download. Velocity and a single static binary matter more than
the last 10% of runtime performance, because the heavy work happens inside Blender, ffmpeg and
Tesseract, not in our code.

## 2.0 Build our own core, or wrap an existing system?

| Option | For | Against | Verdict |
|---|---|---|---|
| Wrap HTCondor: installer, invite flow and runners on top | Decades of hardening, cycle-scavenging built in, all three OSes | Heavy configuration model, its own security and networking stack to learn, hard to give a one-click experience, little room for our own scheduler | Good for a production lab today; wrong for a project whose point is the scheduler and the experience |
| Ray or Nomad as the engine | Mature scheduling (Ray) or job running (Nomad) | Ray is Python-first and server-oriented, weak on Windows and on desktop politeness; Nomad expects operators and drivers, not end users | No |
| Extend ComputeLink in the browser | Already works, zero install | No real sandbox, no OS priority control, no access to native tools or the GPU, tabs throttled in the background | Keep it as the demo of the ideas; this project is the native version |
| **Own core in Go, reusing ComputeLink's protocol ideas** | Small, focused, ours to explain and evaluate; leases, checkpoints-as-results, verification and the predictor already proven in ComputeLink | We own the bugs; security needs care | **Chosen** |

## 2.1 Daemon and runtime language

| Language | For | Against |
|---|---|---|
| **Go (chosen)** | Linux and Windows (x86-64 and ARM64) cross-compile from one machine with `CGO_ENABLED=0`; macOS needs cgo for a few IOKit/CoreFoundation calls and the tray, so macOS binaries build on a macOS CI runner; single binary per target; excellent networking, gRPC and TLS in the standard library or close to it; `golang.org/x/sys` covers Job Objects, Windows services and Linux syscalls; `os/exec` can spawn straight into namespaces and a cgroup; embeddable Tailscale (`tsnet`) and a pure-Go WASM runtime (`wazero`) for later phases; easy for one person to read and maintain | Garbage collector (irrelevant here: no hard real-time paths); multi-threaded runtime makes in-process `unshare` unsafe (spawn-time flags avoid it); less precise memory control than Rust |
| Rust | Best control and safety; strong OS crates (`nix`, `windows`); Tauri for UI; `wasmtime` | Slower to write and compile; async ecosystem choices; steeper for a solo build under time pressure |
| C++ | Every OS API natively | Memory safety in a program that parses network input as root; slow to build safely |
| Node.js | Reuse ComputeLink code | Native OS integration needs C++ addons per OS; packaging a service is awkward; heavier memory |

Go wins because almost every hard part of this project is OS plumbing and networking, where Go's
standard library and `x/sys` are strongest, and because a single statically linked binary makes three
installers simple.

## 2.2 Networking and RPC

| Layer | Choice | Alternatives considered |
|---|---|---|
| Control channel | **gRPC over HTTP/2 with mutual TLS**, one long-lived bidirectional stream per node (leases, heartbeats, commands) plus unary calls (submit, status) | Connect (simpler, browser-friendly; a fine swap later), Cap'n Proto RPC (faster, smaller ecosystem in Go), JSON over WebSocket (no schema, easy to break), libp2p (built-in hole punching, but heavy and complex for a coordinator design) |
| Schema | **Protocol Buffers**, generated with `buf`, with breaking-change checks in CI | JSON Schema, FlatBuffers |
| Bulk data | **HTTP/2 range requests** on the hub's mTLS listener (and, from phase 3, a LAN-only listener on peers), content-addressed by SHA-256 (hardware-accelerated, about 1.5 to 2 GB/s) | BLAKE3 (faster, not in the standard library), BitTorrent-style swarm (phase 3 idea, built on the same content addressing) |
| LAN discovery | **mDNS/DNS-SD** with a pure-Go library (for example `grandcat/zeroconf` or `brutella/dnssd`) | UDP broadcast (blocked as often as multicast, no standard), manual address only |
| Internet | **Hub on a reachable address** (public VPS, port-forwarded PC) or **inside a tailnet** using `tsnet`, which makes the hub a Tailscale node without installing Tailscale; nodes dial out in every case | Own NAT hole punching over QUIC (months of work), WireGuard mesh of our own (reinventing Tailscale), relays for all data (simple but costs bandwidth) |
| Transport security | **mTLS with our own cluster CA**, Ed25519 keys, short-lived certificates (24 h, renewed automatically); node ID = hash of its public key (as Syncthing does) | Pre-shared keys (no per-node revocation), Noise protocol (fine, but TLS tooling is better) |

## 2.3 State and storage

| Need | Choice | Why |
|---|---|---|
| Hub state (nodes, jobs, tasks, leases, events) | **SQLite in WAL mode** via `modernc.org/sqlite` (pure Go, no cgo, so cross-compiling stays trivial) | One file, transactional, survives crashes; Postgres would be an operator burden; bbolt lacks queries |
| Blobs | **Files named by hash** in a cache directory, LRU-evicted to a size cap, written to a temp name and renamed so a crash never leaves a half file under a valid name | Simple, debuggable, resumable |
| Node config | TOML file plus the same values editable in the UI | Human-readable for lab admins |

## 2.4 Sandboxing

| OS | Chosen | Libraries | Alternatives |
|---|---|---|---|
| Linux | namespaces + cgroup v2 + Landlock + seccomp-bpf | `golang.org/x/sys/unix`, `landlock-lsm/go-landlock`, `elastic/go-seccomp-bpf` (both pure Go) | bubblewrap as a helper binary (proven, extra dependency), gVisor (strong, Linux only, heavy), Firecracker (strongest, needs KVM) |
| macOS | `sandbox-exec` profile + background QoS + watchdog | `golang.org/x/sys/unix` for `sysctl`; one small cgo file for IOKit/CoreFoundation (power source, sleep assertion, HID idle time) and `proc_pid_rusage`, or `ebitengine/purego` to avoid cgo | App Sandbox for child processes (needs signing entitlements per binary), Virtualization.framework VM (heavy) |
| Windows | Job Objects + AppContainer + restricted token | `golang.org/x/sys/windows`, direct calls to `userenv.dll` for AppContainer profiles | Windows Sandbox / Hyper-V isolation (needs Pro editions and virtualization) |
| Later, any OS | WebAssembly tasks for custom user code | `wazero` (pure Go, WASI) | `wasmtime-go` (faster, needs cgo) |

## 2.5 Desktop UI and CLI

| Part | Choice | Alternatives |
|---|---|---|
| Dashboard | **Web UI embedded in `dcnd`** (`go:embed`), served on `127.0.0.1` with a random token; vanilla JS and the ComputeLink style, opened in the default browser | Wails (Go plus system WebView, a native window; good upgrade path), Tauri (needs a Rust toolchain), Electron (150 MB and heavy memory for a background utility), Fyne (pure Go, looks dated) |
| Tray | **`dcn tray`**, same binary, using `fyne.io/systray` (needs cgo on macOS, pure Go elsewhere): pause/resume, status colour, "open dashboard", activity reporting | A native app per OS (three codebases) |
| CLI | **`dcn`** with `spf13/cobra`: `info`, `join`, `submit`, `status`, `nodes`, `pause`, `logs` | `urfave/cli` |

Syncthing is the model here: a Go daemon, a local web UI, and community tray wrappers, used by
millions on all three OSes.

## 2.6 Observability

- Logs: `log/slog` JSON lines with rotation, per task a separate log file that travels back with the
  result so a failed render can be read on the hub.
- Metrics: a Prometheus `/metrics` endpoint on the hub, off by default; the dashboard shows the
  same numbers without Prometheus.
- Events: the hub's event table (like ComputeLink's event log) drives the dashboard and the run
  reports.
- No telemetry leaves the cluster. A "diagnostics bundle" button zips logs and config for a bug
  report, with tokens removed.

## 2.7 Build, packaging and updates

| Step | Choice |
|---|---|
| CI | GitHub Actions matrix: `ubuntu-latest`, `macos-latest` (ARM64), `windows-latest`; unit tests on all three, sandbox tests on real runners (not containers) |
| Release | GoReleaser (free edition): archives, checksums, and `.deb`/`.rpm` with the systemd unit through `nfpm`. Its `.msi` and `.pkg` support is Pro-only, so `packaging/windows` scripts WiX v4 and `packaging/macos` scripts `pkgbuild`/`productbuild` directly |
| Signing | Windows `signtool` with a code-signing certificate (from about $100 to several hundred dollars a year); macOS `codesign` + `notarytool` (Apple Developer Program, $99 a year); Linux packages signed with a free GPG key. Without certificates the project still works, with SmartScreen and Gatekeeper warnings that must be documented |
| Updates | The hub announces the cluster's version; nodes download a signed manifest (minisign/Ed25519 signature checked against a key compiled into the binary) and swap binaries on the next idle moment. Never update without a valid signature; never update in the middle of a task |
