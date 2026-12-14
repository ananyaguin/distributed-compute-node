# distributed-compute-node

Install it on every computer you control. Link them over the local network or the internet. Heavy
jobs (Blender renders, ffmpeg transcodes, OCR of scanned pages) are cut into tasks and run on
whichever linked machines have spare capacity, without slowing down the people using them and
without letting a job touch anything outside its sandbox.

Status: design. No code yet.

1. [Architecture and feasibility](docs/01-architecture.md): what can and cannot be shared, topology,
   failure handling, keeping machines responsive, sandboxing, OS integration.
2. [Technology stack](docs/02-stack.md): Go daemon, gRPC with mutual TLS, SQLite, per-OS sandboxes,
   local web dashboard, and the alternatives considered for each.
3. [Scheduling](docs/03-scheduling.md): rule-based baseline first, learned runtime and availability
   models second, and how they are measured.
4. [Repository blueprint](docs/04-blueprint.md): the directory tree and the boundaries between parts.
5. [Roadmap](docs/05-roadmap.md): phases from a LAN MVP to signed installers, each with acceptance
   checks.

It grows out of [ComputeLink](https://github.com/ananyaguin/Compute-Link), the browser version:
same lease, verification and prediction ideas, now with native sandboxes, OS priority control and
real tools.
