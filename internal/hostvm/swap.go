package hostvm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"agentbox/internal/api"
	"agentbox/internal/paths"
)

// AgentBox's VM has no swap (decided Nov 2026): agents' memory.swap.max is 0,
// and nothing waits for memory. Earlier releases let `agentbox vm swap on`
// give the VM a swapfile on its own disk, listed in its /etc/fstab, so a VM
// made by one may still have it. Only the way out is kept: `agentbox vm swap
// off` (and the app's switch, shown only while there is swap) takes it away.
// The front end does it the way it does host setup, with a script run in the
// VM over exec, the same for Lima and Cloud Hypervisor. The size it last made
// is also kept on the host (swapSettingFile), so `vm status` can say it
// without reaching into the VM, and say it while the VM is off.

// swapPath is the swapfile earlier releases made in the VM.
const swapPath = "/swapfile"

// swapSettingFile is where the host keeps the size of the VM's swapfile.
func swapSettingFile(p paths.Paths, name string) string {
	return filepath.Join(p.Config, "vm", name+"-swap.json")
}

type swapSetting struct {
	Size int64 `json:"size"`
}

// SwapSize is the swapfile `vm swap` last made in the VM named name: 0 when
// swap is off, or was never turned on.
func SwapSize(p paths.Paths, name string) int64 {
	b, err := os.ReadFile(swapSettingFile(p, name))
	if err != nil {
		return 0
	}
	var s swapSetting
	if json.Unmarshal(b, &s) != nil {
		return 0
	}
	return max(s.Size, 0)
}

func writeSwapSize(p paths.Paths, name string, size int64) error {
	file := swapSettingFile(p, name)
	if size == 0 {
		if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	b, _ := json.Marshal(swapSetting{Size: size})
	return os.WriteFile(file, b, 0o644)
}

// withSwap adds the setting to what a VM's status says of its swap.
func withSwap(st *api.VMStatus, p paths.Paths) {
	if st.Mode != api.ModeVM || st.State == api.VMMissing {
		return
	}
	if st.Swap == nil {
		st.Swap = &api.VMSwap{}
	}
	st.Swap.Size = SwapSize(p, st.Name)
}

// swapOffScript is run as root in the VM: it takes the swapfile there is off
// and away. swapoff brings what's swapped out back into memory, so it can fail
// on a VM short of it; the script then stops there, with the swapfile as it was.
func swapOffScript() string {
	return fmt.Sprintf(`set -e
f=%[1]s
if grep -q "^$f " /proc/swaps; then
  swapoff "$f" || { echo "the VM hasn't the memory free to take back what's in its swap: stop an agent or two and try again" >&2; exit 1; }
fi
rm -f "$f"
sed -i '\|^%[1]s[[:space:]]|d' /etc/fstab
`, swapPath)
}

// running says whether the VM runs, which a change to its swap needs.
func (v *VM) running(ctx context.Context) error {
	if v.CHV != nil {
		st := chvStatus(ctx, v.CHV.Config, v.CHV.Layout, v.Paths)
		switch {
		case st.State == api.VMMissing:
			return ErrNotCreated
		case st.State != api.VMRunning:
			return fmt.Errorf("AgentBox's VM is %s: start it (agentbox vm start), then change its swap", st.State)
		}
		return nil
	}
	st, err := v.State(ctx)
	switch {
	case err != nil:
		return err
	case !st.Exists:
		return ErrNotCreated
	case st.Status != "Running":
		return fmt.Errorf("AgentBox's VM is %s: start it (agentbox vm start), then change its swap", strings.ToLower(st.Status))
	}
	return nil
}

// SwapOff takes the running VM's swapfile away while every agent keeps
// running.
func (v *VM) SwapOff(ctx context.Context) error {
	unlock, err := v.lock(ctx, false)
	if err != nil {
		return err
	}
	defer unlock()
	if err := v.running(ctx); err != nil {
		return err
	}
	_, _ = fmt.Fprintln(v.Log, "==> Turning AgentBox's VM's swap off")
	start := time.Now()
	if _, err := v.exec(ctx, nil, "sudo", "sh", "-c", swapOffScript()); err != nil {
		return fmt.Errorf("changing the VM's swap: %w", err)
	}
	v.took(start)
	if err := writeSwapSize(v.Paths, v.Name, 0); err != nil {
		return err
	}
	_, _ = fmt.Fprintln(v.Log, "AgentBox's VM has no swap now.")
	return nil
}

func newSwapCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "swap [off]",
		Short: "Take the VM's swap away while it runs, or say what it has",
		Long: `AgentBox's VM has no swap: an agent that needs more memory than it has loses a
process at once instead of slowing everything down. A VM made by an earlier release may
still have the swapfile that agentbox vm swap on made; agentbox vm swap off takes it
away while every agent keeps running, which needs the memory free for what's swapped
out. With no argument, it says what swap the VM has.`,
		Example:   "  agentbox vm swap off",
		Args:      cobra.MaximumNArgs(1),
		ValidArgs: []string{"off"},
		RunE: func(cmd *cobra.Command, args []string) error {
			vm, err := New()
			if err != nil {
				return err
			}
			if len(args) == 1 {
				if args[0] != "off" {
					return fmt.Errorf("%q isn't off: the VM no longer gets swap", args[0])
				}
				vm.Log = cmd.OutOrStdout()
				return vm.SwapOff(cmd.Context())
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), describeSwap(vm.swapStatus(cmd.Context())))
			return nil
		},
	}
	return cmd
}

// swapStatus is what the host knows of the VM's swap without reaching into
// it: the setting, and, from a running Cloud Hypervisor VM's supervisor, what
// it has and uses.
func (v *VM) swapStatus(ctx context.Context) api.VMSwap {
	sw := api.VMSwap{Size: SwapSize(v.Paths, v.Name)}
	if v.CHV != nil {
		if st := chvStatus(ctx, v.CHV.Config, v.CHV.Layout, v.Paths); st.Swap != nil {
			sw.Total, sw.Used = st.Swap.Total, st.Swap.Used
		}
	}
	return sw
}

func describeSwap(sw api.VMSwap) string {
	switch {
	case sw.Size == 0 && sw.Total == 0:
		return "AgentBox's VM has no swap."
	case sw.Size == 0:
		return fmt.Sprintf("AgentBox's VM has %s of swap that agentbox didn't make, %s of it in use.", sizeWords(sw.Total), sizeWords(sw.Used))
	case sw.Total > 0:
		return fmt.Sprintf("AgentBox's VM has %s of swap, %s of it in use.", sizeWords(sw.Size), sizeWords(sw.Used))
	}
	return fmt.Sprintf("AgentBox's VM has %s of swap.", sizeWords(sw.Size))
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}
