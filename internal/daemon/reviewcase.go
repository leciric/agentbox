package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/memory"
	"agentbox/internal/state"
)

// An agent's work as a case (api.ReviewCase, M1 of the Case Review): what it
// was asked, what it claims, and the proof of each claim.
//
// The claims the agent declared itself (claims.go) come first, exactly as it
// wrote them, whichever way the rest was made (withAgentClaims).
//
// The finish reviewer writes one as it reviews a finish (reviewAsk's CASE:
// block, read by parseCase), which is kept against that finish
// (review_cases, the latest only). Where there is none for the agent's latest
// finish — reviews are off, its tool has no reviewer, the review couldn't
// run or wrote no case — the daemon infers one from what the agent left
// (inferCase): each before/after pair is a claim it shows, each recording
// one it shows happening, each bullet of its report's summary one it only
// says. The user marks claims y or n (review_marks), against the finish.
//
// The To review list shows each case at a glance (caseGlance), which it reads
// on every poll: the case is cached per agent until its finish, media, kept
// case or marks change, and the glance itself reads nothing slower than the
// database.

const (
	maxCaseClaims = 12
	maxCaseText   = 300 // bytes of a claim's text, a gap or the reviewer's words
	maxCaseList   = 12  // gaps, unlinked files, a claim's files and evidence
	maxClaimText  = 500 // bytes of a claim a note quotes
)

// caseCache is each agent's case as last built, by ref, with what it was
// built from; and a version per agent that a kept case or a mark moves on.
type caseCache struct {
	mu       sync.Mutex
	built    map[string]cachedCase
	versions map[string]uint64
}

type cachedCase struct {
	key caseKey
	c   api.ReviewCase
}

// caseKey is what a case is built from that can change without the finish
// changing: its media, and the version (a kept case, a mark).
type caseKey struct {
	finish  string
	media   int
	latest  int64
	version uint64
}

func (cc *caseCache) get(ref string, key caseKey) (api.ReviewCase, bool) {
	cc.mu.Lock()
	defer cc.mu.Unlock()
	if b, ok := cc.built[ref]; ok && b.key == key {
		return b.c, true
	}
	return api.ReviewCase{}, false
}

func (cc *caseCache) put(ref string, key caseKey, c api.ReviewCase) {
	cc.mu.Lock()
	defer cc.mu.Unlock()
	if cc.built == nil {
		cc.built = map[string]cachedCase{}
	}
	cc.built[ref] = cachedCase{key: key, c: c}
}

func (cc *caseCache) version(ref string) uint64 {
	cc.mu.Lock()
	defer cc.mu.Unlock()
	return cc.versions[ref]
}

// moved says ref's case or marks changed.
func (cc *caseCache) moved(ref string) {
	cc.mu.Lock()
	defer cc.mu.Unlock()
	if cc.versions == nil {
		cc.versions = map[string]uint64{}
	}
	cc.versions[ref]++
}

// keepReviewCase keeps the case a finish review wrote, when it wrote one.
func (s *Server) keepReviewCase(ctx context.Context, a state.Agent, finish, model, answer string, images []reviewImage) {
	items, err := s.store.Media(ctx, a.Project, a.Name)
	if err != nil {
		s.logf("%s: reading its media for its case: %v", a.Ref(), err)
		return
	}
	c := parseCase(answer, images, items)
	if c == nil {
		return
	}
	c.Finish, c.Model = finish, model
	if err := s.store.SetReviewCase(ctx, a.Project, a.Name, *c); err != nil {
		s.logf("%s: keeping its case: %v", a.Ref(), err)
		return
	}
	s.cases.moved(a.Ref())
	s.events.publish(api.EventReview, a.Project)
}

// caseJSON is the case as the reviewer writes it (reviewAsk). Evidence is
// read loosely: {"image": 3}, {"media": "settings-after"}, 3 or "image 3".
type caseJSON struct {
	Claims []struct {
		ID       string            `json:"id"`
		Text     string            `json:"text"`
		Kind     string            `json:"kind"`
		Status   string            `json:"status"`
		Evidence []json.RawMessage `json:"evidence"`
		Files    []string          `json:"files"`
		Reviewer string            `json:"reviewer"`
	} `json:"claims"`
	Gaps     []string `json:"gaps"`
	Unlinked []string `json:"unlinked"`
}

var imageRef = regexp.MustCompile(`(?i)^\s*(?:image|picture|frame)?\s*#?(\d+)\s*$`)

// parseCase reads the case a review wrote before its verdict: the JSON after
// its last "CASE:" line, fenced or not, or failing that its last json fence
// before the verdict. Images it cites by number become their media (and a
// frame's second), media it names their IDs; evidence that names neither is
// dropped. Kinds and statuses outside theirs are made the nearest that is in
// them, and it is cut to maxCaseClaims claims. Nil when there is none, or it
// isn't JSON: the daemon infers a case then.
func parseCase(answer string, images []reviewImage, items []state.Media) *api.ReviewCase {
	upper := strings.ToUpper(answer)
	end := strings.LastIndex(upper, "VERDICT:")
	if end < 0 {
		end = len(answer)
	}
	body := answer[:end]
	if at := strings.LastIndex(upper[:end], "CASE:"); at >= 0 {
		body = body[at+len("CASE:"):]
	} else if at := strings.LastIndex(body, "```json"); at >= 0 {
		body = body[at:]
	} else {
		return nil
	}
	lo, hi := strings.Index(body, "{"), strings.LastIndex(body, "}")
	if lo < 0 || hi < lo {
		return nil
	}
	var in caseJSON
	if json.Unmarshal([]byte(body[lo:hi+1]), &in) != nil {
		return nil
	}
	byName := map[string]string{}
	for _, it := range items {
		if it.Kind != agent.MediaScreenshot && it.Kind != agent.MediaRecording {
			continue
		}
		byName[it.ID] = it.ID
		// The latest of a name wins: a retake.
		byName[strings.ToLower(it.Name)] = it.ID
		byName[strings.ToLower(trimMediaExt(it.Name))] = it.ID
	}
	out := &api.ReviewCase{Source: api.CaseSourceReviewer, Claims: []api.CaseClaim{}}
	var ids []string
	for _, cl := range in.Claims {
		text := oneLine(cl.Text, maxCaseText)
		if text == "" {
			continue
		}
		c := api.CaseClaim{
			Text: text, Kind: caseKind(cl.Kind), Status: caseStatus(cl.Status), By: api.CaseByReviewer,
			Reviewer: oneLine(cl.Reviewer, maxCaseText),
		}
		for _, raw := range cl.Evidence {
			if e, ok := caseEvidence(raw, images, byName); ok && len(c.Evidence) < maxCaseList &&
				!slices.ContainsFunc(c.Evidence, func(x api.CaseEvidence) bool { return sameEvidence(x, e) }) {
				c.Evidence = append(c.Evidence, e)
			}
		}
		for _, f := range cl.Files {
			if f = strings.TrimSpace(f); f != "" && len(c.Files) < maxCaseList {
				c.Files = append(c.Files, headBytes(f, maxCaseText))
			}
		}
		if c.Status == api.CaseShown && len(c.Evidence) == 0 {
			c.Status = api.CaseSaid // shown by nothing it named
		}
		out.Claims = append(out.Claims, c)
		ids = append(ids, cl.ID)
		if len(out.Claims) == maxCaseClaims {
			break
		}
	}
	// A claim the agent declared keeps its ID, which is how the case finds
	// it again (withAgentClaims); the rest are numbered.
	seen := map[string]bool{}
	for i := range out.Claims {
		id := strings.ToLower(strings.TrimSpace(ids[i]))
		if agent.CheckClaimID(id) != nil || seen[id] {
			id = "c" + strconv.Itoa(i+1)
		}
		seen[id] = true
		out.Claims[i].ID = id
	}
	out.Gaps = caseList(in.Gaps)
	out.Unlinked = caseList(in.Unlinked)
	return out
}

// caseEvidence is one piece of a claim's evidence as the reviewer cited it.
func caseEvidence(raw json.RawMessage, images []reviewImage, byName map[string]string) (api.CaseEvidence, bool) {
	image := func(n int) (api.CaseEvidence, bool) {
		if n < 1 || n > len(images) || images[n-1].media == "" {
			return api.CaseEvidence{}, false
		}
		im := images[n-1]
		return api.CaseEvidence{Media: im.media, At: im.at}, true
	}
	named := func(name string) (api.CaseEvidence, bool) {
		name = strings.TrimSpace(name)
		if m := imageRef.FindStringSubmatch(name); m != nil {
			n, _ := strconv.Atoi(m[1])
			return image(n)
		}
		key := strings.ToLower(strings.Trim(name, `"'`))
		if id, ok := byName[key]; ok {
			return api.CaseEvidence{Media: id}, true
		}
		if id, ok := byName[trimMediaExt(key)]; ok {
			return api.CaseEvidence{Media: id}, true
		}
		return api.CaseEvidence{}, false
	}
	var n int
	if json.Unmarshal(raw, &n) == nil {
		return image(n)
	}
	var name string
	if json.Unmarshal(raw, &name) == nil {
		return named(name)
	}
	var obj struct {
		Image  json.RawMessage `json:"image"`
		Media  string          `json:"media"`
		At     *float64        `json:"at"`
		Region *api.CaseRect   `json:"region"`
	}
	if json.Unmarshal(raw, &obj) != nil {
		return api.CaseEvidence{}, false
	}
	var e api.CaseEvidence
	ok := false
	if len(obj.Image) > 0 {
		if json.Unmarshal(obj.Image, &n) == nil {
			e, ok = image(n)
		} else if json.Unmarshal(obj.Image, &name) == nil {
			e, ok = named(name)
		}
	}
	if !ok && obj.Media != "" {
		e, ok = named(obj.Media)
	}
	if !ok {
		return api.CaseEvidence{}, false
	}
	if obj.At != nil && *obj.At >= 0 {
		e.At = obj.At
	}
	if obj.Region != nil && validRect(*obj.Region) {
		e.Region = obj.Region
	}
	return e, true
}

func sameEvidence(a, b api.CaseEvidence) bool {
	if a.Media != b.Media || (a.At == nil) != (b.At == nil) {
		return false
	}
	return a.At == nil || *a.At == *b.At
}

// caseKind is a kind the reviewer wrote, as one of a claim's.
func caseKind(k string) string {
	switch k = strings.ToLower(strings.TrimSpace(k)); {
	case k == api.CaseVisual || k == "visible" || k == "ui":
		return api.CaseVisual
	case strings.HasPrefix(k, "behavio"):
		return api.CaseBehaviour
	}
	return api.CaseCode
}

// caseStatus is a status the reviewer wrote, as one of a claim's.
func caseStatus(st string) string {
	st = strings.ToLower(strings.TrimSpace(st))
	switch st {
	case api.CaseChecked, "verified", "pass", "passed":
		return api.CaseChecked
	case api.CaseShown:
		return api.CaseShown
	case api.CaseFailed, "fail", "broken", "untrue":
		return api.CaseFailed
	}
	return api.CaseSaid
}

func caseList(in []string) []string {
	var out []string
	for _, s := range in {
		if s = oneLine(s, maxCaseText); s != "" && len(out) < maxCaseList {
			out = append(out, s)
		}
	}
	return out
}

// oneLine is s on one line, cut to n bytes.
func oneLine(s string, n int) string {
	return headBytes(strings.Join(strings.Fields(s), " "), n)
}

// validRect is whether r is a region of a picture: inside it, and not empty.
func validRect(r api.CaseRect) bool {
	const slack = 1e-9
	return r.X >= 0 && r.Y >= 0 && r.W > 0 && r.H > 0 && r.X+r.W <= 1+slack && r.Y+r.H <= 1+slack
}

var mediaExt = regexp.MustCompile(`(?i)\.(png|jpe?g|webp|mp4|webm)$`)

func trimMediaExt(name string) string { return mediaExt.ReplaceAllString(strings.TrimSpace(name), "") }

// sideInName is the before or after at either end of an item's name, as the
// app reads it (desktop/src/shared/pairs.ts).
var sideInName = regexp.MustCompile(`(?i)^(?:(before|after)[-_ ]+(.+)|(.+?)[-_ ]+(before|after))$`)

// mediaSide is which half of which pair an item is, its meta first and then
// its name, or ok false for one in none (pairs.ts's sideOf).
func mediaSide(it state.Media) (pair, side string, ok bool) {
	var meta agent.MediaMeta
	_ = json.Unmarshal([]byte(it.Meta), &meta)
	if s := strings.ToLower(meta.Side); meta.Pair != "" && (s == "before" || s == "after") {
		return meta.Pair, s, true
	}
	m := sideInName.FindStringSubmatch(trimMediaExt(it.Name))
	switch {
	case m == nil:
		return "", "", false
	case m[1] != "":
		return m[2], strings.ToLower(m[1]), true
	}
	return m[3], strings.ToLower(m[4]), true
}

// mediaPair is a before and an after of one thing.
type mediaPair struct {
	name          string
	before, after state.Media
}

var pairKeySep = regexp.MustCompile(`[-_\s]+`)

// pairMedia sorts screenshots and recordings into before/after pairs, in the
// order their first half was taken, and the rest, as the app does
// (pairs.ts's pairUp): halves of one kind, a retaken half by its latest take.
func pairMedia(items []state.Media) ([]mediaPair, []state.Media) {
	type group struct {
		name          string
		before, after *state.Media
	}
	groups := map[string]*group{}
	var order []string
	for i := range items {
		it := &items[i]
		if it.Kind != agent.MediaScreenshot && it.Kind != agent.MediaRecording {
			continue
		}
		pair, side, ok := mediaSide(*it)
		if !ok {
			continue
		}
		key := it.Kind + ":" + pairKeySep.ReplaceAllString(strings.ToLower(strings.TrimSpace(pair)), "-")
		g := groups[key]
		if g == nil {
			g = &group{name: pair}
			groups[key] = g
			order = append(order, key)
		}
		half := &g.before
		if side == "after" {
			half = &g.after
		}
		if *half == nil || !it.CreatedAt.Before((*half).CreatedAt) {
			*half = it
		}
	}
	var pairs []mediaPair
	paired := map[string]bool{}
	for _, key := range order {
		if g := groups[key]; g.before != nil && g.after != nil {
			pairs = append(pairs, mediaPair{name: g.name, before: *g.before, after: *g.after})
			paired[g.before.ID], paired[g.after.ID] = true, true
		}
	}
	first := func(p mediaPair) time.Time {
		if p.before.CreatedAt.Before(p.after.CreatedAt) {
			return p.before.CreatedAt
		}
		return p.after.CreatedAt
	}
	slices.SortStableFunc(pairs, func(a, b mediaPair) int { return first(a).Compare(first(b)) })
	var rest []state.Media
	for _, it := range items {
		if !paired[it.ID] {
			rest = append(rest, it)
		}
	}
	return pairs, rest
}

// humanName is a media name as a claim says it: "settings-tabs-800" is
// "Settings tabs 800".
func humanName(name string) string {
	words := strings.Fields(pairKeySep.ReplaceAllString(trimMediaExt(name), " "))
	s := strings.Join(words, " ")
	if r, size := utf8.DecodeRuneInString(s); size > 0 {
		s = string(unicode.ToUpper(r)) + s[size:]
	}
	return s
}

// inferCase is the case the daemon makes of an agent's work where no review
// wrote one: a claim of each before/after pair it shows (the after first in
// its evidence), of each recording outside a pair, which shows something
// happen, of each test report with failures, and of each bullet of its
// report's summary, which it only says, unless the bullet is plainly about
// a pair already claimed. What its report left open is Left.
func inferCase(items []state.Media, report *memory.Report) api.ReviewCase {
	sorted := slices.Clone(items)
	slices.SortStableFunc(sorted, func(x, y state.Media) int { return x.CreatedAt.Compare(y.CreatedAt) })
	c := api.ReviewCase{Source: api.CaseSourceInferred, Claims: []api.CaseClaim{}}
	add := func(cl api.CaseClaim) {
		if len(c.Claims) < maxCaseClaims {
			cl.By = api.CaseByInferred
			c.Claims = append(c.Claims, cl)
		}
	}
	pairs, rest := pairMedia(sorted)
	var pairNames []string
	for _, p := range pairs {
		name := humanName(p.name)
		pairNames = append(pairNames, strings.ToLower(name))
		add(api.CaseClaim{
			Text: headBytes(name, maxCaseText), Kind: api.CaseVisual, Status: api.CaseShown,
			Evidence: []api.CaseEvidence{{Media: p.after.ID}, {Media: p.before.ID}},
		})
	}
	for _, it := range rest {
		switch it.Kind {
		case agent.MediaRecording:
			add(api.CaseClaim{
				Text: headBytes(humanName(it.Name), maxCaseText), Kind: api.CaseBehaviour, Status: api.CaseShown,
				Evidence: []api.CaseEvidence{{Media: it.ID}},
			})
		case agent.MediaReport:
			var meta agent.MediaMeta
			if json.Unmarshal([]byte(it.Meta), &meta) == nil && meta.Tests != nil && meta.Tests.Failed > 0 {
				t := meta.Tests
				add(api.CaseClaim{
					Text: headBytes(fmt.Sprintf("%s: %d of %d tests failed", humanName(it.Name), t.Failed, t.Passed+t.Failed+t.Skipped), maxCaseText),
					Kind: api.CaseCode, Status: api.CaseFailed,
				})
			}
		}
	}
	if report != nil {
		for line := range strings.SplitSeq(report.Summary, "\n") {
			item, ok := bulletOf(strings.TrimSpace(line))
			if !ok || item == "" {
				continue
			}
			lower := strings.ToLower(item)
			if slices.ContainsFunc(pairNames, func(n string) bool { return len(n) >= 4 && strings.Contains(lower, n) }) {
				continue
			}
			add(api.CaseClaim{Text: oneLine(item, maxCaseText), Kind: api.CaseCode, Status: api.CaseSaid})
		}
	}
	for i := range c.Claims {
		c.Claims[i].ID = "c" + strconv.Itoa(i+1)
	}
	return c
}

// latestReport is the agent's newest report, or nil.
func (s *Server) latestReport(ctx context.Context, a state.Agent) *memory.Report {
	reports, err := s.memory().Reports(ctx, a.Project, a.Name)
	if err != nil || len(reports) == 0 {
		return nil
	}
	return &reports[0]
}

// caseOf is a's case for its finish (ID "" when it has none): the one its
// review kept for that finish, else one inferred; with Left from its report
// and the user's marks. Not Task, which only the full case reads (it reads
// the agent's chat). Cached until its finish, media, kept case or marks
// change: a report the agent writes after its finish shows in an inferred
// case only once one of those does.
func (s *Server) caseOf(ctx context.Context, a state.Agent, finish string) (api.ReviewCase, error) {
	items, err := s.store.Media(ctx, a.Project, a.Name)
	if err != nil {
		return api.ReviewCase{}, err
	}
	key := caseKey{finish: finish, media: len(items), version: s.cases.version(a.Ref())}
	for _, it := range items {
		key.latest = max(key.latest, it.CreatedAt.UnixNano())
	}
	if c, ok := s.cases.get(a.Ref(), key); ok {
		return c, nil
	}
	report := s.latestReport(ctx, a)
	var c api.ReviewCase
	kept, err := s.store.ReviewCase(ctx, a.Project, a.Name)
	switch {
	case err == nil && finish != "" && kept.Finish == finish:
		c = kept
	case err == nil || errors.Is(err, state.ErrNotFound):
		c = inferCase(items, report)
		c.Finish = finish
	default:
		return api.ReviewCase{}, err
	}
	claims, err := s.store.Claims(ctx, a.Project, a.Name)
	if err != nil {
		return api.ReviewCase{}, err
	}
	c = withAgentClaims(c, claims, items)
	if len(c.Left) == 0 && report != nil {
		c.Left = caseList(report.RemainingIssues)
	}
	if c.Claims == nil {
		c.Claims = []api.CaseClaim{}
	}
	if finish != "" {
		marks, err := s.store.ReviewMarks(ctx, a.Project, a.Name, finish)
		if err != nil {
			return api.ReviewCase{}, err
		}
		for i := range c.Claims {
			c.Claims[i].Mark = marks[c.Claims[i].ID]
		}
		s.carryMarks(ctx, a, finish, &c)
	}
	if finish != "" {
		// Work with no finish yet is still moving, its report too: built
		// afresh, which only the full case asks for.
		s.cases.put(a.Ref(), key, c)
	}
	return c, nil
}

// latestFinish is the ID of a's latest finish with something to show, or "".
func (s *Server) latestFinish(ctx context.Context, a state.Agent) string {
	if ev, ok := s.finishOf(ctx, a); ok {
		return ev.ID
	}
	return ""
}

// agentCase is GET /v1/agents/{project}/{agent}/case.
func (s *Server) agentCase(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	a, err := s.agentFromPath(r)
	if err != nil {
		return err
	}
	c, err := s.caseOf(ctx, a, s.latestFinish(ctx, a))
	if err != nil {
		return err
	}
	// A copy: the cached one is shared.
	c.Claims = slices.Clone(c.Claims)
	task, _ := s.reviewAsks(ctx, a)
	if task == "" {
		if report := s.latestReport(ctx, a); report != nil {
			task = report.Task
		}
	}
	c.Task = task
	return writeJSON(w, http.StatusOK, c)
}

// markCase is PUT /v1/agents/{project}/{agent}/case/marks: the user's mark on
// a claim of the case of a finish.
func (s *Server) markCase(w http.ResponseWriter, r *http.Request) error {
	a, err := s.agentFromPath(r)
	if err != nil {
		return err
	}
	var req api.CaseMarkRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	switch {
	case req.Mark != api.CaseMarkYes && req.Mark != api.CaseMarkNo && req.Mark != "":
		return fmt.Errorf("mark must be %q, %q or empty", api.CaseMarkYes, api.CaseMarkNo)
	case strings.TrimSpace(req.Finish) == "":
		return errors.New("say which finish's case the claim is of")
	case strings.TrimSpace(req.Claim) == "" || len(req.Claim) > 64:
		return errors.New("say which claim")
	}
	if err := s.store.SetReviewMark(r.Context(), a.Project, a.Name, req.Finish, req.Claim, req.Mark, time.Now()); err != nil {
		return err
	}
	s.cases.moved(a.Ref())
	s.events.publish(api.EventReview, a.Project)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// caseGlance is a case at a glance (api.CaseGlance), with what else of the
// finish needs a look: its finish review's problems, its adversarial
// review's concerns, its pull request's failing checks.
func caseGlance(c api.ReviewCase, review *api.AgentReview, adversarial *api.AdversarialReview, pr *api.PullRequest) *api.CaseGlance {
	g := &api.CaseGlance{Claims: make([]api.CaseDot, 0, len(c.Claims)), Gaps: len(c.Gaps), Source: c.Source}
	need := func(n string) {
		if !slices.Contains(g.Needs, n) {
			g.Needs = append(g.Needs, n)
		}
	}
	for _, cl := range c.Claims {
		g.Claims = append(g.Claims, api.CaseDot{Status: cl.Status, Mark: cl.Mark})
		switch {
		case cl.Mark == api.CaseMarkNo:
			need(api.CaseNeedFailed) // the user found it untrue
		case cl.Status == api.CaseFailed && cl.Mark != api.CaseMarkYes:
			need(api.CaseNeedFailed)
		case cl.Status == api.CaseSaid && cl.Mark == "":
			need(api.CaseNeedSaid)
		}
	}
	if g.Gaps > 0 {
		need(api.CaseNeedGap)
	}
	if review != nil && review.Verdict == api.AgentReviewProblems {
		need(api.CaseNeedReview)
	}
	if adversarial != nil && (adversarial.Verdict == api.AdversarialConcerns || adversarial.Verdict == api.AdversarialFail) {
		need(api.CaseNeedAdversarial)
	}
	if pr != nil && pr.Checks == "failing" {
		need(api.CaseNeedCI)
	}
	// In the order of how much each says: the list sorts by the first.
	order := []string{api.CaseNeedFailed, api.CaseNeedReview, api.CaseNeedAdversarial, api.CaseNeedCI, api.CaseNeedGap, api.CaseNeedSaid}
	slices.SortStableFunc(g.Needs, func(a, b string) int { return cmp.Compare(slices.Index(order, a), slices.Index(order, b)) })
	g.Suggest = api.CaseSuggestMerge
	if len(g.Needs) > 0 {
		g.Suggest = api.CaseSuggestLook
	}
	return g
}

// glanceOf is a's case at a glance for its finish ev, nil when it can't be
// read. Its reviews are the newest of that finish.
func (s *Server) glanceOf(ctx context.Context, a state.Agent, ev api.AgentEvent, pr *api.PullRequest) *api.CaseGlance {
	c, err := s.caseOf(ctx, a, ev.ID)
	if err != nil {
		return nil
	}
	var review *api.AgentReview
	var adversarial *api.AdversarialReview
	if rows, err := s.store.AgentEventsOf(ctx, a.Project, a.Name); err == nil {
		for _, row := range rows {
			if review != nil && adversarial != nil {
				break
			}
			var e api.AgentEvent
			if json.Unmarshal(row.Data, &e) != nil {
				continue
			}
			switch {
			case e.Kind == api.AgentReviewed && review == nil && e.Review != nil && e.Review.Finish == ev.ID:
				review = e.Review
			case e.Kind == api.AgentAdversarialReviewed && adversarial == nil && e.Adversarial != nil && e.Adversarial.Finish == ev.ID:
				adversarial = e.Adversarial
			}
		}
	}
	return caseGlance(c, review, adversarial, pr)
}
