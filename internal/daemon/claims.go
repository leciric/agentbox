package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

// What an agent claims its work does, in its own words (L1 of the Case
// Review): `agentbox claim add <id> "text"` or the report tool's claims, and
// `--claim <id>` on the media that proves one, with `--focus` for the part
// of a screenshot that shows it. They are the most exact claims a case can
// have, so the case puts them first, as written (withAgentClaims); the
// finish reviewer checks them by ID and completes the rest, and the daemon's
// heuristics cover only what neither does.

// claims serves an agent's claims: "list", "add" (or rewrite, by ID) and
// "remove", on its own socket and on the host's API.
func (s *Server) claims(action string, agentOf func(*http.Request) (state.Agent, error)) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		a, err := agentOf(r)
		if err != nil {
			return err
		}
		ctx := r.Context()
		switch action {
		case "list":
			claims, err := s.store.Claims(ctx, a.Project, a.Name)
			if err != nil {
				return err
			}
			return writeJSON(w, http.StatusOK, claims)
		case "add":
			var req api.AddClaimRequest
			if err := readJSON(r, &req); err != nil {
				return err
			}
			c, err := s.addClaim(ctx, a, req)
			if err != nil {
				return err
			}
			return writeJSON(w, http.StatusCreated, c)
		case "remove":
			id := r.PathValue("id")
			if err := s.store.RemoveClaim(ctx, a.Project, a.Name, id); err != nil {
				if errors.Is(err, state.ErrNotFound) {
					return fmt.Errorf("%s has no claim %q: %w", a.Ref(), id, err)
				}
				return err
			}
			s.claimsMoved(a)
			w.WriteHeader(http.StatusNoContent)
			return nil
		}
		return fmt.Errorf("unknown claims action %q", action)
	}
}

// addClaim keeps a claim of a's, made whole, or says why it can't.
func (s *Server) addClaim(ctx context.Context, a state.Agent, req api.AddClaimRequest) (api.AgentClaim, error) {
	c, err := checkClaim(req)
	if err != nil {
		return api.AgentClaim{}, err
	}
	have, err := s.store.Claims(ctx, a.Project, a.Name)
	if err != nil {
		return api.AgentClaim{}, err
	}
	if len(have) >= maxCaseClaims && !slices.ContainsFunc(have, func(x api.AgentClaim) bool { return x.ID == c.ID }) {
		return api.AgentClaim{}, fmt.Errorf("%s already has %d claims, the most a review shows: rewrite one (same id) or remove one (agentbox claim rm <id>)", a.Ref(), maxCaseClaims)
	}
	c.CreatedAt = time.Now().UTC()
	if err := s.store.SetClaim(ctx, a.Project, a.Name, c); err != nil {
		return api.AgentClaim{}, err
	}
	s.claimsMoved(a)
	return c, nil
}

// checkClaim is a claim as it is kept: an ID that can be one, one line of
// text, and a kind the case knows.
func checkClaim(req api.AddClaimRequest) (api.AgentClaim, error) {
	c := api.AgentClaim{ID: strings.ToLower(strings.TrimSpace(req.ID)), Text: strings.Join(strings.Fields(req.Text), " ")}
	if err := agent.CheckClaimID(c.ID); err != nil {
		return c, err
	}
	switch {
	case c.Text == "":
		return c, fmt.Errorf("say what claim %s is: one sentence a reviewer can check, like \"Settings' tabs wrap at 800x600\"", c.ID)
	case len(c.Text) > maxCaseText:
		return c, fmt.Errorf("claim %s is %d characters: make it one sentence, at most %d", c.ID, len(c.Text), maxCaseText)
	}
	switch k := strings.ToLower(strings.TrimSpace(req.Kind)); k {
	case "":
	case api.CaseVisual, api.CaseBehaviour, api.CaseCode:
		c.Kind = k
	case "behavior":
		c.Kind = api.CaseBehaviour
	default:
		return c, fmt.Errorf("unknown kind %q: visual (something people see), behaviour (something that happens when used) or code", req.Kind)
	}
	return c, nil
}

// claimsMoved says a's claims changed: its case is built again.
func (s *Server) claimsMoved(a state.Agent) {
	s.cases.moved(a.Ref())
	s.events.publish(api.EventReview, a.Project)
}

// withAgentClaims is case c with the agent's own claims put first, exactly as
// it wrote them, each with the media that names it as its proof (and the
// other half of a pair it is in), the focus box as its region. A claim is
// shown when media proves it, said when none does, and checked or failed
// when a test report with it says so.
//
// What the finish reviewer wrote of a claim (by its ID, or failing that its
// exact text) completes it: its words, its files, the evidence it cited, and
// its status when it checked the claim or found it untrue. The reviewer's
// other claims follow, as theirs. In a case the daemon inferred, the
// heuristics keep only what the agent's claims leave out: media no claim
// names, and failed tests, but not the report's summary, which says again
// what the claims say. Claims that don't fit maxCaseClaims are the
// heuristics', then the reviewer's.
func withAgentClaims(c api.ReviewCase, claims []api.AgentClaim, items []state.Media) api.ReviewCase {
	if len(claims) == 0 {
		return c
	}
	sorted := slices.Clone(items)
	slices.SortStableFunc(sorted, func(x, y state.Media) int { return x.CreatedAt.Compare(y.CreatedAt) })
	pairs, _ := pairMedia(sorted)
	partner := map[string]string{}
	for _, p := range pairs {
		partner[p.after.ID], partner[p.before.ID] = p.before.ID, p.after.ID
	}
	metas := map[string]agent.MediaMeta{}
	kinds := map[string]string{}
	for _, it := range sorted {
		var meta agent.MediaMeta
		_ = json.Unmarshal([]byte(it.Meta), &meta)
		metas[it.ID], kinds[it.ID] = meta, it.Kind
	}
	// A retake replaces what it retakes: of the items named alike, only the
	// latest is proof (pairMedia keeps the same for a pair's halves).
	latest := map[string]string{}
	for _, it := range sorted {
		latest[it.Kind+":"+strings.ToLower(it.Name)] = it.ID
	}
	named := map[string]bool{} // media some agent claim names, and their partners
	reviewed := map[int]bool{}
	var out []api.CaseClaim
	for _, ac := range claims {
		cl := api.CaseClaim{ID: ac.ID, Text: ac.Text, Kind: ac.Kind, Status: api.CaseSaid, By: api.CaseByAgent}
		has := func(id string) bool {
			return slices.ContainsFunc(cl.Evidence, func(e api.CaseEvidence) bool { return e.Media == id && e.At == nil })
		}
		tests := ""
		for _, it := range sorted {
			meta := metas[it.ID]
			if !slices.Contains(meta.Claims, ac.ID) || latest[it.Kind+":"+strings.ToLower(it.Name)] != it.ID {
				continue
			}
			named[it.ID] = true
			if it.Kind == agent.MediaReport && meta.Tests != nil {
				switch {
				case meta.Tests.Failed > 0:
					tests = api.CaseFailed
				case meta.Tests.Passed > 0 && tests == "":
					tests = api.CaseChecked
				}
			}
			// A note isn't proof to look at: it marks the step of a
			// recording the claim starts at (below).
			if it.Kind == agent.MediaNote || has(it.ID) || len(cl.Evidence) >= maxCaseList {
				continue
			}
			e := api.CaseEvidence{Media: it.ID}
			if f := meta.Focus; f != nil {
				e.Region = &api.CaseRect{X: f.X, Y: f.Y, W: f.W, H: f.H}
			}
			// The after of a pair first: the review opens a pair on it.
			if other, ok := partner[it.ID]; ok && metaSide(sorted, it.ID) == "before" && !has(other) {
				cl.Evidence = append(cl.Evidence, api.CaseEvidence{Media: other})
				named[other] = true
			}
			cl.Evidence = append(cl.Evidence, e)
			if other, ok := partner[it.ID]; ok && !has(other) && len(cl.Evidence) < maxCaseList {
				cl.Evidence = append(cl.Evidence, api.CaseEvidence{Media: other})
				named[other] = true
			}
		}
		cl.Evidence = claimSteps(cl.Evidence, ac.ID, sorted, metas, latest, named)
		if cl.Kind == "" {
			cl.Kind = kindOfEvidence(cl.Evidence, kinds)
		}
		switch {
		case tests != "":
			cl.Status = tests
		case len(cl.Evidence) > 0:
			cl.Status = api.CaseShown
		}
		if c.Source == api.CaseSourceReviewer {
			if i := reviewerClaim(c.Claims, ac, reviewed); i >= 0 {
				reviewed[i] = true
				r := c.Claims[i]
				cl.Reviewer, cl.Files = r.Reviewer, r.Files
				for _, e := range r.Evidence {
					if !slices.ContainsFunc(cl.Evidence, func(x api.CaseEvidence) bool { return sameEvidence(x, e) }) && len(cl.Evidence) < maxCaseList {
						cl.Evidence = append(cl.Evidence, e)
					}
				}
				switch {
				case r.Status == api.CaseChecked || r.Status == api.CaseFailed:
					cl.Status = r.Status
				case cl.Status == api.CaseSaid && len(cl.Evidence) > 0:
					cl.Status = api.CaseShown // what the reviewer cited shows it
				}
			}
		}
		out = append(out, cl)
	}
	for i, cl := range c.Claims {
		switch {
		case len(out) >= maxCaseClaims:
		case c.Source == api.CaseSourceReviewer:
			if !reviewed[i] {
				out = append(out, cl)
			}
		case len(cl.Evidence) == 0 && cl.Status == api.CaseSaid:
			// A bullet of the report's summary: the agent's claims say it.
		case len(cl.Evidence) > 0 && !slices.ContainsFunc(cl.Evidence, func(e api.CaseEvidence) bool { return !named[e.Media] }):
			// Media an agent's claim already holds.
		default:
			out = append(out, cl)
		}
	}
	c.Claims = out
	return c
}

// reviewerClaim is the index of the reviewer's claim that is ac, by its ID
// or its exact text, or -1.
func reviewerClaim(claims []api.CaseClaim, ac api.AgentClaim, taken map[int]bool) int {
	for i, r := range claims {
		if !taken[i] && r.ID == ac.ID {
			return i
		}
	}
	for i, r := range claims {
		if !taken[i] && strings.EqualFold(strings.TrimRight(r.Text, ". "), strings.TrimRight(ac.Text, ". ")) {
			return i
		}
	}
	return -1
}

// metaSide is the side of the pair the item id is in, or "".
func metaSide(items []state.Media, id string) string {
	for _, it := range items {
		if it.ID == id {
			_, side, _ := mediaSide(it)
			return side
		}
	}
	return ""
}

// kindOfEvidence is the kind of claim its proof says it is: visual when a
// screenshot shows it, behaviour when only a recording does, else code.
func kindOfEvidence(evidence []api.CaseEvidence, kinds map[string]string) string {
	kind := api.CaseCode
	for _, e := range evidence {
		switch kinds[e.Media] {
		case agent.MediaScreenshot:
			return api.CaseVisual
		case agent.MediaRecording:
			kind = api.CaseBehaviour
		}
	}
	return kind
}

// claimSteps points a claim's recordings at its step (L2): a note or a
// screenshot the claim names, made while a recording ran, is where in that
// recording the claim's proof starts. A recording the claim already holds
// starts there; one it doesn't is added at that moment for a note, which
// is no proof to look at by itself. A screenshot is proof of its own, and
// doesn't bring in the recording it was taken during.
func claimSteps(evidence []api.CaseEvidence, id string, sorted []state.Media, metas map[string]agent.MediaMeta, latest map[string]string, named map[string]bool) []api.CaseEvidence {
	for _, it := range sorted {
		if (it.Kind != agent.MediaNote && it.Kind != agent.MediaScreenshot) || !slices.Contains(metas[it.ID].Claims, id) {
			continue
		}
		for _, rec := range sorted {
			if rec.Kind != agent.MediaRecording || latest[rec.Kind+":"+strings.ToLower(rec.Name)] != rec.ID {
				continue
			}
			at, ok := during(rec, metas[rec.ID], it.CreatedAt)
			if !ok {
				continue
			}
			i := slices.IndexFunc(evidence, func(e api.CaseEvidence) bool { return e.Media == rec.ID })
			switch {
			case i >= 0 && evidence[i].At == nil:
				evidence[i].At = &at
			case i < 0 && it.Kind == agent.MediaNote && len(evidence) < maxCaseList:
				evidence = append(evidence, api.CaseEvidence{Media: rec.ID, At: &at})
				named[rec.ID] = true
			}
		}
	}
	return evidence
}
