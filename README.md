# dcn: your computers as one private compute cluster

Install `dcn` on every computer you own (Linux, Windows, macOS) and link them on the same Wi-Fi or
LAN, or across the internet. Then:

- **Run heavy work on all of them at once.** Blender renders, video transcodes, OCR of scanned
  pages, parameter sweeps, or any command over a list of items are cut into tasks and run on the
  machines that have the CPU, GPU, memory and tools for them.
- **Open desktop apps on an idle machine.** `dcn open chrome` (or `code`, `idea`, `firefox`...)
  starts the app on the machine with the most free memory and shows its window on yours, so a
  weak laptop can use a strong desktop's CPU, RAM and GPU.

A running program cannot move its memory or CPU work to another computer over a network, so dcn
does not pretend to merge machines into one. It does the two things that work: send whole pieces
of work to other machines, and run whole apps there.

## Install

Download one file for each computer from the releases page and open it.

| System | File | Install |
|---|---|---|
| Windows 10/11 | `dcn_<version>_windows_setup.exe` | double-click, Install, Finish |
| macOS 11 or newer | `dcn_<version>_macos.dmg` | open it, drag dcn to Applications |
| Ubuntu, Debian | `dcn_<version>_amd64.deb` | double-click, Install (`arm64` for ARM boards) |

The installers are not signed with paid publisher certificates, so the first time each system
asks you to confirm:

- **Windows:** "Windows protected your PC": click More info, then Run anyway.
- **macOS:** "dcn cannot be opened": open System Settings, Privacy & Security, and click Open
  Anyway next to dcn.

## Start

Open dcn. Its window offers two choices:

- **Start a new group** on one computer, usually the one that is on the most. It opens the group
  dashboard. Click **Add a machine** to get a code.
- **Join a group** on every other computer: paste that code and click Join.

That is all. dcn starts by itself at every login and keeps working in the background. Its icon in
the tray (Windows), menu bar (macOS) or top bar (Linux) has Open dcn, Pause sharing and Quit. A
laptop running on battery takes no new work unless you tick **Keep working on battery**.

The dashboard shows every computer with its CPU, memory, GPUs and tools, and every job with its
progress, failure logs and result downloads.

On Linux the top-bar icon needs an AppIndicator extension, which Ubuntu has built in. Everything
else in this README uses the `dcn` command, which the Linux and Windows installers include
(Windows: `%LOCALAPPDATA%\Programs\dcn\dcn.exe`; macOS: `/Applications/dcn.app/Contents/MacOS/dcn`).
Without the app, `dcn up` runs a group and `dcn join <code>` joins one from a terminal.

## Run work

```bash
dcn ocr --files 'scans/*.png'                     # text of every page, plus all.txt in page order
dcn video --files 'clips/*.mov' --gpu             # H.264 MP4s, NVIDIA NVENC on GPU machines
dcn render scene.blend --frames 1-250 --chunk 10 --gpu   # PNG frames from Blender (CUDA)
dcn sweep train.py --values 0.1,0.01,0.001 --gpu  # python3 train.py <value> <out folder>, once per value
```

Any command works with `dcn run`, once per item:

```bash
dcn run --range 1-1000 --needs python3 -- python3 simulate.py --seed {item} --out {out}
dcn run --files 'data/*.csv' --with model.py -- python3 {dir}/model.py {file} {out}/{name}.json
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
`./dcn-<job>/<item>/`.

The command runs without a shell unless you pass `--shell`, so an item containing spaces or `;`
stays one argument. If no online machine has the tool or GPU a job needs, dcn says so and the job
waits for one.

## Open apps on another machine

```bash
dcn apps                 # which machine offers which apps
dcn open chrome          # on the best idle machine; its window shows here
dcn open code --on desk  # on a machine you choose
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
to a Windows machine with one of its own Windows accounts; dcn never handles passwords.

Apps opened for other machines get their own profile folder on that machine, so a remote Chrome
starts clean instead of opening the owner's signed-in browser. Closing the Xpra or Remote Desktop
window, or pressing Ctrl+C where `dcn open` runs, closes the app.

## Networks

- **Same LAN or Wi-Fi:** works as is. The hub announces itself on UDP 7339, so machines find it
  again when its address changes.
- **Different places, with [Tailscale](https://tailscale.com):** install Tailscale on each machine.
  Its addresses go into the join code and app links like any other, and connections are direct.
- **Different places, without Tailscale:** run the hub on [Render](https://render.com) using
  `render.yaml`. Every machine connects out to it, so no router needs an open port, and app
  windows are relayed through it (slower than a direct link). Then, on your own computer:

  ```bash
  DCN_SECRET=<the DCN_SECRET value from Render> dcn connect https://your-hub.onrender.com
  ```

  This prints a join code and makes `dcn run`, `dcn dashboard` and `dcn invite` work from that
  computer. Render's free plan forgets jobs when it restarts; machines rejoin by themselves.

Ports on a self-hosted hub: TCP 7340 (hub), UDP 7339 (announcements), TCP 7342 on machines that
host apps (direct app links). The dashboard is also on `http://127.0.0.1:7349` on the hub machine.

## Security

- All traffic is encrypted. A self-hosted hub has its own certificate, and the join code carries
  its fingerprint, so machines refuse anything else.
- Join codes expire (1 hour by default, `dcn invite --minutes N`). Each machine gets its own token,
  and `dcn remove <machine>` shuts out a lost or stolen one for good.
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
- Remote apps run as the user who runs dcn on that machine. Use `--no-apps` on machines that
  should only run jobs.

## Build from source

```bash
go test ./...
go build -o dcn ./cmd/dcn
VERSION=0.2.0 packaging/build.sh            # .deb and Windows setup into dist/ (needs dpkg-deb, makensis)
VERSION=0.2.0 packaging/macos/build-dmg.sh  # the macOS .dmg, on a Mac
```

Pushing a tag `v*` to GitHub builds and publishes the packages (`.github/workflows/release.yml`).

The design notes in [docs/](docs/) were written before the build; where they differ, this README
and the code are right. dcn grows out of
[ComputeLink](https://github.com/ananyaguin/Compute-Link), the browser version.
