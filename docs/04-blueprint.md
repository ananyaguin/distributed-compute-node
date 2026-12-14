# 4. Repository blueprint

One Go module, one binary (`dcnd`, with `dcn` as the CLI name of the same program), platform code
separated by Go's file-name build tags (`_linux.go`, `_darwin.go`, `_windows.go`) so every package
compiles everywhere and each OS's code sits next to the interface it implements.

```
distributed-compute-node/
├── go.mod                         module path, Go version
├── tools.lock.json                pinned Blender / ffmpeg / Tesseract builds: version, source URL, SHA-256 per OS/arch
├── .goreleaser.yaml               archives, checksums, .deb/.rpm (msi and pkg are scripted under packaging/)
├── cmd/
│   └── dcn/main.go                one entry point: `dcn daemon`, `dcn tray`, `dcn submit`, ... and the hidden `dcn sandbox-init`
├── proto/dcn/v1/
│   ├── node.proto                 Join, Session stream (lease, heartbeat, held, abort), Result
│   ├── job.proto                  Submit, Status, Cancel, Events
│   └── buf.yaml, buf.gen.yaml     codegen and breaking-change checks
├── internal/
│   ├── hub/                       coordinator role
│   │   ├── registry.go            nodes, capabilities, health
│   │   ├── queue.go               jobs, tasks, attempts, fair share
│   │   ├── lease.go               grant, renew, expire, exactly-once commit
│   │   ├── server.go              gRPC services
│   │   └── *_test.go              pure state-machine tests with an injected clock
│   ├── node/                      worker role
│   │   ├── session.go             dial hub, stream, reconnect with backoff
│   │   ├── executor.go            runs a task: blobs, tool, sandbox, outputs, logs
│   │   └── held.go                local record of held tasks, survives restart
│   ├── scheduler/
│   │   ├── policy.go              interface: Pick(node, eligible tasks, now) -> task
│   │   ├── baseline.go            phase 1 rules
│   │   ├── predictive.go          phase 2 earliest-finish placement
│   │   └── straggler.go           backup copies
│   ├── predict/
│   │   ├── ridge.go               runtime model, residuals, quantiles
│   │   ├── availability.go        hour-of-week idle model
│   │   └── drift.go               CUSUM anomaly flags
│   ├── governor/                  local politeness
│   │   ├── governor.go            slots from caps, idle, power, pressure
│   │   ├── pressure_linux.go      PSI
│   │   ├── pressure_darwin.go     memory pressure, thermal state
│   │   ├── pressure_windows.go    memory notification, CPU load
│   │   ├── power_{linux,darwin,windows}.go
│   │   └── idle_{linux,darwin,windows}.go   via the tray helper where the service cannot see input
│   ├── sandbox/
│   │   ├── sandbox.go             interface: Prepare(task dir, tool dir, caps) -> Cmd; Kill; Usage
│   │   ├── sandbox_linux.go       spawn with namespaces and cgroup v2
│   │   ├── init_linux.go          `sandbox-init`: Landlock, seccomp, drop to slot user, exec tool
│   │   ├── seccomp_linux.go       allow-list
│   │   ├── sandbox_darwin.go      sandbox-exec, QoS, watchdog, kill by slot user
│   │   ├── profile_darwin.sb      SBPL profile (embedded)
│   │   ├── sandbox_windows.go     Job Object, AppContainer, restricted token
│   │   └── escape_test.go         the hostile-task suite (section 5), run on every OS in CI
│   ├── runners/
│   │   ├── runner.go              interface: Plan, Estimate, Run, Merge, Benchmark
│   │   ├── blender/
│   │   ├── ffmpeg/
│   │   └── ocr/
│   ├── tools/                     download, verify SHA-256, unpack, cache, ACL on Windows
│   ├── blob/                      content-addressed store, range transfer, LRU, peer fetch (phase 3)
│   ├── identity/                  keys, cluster CA, invites, cert renewal, revocation list
│   ├── transport/                 TLS config, gRPC dial/listen, tsnet option
│   ├── discovery/                 mDNS advertise/browse, static addresses
│   ├── store/                     SQLite schema, migrations, queries (hub)
│   ├── localapi/                  Unix socket / named pipe API, localhost web server, token auth
│   ├── platform/                  hwinfo, service install/uninstall, sleep inhibit, per-OS paths
│   │   └── hwinfo_{linux,darwin,windows}.go
│   └── telemetry/                 slog setup, rotation, metrics, diagnostics bundle
├── ui/
│   ├── web/                       dashboard (vanilla JS, embedded with go:embed)
│   └── tray/                      systray menu and activity reporting
├── packaging/
│   ├── linux/                     dcnd.service (Delegate=yes), postinst (dcn-job-1..N slot users, dcn group), nfpm config
│   ├── macos/                     launchd daemon + agent plists, pkgbuild scripts, notarization script
│   ├── windows/                   WiX v4 source, service registration, firewall rule, ACL setup
│   └── tesseract/                 phase 2: one zig-cc recipe that builds Tesseract for every target
├── test/
│   ├── e2e/                       multi-node tests: hub + nodes in network namespaces (Linux CI), real runners on mac/Windows CI
│   ├── chaos/                     kill -9, netem latency/loss, clock jumps, disk full
│   ├── fixtures/                  tiny .blend, 10 s video, scanned pages
│   └── sim/                       trace format, discrete-event simulator, policy comparisons
├── docs/
│   ├── 01-architecture.md ... 05-roadmap.md
│   ├── security.md                threat model, key handling, what a compromised node can and cannot do
│   └── adr/                       one short file per decision that was hard to make
└── scripts/                       dev helpers: run a 3-node cluster locally, regenerate protos
```

Boundaries that keep it testable:

- `hub`, `scheduler` and `predict` are pure logic with an injected clock and no I/O, tested without
  networks or timers (ComputeLink's `coordinator.js` pattern).
- `sandbox` and `governor` hide every OS difference behind small interfaces; the rest of the code
  never checks `runtime.GOOS`.
- `runners` only build command lines, estimate cost and merge outputs; they never touch the network.
- Generated protobuf code is committed under `internal/gen/`, so a plain `go build` works without
  `buf` installed.
