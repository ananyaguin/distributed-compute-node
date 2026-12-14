# SWARM AI

Every home, lab and college has computers sitting idle while one of them struggles with a render,
a dataset or a stack of scans. SWARM AI turns all of them into one private compute swarm: install
it on each computer, click **Start a new group** on one and **Join** on the others, and heavy work
spreads across every free CPU and GPU, on Wi-Fi, a LAN or the internet.

- **Run heavy work on all of them at once.** Blender renders, video transcodes (NVIDIA NVENC), OCR
  of scanned pages, parameter sweeps, or any command over a list of items are cut into tasks and
  run on the machines that have the CPU, GPU, memory and tools for them.
- **Open desktop apps on an idle machine.** `swarm open chrome` (or `code`, `idea`, `firefox`)
  starts the app on the machine with the most free memory and shows its window on yours.
- **Phones join from a QR code.** Anyone in the room scans the code on the screen and their
  phone's browser paints part of a 4K picture with the laptops. Nothing to install.
- **AI pictures on every laptop.** `swarm imagine "a fox made of fire"` paints pictures with
  SD-Turbo on every machine set up for it, on its GPU (NVIDIA or Apple) or CPU.
- **Watch it live.** The dashboard draws the swarm in real time: tasks fly from the hub to each
  machine and back, every machine shows how busy it is, and a chart tracks throughput.

A running program cannot move its memory or CPU work to another computer over a network, so SWARM
AI does not pretend to merge machines into one. It sends whole pieces of work to other machines,
and runs whole apps there.

## The intelligence in the swarm

The hub learns from every task it hands out, and acts on what it learns:

- **Machine speed.** Each finished task is compared with the job's average, and each machine keeps
  a smoothed speed score (exponential moving average): 2.0x means twice as fast as the swarm
  average on the same work.
- **Finish-time prediction.** Each running job shows when it should finish, from the time its
  finished tasks took and how many machines are working on it.
- **Tail-aware scheduling.** Near the end of a job, a machine that learned to be less than half as
  fast as the best one leaves the last tasks to faster machines that have room, so a slow laptop
  cannot hold up the whole job.
- **Measured speedup.** Every job reports the work it did against the time it took: 20x means it
  finished twenty times faster than on one core.
- **Self-healing.** A machine that disappears gives its tasks back after its lease runs out; each
  task commits exactly once. With `--verify`, every task runs on two machines, and a machine whose
  results others disagree with is quarantined.
- **Owner first.** Every machine reports its CPU use every three seconds. When its owner opens a
  heavy program, the swarm gives that machine only the cores the owner leaves free and sends the
  rest of the work to the others; when the owner is done, it takes the machine back.
- **Straggler detection.** A running task that has taken more than three times the job's usual
  time is flagged with its machine, a sign that machine is hot or busy.
- **What if.** While a job runs, the swarm works out how much sooner it would end with one more
  machine like its best one.
- **Swarm intelligence panel.** The dashboard says in plain words what all this means right now:
  which machine is fastest, when a job will end, how much faster than one core it ran, what is
  idle, paused, slow or failing.

## What you see

Both windows fit on one screen, with no scrolling, so two laptops side by side show everything.

- **Coordinator dashboard:** key numbers on top (machines, cores, tasks per minute, speedup,
  predicted finish, compute delivered). Below them, a live map where tasks fly from the hub to each
  machine and results fly back in that machine's colour, with one ring for its tasks and one for
  its real CPU use (the owner's share in grey). In the middle, the job on stage: the 4K picture
  fills in strip by strip, each strip scanning in the colour of the machine computing it (other
  jobs show a mosaic of tiles), and a progress chart with the predicted finish as a dashed line.
  On the right, the swarm intelligence panel and live events. Along the bottom, one card per
  machine with its CPU over the last minutes. Jobs and machines open in side drawers; **Present**
  is a full screen view for a projector.
- **Every member's window:** work flowing in from the hub, tasks orbiting the machine while they
  run, gauges for CPU, memory and cores in use, the owner's programs against the swarm's tasks,
  three minutes of CPU history, what this machine has given, and the other machines of the group.

## Demo in five minutes

1. Install SWARM AI on two or three computers on the same Wi-Fi (laptops are fine).
2. On the one you present from, open SWARM AI and click **Start a new group**. Click
   **Add a machine**, and on each other computer choose **Join a group** and paste the code.
3. Plug the laptops in, or tick **Keep working on battery** on each.
4. On the dashboard, click **Run a demo**:
   - **4K picture**: a 3840x2160 fractal in 120 strips, about 20 CPU-minutes of work. It is built
     into SWARM AI, so it runs on every system with nothing else installed. Watch the picture fill
     in, strip by strip, in the colours of the machines computing it.
   - **Burst**: 200 tasks fan out to every core and come back; the throughput chart climbs.
   - **Heavy compute**: 48 prime-counting tasks. The swarm learns which machine is fastest, shows
     a predicted finish, and reports the speedup when it ends.
   - **Failover drill** (while Heavy compute runs): the busiest machine is taken out for 15
     seconds. It finishes what it holds and the rest of the queue flows to the others.
5. From a terminal on the hub, `swarm demo` runs the same 4K picture and saves it as
   `swarm-demo.png`, then prints how much faster than one core it was (`--quick` for a lighter
   one). The commands for each system are below.
6. **Owner comes back:** while Heavy compute or the render runs, type `swarm stress` on the other
   computer (or run `stress.py`, below). Its CPU ring fills grey, the events say the swarm backs
   off, its tiles stop appearing in the mosaic, and the work flows to the other machines. When
   stress ends after a minute, the swarm takes the machine back.
7. Press **Present** for the projector, and switch **Light** or **Dark** to suit the room.

## Showtime: phones and AI pictures together

1. On each laptop that should paint AI pictures, run `swarm setup-ai` once (it needs Python 3.9 or
   newer and downloads PyTorch and the 2.5 GB SD-Turbo model), then restart SWARM AI. The
   Machines drawer lists **imagegen** among its tools.
2. On the dashboard, click **Showtime**. A QR code appears: people scan it with the phone camera
   and tap **Join the swarm**. Phones must be on the same Wi-Fi as the hub laptop.
3. Type a prompt and click **Start the show**. The dashboard goes full screen. The laptops paint 16
   AI pictures, framed in the colour of the machine that made each one, while every machine,
   phones included, builds the 4K picture. Each phone shows its own share of the picture.

**Phones** opens the QR code on its own. From a terminal, `swarm imagine -n 16 "prompt"` sends the
same AI job and saves the pictures in `swarm-images`.

### Heavy work and load from a terminal

`swarm demo` sends the 4K picture to the whole group. `swarm stress` comes with SWARM AI on every system: it keeps all cores and 1 GB of memory busy for
a minute (`--cpu 50 --mem 2G --time 2m` to change that; Ctrl+C stops it). Where the `swarm`
command is:

| System | Command |
|---|---|
| Linux | `swarm demo`, `swarm stress` |
| Windows (PowerShell) | `& "$env:LOCALAPPDATA\Programs\SWARM AI\swarm.exe" demo` (or `stress`) |
| macOS (Terminal) | `"/Applications/SWARM AI.app/Contents/MacOS/swarm-$(uname -m)" demo` (or `stress`) |

On a computer without SWARM AI, the same with Python 3:
[stress.py](https://raw.githubusercontent.com/ananyaguin/distributed-compute-node/main/demo/stress.py)
(save it, then `python3 stress.py`, or `python stress.py` on Windows). A Python version of the
picture,
[render.py](https://raw.githubusercontent.com/ananyaguin/distributed-compute-node/main/demo/render.py),
runs on the coordinator with `python3 render.py`.

For real failover, close the lid of one laptop (or quit SWARM AI on it) in the middle of a job:
about 30 seconds later its unfinished tasks run on the others, and every result still arrives
exactly once.

## Testing it

Automated: `go test ./...` runs every unit and end-to-end test: scheduling, leases and failover,
the learning and tail rules, the sandbox (which proves a task cannot read your home folder or use
the network), the relay for remote apps, and the app's setup window.

By hand, on one computer:

1. Open SWARM AI and click **Start a new group**. The dashboard opens with one machine.
2. Click **Demo**, then **Burst**. The machine's ring fills, tasks per minute rises, the job
   reaches 200/200 and shows its speedup.
3. Click the job's ID to see which machine ran each task and how long it took.
4. Click **Pause** on the machine: it takes no new tasks and the Swarm intelligence panel says so.
   Click **Resume**.
5. In a terminal, `swarm run --range 1-1 -- cat ~/.bashrc` must fail: tasks cannot read your
   home folder.

With a second computer, also check: it appears within seconds after Join; work splits between
both; and when you quit SWARM AI on it in the middle of a job, its tasks finish on the first one.

## Install

Download one file for each computer from the releases page and open it.

| System | File | Install |
|---|---|---|
| Windows 10/11 | `swarm-ai_<version>_windows_setup.exe` | double-click, Install, Finish |
| macOS 11 or newer | `swarm-ai_<version>_macos.dmg` | open it, drag SWARM AI to Applications |
| Ubuntu, Debian | `swarm-ai_<version>_amd64.deb` | double-click, Install (`arm64` for ARM boards) |

The installers are not signed with paid publisher certificates, so the first time each system
asks you to confirm:

- **Windows:** "Windows protected your PC": click More info, then Run anyway.
- **macOS:** "SWARM AI cannot be opened": open System Settings, Privacy & Security, and click
  Open Anyway.

## Start

Open SWARM AI. Its window offers two choices:

- **Start a new group** on one computer, usually the one that is on the most. It opens the group
  dashboard. Click **Add a machine** to get a code.
- **Join a group** on every other computer: paste that code and click Join.

That is all. SWARM AI starts by itself at every login and keeps working in the background. Its icon in
the tray (Windows) or top bar (Linux) has Open SWARM AI, Pause sharing and Quit; on macOS, open
SWARM AI again to show its window, which has Quit. A
laptop running on battery takes no new work unless you tick **Keep working on battery**.

The dashboard shows every computer with its CPU, memory, GPUs and tools, and every job with its
progress, failure logs and result downloads.

On Linux the top-bar icon needs an AppIndicator extension, which Ubuntu has built in. Everything
else in this README uses the `swarm` command, which the Linux and Windows installers include
(Windows: `%LOCALAPPDATA%\Programs\SWARM AI\swarm.exe`; macOS: `"/Applications/SWARM AI.app/Contents/MacOS/swarm-arm64"`, or `swarm-x86_64` on Intel).
Without the app, `swarm up` runs a group and `swarm join <code>` joins one from a terminal.

## Send work from the window

Click **Send work** (or drop files anywhere on either window), and SWARM AI suggests a task for
them: convert videos to MP4, resize photos, read text from scans, render a Blender animation, or
run your own Python script once per data file. It shows which machines have the tool it needs,
cuts the work into one task per file, and runs them on every free machine at once, with a live
split per machine and a **Download results** button at the end. Members can send work too, from
their own window.

When you use your computer heavily, its window says so and names a machine with free cores:
"You are using 85% of this computer. PC-0118 has 6 free cores: send heavy work to the swarm and it
runs there, not here." The dashboard says the same in its intelligence panel. SWARM AI does not move
programs that are already running: a running program's memory, files and windows live on its own
computer. It shares the work you send it, and keeps that work away from any computer whose owner is
busy.

## Run work

```bash
swarm ocr --files 'scans/*.png'                     # text of every page, plus all.txt in page order
swarm video --files 'clips/*.mov' --gpu             # H.264 MP4s, NVIDIA NVENC on GPU machines
swarm render scene.blend --frames 1-250 --chunk 10 --gpu   # PNG frames from Blender (CUDA)
swarm sweep train.py --values 0.1,0.01,0.001 --gpu  # python3 train.py <value> <out folder>, once per value
```

Any command works with `swarm run`, once per item:

```bash
swarm run --range 1-1000 --needs python3 -- python3 simulate.py --seed {item} --out {out}
swarm run --files 'data/*.csv' --with model.py -- python3 {dir}/model.py {file} {out}/{name}.json
```

| Placeholder | Becomes |
|---|---|
| `{item}` | the item: a number, a value, or the file's name |
| `{file}` | the item's input file, copied next to the task |
| `{name}` | that file's name without extension |
| `{first}` `{last}` | the ends of a chunk of a range (`--range 1-100` with `--chunk 10`) |
| `{out}` | the folder for results: everything written there comes back to you |
| `{dir}` | the task's folder, where `--with` files are |

Items come from `--files`, `--range`, `--values` or `--values-file`. Useful flags: `--gpu`,
`--cpus N`, `--mem MB` (also the task's memory limit), `--needs blender,ffmpeg`, `--timeout 30m`,
`--verify` (run every task on two machines and keep the result they agree on), `--net` (allow the
network), `--shell` (run through `sh`/`cmd` for pipes), `--detach`. Results land in
`./swarm-<job>/<item>/`.

The command runs without a shell unless you pass `--shell`, so an item containing spaces or `;`
stays one argument. If no online machine has the tool or GPU a job needs, SWARM AI says so and the job
waits for one.

## Open apps on another machine

```bash
swarm apps                 # which machine offers which apps
swarm open chrome          # on the best idle machine; its window shows here
swarm open code --on desk  # on a machine you choose
```

What the machine running the app needs:

| Running the app | Shows | Needs |
|---|---|---|
| Linux | single app windows | [Xpra](https://xpra.org) |
| Windows 10/11 Pro | single app windows (RemoteApp) | Remote Desktop on (Settings, System, Remote Desktop) and RemoteApp allowed for any program, see below |
| macOS | the whole screen | Screen Sharing on (System Settings, General, Sharing) |

To allow RemoteApp for any program on Windows, run once in PowerShell as administrator:

```powershell
New-Item -Force "HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Terminal Server\TSAppAllowList" | Set-ItemProperty -Name fDisabledAllowList -Value 1
```

What the machine showing it uses: Xpra if installed, otherwise your browser (Xpra's web client);
for Windows apps `mstsc` on Windows, FreeRDP or Remmina on Linux, Windows App on macOS. You sign in
to a Windows machine with one of its own Windows accounts; SWARM AI never handles passwords.

Apps opened for other machines get their own profile folder on that machine, so a remote Chrome
starts clean instead of opening the owner's signed-in browser. Closing the Xpra or Remote Desktop
window, or pressing Ctrl+C where `swarm open` runs, closes the app.

## Networks

- **Same LAN or Wi-Fi:** works as is. The hub announces itself on UDP 7339, so machines find it
  again when its address changes.
- **Different places, with [Tailscale](https://tailscale.com):** install Tailscale on each machine.
  Its addresses go into the join code and app links like any other, and connections are direct.
- **Different places, without Tailscale:** run the hub on [Render](https://render.com) using
  `render.yaml`. Every machine connects out to it, so no router needs an open port, and app
  windows are relayed through it (slower than a direct link). Then, on your own computer:

  ```bash
  DCN_SECRET=<the DCN_SECRET value from Render> swarm connect https://your-hub.onrender.com
  ```

  This prints a join code and makes `swarm run`, `swarm dashboard` and `swarm invite` work from that
  computer. Render's free plan forgets jobs when it restarts; machines rejoin by themselves.

Ports on a self-hosted hub: TCP 7340 (hub), UDP 7339 (announcements), TCP 7342 on machines that
host apps (direct app links), TCP 7343 on the hub for phones (plain HTTP, LAN only). The dashboard is also on `http://127.0.0.1:7349` on the hub machine.

## Security

- All traffic is encrypted. A self-hosted hub has its own certificate, and the join code carries
  its fingerprint, so machines refuse anything else.
- Join codes expire (1 hour by default, `swarm invite --minutes N`). Each machine gets its own token,
  and `swarm remove <machine>` shuts out a lost or stolen one for good.
- On Linux each task runs under Landlock and a seccomp filter: it can read system folders and its
  tool's folder, write only its own folder, and cannot open network sockets (TCP or UDP) or talk
  to local services such as D-Bus, the systemd user manager or the desktop. Your home folder is
  out of reach. `--allow-read <folder>` opens extra folders, such as a Python venv. `--net` lifts
  the network and local-socket limits, so use it only for jobs you trust.
- On macOS tasks run under the system sandbox with the same intent. On Windows they run at idle
  priority in a job object with a memory limit, but can read your files: only join Windows
  machines you trust with your jobs.
- Tasks run at the lowest CPU priority, use at most `--cpu` percent of the cores (75 by default),
  and a machine on battery takes no new tasks unless joined with `--battery`.
- A task that dies with its machine is given to another one. A machine that returns results the
  others disagree with on `--verify` jobs gets strikes and, after two, no more work.
- Phones join with their own code from the QR, which works for two hours. A phone's pass only
  works on the phone port (7343), which offers nothing but its page and the three calls a phone
  needs: it can take strips of the built-in picture and hand them back, and cannot see jobs, files
  or other machines, submit work, or claim more cores than it said when it joined. Phones talk
  plain HTTP, because they cannot trust the hub's own certificate: keep the hub on a network you
  trust. Without phones, start SWARM AI with `DCN_PHONE_ADDR=127.0.0.1:7343` to keep that port off
  the network.
- Remote apps run as the user who runs SWARM AI on that machine. Use `--no-apps` on machines that
  should only run jobs.

## Build from source

```bash
go test ./...
go build -o swarm ./cmd/dcn
VERSION=0.3.0 packaging/build.sh   # every installer into dist/ (needs dpkg-deb, makensis, xorriso)
```

Pushing a tag `v*` to GitHub builds and publishes the packages (`.github/workflows/release.yml`).

The design notes in [docs/](docs/) were written before the build; where they differ, this README
and the code are right. SWARM AI grows out of
[ComputeLink](https://github.com/ananyaguin/Compute-Link), the browser version.
