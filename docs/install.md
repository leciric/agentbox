# Installing AgentBox

AgentBox is a desktop app with the `agentbox` command-line tool inside. One command checks your
computer and installs it. On Linux and on a Mac:

```bash
curl -fsSL https://github.com/leciric/agentbox/releases/latest/download/install.sh | sh
```

On Windows, in PowerShell:

```powershell
irm https://github.com/leciric/agentbox/releases/latest/download/install.ps1 | iex
```

Then open **AgentBox** (on a Mac and on Windows it opens by itself). Its **Setup** does the rest
the first time it runs: it makes AgentBox's VM, or on Windows its WSL distro, installing WSL first
when it's missing; gets the machine your agents are copied from; and logs you in to Claude Code,
Codex or OpenCode.

(See [macOS and Windows](#macos-and-windows-alpha) for what those two are and aren't yet.)

## What the install script does

Before it downloads anything, it checks that this computer can run AgentBox, and lists everything
that's missing at once, in plain words. On Linux:

| Check | Needs | If it's missing |
|---|---|---|
| Processor | x86_64 (Linux on ARM isn't supported yet) | It stops. |
| Virtualization | `/dev/kvm`, for AgentBox's VM | No virtualization: it stops, and says to turn on Intel VT-x or AMD-V in the firmware's settings, or nested virtualization in a VM. A `/dev/kvm` you can't open yet, or KVM's module not loaded, is fine: Setup fixes both (see [below](#kvm)). |
| Memory | 8 GB | It stops. |
| Disk | 30 GB free in your home folder, where the VM's disk goes | It stops. |
| FUSE | `/dev/fuse` and libfuse2, only for the AppImage | It stops, and names the package to install. |

Then it downloads the latest release, checks it against the release's `SHA256SUMS`, and installs
the package that fits your distribution:

- **Debian and Ubuntu**: the `.deb`, with `apt-get` (asks for your password, through `sudo`).
- **Arch** and its derivatives: the `.pacman`, with `pacman` (asks for your password, through `sudo`).
- **Anything else**, Fedora included: the AppImage, in `~/.local/bin/AgentBox.AppImage`, with an
  entry in your applications menu. No password.

**On a Mac** it checks for macOS 13 or later, 8 GB of memory and 30 GB free, then downloads the
`.zip` for your Mac (Apple silicon or Intel), checks it, and puts **AgentBox** in `/Applications`
(or `~/Applications` when that one isn't yours to write to), replacing a copy that's there, and
opens it. No password. A download made by `curl` isn't quarantined, so the app opens without the
right-click **Open** a browser's download needs while the app isn't notarized. Quit AgentBox first
when it's open: the script stops and says so.

**On Windows**, `install.ps1` checks for 64-bit Windows 10 version 2004 or later (or Windows 11),
8 GB of memory and 30 GB free on the drive with `%LOCALAPPDATA%`, where AgentBox keeps its WSL
distro. WSL not being installed yet is fine, and it says so: Setup installs it. Then it downloads
the installer, checks it, runs it silently for your user alone (no administrator), and opens
AgentBox. Its options are environment variables when it's piped into `iex`, and parameters when
it's run from a file:

| Option | Piped | What |
|---|---|---|
| `-Check` | `$env:AGENTBOX_INSTALL_CHECK = 1` | Only the checks |
| `-Native` | `$env:AGENTBOX_INSTALL_NATIVE = 1` | The [native app](#the-native-app-experimental) instead |
| `-Channel nightly` | `$env:AGENTBOX_CHANNEL = 'nightly'` | The newest nightly |
| `-NoOpen` | `$env:AGENTBOX_INSTALL_NO_OPEN = 1` | Don't open AgentBox afterwards |
| `-NoSetup` | `$env:AGENTBOX_INSTALL_NO_SETUP = 1` | Don't set up WSL or its distro: both wait until you start them in Setup |

When it opens, AgentBox downloads and sets up its WSL distro by itself (about 2 GB). To have it
wait for you instead, install with `-NoSetup`, or run `agentbox wsl auto-setup off` before you
open it. It then waits until you press the button in Setup, run `agentbox wsl init` or `agentbox
wsl fix`, turn it back on with `agentbox wsl auto-setup on`, or run `install.ps1` again without
`-NoSetup`. The native app always waits for its button.

Each runs only once it has downloaded completely: a connection cut half-way runs nothing.

| Option | What |
|---|---|
| `--check` | Only the checks: says what it would install, downloads nothing |
| `--appimage` | The AppImage, whatever your distribution |
| `AGENTBOX_CHANNEL=nightly` | The newest nightly instead of the newest release |

`install.sh`'s options go after `sh -s --`:

```bash
curl -fsSL https://github.com/leciric/agentbox/releases/latest/download/install.sh | sh -s -- --check
```

To read the script before running it, download it first:

```bash
curl -fsSLO https://github.com/leciric/agentbox/releases/latest/download/install.sh
less install.sh
sh install.sh
```

### By hand

Every release's files are on the [downloads page](https://github.com/leciric/agentbox/releases/latest):

| File | What |
|---|---|
| `AgentBox-<version>-x86_64.AppImage` | Any distribution: `chmod +x` it and run it. Needs FUSE: `fuse2` (Arch), `fuse-libs` (Fedora), `libfuse2` (Debian 12, Ubuntu 22.04) or `libfuse2t64` (Ubuntu 24.04) |
| `AgentBox-<version>-amd64.deb` | Debian and Ubuntu: `sudo apt install ./AgentBox-<version>-amd64.deb` |
| `AgentBox-<version>-x64.pacman` | Arch: `sudo pacman -U AgentBox-<version>-x64.pacman` |
| `SHA256SUMS` | Checksums: `sha256sum -c --ignore-missing SHA256SUMS` |

## AgentBox's VM, on Linux

On Linux, AgentBox runs in a VM of its own: the daemon, Incus and every agent in one
[Cloud Hypervisor](https://www.cloudhypervisor.org) VM, with the CPUs and memory cap you give it
rather than all of your computer's, so heavy agent work can't freeze your desktop. Nothing is
installed on your system and no password is asked. It needs `/dev/kvm` (see [KVM](#kvm) below
if your user can't open it yet) and an `ssh` client. Setup makes it, at the size you pick; from the command line it's
`agentbox vm init` (`--cpus`, `--memory-cap`), which fetches Cloud Hypervisor, passt, virtiofsd and
the VM's disk into `~/.local/share/agentbox/vm` and sets the VM up (about a minute). Every
other `agentbox` command runs in the VM, and until it's made says to run `agentbox vm init`.

The VM's disk is a ready-made one AgentBox publishes on its GitHub releases (`vmdisk-<version>`,
about 230 MB, as big as Debian's own): Debian 13's cloud image with Incus and the other packages
the VM needs already installed, checked against the release's `SHA256SUMS`, so the VM's first boot
only sets up your user, your home's share and its keys. When it can't be downloaded, or this
version of AgentBox has none (only the newest is kept), `vm init` says so and uses Debian's own
cloud image instead, whose first boot installs those packages from Debian: a few minutes more, as
slow as your network. `AGENTBOX_VM_DISKS_URL=off` always does that. The release lists every
package in the disk, with where its sources are.

The VM starts with 4 GiB and takes more memory as its agents need it, up to its cap (three quarters
of your memory by default), and gives it back as they stop. The cap can't go past your computer's
memory less 4 GiB, or less 6% of it on a computer with more than 66 GiB (a cap set higher by hand
is lowered to it). While it runs, the VM grows only into what your computer has free beyond the larger
of 3 GiB and an eighth of its memory, and gives back what it can spare within seconds when your
computer has less than that free or stalls for memory. It also lets go of files its agents read
once and haven't touched since: after a few minutes without growing or shrinking, up to 2 GiB of
them every 5 minutes, even when your computer isn't short. It keeps what the agents read again
and again, and waits while they are reading back files it let go. When your computer is what keeps the VM
from growing, the top bar's machine status says so, with how much the agents need. The top bar's **Free resources** stops
every agent and turns the VM off. Settings → Storage and machine changes its CPUs and cap (in GiB,
or as a share of your computer's memory), as does `agentbox vm resize`: a running VM changes at once, and its agents keep running. Your home folder is
shared with the VM at the same path, so projects stay where they are. Each agent's worktree is
on the VM's own disk, where builds and installs don't go through the share: its commits and
branch are in your project's repository as soon as it makes them, and **Open in** opens the
worktree in your editor, inside the agent's machine. Agents made by an earlier release keep theirs in your
home.
`agentbox vm delete --yes` removes it, and every agent's machine in it. Android emulators run in
the VM's agents when your CPU's KVM module has nested virtualization on (`nested=1`), and boot in
30–50 seconds rather than 20–25; GPUs aren't available in the VM.

Agents share the VM's memory, and every agent starts at once. Each agent's machine may use half of
the VM's memory cap (Settings → Storage and machine → **Memory for one agent**, 10% to 90%): a
process that outgrows that is stopped at once inside that machine, and its agent is told what was
stopped and to run fewer test workers at once, while the daemon, Incus and the other agents keep
the rest. The VM has no swap: when the agents together need more memory than it has, the
kernel stops one of their processes, never the daemon, Incus or a project's chat, whose memory is
kept for them, and that agent's chat says what was stopped and why. All the agents together may use
the memory the VM has now, less what AgentBox, Incus, the project chats and the VM's own services
hold and 1 GiB (at least 2 GiB in all): past that a process of theirs is stopped the same way, before
the VM itself runs out. Nothing waits for memory: an agent's machine starts when
you ask (a few seconds after the one before it, when several start at once), and its tests and
builds start at once and are never paused. The one exception is your computer itself: while it is
nearly out of memory (under 2 GiB free, or 6% of its memory when that's more), no agent's machine
starts and AgentBox stops agents to give memory back, and they start again as soon as it is over
that. Agents' disk use also gives way to the daemon's and Incus's: the VM's disks use the BFQ scheduler, and each agent's
machine gets a quarter of their weight, so a build writing as fast as it can doesn't keep Incus from
answering. An agent may write 24 GiB as fast as the disk takes it, and gets that back at 32 MiB a
second, so builds and installs aren't slowed; one that keeps writing past it has the commands that
write paused for up to 10 seconds at a time to hold it to that rate, and is told, while its chat goes
on. While AgentBox itself is waiting for the disk, that starts after 4 GiB for the agent writing the
most. Turn it off in Settings → Storage and machine → **Slow agents that keep writing to the disk**. Tests and builds split the VM's cores between those running at once (Go, make, cargo,
vitest, turbo, nx, pnpm workspaces, and with the setting below jest, Gradle and TypeScript 7's
`tsc`), however busy your computer is; any other command can join in as
`agentbox heavy -- <command>`. While the VM's memory is short they also start with fewer workers
(Settings → Storage and machine → **Fewer build workers when memory is short**, on by default): no
more than the memory free as one starts can hold, counting what the VM can still grow to and less
what the other builds running will likely still take, and never more than its agent's own limit
leaves; at least one. What one worker takes is learned for each project and tool from the runs that
finish, starting from a generous guess. This only lowers the count as a command starts: nothing
waits, and nothing already running changes. The Running view shows each build's count and why
("4 workers: 2.1 GiB free"); turn the setting off for the cores alone. Running the app, Docker
Compose, Playwright, the desktop or a recording never waits for anything either. To give every
agent more, raise the VM's cap (`agentbox vm resize --memory-cap`).

An agent that's only editing code holds little: its browser closes after five minutes unused (no
browser or desktop tool call, nothing watching its Desktop tab) and opens again on the next use,
and its Docker starts on the first `docker` command instead of at boot, and stops after five
minutes with no container running.

## Upgrading from 0.16

Upgrading to 0.17 removes the Tasks tab and deletes its tasks: they aren't exported anywhere, so
copy any open tasks somewhere else before you upgrade.

## Moving an installation from before the VM

Earlier versions could also run agents directly on your computer's own Incus. An installation set
up that way keeps working exactly as it was until you move it, and nothing of it is deleted. After
updating, the app says once that AgentBox runs in a VM now and takes you to Settings → Setup →
**Move to a VM**; `agentbox vm migrate` does the same from the command line. It moves all of it in
one step: projects, settings, accounts, notes, memory, chats and media, and every agent with its
branch, worktree (uncommitted changes included), title and model. Each agent gets a new
machine in the VM, and its chat carries on; what was installed inside its old machine, and its home
folder outside the worktree, don't come along. It backs `state.db` up first, checks that everything
arrived, and can be run again if it stops half-way. Your system's Incus, and everything else in it,
stays as it was: the agents' old machines stay there, stopped, until you remove them with
`agentbox vm migrate --remove-old` (or the same place in Settings), which removes only AgentBox's
own. Until you remove them, `agentbox vm delete --yes` goes back to running on your system as before.

## KVM

AgentBox's VM needs `/dev/kvm`. Arch and Fedora give it to every user. Debian and Ubuntu give it
only to the `kvm` group, which counts from your next login, so a new install there can't open it
yet. When Setup finds that, it shows **Give access to KVM**: one password prompt, and the VM can be
made straight away, with no need to log out. From a terminal, the same is:

```bash
sudo agentbox host kvm
```

It gives your user `/dev/kvm` now (an access-control entry on the device, which counts for the
programs you're already running) and adds you to the `kvm` group for your later logins. On a
system with no `kvm` group, it adds a udev rule instead that gives `/dev/kvm` to whoever is using
the computer's screen. When there's no `/dev/kvm` at all but the processor can virtualize, it loads
KVM's module, now and at every start. It's safe to run again.

If the processor shows no virtualization at all, it's off in the firmware's settings (Intel VT-x or
AMD-V, often under CPU or Advanced), or, in a virtual machine, nested virtualization is off. Only
you can turn that on; Setup says so.

## When something doesn't work

```bash
agentbox doctor          # every check, in order, each ok, warn or FAIL, with its fix
agentbox doctor --fix    # first fix what's safe to try again
agentbox doctor --json   # the same, for a script
```

It checks that this computer can run a VM (KVM, or Lima on a Mac), that the VM runs and its daemon
answers with this command's version, disk space, that downloads of the base image and GitHub are
reachable, the base image, the Home chat's AI tool and its login, the GitHub CLI and your GitHub
account. It exits 1 when a check fails.

`--fix` starts the VM or the daemon, restarts a daemon older than the command, downloads the base
image (building it when the download fails), and installs the chat's AI tool and the GitHub CLI.
Everything else has a command to run, or a step only you can take, such as turning on
virtualization in the firmware.

Setup in the app shows the same list at the top, with **Fix it** on what fixes itself. A check that
fails with no such fix also has **Ask Home to fix it**: it opens a new session of the Home chat,
told what failed and the end of the daemon's log, on the Home chat's own AI tool and account. It
looks into it from where the daemon runs, fixes what it can there, and gives you as commands what
only you can do on your computer. It isn't offered for a warning, or when the failing check is
the AI tool's login, which the Home chat needs to run at all.

## macOS and Windows (alpha)

AgentBox also runs on a **Mac**, in a Linux VM it makes for you with [Lima](https://lima-vm.io)
(Setup downloads Lima when the Mac has none; a Lima you installed is used first), and on **Windows**, in a WSL2 distro it sets up the same way: the
daemon, Incus and every agent are the Linux ones, and the app and `agentbox` command on your machine
just talk to them there. Both are newer than the Linux build and ship unsigned for now — on a Mac,
right-click AgentBox in Applications and choose **Open** the first time; on Windows, the installer
and antivirus may need an exception. Download `AgentBox-<version>-mac-arm64.dmg` or
`-mac-x64.dmg`, or `AgentBox-<version>-x64-setup.exe` (installer) or `-x64-portable.exe`, from the
same [downloads](https://github.com/leciric/agentbox/releases/latest) page, or let
[the install script](#installing-agentbox) do it, which needs neither exception.

On Windows, Setup first needs WSL 2. When it isn't installed, or Windows' Virtual Machine Platform
is off, Setup offers **Install WSL** (or **Turn it on**): one administrator prompt from Windows,
then a window of WSL's own shows its progress. When Windows has to restart to finish, Setup says
so, and carries on from the same place afterwards. Once WSL 2 works, the app downloads and sets up
AgentBox's distro by itself (about 2 GB), with nothing to click, unless you
[asked it to wait](#installing-agentbox). If that fails, it shows why, with **Try again**. From a terminal the same is `agentbox wsl install`, then `agentbox wsl
init`. Only virtualization turned off in the firmware (BIOS/UEFI) is left for you to turn on.

### The native app (experimental)

A rewrite of the desktop app in Rust, beside the Electron one and for the same AgentBox. Nightlies
have it for Linux, Apple silicon Macs and Windows, and releases for Windows:
`AgentBox-Native-experimental-<version>-windows-x64-setup.exe` installs it for your user alone, in
`%LOCALAPPDATA%\Programs\AgentBox Native`, with a Start menu entry and an uninstaller, asking for
no administrator (`install.ps1 -Native` downloads and runs it). It has the `agentbox` tool built
in, so it needs nothing else installed: where there's no AgentBox yet it offers **Install WSL**
and **Set up the distro** on Windows, and **Set up the VM** on Linux and a Mac, and shows how each
goes. It updates itself in place.

On a Mac the same memory rule holds: AgentBox's VM never takes more than your computer's memory
less 4 GiB (6% of it past 66 GiB), the most Settings and `agentbox vm resize` let you give the Lima
VM. Windows keeps more, the larger of 4 GiB and a quarter of its memory, because WSL sizes its VM
itself and nothing gives memory back the moment Windows needs it. WSL gives its distros half of
your memory unless `memory=` under `[wsl2]` in `%UserProfile%\.wslconfig` says otherwise. Setup
lowers a `memory=` set above the limit to it, and leaves one under it alone. WSL reads that file when it starts, so the new limit
counts after `wsl --shutdown` or a restart. Setup doesn't run that for you, because it would also
stop your other distros.

On Windows, Android emulators run in agents when WSL has `/dev/kvm`: set
`nestedVirtualization=true` under `[wsl2]` in `%UserProfile%\.wslconfig`, then `wsl --shutdown`.
The Android SDK they use is a Linux one, installed in the WSL distro (in `~/Android/Sdk`, or where
`AGENTBOX_ANDROID_SDK` says), not Android Studio's on Windows. On a Mac, Android is off.

On a Mac with Apple Silicon, the VM is made with [krunkit](https://lima-vm.io/docs/config/vmtype/krunkit/)
when it's installed: it has a GPU for agents, and gives the memory its agents stop using back to
your Mac. The app's Setup installs it with Homebrew when it's missing (**Install krunkit and set up
the VM**), as does `agentbox vm krunkit`; by hand, before setting AgentBox up:

```bash
brew tap slp/krun && brew trust slp/krun && brew install krunkit
```

Lima's krunkit driver comes with Homebrew's Lima from 2.0 (`brew upgrade lima`), and with the Lima
that Setup downloads. Without krunkit,
the VM is made with Apple's Virtualization framework: no GPU, and it keeps whatever memory it has
used until it stops. A VM keeps the kind it was made with: to switch an existing one, Settings →
**GPU for agents** offers to install krunkit and remake the VM, or `agentbox vm krunkit --remake
--yes`. Either removes every agent's machine, the base image and AgentBox's projects and agents
(agents' commits stay on their branches in your projects, but their worktrees on the VM's disk
go with it: commit or push what you want to keep first).

A krunkit VM also has a **GPU for agents**: Vulkan, run on your Mac's GPU through Metal, and
OpenGL on top of it. Turning on "GPU for agents" in Settings readies it, building a Vulkan driver
in the VM (a few minutes). A VM made before this needs Debian's generic kernel too, and one restart
for it (`agentbox vm stop`, then `agentbox vm start`); its old kernel stays until the new one has
started, and the VM goes back to it if the new one doesn't (restart the VM again if it hangs).
`agentbox vm gpu` says what the VM has, and `agentbox vm gpu --agent project/agent` what an agent
gets. Apple's Virtualization framework gives a Linux VM no 3D, so a
VM made without krunkit has none.

With Xcode installed, agents on a Mac can use the **iOS Simulator**, which runs on the Mac itself,
beside the VM: an agent's panel has an iOS view to pick a simulator, boot it, and watch and use its
screen, and agents drive it with `agentbox ios` (open, tap, swipe, type, screenshot, install a `.app`
built for the simulator, launch). An agent can't build for iOS, but a dev build already on the simulator runs its code:
`agentbox ios forward 8081 <api port>` makes its Metro and API reach the Mac at `http://localhost:<port>`.
The simulators are the Mac's, shared by every agent. A small helper,
`agentbox ios-helper`, runs on the Mac for it, started by any `agentbox` command there (the app runs
them); it listens on the Mac's `127.0.0.1` only, with a token in AgentBox's config, and the VM's
daemon reaches it there. It doesn't run with the experimental vz driver below, and hasn't been tried
on a real Mac yet.

On a Mac there is also an **experimental** way without Lima: `agentbox vm init --driver vz` (or
**Apple Virtualization, without Lima** in the app's Setup) has AgentBox run the VM itself with
Apple's Virtualization framework, on macOS 13 or later. It hasn't been tried on a real Mac yet; its
VM holds all of its memory while it runs, and `agentbox vm delete --yes` goes back to Lima's. It
boots the same ready-made disk as on Linux (Lima's VM doesn't: it starts from Lima's own Debian
image, and its first boot installs Incus). A build of your own needs signing for it:
`scripts/mac-sign.sh bin/agentbox`.
