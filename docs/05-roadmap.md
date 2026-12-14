# 5. Phased roadmap

Each phase ends with something a person can install and use, and is not finished until its
acceptance checks pass on real Linux, macOS and Windows machines (CI runners plus at least one
physical machine of each, because sandboxes and idle detection behave differently in VMs).

Times assume one builder working part time with help; they are for planning, not promises.

One deliberate change from the usual order: mutual TLS and invites come in phase 1, not at the end.
Retrofitting identity into a working protocol touches every message; with Go's TLS stack it costs
about two days up front.

## Phase 0: Foundations (1 week)

Build: the module, the `dcn` binary with `dcn info`, CI on all three OSes, protobuf codegen,
SQLite migrations, structured logging.

Acceptance:
- `dcn info --json` prints cores (performance and efficiency counted separately), architecture,
  total and available RAM, GPUs with VRAM, OS version, on all three OSes; output validated against a
  JSON schema in CI.
- Inside a container limited to 2 CPUs, `dcn info` reports 2, not the host's count.
- Linux and Windows binaries (x86-64 and ARM64) cross-compile from one Linux machine with
  `CGO_ENABLED=0`; macOS binaries build on the macOS CI runner.

## Phase 1: MVP, one LAN cluster running OCR (3 to 4 weeks)

Build:
- Hub role: registry, queue, leases, exactly-once commit, SQLite persistence, event log.
- Node role: session stream, pull loop, held-task report on reconnect, executor.
- Identity: cluster CA, invite codes (one-time, 15-minute expiry, contain hub addresses and CA
  fingerprint; shown as text and QR), node certificates, mTLS on every connection.
- Discovery: mDNS advertise and browse, plus addresses from the invite.
- OCR runner using the OS's Tesseract package, our own `best_int` language file, pages converted to
  PNG at submit time; nodes report their Tesseract build.
- Trace recording from day one (every task's features, node, times, outcome, and each node's
  idle/busy minutes), so phase 3 has weeks of real data instead of synthetic traces.
- Governor, first version: fixed caps (threads, memory), lowest priority on each OS, pause/resume.
- Sandbox, first version on each OS: dedicated user, no network, task directory only, CPU and memory
  caps, kill-the-tree.
- CLI: `dcn hub init`, `dcn invite`, `dcn join <code>`, `dcn submit ocr ./scans/*.jpg`, `dcn status`.
- Services: systemd unit, launchd daemon, Windows service; install scripts (installers come later).

Acceptance:
- Three machines (one per OS) on one LAN read 200 pages; pages read by a node with the same Tesseract
  build as the reference machine match its single-machine run byte for byte, and pages from other
  builds differ by under 0.5% of characters; wall time is at most 45% of the single-machine time.
- `kill -9` of a node mid-task: its tasks are re-run elsewhere within 40 s, and the job finishes
  with each page's text committed exactly once.
- `kill -9` of the hub mid-job: after restart, the job finishes, no task result is lost or
  duplicated.
- A node with a stolen invite that was already used is refused; a node without a valid certificate
  cannot open a stream (tested with a self-signed client).
- Foreground impact: a CPU benchmark run by the user (for example `7z b` or a compile) is at most 10%
  slower with sharing on at the "in use" cap than with sharing off.

Hostile-task suite (`sandbox/escape_test.go`), run on every OS; every case must be blocked or killed
and the node must stay healthy:
- read `~/.ssh/id_ed25519` of the desktop user and another task's directory;
- open a TCP connection and a DNS lookup;
- fork bomb; allocate 10 GB; write 50 GB to the task directory;
- spawn a child that ignores SIGTERM, calls `setsid()` and double-forks to outlive the task;
- fork bomb in one slot while another slot's task keeps running normally;
- write outside the task directory through a symlink planted in an input name.

Failure modes to probe: hub unreachable at node start, invite expiry during join, Wi-Fi client
isolation (expect a clear "cannot reach the hub" message), two clusters on one LAN (cluster ID in
mDNS keeps them apart), clock jump of one hour on a node.

## Phase 2: Real jobs and real politeness (3 to 4 weeks)

Build:
- Blender runner (frame ranges, packed scene check, `-Y --factory-startup`, CPU or one GPU class per
  job, image sequence or video merge).
- ffmpeg runner (keyframe segmenting, CRF encode, audio muxed once, concat).
- Tool manager: `tools.lock.json`, download from the pinned source per tool, SHA-256 check, cache,
  ACLs. Tesseract built for every target from one recipe in CI, replacing the OS packages.
- Blob store with LRU cap and locality-aware placement.
- Straggler backup copies (rule version).
- Governor, full version: idle and in-use caps from the tray's activity reports, battery pause,
  pressure back-off (PSI, macOS pressure level, Windows memory notification), thermal pause.
- Tray helper and web dashboard: nodes, jobs, per-task progress, pause, caps, invite QR, per-task logs.

Acceptance:
- A 240-frame 1080p Cycles render on 4 machines finishes at least 3x faster than on the fastest one
  alone; every frame present; frames rendered on different OSes are visually identical (pixel diff
  below a small threshold, same device class).
- A 10-minute 1080p video transcoded on 4 machines is at least 2.5x faster; the output plays
  through; `ffprobe` shows audio and video durations within 50 ms; no audible click at segment joins
  (listened to and checked with a waveform diff at join points).
- Typing in a text editor while a render runs at the idle cap: the governor drops to the in-use cap
  within 2 s of the first key press.
- Unplugging a laptop pauses its tasks within 5 s; plugging back resumes them.
- Closing a laptop lid mid-task: task re-run elsewhere within 40 s; the late result after wake-up is
  rejected and logged as stale.
- A corrupted tool download (one flipped byte) is detected and never executed.

## Phase 3: Learned scheduling and measurement (2 to 3 weeks)

Build: the discrete-event simulator over the traces recorded since phase 1, runtime model with quantiles, earliest-finish
placement, availability model, CUSUM drift flags, P90-based stragglers, dashboard explanations, peer
blob fetch on LAN.

Acceptance:
- On recorded traces from phases 1 and 2, the predictive policy cuts mean job makespan by at least
  10% versus the baseline with no increase in foreground impact.
- Runtime prediction: MAPE at most 30% after 20 tasks per node and runner; P90 covers 85 to 95% of
  tasks.
- Injected slowdown (a node throttled to half speed with `cpu.max`) is flagged within 10 tasks.
- With predictions made useless (noise injected), the policy falls back to the baseline and says so.
- 20 nodes downloading the same 1 GB scene (node processes in network namespaces on a few machines
  are fine): hub upload drops by at least half with peer fetch on.

## Phase 4: Internet and security hardening (3 weeks)

Build:
- Hub reachable from the internet: guide for a small VPS, and `tsnet` mode so the hub joins a tailnet
  without installing Tailscale.
- Roles: admin, submitter, worker-only. Per-job allowed-node lists ("this job's files only go to the
  lab, not to home PCs").
- Certificate rotation (24 h certificates, renewed at 50% lifetime), revocation list pushed to nodes,
  immediate disconnect of revoked nodes.
- Bandwidth-aware placement: tasks with high bytes per compute-second stay on LAN nodes.
- `docs/security.md`: threat model, what a compromised node can read (only the tasks it was given),
  CA key storage (file readable only by the service account; optional passphrase), backup and
  recovery of the hub.

Acceptance:
- A node on a phone hotspot (carrier NAT) joins and runs tasks through a VPS hub with no port open
  on its side.
- A revoked node is disconnected within 5 s and cannot reconnect; a renewed certificate takes effect
  without restarting the node.
- A job restricted to LAN nodes never has a blob fetched by a non-LAN node (checked from hub logs).
- Protocol fuzzing: `go test -fuzz` on every message decoder and on the blob manifest parser runs
  for an hour per target in CI nightly with no crash.

## Phase 5: Production hardening (4+ weeks)

Build:
- Installers: signed `.msi`, notarized `.pkg`, signed `.deb`/`.rpm`; first-run wizard: join with a
  code or create a cluster.
- Signed auto-update with rollback.
- Observability: metrics endpoint, diagnostics bundle, log rotation limits.
- Hub standby: a second node keeps a replica (SQLite backup API or Litestream-style WAL shipping)
  and takes over by lease when the hub is gone for 60 s.
- Chaos suite in CI: random `kill -9`, 200 ms latency and 5% loss with `netem`, disk full, clock
  jumps, during a 1,000-task job.

Acceptance:
- On a fresh VM of each OS: download, install, join, run a task in under 5 minutes, with no terminal.
- Upgrade the whole cluster during a running job: no task lost or duplicated.
- The chaos run finishes with every task committed exactly once, every time, across 20 nightly runs.
- Uninstall leaves no service, user, firewall rule or cache behind (checked by a script per OS).

## Hackathon cut

If a demo is needed in 48 hours: phase 0 plus the phase 1 hub, node, invite and OCR runner on Linux
and Windows only, with priority and Job Object caps but the full sandbox deferred and the demo run
on your own trusted machines. Say so on the slide. Keep phase 1's two crash tests; they are what make
the demo convincing.

## Questions to settle before phase 1 code

These do not change the architecture, but change phase 1 details:

1. The product name and binary name (`dcn` is a placeholder).
2. Whether the hub for the first demo will be a lab PC, a laptop, or a VPS.
3. Which OS each of your demo machines runs, to decide which sandbox to finish first.
