//go:build !windows

package main

import (
	"agentbox/internal/leadsandbox"
	"os"

	"agentbox/internal/cli"
	"agentbox/internal/homehost"
	"agentbox/internal/hostvm"
	"agentbox/internal/hostwsl"
	"agentbox/internal/iossim"
)

func main() {
	// `agentbox machines` is this machine's own: its containers, for the AI
	// tools running here, with no daemon or VM involved.
	if len(os.Args) > 1 && os.Args[1] == "machines" {
		os.Exit(cli.Execute())
	}
	// `agentbox home-host` is the user's computer's, wherever the daemon runs:
	// it runs the Home chat's AI tool there, for the daemon (homehost).
	if len(os.Args) > 1 && os.Args[1] == "home-host" {
		os.Exit(homehost.Main(os.Args[2:], cli.Version()))
	}
	// `agentbox lead-sandbox` runs an AgentBox server's leads apart from its
	// hub (serve, in the leads' container), and starts them there (exec, for
	// the daemon): no daemon, VM or front end of its own.
	if len(os.Args) > 1 && os.Args[1] == leadsandbox.Command {
		os.Exit(leadsandbox.Main(os.Args[2:]))
	}
	// The iOS Simulator's helper runs beside the simulator, on the Mac,
	// which the front end starts there (internal/iossim).
	if len(os.Args) > 1 && os.Args[1] == iossim.HelperCommand {
		os.Exit(iossim.Main(os.Args[2:], cli.Version()))
	}
	// `agentbox snap` and `agentbox browser-cookies` are the user's machine's
	// too, VM or not: the window they capture and the export they read are
	// here. They reach the daemon in the VM through its socket, forwarded to
	// its usual path, and never start one here. So is `agentbox ssh-config`:
	// the ssh config and key it writes are this machine's, for its ssh and
	// editors, whose ProxyCommand (ssh-proxy) is then forwarded to the VM.
	if len(os.Args) > 1 && (os.Args[1] == "snap" || os.Args[1] == "browser-cookies" || os.Args[1] == "ssh-config") && hostvm.Front() {
		_ = os.Setenv("AGENTBOX_NO_AUTOSTART", "1")
		os.Exit(cli.Execute())
	}
	// So is `agentbox connector approve`: the user lets this computer run a
	// connector's command on this computer, not in the VM (internal/hostcmd).
	if len(os.Args) > 2 && (os.Args[1] == "connector" || os.Args[1] == "connectors") && os.Args[2] == "approve" && hostvm.Front() {
		_ = os.Setenv("AGENTBOX_NO_AUTOSTART", "1")
		os.Exit(cli.Execute())
	}
	// On a Mac, AgentBox runs in a Linux VM, and this binary is its front end;
	// on Linux too once `agentbox vm init` made one (Cloud Hypervisor). On a
	// Linux machine running AgentBox itself, `agentbox vm …` is still the
	// front end's: vm init is how the machine becomes one, and vm status says
	// which it is.
	// Help is this binary's own, the VM's being the same build: asking for it
	// never starts the VM.
	if hostvm.Handles(os.Args[1:]) && !hostvm.Help(os.Args[1:]) {
		os.Exit(hostvm.Main(os.Args[1:], cli.Version()))
	}
	// On Windows it runs in a WSL distro, and this is that front end.
	// AGENTBOX_FRONT_END=wsl makes it the Windows front end on Linux too: how
	// it is tested without Windows (internal/hostwsl/fakewsl).
	if hostwsl.Front() {
		os.Exit(hostwsl.Main(os.Args[1:], cli.Version()))
	}
	os.Exit(cli.Execute())
}
