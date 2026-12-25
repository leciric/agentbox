package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"agentbox/internal/api"
)

// The quota planner on the command line (internal/daemon/quota.go), and the
// todo list it starts from.

func newQuotaCmd(a *app) *cobra.Command {
	var before, stop int
	var quiet string
	cmd := &cobra.Command{
		Use:   "quota <project> [on|off]",
		Short: "Start marked todos when a Claude plan's week is about to reset with quota left",
		Long: `What is left of a Claude plan's weekly allowance is lost when it resets. With
this on, AgentBox starts the project's todos marked "run when there's quota to
spare" (agentbox todo spare) as the reset nears, in the list's order and within
the project's agent limit, until the week or the 5-hour window is used to the
level you set. It goes by the Claude account the project already uses, and no
other. It is off until you turn it on.

Without on or off, or a flag, it shows the plan and what would start when.

    agentbox quota web
    agentbox quota web on --before 12 --stop-at 90 --quiet 09:00-18:00
    agentbox quota web --quiet none`,
		Args:      cobra.RangeArgs(1, 2),
		ValidArgs: []string{"on", "off"},
		RunE: func(cmd *cobra.Command, args []string) error {
			var req api.QuotaPlanRequest
			if len(args) == 2 {
				on := args[1] == "on"
				if !on && args[1] != "off" {
					return fmt.Errorf("say on or off, not %q", args[1])
				}
				req.On = &on
			}
			flags := cmd.Flags()
			if flags.Changed("before") {
				req.BeforeHours = &before
			}
			if flags.Changed("stop-at") {
				req.StopPercent = &stop
			}
			if flags.Changed("quiet") {
				from, to, ok := strings.Cut(quiet, "-")
				if quiet == "none" {
					from, to, ok = "", "", true
				}
				if !ok {
					return errors.New(`give the quiet hours as 09:00-18:00, or "none"`)
				}
				req.QuietFrom, req.QuietTo = &from, &to
			}
			c, err := a.client(cmd)
			if err != nil {
				return err
			}
			var plan api.QuotaPlan
			if req == (api.QuotaPlanRequest{}) {
				plan, err = c.QuotaPlan(cmd.Context(), args[0])
			} else {
				plan, err = c.SetQuotaPlan(cmd.Context(), args[0], req)
			}
			if err != nil {
				return err
			}
			renderQuota(cmd.OutOrStdout(), plan, time.Now())
			return nil
		},
	}
	cmd.Flags().IntVar(&before, "before", 24, "hours before the weekly reset to begin")
	cmd.Flags().IntVar(&stop, "stop-at", 95, "percent of the week, or of the 5-hour window, to stop starting more at")
	cmd.Flags().StringVar(&quiet, "quiet", "", `hours to start nothing in, like 09:00-18:00, or "none"`)
	return cmd
}

func renderQuota(w io.Writer, p api.QuotaPlan, now time.Time) {
	state := "off"
	if p.Settings.On {
		state = "on"
	}
	quiet := "no quiet hours"
	if p.Settings.QuietFrom != "" {
		quiet = "nothing between " + p.Settings.QuietFrom + " and " + p.Settings.QuietTo
	}
	_, _ = fmt.Fprintf(w, "%s: %s · from %dh before the weekly reset · stops at %d%% · %s\n", p.Project, state, p.Settings.BeforeHours, p.Settings.StopPercent, quiet)
	if p.Limit != nil {
		renderLimits(w, []api.ClaudeLimit{*p.Limit}, now)
	}
	_, _ = fmt.Fprintln(w, describeQuota(p, now))
	for _, t := range p.Todos {
		text, _, _ := strings.Cut(t.Text, "\n")
		when := "not known yet"
		switch {
		case t.At != nil && !t.At.After(now):
			when = "now"
		case t.At != nil:
			when = t.At.Local().Format("Mon Jan 2 15:04")
		}
		if t.WaitsForAgent && t.At != nil {
			when = "after that, when an agent finishes"
		}
		if t.Behind != "" {
			when = "after " + t.Behind + ", which is changing the same files"
		}
		_, _ = fmt.Fprintf(w, "  %d. %s · %s\n", t.Position, text, when)
	}
}

// describeQuota is what a plan waits for, in a sentence.
func describeQuota(p api.QuotaPlan, now time.Time) string {
	until := ""
	if p.Until != nil {
		until = p.Until.Local().Format("Mon Jan 2 15:04")
	}
	why := map[string]string{
		api.QuotaReady:     "Nothing is in the way: the next marked todo starts within about a minute.",
		api.QuotaNoTodos:   "No open todo is marked to run with quota to spare.",
		api.QuotaNoAccount: "The project has no Claude account to go by: " + p.Detail,
		api.QuotaUnknown:   "How much of the week is used isn't known: a chat on the account brings a new figure. Nothing starts until then.",
		api.QuotaEarly:     "It begins on " + until + ".",
		api.QuotaSpent:     "The account's limit is spent, or it is paying past its plan: nothing starts.",
		api.QuotaWeek:      fmt.Sprintf("The %s limit is at %d%% or more: nothing starts until it resets on %s.", p.Window, p.Settings.StopPercent, until),
		api.QuotaFiveHour:  fmt.Sprintf("The 5-hour limit is at %d%% or more: nothing starts until it resets on %s.", p.Settings.StopPercent, until),
		api.QuotaQuiet:     "It is in your quiet hours: nothing starts until " + until + ".",
		api.QuotaFigure:    "It just started one, and waits for the account's next figure before another.",
		api.QuotaAgents:    fmt.Sprintf("%d of %d agents are running: the next todo starts when one finishes.", p.Running, p.MaxRunning),
		api.QuotaFiles:     "The marked todos name files that running agents are changing: they wait for them.",
		api.QuotaNoTime:    "There is no time left before the reset, with the quiet hours and the 5-hour limit: nothing starts.",
		api.QuotaFailed:    "The last start failed, and is tried again on " + until + ": " + p.Detail,
		api.QuotaMachines:  "The project's machines can't be listed, so nothing starts: " + p.Detail,
	}[p.Why]
	if !p.Settings.On {
		return "It is off, so nothing starts by itself. If it were on: " + why
	}
	return why
}
