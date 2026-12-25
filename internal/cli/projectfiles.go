package cli

import (
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"agentbox/internal/api"
	"agentbox/internal/gitrepo"
	"agentbox/internal/transfer"
)

// newProjectFilesCmd lists the gitignored files a project's agents are given,
// and turns sending them off this computer on or off.
func newProjectFilesCmd(a *app) *cobra.Command {
	var send bool
	cmd := &cobra.Command{
		Use:   "files <project>",
		Short: "The gitignored files this project's agents are given",
		Long: `Lists what a new agent of the project would be given of the files git ignores:
its .env and .env.* files, and what a .worktreeinclude file at the repository's
root adds, in .gitignore syntax ("**/.envrc", "certs/*.pem", "!.env.local" to
leave one out). node_modules, build output, large files and links leading out of
the repository are never copied. 'agentbox create --no-env' gives none.

They are secrets, so they stay on this computer unless you send them: --send
also gives them to agents on a hub's pool and to agents you move to another
computer.`,
		Example: `  agentbox project files web
  agentbox project files web --send
  agentbox project files web --send=false`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			var files api.AgentFiles
			if cmd.Flags().Changed("send") {
				files, err = c.SetSendAgentFiles(cmd.Context(), args[0], send)
			} else {
				files, err = c.AgentFiles(cmd.Context(), args[0])
			}
			if err != nil {
				return err
			}
			printAgentFiles(cmd.OutOrStdout(), files)
			return nil
		},
	}
	cmd.Flags().BoolVar(&send, "send", false, "send them to agents that leave this computer (--send=false stops)")
	return cmd
}

func printAgentFiles(w io.Writer, files api.AgentFiles) {
	if len(files.Files) == 0 {
		_, _ = fmt.Fprintln(w, "No gitignored files to give its agents.")
	}
	t := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	for _, f := range files.Files {
		from := ".env"
		if f.Listed {
			from = ".worktreeinclude"
		}
		_, _ = fmt.Fprintf(t, "  %s\t%s\t%s\n", f.Path, transfer.Size(f.Size), from)
	}
	for _, f := range files.Skipped {
		_, _ = fmt.Fprintf(t, "  %s\tnot copied: %s\n", f.Path, gitrepo.SkipText(f.Reason))
	}
	_ = t.Flush()
	if files.Send {
		_, _ = fmt.Fprintln(w, "Sent to agents on a hub's pool or moved to another computer.")
	} else {
		_, _ = fmt.Fprintln(w, "Kept on this computer (--send to change).")
	}
}
