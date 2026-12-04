package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"agentbox/internal/api"
)

// newPoolBenchCmd times a pool agent's operations from this daemon, through
// the hub to its runner, reading only: what the user waits for, to compare
// with the latency harness (internal/pool TestPoolBench).
func newPoolBenchCmd(a *app) *cobra.Command {
	var samples int
	var old bool
	cmd := &cobra.Command{
		Use:   "bench <project/agent>",
		Short: "Time a pool agent's status, commands, terminal, files, diff and desktop from here (read-only)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			b, err := c.PoolBench(cmd.Context(), args[0], api.PoolBenchRequest{Samples: samples, Old: old})
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "Pool %s, hub %s\n\n", b.Pool, b.Hub)
			printBench(out, "", b.Ops)
			if old {
				_, _ = fmt.Fprintln(out, "\nThe old way (a WebSocket through the hub for each):")
				printBench(out, "", b.Old)
			}
			return nil
		},
	}
	cmd.Flags().IntVar(&samples, "samples", 5, "how many times to run each operation")
	cmd.Flags().BoolVar(&old, "old", false, "also time the old way, for comparing")
	return cmd
}

func printBench(w io.Writer, _ string, ops []api.PoolBenchOp) {
	_, _ = fmt.Fprintf(w, "%-50s %9s %9s\n", "operation", "first", "median")
	for _, o := range ops {
		if len(o.SamplesMs) == 0 {
			_, _ = fmt.Fprintf(w, "%-50s %9s %9s %s\n", o.Op, "-", "-", o.Error)
			continue
		}
		note := o.Error
		if o.Bytes > 0 {
			note = strings.TrimSpace(fmt.Sprintf("%d KiB %s", o.Bytes>>10, note))
		}
		_, _ = fmt.Fprintf(w, "%-50s %6d ms %6d ms %s\n", o.Op, o.SamplesMs[0], o.MedianMs, note)
	}
}
