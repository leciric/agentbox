package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/spf13/cobra"

	"agentbox/internal/runnerdisk"
)

// newRunnerDiskCmd is agentbox runner-disk, which the runner image's
// entrypoint and the hub (agentbox-hub --runners) run in privileged
// containers.
func newRunnerDiskCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:    "runner-disk",
		Short:  "Set up, check and remove the disk of a pool's runner, in its container",
		Hidden: true,
	}
	var encryption, limit, name string
	required := func() (bool, error) {
		switch encryption {
		case "required":
			return true, nil
		case runnerdisk.Off:
			return false, nil
		}
		return false, fmt.Errorf("--encryption is %q: required or off", encryption)
	}
	runnerName := func(n string) error {
		if n != filepath.Base(n) || n == "." || n == ".." {
			return fmt.Errorf("%q isn't a runner's name", n)
		}
		return nil
	}
	enter := &cobra.Command{
		Use:   "enter <dir> -- <command>...",
		Short: "Keep all this container writes in <dir>, encrypted with a new key, and run a command",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			encrypt, err := required()
			if err != nil {
				return err
			}
			c := runnerdisk.Config{Dir: filepath.Clean(args[0]), Encrypt: encrypt, Log: cmd.ErrOrStderr()}
			if limit != "" {
				n, err := strconv.ParseInt(limit, 10, 64)
				if err != nil || n <= 0 {
					return fmt.Errorf("--max-bytes is %q: a number of bytes", limit)
				}
				c.MaxBytes = n
			}
			return runnerdisk.Enter(c, os.Environ(), args[1:])
		},
	}
	enter.Flags().StringVar(&encryption, "encryption", "required", "required: encrypt it or fail; off: don't")
	enter.Flags().StringVar(&limit, "max-bytes", "", "the most the encrypted disk takes, when it is a file (dm-crypt)")
	check := &cobra.Command{
		Use:   "check <dir>",
		Short: "Say how agents' files in <dir> can be encrypted and what disk it is on, or fail",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			encrypt, err := required()
			if err != nil {
				return err
			}
			if name != "" {
				if err := runnerName(name); err != nil {
					return err
				}
			}
			method, disk, err := runnerdisk.Check(filepath.Clean(args[0]), name, encrypt, cmd.ErrOrStderr())
			if err == nil {
				_, err = fmt.Fprintln(cmd.OutOrStdout(), method, disk)
			}
			return err
		},
	}
	check.Flags().StringVar(&encryption, "encryption", "required", "required: fail when they can't be encrypted; off: only look at the disk")
	check.Flags().StringVar(&name, "make", "", "then make this runner's directory in it")
	list := &cobra.Command{
		Use:   "list <root>",
		Short: "List the runners' directories under <root>",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			names, err := runnerdisk.List(args[0])
			for _, n := range names {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), n)
			}
			return err
		},
	}
	remove := &cobra.Command{
		Use:   "remove <root> <name>...",
		Short: "Forget the keys of runners whose containers are gone, and delete their directories",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			var errs []error
			for _, n := range args[1:] {
				if err := runnerName(n); err != nil {
					return err
				}
				errs = append(errs, runnerdisk.Remove(filepath.Join(filepath.Clean(args[0]), n)))
			}
			return errors.Join(errs...)
		},
	}
	cmd.AddCommand(enter, check, list, remove)
	return cmd
}
