package daemon

import (
	"cmp"
	"slices"

	"agentbox/internal/api"
	"agentbox/internal/execfiles"
)

// The risk of an agent's finished work, which orders "Ready to review"
// (revieworder.go): riskiest first, because the top of the list is where the
// user's attention is, and the end of it is what gets waved through.
//
// It is fixed rules over what the daemon already holds (riskFacts), no model
// and no reading: the list is polled. riskRules is the one place the rules
// and their weights live, and TestReviewRisk is their table. What couldn't be
// read is unknown (riskUnknowns), which weighs about half of the worst it
// could be: above work known to be safe, below work known to be risky.

// riskFacts is what the rules read of one agent's work.
type riskFacts struct {
	// flagged are the files that make tools run code (flagged.go), as its
	// finish recorded them; filesKnown is false when they couldn't be read,
	// as a pool agent's, whose worktree is in its pod.
	flagged    []api.FlaggedFile
	filesKnown bool
	// lines and files are how much it changed.
	lines, files int
	sizeKnown    bool
	// media is whether it kept a screenshot or recording, tests whether any
	// tests or checks ran on it.
	media, tests bool
	proofKnown   bool
	claims       []api.CaseDot
	// problems are how many its latest finish review left, and adversarial
	// whether the adversarial review objected.
	problems    int
	adversarial bool
	// checks is its pull request's: passing, failing, pending, or "" for
	// none.
	checks      string
	flaky       bool
	checksKnown bool
}

// riskRule is one rule: count is how many times it applies to the work, each
// worth points, up to most of them (0 is once, however many).
type riskRule struct {
	code   string
	points int
	most   int
	count  func(riskFacts) int
}

const (
	riskLargeLines, riskLargeFiles   = 1000, 40
	riskMediumLines, riskMediumFiles = 300, 15
)

var riskRules = []riskRule{
	// Files that make tools run code.
	{api.RiskCIFiles, 40, 0, flaggedCount(execfiles.CI)},
	{api.RiskHookFiles, 40, 0, flaggedCount(execfiles.GitHook)},
	{api.RiskAIToolFiles, 40, 0, flaggedCount(execfiles.AITool)},
	{api.RiskEditorFiles, 25, 0, flaggedCount(execfiles.Editor)},
	// Checks.
	{api.RiskChecksFailing, 35, 0, func(f riskFacts) int { return once(f.checksKnown && f.checks == "failing") }},
	{api.RiskChecksFlaky, 15, 0, func(f riskFacts) int { return once(f.checksKnown && f.checks != "failing" && f.flaky) }},
	{api.RiskChecksPending, 5, 0, func(f riskFacts) int { return once(f.checksKnown && f.checks == "pending") }},
	// What a reviewer, or a test, found wrong.
	{api.RiskProblems, 10, 3, func(f riskFacts) int { return f.problems }},
	{api.RiskAdversarial, 30, 0, func(f riskFacts) int { return once(f.adversarial) }},
	{api.RiskFailedClaims, 15, 2, claimCount(api.CaseFailed)},
	// Size.
	{api.RiskLarge, 30, 0, func(f riskFacts) int {
		if f.sizeKnown && f.large() {
			return max(f.lines, 1)
		}
		return 0
	}},
	{api.RiskMedium, 15, 0, func(f riskFacts) int {
		if f.sizeKnown && !f.large() && (f.lines >= riskMediumLines || f.files >= riskMediumFiles) {
			return max(f.lines, 1)
		}
		return 0
	}},
	// Weak proof. Work that changed no files, a report say, needs none, and
	// tests aren't missing while its checks, which may be them, are unread or
	// still running.
	{api.RiskNoProof, 25, 0, func(f riskFacts) int { return once(f.needsProof() && !f.media && f.untested()) }},
	{api.RiskNoTests, 12, 0, func(f riskFacts) int { return once(f.needsProof() && f.media && f.untested()) }},
	{api.RiskNoMedia, 8, 0, func(f riskFacts) int { return once(f.needsProof() && !f.media && !f.untested()) }},
	{api.RiskUnproven, 3, 5, claimCount(api.CaseSaid)},
}

// riskUnknowns is what each thing that couldn't be read weighs.
var riskUnknowns = []struct {
	what   string
	points int
	known  func(riskFacts) bool
}{
	{api.RiskOfFiles, 20, func(f riskFacts) bool { return f.filesKnown || len(f.flagged) > 0 }},
	{api.RiskOfSize, 15, func(f riskFacts) bool { return f.sizeKnown }},
	{api.RiskOfChecks, 15, func(f riskFacts) bool { return f.checksKnown }},
	{api.RiskOfProof, 12, func(f riskFacts) bool { return f.proofKnown }},
}

// riskOf ranks work by the rules: its score, and why, the weightiest reason
// first. Clients show the first api.RiskShown, so what isn't known is always
// one of those.
func riskOf(f riskFacts) *api.ReviewRisk {
	type scored struct {
		reason api.RiskReason
		points int
	}
	var all []scored
	for _, r := range riskRules {
		if n := r.count(f); n > 0 {
			all = append(all, scored{api.RiskReason{Code: r.code, Count: n}, r.points * min(n, max(r.most, 1))})
		}
	}
	slices.SortStableFunc(all, func(a, b scored) int { return cmp.Compare(b.points, a.points) })
	unknown := scored{reason: api.RiskReason{Code: api.RiskUnknown}}
	for _, u := range riskUnknowns {
		if !u.known(f) {
			unknown.reason.Unknown = append(unknown.reason.Unknown, u.what)
			unknown.points += u.points
		}
	}
	if unknown.points > 0 {
		at := slices.IndexFunc(all, func(s scored) bool { return s.points < unknown.points })
		if at < 0 {
			at = len(all)
		}
		all = slices.Insert(all, min(at, api.RiskShown-1), unknown)
	}
	out := &api.ReviewRisk{Reasons: make([]api.RiskReason, 0, max(len(all), 1))}
	for _, s := range all {
		out.Score += s.points
		out.Reasons = append(out.Reasons, s.reason)
	}
	if len(all) == 0 {
		out.Reasons = append(out.Reasons, api.RiskReason{Code: api.RiskClear})
	}
	return out
}

func (f riskFacts) large() bool { return f.lines >= riskLargeLines || f.files >= riskLargeFiles }

func (f riskFacts) needsProof() bool { return f.proofKnown && (f.files > 0 || !f.sizeKnown) }

func (f riskFacts) untested() bool {
	return !f.tests && f.checksKnown && f.checks != "pending"
}

func once(is bool) int {
	if is {
		return 1
	}
	return 0
}

func flaggedCount(kind execfiles.Kind) func(riskFacts) int {
	return func(f riskFacts) int {
		n := 0
		for _, file := range f.flagged {
			if file.Kind == string(kind) {
				n++
			}
		}
		return n
	}
}

// claimCount counts the case's claims of a status, but for those the user
// marked right themselves.
func claimCount(status string) func(riskFacts) int {
	return func(f riskFacts) int {
		n := 0
		for _, c := range f.claims {
			if c.Status == status && c.Mark != api.CaseMarkYes {
				n++
			}
		}
		return n
	}
}

// riskFactsOf is what an item says of itself: its size, its case's claims and
// its pull request's checks. prRead is whether its pull request is as the
// cache has it now, rather than as its finish recorded it. For another
// computer's agent whose AgentBox sends no risk, it is all there is.
func riskFactsOf(i api.ReviewItem, prRead bool) riskFacts {
	f := riskFacts{checksKnown: true}
	if c := i.Changes; c != nil {
		f.files, f.lines = c.Files, c.Insertions+c.Deletions
	}
	f.sizeKnown = i.Changes != nil
	if i.Case != nil {
		f.claims = i.Case.Claims
	}
	pr := i.PR
	if pr == nil {
		return f
	}
	counted := pr.Additions+pr.Deletions > 0
	if f.files == 0 {
		// A pull request changes something: none counted is a diff that
		// wasn't read.
		f.sizeKnown = counted
		if counted {
			f.files, f.lines = 1, pr.Additions+pr.Deletions
		}
	}
	f.checks = pr.Checks
	// GitHub is asked for the checks and the size of the diff together
	// (github.openStats), and the list is served without them when it doesn't
	// answer: no checks is a repository without any only once either was read.
	f.checksKnown = prRead && (pr.Checks != "" || pr.Watched || counted)
	return f
}

// riskHere is the risk of a live agent's item: what the item says, and what
// the daemon keeps of its finish, its media, its reviews and, as flaky, its
// pull request's checks (prWatcher.isFlaky).
func riskHere(i api.ReviewItem, ev api.AgentEvent, found finishFindings, proof *caseProof, pool, prRead, flaky bool) *api.ReviewRisk {
	f := riskFactsOf(i, prRead)
	f.flaky = flaky
	f.flagged, f.filesKnown = ev.Flagged, !pool && !ev.FlaggedUnread
	if pool && f.files == 0 {
		f.sizeKnown = false // its branch isn't back from GitHub yet
	}
	if proof != nil {
		f.proofKnown = true
		f.media, f.tests = proof.media, proof.tests
	}
	if r := found.review; r != nil && r.Verdict == api.AgentReviewProblems {
		f.problems = max(len(r.Problems), 1)
	}
	if r := found.adversarial; r != nil {
		f.adversarial = r.Verdict == api.AdversarialFail || r.Verdict == api.AdversarialConcerns
		f.tests = f.tests || len(r.Ran) > 0
	}
	ran := f.checksKnown && (f.checks == "passing" || f.checks == "failing")
	f.tests = f.tests || ran || slices.ContainsFunc(f.claims, func(c api.CaseDot) bool { return c.Status == api.CaseChecked })
	return riskOf(f)
}
