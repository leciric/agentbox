package daemon

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// A review opens on a title and a sentence: what the work is, and what
// changed for the user. The agent's own title and summary move with every
// finish and push, and a summary is written for the lead, not for a glance,
// so the review's are made apart from them, once: by the tool's cheap model
// (askAside's way, as session names and turn checks are), from the task, the
// diff and the agent's summary, when the work first comes up for review.
//
// Once made they stay (state.AddReviewHeadline never replaces one): a later
// push, finish or summary doesn't make them again, so the review reads the
// same each time it opens. When the work really changes, the agent says so
// itself (agentbox review headline, PUT /v1/self/headline) or the lead does
// (set_review_headline, PUT /v1/agents/{project}/{agent}/headline).
//
// Until there is one, or when the model can't make one, the app shows the
// summary's first sentence (lib/evidence.ts sayOf). Open reviews from before
// this get theirs lazily, as the review list is read (backfillHeadlines).

// headlineAsk is what the cheap model is asked. %[1]s is the task, %[2]s
// the agent's summary and %[3]s its diff.
const headlineAsk = `An AI coding agent finished a piece of work in a software project. Write the title and description its reviewer reads first, from the task, the agent's summary and the diff below. Change nothing and run nothing: answer from what is here.

Answer in exactly this form, and nothing else:
TITLE: <a short plain phrase naming the change, at most 70 characters, no trailing period>
DESCRIPTION: <one plain sentence saying what changed for the user>
- <optional short bullet>

Rules:
- Say what changed for whoever uses the software, not how the code did it.
- Plain text: no Markdown, quotes, code formatting or emoji.
- No file paths, function names or branch names unless the change is about them.
- Add bullets (at most 3, each a few words) only when one sentence truly isn't enough; usually there are none.

<task>
%[1]s
</task>

<summary>
%[2]s
</summary>

<diff>
%[3]s
</diff>`

const (
	// headlineTimeout bounds the cheap model's look; without an answer the
	// review shows the summary, and the next read of the list tries again.
	headlineTimeout = 2 * time.Minute
	// What the model reads of each: enough for a title, cheap to send.
	maxHeadlineTask    = 4000
	maxHeadlineSummary = 4000
	maxHeadlineDiff    = 16_000
	// headlineTitleMax is how long a title may be, in runes: a model's is
	// cut to it, and a set one longer is refused.
	headlineTitleMax = 80
	headlineBullets  = 3
	headlineBullet   = 120
	headlineSentence = 300
)

// parseHeadline reads the model's answer: its TITLE and DESCRIPTION lines
// and the bullets after them, cleaned of the Markdown a model dresses them
// in. ok is false when it has no title or no description.
func parseHeadline(answer string) (h api.ReviewHeadline, ok bool) {
	var inDescription bool
	for _, raw := range strings.Split(strings.ReplaceAll(answer, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		label := strings.ToUpper(strings.Trim(line, "*_#` "))
		switch {
		case line == "":
			continue
		case strings.HasPrefix(label, "TITLE:"):
			h.Title = cleanHeadlineTitle(afterLabel(line))
			inDescription = false
		case strings.HasPrefix(label, "DESCRIPTION:"):
			h.Description = afterLabel(line)
			inDescription = true
		case bulletLine.MatchString(line):
			if h.Description != "" && len(h.Bullets) < headlineBullets {
				if b := cleanHeadlineBullet(bulletLine.ReplaceAllString(line, "")); b != "" {
					h.Bullets = append(h.Bullets, b)
				}
			}
			inDescription = false
		case inDescription && len(h.Bullets) == 0:
			// A description that ran onto a second line.
			h.Description += " " + line
		}
	}
	h.Description = cleanHeadlineSentence(h.Description)
	return h, h.Title != "" && h.Description != ""
}

var (
	bulletLine = regexp.MustCompile(`^\s*(?:[-*•+]|\d+[.)])\s+`)
	// mdMarks are the emphasis, code and link marks a plain line goes without.
	mdLink  = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	mdMarks = regexp.MustCompile("\\*\\*|__|`|\\*")
	spaces  = regexp.MustCompile(`\s+`)
	// sentenceStop is where the first sentence of a description ends: a stop
	// followed by a space and a capital, so "v1.2" and "e.g. this" stay whole.
	sentenceStop = regexp.MustCompile(`[.!?](\s+)[A-Z"“(]`)
)

// afterLabel is a "LABEL: text" line's text, whatever marks wrap the label.
func afterLabel(line string) string {
	_, rest, _ := strings.Cut(line, ":")
	return strings.TrimLeft(rest, "*_ ")
}

// plainLine is a line of text with no Markdown marks, quotes around it or
// runs of spaces.
func plainLine(s string) string {
	s = mdLink.ReplaceAllString(s, "$1")
	s = mdMarks.ReplaceAllString(s, "")
	s = spaces.ReplaceAllString(strings.TrimSpace(s), " ")
	return strings.Trim(s, `"'“”‘’ `)
}

// cleanHeadlineTitle is a title as the review shows it: plain, no trailing
// period, and cut at a word to headlineTitleMax.
func cleanHeadlineTitle(s string) string {
	s = strings.TrimRight(plainLine(s), ".;:, ")
	if utf8.RuneCountInString(s) <= headlineTitleMax {
		return s
	}
	cut := string([]rune(s)[:headlineTitleMax])
	if i := strings.LastIndexByte(cut, ' '); i > headlineTitleMax/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, ".;:,- ") + "…"
}

// cleanHeadlineSentence is a description's first sentence, plain, ending in
// a stop.
func cleanHeadlineSentence(s string) string {
	s = plainLine(s)
	if m := sentenceStop.FindStringSubmatchIndex(s); m != nil {
		s = s[:m[2]]
	}
	s = headWords(s, headlineSentence)
	if s != "" && !strings.ContainsAny(s[len(s)-1:], ".!?…") {
		s += "."
	}
	return s
}

func cleanHeadlineBullet(s string) string {
	return headWords(strings.TrimRight(plainLine(s), ";, "), headlineBullet)
}

// checkHeadline is a headline someone set, cleaned, or why it can't be one.
func checkHeadline(req api.SetReviewHeadlineRequest) (api.ReviewHeadline, error) {
	title := strings.TrimRight(plainLine(req.Title), ".;:, ")
	if title == "" {
		return api.ReviewHeadline{}, errors.New("a review headline needs a title: a short phrase naming the change")
	}
	if n := utf8.RuneCountInString(title); n > headlineTitleMax {
		return api.ReviewHeadline{}, fmt.Errorf("the title is %d characters: keep it to about 70, a short phrase", n)
	}
	description := spaces.ReplaceAllString(plainLine(req.Description), " ")
	if description == "" {
		return api.ReviewHeadline{}, errors.New("a review headline needs a description: one sentence saying what changed for the user")
	}
	if utf8.RuneCountInString(description) > headlineSentence {
		return api.ReviewHeadline{}, fmt.Errorf("the description is longer than %d characters: one sentence, with bullets for the rest", headlineSentence)
	}
	var bullets []string
	for _, b := range req.Bullets {
		if b = cleanHeadlineBullet(bulletLine.ReplaceAllString(b, "")); b != "" {
			bullets = append(bullets, b)
		}
	}
	if len(bullets) > headlineBullets {
		return api.ReviewHeadline{}, fmt.Errorf("%d bullets: at most %d, and only when one sentence isn't enough", len(bullets), headlineBullets)
	}
	return api.ReviewHeadline{Title: title, Description: description, Bullets: bullets}, nil
}

func headlineOf(h state.ReviewHeadline) *api.ReviewHeadline {
	return &api.ReviewHeadline{Title: h.Title, Description: h.Description, Bullets: h.Bullets, Source: h.Source, At: h.At}
}

// headlinePrompt is what the cheap model is sent for a's work: its task, its
// summary and its diff, each cut short.
func (s *Server) headlinePrompt(ctx context.Context, a state.Agent, summary string, pr *api.PullRequest) string {
	task, _ := s.reviewAsks(ctx, a)
	if strings.TrimSpace(task) == "" {
		task = a.Title
	}
	return fmt.Sprintf(headlineAsk,
		headBytes(strings.TrimSpace(task), maxHeadlineTask),
		headBytes(strings.TrimSpace(cmpOr(strings.TrimSpace(summary), "(none)")), maxHeadlineSummary),
		s.headlineDiff(a, pr))
}

// headlineDiff is a's diff for the model: the files it touches, then as
// much of the patch as fits.
func (s *Server) headlineDiff(a state.Agent, pr *api.PullRequest) string {
	m := s.manager(nil)
	stat, err := m.Diff(a, prBase(pr), true)
	if err != nil {
		return "(it couldn't be read)"
	}
	diff, _ := m.Diff(a, prBase(pr), false)
	return strings.TrimRight(stat, "\n") + "\n\n" + headBytes(diff, maxHeadlineDiff)
}

// makeHeadline makes a's review headline with the cheap model of via's tool
// (a itself as it finishes, when its machine is up; the project's lead
// otherwise), unless a has one, and keeps it unless one was set meanwhile.
// One at a time per agent, and a finish the model failed on isn't tried
// again until the list is read after headlineRetry.
func (s *Server) makeHeadline(ctx context.Context, a, via state.Agent, summary string, pr *api.PullRequest) {
	model := state.CheapModelFor(via.AI)
	if model == "" || s.askHeadline == nil {
		return
	}
	ref := a.Ref()
	s.mu.Lock()
	if s.headlining == nil {
		s.headlining = map[string]time.Time{}
	}
	if last, busy := s.headlining[ref]; busy && time.Since(last) < headlineRetry {
		s.mu.Unlock()
		return
	}
	s.headlining[ref] = time.Now()
	s.mu.Unlock()
	made := false
	defer func() {
		if made {
			s.mu.Lock()
			delete(s.headlining, ref)
			s.mu.Unlock()
		}
	}()

	if _, ok, err := s.store.ReviewHeadlineOf(ctx, a.Project, a.Name); err != nil || ok {
		made = ok
		return
	}
	ask, cancel := context.WithTimeout(ctx, headlineTimeout)
	defer cancel()
	answer, err := s.askHeadline(ask, via, model, s.headlinePrompt(ctx, a, summary, pr))
	if err != nil {
		s.logf("making %s's review title: %v", ref, err)
		return
	}
	h, ok := parseHeadline(answer)
	if !ok {
		s.logf("making %s's review title: the model's answer has no title and description", ref)
		return
	}
	added, err := s.store.AddReviewHeadline(ctx, state.ReviewHeadline{
		Project: a.Project, Agent: a.Name, Title: h.Title, Description: h.Description, Bullets: h.Bullets,
		Source: state.HeadlineModel, At: time.Now(),
	})
	if err != nil {
		s.logf("making %s's review title: %v", ref, err)
		return
	}
	made = true
	if added {
		s.events.publish(api.EventReview, a.Project)
	}
}

// headlineRetry is how long a headline the model failed to make waits
// before the review list asks for it again.
const headlineRetry = 10 * time.Minute

// headlineAtFinish makes a's headline as it finishes with work to show,
// on its own tool while its machine is still up.
func (s *Server) headlineAtFinish(a state.Agent, ev api.AgentEvent) {
	if s.askHeadline == nil || ev.Outcome != api.AgentOutcomeDone || a.IsLead() {
		return
	}
	go s.makeHeadline(s.background(), a, a, ev.Summary, ev.PR)
}

// backfillHeadline makes the headline of an open review that has none: one
// from before headlines, or whose making failed. It runs on the project's
// lead, since a's machine may well be stopped, or on a when there is no lead.
func (s *Server) backfillHeadline(a state.Agent, item api.ReviewItem) {
	if s.askHeadline == nil || a.IsLead() {
		return
	}
	s.mu.Lock()
	last, busy := s.headlining[a.Ref()]
	s.mu.Unlock()
	if busy && time.Since(last) < headlineRetry {
		return
	}
	go func() {
		ctx := s.background()
		via := a
		if leads, err := s.manager(nil).SessionLeads(ctx, a.Project); err == nil && len(leads) > 0 {
			via = leads[0]
		}
		s.makeHeadline(ctx, a, via, item.Summary, item.PR)
	}()
}

// setHeadline is PUT .../headline: the agent (self) or the lead replacing
// the review's title and description, because the work changed.
func (s *Server) setHeadline(source string, agentOf func(*http.Request) (state.Agent, error)) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		a, err := agentOf(r)
		if err != nil {
			return err
		}
		if a.IsLead() {
			return errors.New("the project's chat has no review of its own: set the headline of one of its agents")
		}
		var req api.SetReviewHeadlineRequest
		if err := readJSON(r, &req); err != nil {
			return err
		}
		h, err := checkHeadline(req)
		if err != nil {
			return err
		}
		h.Source, h.At = source, time.Now()
		if err := s.store.SetReviewHeadline(r.Context(), state.ReviewHeadline{
			Project: a.Project, Agent: a.Name, Title: h.Title, Description: h.Description, Bullets: h.Bullets,
			Source: h.Source, At: h.At,
		}); err != nil {
			return err
		}
		s.events.publish(api.EventReview, a.Project)
		return writeJSON(w, http.StatusOK, h)
	}
}
