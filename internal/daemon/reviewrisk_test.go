package daemon

import (
	"slices"
	"strings"
	"testing"

	"agentbox/internal/api"
	"agentbox/internal/execfiles"
)

// safe is work the rules find nothing in: small, read, shown and tested.
func safeFacts() riskFacts {
	return riskFacts{filesKnown: true, files: 2, lines: 40, sizeKnown: true, media: true, tests: true, proofKnown: true, checks: "passing", checksKnown: true}
}

func reasonCodes(r *api.ReviewRisk) string {
	var out []string
	for _, reason := range r.Reasons {
		code := reason.Code
		if code == api.RiskUnknown {
			code += "(" + strings.Join(reason.Unknown, "+") + ")"
		}
		out = append(out, code)
	}
	return strings.Join(out, " ")
}

// TestReviewRisk is the rules and their weights, one row each.
func TestReviewRisk(t *testing.T) {
	t.Parallel()
	flagged := func(kinds ...execfiles.Kind) (out []api.FlaggedFile) {
		for _, k := range kinds {
			out = append(out, api.FlaggedFile{Path: "x", Kind: string(k)})
		}
		return out
	}
	said := func(n int, status, mark string) (out []api.CaseDot) {
		for range n {
			out = append(out, api.CaseDot{Status: status, Mark: mark})
		}
		return out
	}
	for _, tt := range []struct {
		name  string
		work  func(*riskFacts)
		score int
		why   string
	}{
		{"nothing stands out", func(*riskFacts) {}, 0, "clear"},
		{"CI files", func(f *riskFacts) { f.flagged = flagged(execfiles.CI, execfiles.CI) }, 40, "ciFiles"},
		{"git hooks", func(f *riskFacts) { f.flagged = flagged(execfiles.GitHook) }, 40, "hookFiles"},
		{"AI tool settings", func(f *riskFacts) { f.flagged = flagged(execfiles.AITool) }, 40, "aiToolFiles"},
		{"editor settings", func(f *riskFacts) { f.flagged = flagged(execfiles.Editor) }, 25, "editorFiles"},
		{"two kinds of risky files", func(f *riskFacts) { f.flagged = flagged(execfiles.Editor, execfiles.CI) }, 65, "ciFiles editorFiles"},
		{"failing checks", func(f *riskFacts) { f.checks = "failing" }, 35, "checksFailing"},
		{"failing checks that were flaky", func(f *riskFacts) { f.checks, f.flaky = "failing", true }, 35, "checksFailing"},
		{"flaky checks", func(f *riskFacts) { f.flaky = true }, 15, "checksFlaky"},
		{"checks running", func(f *riskFacts) { f.checks = "pending" }, 5, "checksPending"},
		{"one problem", func(f *riskFacts) { f.problems = 1 }, 10, "problems"},
		{"many problems", func(f *riskFacts) { f.problems = 9 }, 30, "problems"},
		{"adversarial review", func(f *riskFacts) { f.adversarial = true }, 30, "adversarial"},
		{"failed claims", func(f *riskFacts) { f.claims = said(3, api.CaseFailed, "") }, 30, "failedClaims"},
		{"large by lines", func(f *riskFacts) { f.lines = 1000 }, 30, "large"},
		{"large by files", func(f *riskFacts) { f.files = 40 }, 30, "large"},
		{"medium", func(f *riskFacts) { f.lines = 300 }, 15, "medium"},
		{"just under medium", func(f *riskFacts) { f.lines, f.files = 299, 14 }, 0, "clear"},
		{"no proof", func(f *riskFacts) { f.media, f.tests = false, false }, 25, "noProof"},
		{"no tests", func(f *riskFacts) { f.tests = false }, 12, "noTests"},
		{"no tests while checks run", func(f *riskFacts) { f.tests, f.checks = false, "pending" }, 5, "checksPending"},
		{"no tests with checks unread", func(f *riskFacts) { f.tests, f.checksKnown = false, false }, 15, "unknown(checks)"},
		{"no media or tests with checks unread", func(f *riskFacts) { f.media, f.tests, f.checksKnown = false, false, false }, 23, "unknown(checks) noMedia"},
		{"no media", func(f *riskFacts) { f.media = false }, 8, "noMedia"},
		{"no files, no proof needed", func(f *riskFacts) { f.media, f.tests, f.files, f.lines = false, false, 0, 0 }, 0, "clear"},
		{"unproven claims", func(f *riskFacts) { f.claims = said(2, api.CaseSaid, "") }, 6, "unproven"},
		{"many unproven claims", func(f *riskFacts) { f.claims = said(12, api.CaseSaid, "") }, 15, "unproven"},
		{"claims the user marked right", func(f *riskFacts) { f.claims = said(2, api.CaseSaid, api.CaseMarkYes) }, 0, "clear"},
		{"files unknown", func(f *riskFacts) { f.filesKnown = false }, 20, "unknown(files)"},
		{"size unknown", func(f *riskFacts) { f.sizeKnown, f.files, f.lines = false, 0, 0 }, 15, "unknown(size)"},
		{"checks unknown", func(f *riskFacts) { f.checksKnown, f.checks = false, "" }, 15, "unknown(checks)"},
		{"stale failing checks are unknown", func(f *riskFacts) { f.checksKnown, f.checks = false, "failing" }, 15, "unknown(checks)"},
		{"proof unknown", func(f *riskFacts) { f.proofKnown, f.media, f.tests = false, false, false }, 12, "unknown(proof)"},
		{"weightiest first", func(f *riskFacts) {
			f.flagged, f.media, f.tests, f.checks = flagged(execfiles.CI), false, false, "failing"
		}, 100, "ciFiles checksFailing noProof"},
		{"unknown is always among those shown", func(f *riskFacts) {
			f.flagged, f.problems, f.lines, f.checksKnown = flagged(execfiles.CI), 3, 5000, false
		}, 115, "ciFiles problems unknown(checks) large"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := safeFacts()
			tt.work(&f)
			got := riskOf(f)
			if got.Score != tt.score || reasonCodes(got) != tt.why {
				t.Errorf("risk = %d %q, want %d %q", got.Score, reasonCodes(got), tt.score, tt.why)
			}
		})
	}
}

// What an item can't say is unknown rather than safe: a pool agent's files,
// a pull request as its finish recorded it, one GitHub answered no checks or
// size for, another computer's agent whose AgentBox sends no risk.
func TestReviewRiskUnknowns(t *testing.T) {
	t.Parallel()
	changes := &api.AgentChanges{Files: 2, Insertions: 10}
	proof := &caseProof{media: true, tests: true}
	read := &api.PullRequest{Number: 1, Checks: "passing", Additions: 10}
	for _, tt := range []struct {
		name string
		got  *api.ReviewRisk
		why  string
	}{
		{"all read", riskHere(api.ReviewItem{Changes: changes, PR: read}, api.AgentEvent{}, finishFindings{}, proof, false, true, false), "clear"},
		{"no pull request", riskHere(api.ReviewItem{Changes: changes}, api.AgentEvent{}, finishFindings{}, proof, false, true, false), "clear"},
		{"no checks set up", riskHere(api.ReviewItem{Changes: changes, PR: &api.PullRequest{Number: 1, Additions: 10}}, api.AgentEvent{}, finishFindings{}, proof, false, true, false), "clear"},
		{"in a pool", riskHere(api.ReviewItem{Changes: changes, PR: read}, api.AgentEvent{}, finishFindings{}, proof, true, true, false), "unknown(files)"},
		{"in a pool, branch not back", riskHere(api.ReviewItem{Changes: &api.AgentChanges{}}, api.AgentEvent{}, finishFindings{}, proof, true, true, false), "unknown(files+size)"},
		{"files unread at its finish", riskHere(api.ReviewItem{Changes: changes, PR: read}, api.AgentEvent{FlaggedUnread: true}, finishFindings{}, proof, false, true, false), "unknown(files)"},
		{"pull request from its finish", riskHere(api.ReviewItem{Changes: changes, PR: read}, api.AgentEvent{}, finishFindings{}, proof, false, false, false), "unknown(checks)"},
		{"checks not read", riskHere(api.ReviewItem{Changes: changes, PR: &api.PullRequest{Number: 1}}, api.AgentEvent{}, finishFindings{}, proof, false, true, false), "unknown(checks)"},
		{"media unread", riskHere(api.ReviewItem{Changes: changes, PR: read}, api.AgentEvent{}, finishFindings{}, nil, false, true, false), "unknown(proof)"},
		{"another computer's", riskOf(riskFactsOf(api.ReviewItem{Changes: changes, PR: read}, false)), "unknown(files+checks+proof)"},
	} {
		if got := reasonCodes(tt.got); got != tt.why {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.why)
		}
	}
	// And a review's findings count only as what they are.
	found := finishFindings{review: &api.AgentReview{Verdict: api.AgentReviewProblems, Problems: []string{"a", "b"}}, adversarial: &api.AdversarialReview{Verdict: api.AdversarialFail}}
	if got := reasonCodes(riskHere(api.ReviewItem{Changes: changes, PR: read}, api.AgentEvent{}, found, proof, false, true, false)); got != "adversarial problems" {
		t.Errorf("with findings: %q", got)
	}
}

// Pages by risk give every agent once, whatever changes rank between them.
func TestPageByRiskAsRanksMove(t *testing.T) {
	t.Parallel()
	item := func(i api.ReviewItem) api.ReviewItem { return i }
	list := func(scores map[string]int) (out []api.ReviewItem) {
		for ref, score := range scores {
			out = append(out, api.ReviewItem{Ref: ref, Risk: &api.ReviewRisk{Score: score}})
		}
		return out
	}
	refs := func(items []api.ReviewItem) (out []string) {
		for _, i := range items {
			out = append(out, i.Ref)
		}
		return out
	}
	scores := map[string]int{"p/a": 50, "p/b": 40, "p/c": 30, "p/d": 20, "p/e": 10}
	first, cursor, err := pageByRisk(list(scores), item, "", 2)
	if err != nil || !slices.Equal(refs(first), []string{"p/a", "p/b"}) || cursor == "" {
		t.Fatalf("first page = %v %q %v", refs(first), cursor, err)
	}
	// One given sinks to the end, one not given yet rises to the top, one
	// arrives and one is reviewed.
	scores["p/a"], scores["p/e"], scores["p/f"] = 1, 99, 25
	delete(scores, "p/d")
	second, cursor, err := pageByRisk(list(scores), item, cursor, 2)
	if err != nil || !slices.Equal(refs(second), []string{"p/e", "p/c"}) || cursor == "" {
		t.Fatalf("second page = %v %q %v", refs(second), cursor, err)
	}
	last, cursor, err := pageByRisk(list(scores), item, cursor, 2)
	if err != nil || !slices.Equal(refs(last), []string{"p/f"}) || cursor != "" {
		t.Fatalf("last page = %v %q %v", refs(last), cursor, err)
	}
	for _, bad := range []string{"risk:", "risk:abc", "12:p/a"} {
		if _, _, err := pageByRisk(list(scores), item, bad, 2); err == nil {
			t.Errorf("cursor %q was taken", bad)
		}
	}
}
