# Where it runs

AgentBox runs in a VM, and the `agentbox` on the user's machine is that VM's front end
(`internal/hostvm`): `agentbox vm …` manages the VM, and every other command runs inside it.

- **Linux**: Cloud Hypervisor (`agentbox vm init`, `internal/hostvm/chv`), booting a ready-made
  disk with its packages installed (`vmdisk.go`, the `vmdisk-<version>` release the
  [Published VM disk](../../.github/workflows/published-vm-disk.yml) workflow makes), or Debian's cloud
  image when there's none, whose first boot installs them. Host mode (Incus on the
  machine itself) is no longer offered, but still runs for installs from earlier releases until
  `agentbox vm migrate` moves them (`MovePrompt` in `desktop/src/renderer/components/RunInVM.tsx`),
  for root, inside agents, and with `AGENTBOX_FRONT_END=host` (CI); `hostvm.Front` decides.
- **Mac** (D92): Lima, with krunkit when installed (gives memory back) and vz otherwise
  (`internal/hostvm/krunkit.go`). The socket is forwarded to its usual path, the Mac's home is shared
  at the same path, and media goes there (`AGENTBOX_MEDIA`). Android is off.
  `AGENTBOX_FRONT_END=vm AGENTBOX_VM_TYPE=qemu` tests the front end on Linux.
- **Worktrees in a VM** (Cloud Hypervisor, Lima, vz) are on the VM's own disk, still linked to the project's
  repository on the host (`internal/agent/worktrees.go`); agents made before that, and an iOS
  project's on a Mac, keep theirs on the share (`paths.SharedWorktrees`).

- **The VM's disk** ([`docs/vm-disk.md`](../../docs/vm-disk.md)): never read `smaps_rollup`, `smaps`, `numa_maps`
  or `pagemap` of Cloud Hypervisor on the host: it stops every disk of the VM for as long as it takes.
  Measure with `scripts/vm-disk-stalls.py` after changing the supervisor or the disks.

- **Windows** (D94): `agentbox.exe` (`cmd/agentbox/main_windows.go`, `internal/hostwsl`) runs
  everything in a WSL 2 distro of AgentBox's own, and relays the apps to its daemon over a named
  pipe. `agentbox wsl status --json` diagnoses what stands in the way, in order (WSL missing or old,
  the Virtual Machine Platform off, virtualization off in the firmware, a VM without nested
  virtualization, a pending restart: `diagnose.go`); `agentbox wsl fix` does everything Windows can
  behind one administrator prompt (exit 3: restart; 4: the rest is the BIOS's or the host's),
  `agentbox wsl restart [--firmware]` restarts and setup resumes after it, and `agentbox wsl init`
  makes the distro; both apps' Setup and `install.ps1` run them. The app starts `wsl init` by itself,
  once per launch, when nothing is in the way and the distro is known to be missing or half made
  (`startsWSLSetup` in `desktop/src/renderer/lib/setup.ts`, on `setup.distro`), unless `agentbox wsl
  auto-setup off` (`install.ps1 -NoSetup`) said not to.
- **Installing** is one line per system, both scripts in `internal/installsh` (tested against fake
  machines, attached to each stable GitHub release by `release.yml`, served from
  `releases/latest/download/`): `install.sh` on Linux
  and a Mac, `install.ps1` on Windows.
- **The native app** (`native/`, Rust and GPUI, experimental) is a second client of the socket with
  the `agentbox` tool built in (`scripts/native-cli.sh`), packaged by `scripts/native-package.sh`.
  CI doesn't build or check it, and the nightly and release builds don't ship it any more: its
  sources and those scripts stay in the repository, for building it by hand.
