package cli

import (
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"agentbox/internal/api"
)

// reviewQueuePage is how many of the queue one request reads.
const reviewQueuePage = 200

// printReviewQueue lists what's ready to review, of project or of every one,
// in the order the daemon gives it.
func printReviewQueue(cmd *cobra.Command, c *api.Client, project string) error {
	var items []api.ReviewItem
	order, cursor := "", ""
	for {
		page, err := c.ReviewPage(cmd.Context(), project, false, reviewQueuePage, cursor)
		if err != nil {
			return err
		}
		items, order = append(items, page.Items...), page.Order
		if cursor = page.Next; cursor == "" {
			break
		}
	}
	out := cmd.OutOrStdout()
	if len(items) == 0 {
		_, _ = fmt.Fprintln(out, "Nothing is waiting for review.")
		return nil
	}
	_, _ = fmt.Fprintf(out, "%d ready for review, %s\n\n", len(items), reviewOrderWords(order))
	w := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
	_, _ = fmt.Fprintln(w, "AGENT\tTITLE\tPR\tFINISHED\tWHY")
	for _, i := range items {
		pr := "-"
		if i.PR != nil && i.PR.Number > 0 {
			pr = fmt.Sprintf("#%d", i.PR.Number)
		}
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", i.Ref, cutTitle(i.Title), pr, i.FinishedAt.Local().Format(time.DateTime), riskText(i.Risk))
	}
	return w.Flush()
}

// cutTitle keeps a row's title from pushing why it ranks off the screen.
func cutTitle(title string) string {
	const most = 48
	if r := []rune(title); len(r) > most {
		return string(r[:most-1]) + "…"
	}
	return title
}

func reviewOrderWords(order string) string {
	if order == api.ReviewByRisk {
		return "riskiest first"
	}
	return "newest first"
}

// riskText is why an item ranks where it does in a few words, as the app says
// it (desktop/src/shared/reviewRisk.ts), like "changes CI files, no proof".
func riskText(r *api.ReviewRisk) string {
	if r == nil {
		return "-"
	}
	var out []string
	for _, reason := range r.Reasons[:min(len(r.Reasons), api.RiskShown)] {
		if words := riskReasonText(reason); words != "" {
			out = append(out, words)
		}
	}
	return strings.Join(out, ", ")
}

func riskReasonText(r api.RiskReason) string {
	some := func(one, many string) string {
		if r.Count == 1 {
			return "1 " + one
		}
		return fmt.Sprintf("%d %s", r.Count, many)
	}
	switch r.Code {
	case api.RiskCIFiles:
		return "changes CI files"
	case api.RiskHookFiles:
		return "changes git hooks"
	case api.RiskAIToolFiles:
		return "changes AI tool settings"
	case api.RiskEditorFiles:
		return "changes editor settings"
	case api.RiskChecksFailing:
		return "checks failing"
	case api.RiskChecksFlaky:
		return "flaky checks"
	case api.RiskChecksPending:
		return "checks running"
	case api.RiskProblems:
		return "reviewer found " + some("problem", "problems")
	case api.RiskAdversarial:
		return "adversarial review objects"
	case api.RiskFailedClaims:
		return some("claim failed", "claims failed")
	case api.RiskLarge:
		return "large diff"
	case api.RiskMedium:
		return "medium diff"
	case api.RiskNoProof:
		return "no proof"
	case api.RiskNoTests:
		return "no tests run"
	case api.RiskNoMedia:
		return "no screenshots"
	case api.RiskUnproven:
		return some("unproven claim", "unproven claims")
	case api.RiskUnknown:
		what := strings.Join(r.Unknown, ", ")
		if at := strings.LastIndex(what, ", "); at >= 0 {
			what = what[:at] + " and " + what[at+2:]
		}
		return what + " unknown"
	case api.RiskClear:
		return "nothing stands out"
	}
	return "" // a newer daemon's
}
