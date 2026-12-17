package daemon

import (
	"context"
	"strings"
	"testing"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/state"
)

// claimsFixture is an agent's media: a pair whose after names tabs-wrap with
// a focus box, a recording naming saves, a passing test report naming
// tests-pass, a retaken screenshot whose older take names menu, and an
// untagged screenshot and recording.
func claimsFixture() ([]state.Media, []api.AgentClaim) {
	t0 := time.Now()
	items := []state.Media{
		{ID: "before", Kind: agent.MediaScreenshot, Name: "tabs-before", Meta: `{}`, CreatedAt: t0},
		{ID: "after", Kind: agent.MediaScreenshot, Name: "tabs-after", Meta: `{"claims":["tabs-wrap"],"focus":{"x":0.1,"y":0.2,"w":0.5,"h":0.1}}`, CreatedAt: t0.Add(time.Second)},
		{ID: "take", Kind: agent.MediaRecording, Name: "saving", Meta: `{"claims":["saves"]}`, CreatedAt: t0.Add(2 * time.Second)},
		{ID: "junit", Kind: agent.MediaReport, Name: "junit.xml", Meta: `{"claims":["tests-pass"],"tests":{"passed":3,"failed":0}}`, CreatedAt: t0.Add(3 * time.Second)},
		{ID: "old", Kind: agent.MediaScreenshot, Name: "menu", Meta: `{"claims":["menu"]}`, CreatedAt: t0.Add(4 * time.Second)},
		{ID: "retake", Kind: agent.MediaScreenshot, Name: "menu", Meta: `{}`, CreatedAt: t0.Add(5 * time.Second)},
		{ID: "loose", Kind: agent.MediaScreenshot, Name: "dark-mode", Meta: `{}`, CreatedAt: t0.Add(6 * time.Second)},
		{ID: "walk", Kind: agent.MediaRecording, Name: "walkthrough", Meta: `{}`, CreatedAt: t0.Add(7 * time.Second)},
	}
	claims := []api.AgentClaim{
		{ID: "tabs-wrap", Text: "Settings' tabs wrap at 800x600"},
		{ID: "saves", Text: "It saves on blur", Kind: api.CaseBehaviour},
		{ID: "tests-pass", Text: "The zoom tests pass"},
		{ID: "menu", Text: "The menu has an Export item"},
	}
	return items, claims
}

// The agent's claims come first in an inferred case, as written, each with
// the media that names it (the pair's after first, its focus as the region),
// and the heuristics keep only what they leave out.
func TestAgentClaimsInInferredCase(t *testing.T) {
	items, claims := claimsFixture()
	inferred := inferCase(items, nil)
	inferred.Claims = append(inferred.Claims, api.CaseClaim{ID: "c9", Text: "A bullet of the summary", Kind: api.CaseCode, Status: api.CaseSaid, By: api.CaseByInferred})
	got := withAgentClaims(inferred, claims, items)
	if got.Source != api.CaseSourceInferred {
		t.Errorf("source = %q", got.Source)
	}
	var ids []string
	for _, c := range got.Claims {
		ids = append(ids, c.ID)
	}
	// The pair and the first recording are the agent's; the untagged
	// recording stays the heuristics'; the summary's bullet goes.
	if strings.Join(ids, " ") != "tabs-wrap saves tests-pass menu c3" {
		t.Fatalf("claims = %v", ids)
	}
	tabs := got.Claims[0]
	if tabs.Text != "Settings' tabs wrap at 800x600" || tabs.By != api.CaseByAgent || tabs.Kind != api.CaseVisual || tabs.Status != api.CaseShown {
		t.Errorf("tabs-wrap = %+v", tabs)
	}
	if ev := tabs.Evidence; len(ev) != 2 || ev[0].Media != "after" || ev[0].Region == nil || ev[0].Region.Y != 0.2 || ev[1].Media != "before" || ev[1].Region != nil {
		t.Errorf("tabs-wrap's evidence = %+v", ev)
	}
	if s := got.Claims[1]; s.Kind != api.CaseBehaviour || s.Status != api.CaseShown || len(s.Evidence) != 1 || s.Evidence[0].Media != "take" {
		t.Errorf("saves = %+v", s)
	}
	if s := got.Claims[2]; s.Status != api.CaseChecked || s.Kind != api.CaseCode {
		t.Errorf("a claim a passing test report names = %+v, want checked", s)
	}
	if s := got.Claims[3]; s.Status != api.CaseSaid || len(s.Evidence) != 0 {
		t.Errorf("a claim only a retaken item named = %+v, want said", s)
	}
	for _, c := range got.Claims[4:] {
		if c.By != api.CaseByInferred || c.Evidence[0].Media == "after" {
			t.Errorf("heuristic claim = %+v", c)
		}
	}

	// No agent claims: the case as it was.
	if again := withAgentClaims(inferred, nil, items); len(again.Claims) != len(inferred.Claims) {
		t.Errorf("without claims, %d claims, want %d", len(again.Claims), len(inferred.Claims))
	}
}

// In a reviewer's case, the agent's claims keep their text and place; the
// reviewer's claim of the same ID (or text) adds its words, files, evidence
// and a checked or failed status; the reviewer's other claims follow.
func TestAgentClaimsInReviewerCase(t *testing.T) {
	items, claims := claimsFixture()
	reviewer := api.ReviewCase{Source: api.CaseSourceReviewer, Claims: []api.CaseClaim{
		{ID: "c1", Text: "Something else entirely", Kind: api.CaseCode, Status: api.CaseSaid, By: api.CaseByReviewer},
		{ID: "tabs-wrap", Text: "Tabs wrap", Kind: api.CaseVisual, Status: api.CaseFailed, By: api.CaseByReviewer, Reviewer: "They overlap in image 2.", Files: []string{"a.tsx"}, Evidence: []api.CaseEvidence{{Media: "loose"}}},
		{ID: "c3", Text: "the menu has an export item.", Kind: api.CaseVisual, Status: api.CaseShown, By: api.CaseByReviewer, Evidence: []api.CaseEvidence{{Media: "retake"}}},
		{ID: "c4", Text: "It saves on blur", Kind: api.CaseBehaviour, Status: api.CaseSaid, By: api.CaseByReviewer, Reviewer: "Not visible."},
	}, Gaps: []string{"no phone"}}
	got := withAgentClaims(reviewer, claims, items)
	var ids []string
	for _, c := range got.Claims {
		ids = append(ids, c.ID)
	}
	if strings.Join(ids, " ") != "tabs-wrap saves tests-pass menu c1" {
		t.Fatalf("claims = %v", ids)
	}
	tabs := got.Claims[0]
	if tabs.Text != "Settings' tabs wrap at 800x600" || tabs.By != api.CaseByAgent || tabs.Status != api.CaseFailed || tabs.Reviewer != "They overlap in image 2." || len(tabs.Files) != 1 {
		t.Errorf("tabs-wrap = %+v", tabs)
	}
	if ev := tabs.Evidence; len(ev) != 3 || ev[2].Media != "loose" {
		t.Errorf("tabs-wrap's evidence = %+v", ev)
	}
	// "said" by the reviewer doesn't undo the agent's proof.
	if s := got.Claims[1]; s.Status != api.CaseShown || s.Reviewer != "Not visible." {
		t.Errorf("saves = %+v", s)
	}
	// Matched by its text: the reviewer's evidence shows it.
	if s := got.Claims[3]; s.Status != api.CaseShown || len(s.Evidence) != 1 || s.Evidence[0].Media != "retake" {
		t.Errorf("menu = %+v", s)
	}
	if s := got.Claims[4]; s.By != api.CaseByReviewer || s.Text != "Something else entirely" {
		t.Errorf("the reviewer's own claim = %+v", s)
	}
	if len(got.Gaps) != 1 {
		t.Errorf("gaps = %v", got.Gaps)
	}
}

// The reviewer's case keeps the ID of an agent's claim it names, and numbers
// the rest.
func TestParseCaseKeepsAgentClaimIDs(t *testing.T) {
	answer := "CASE: {\"claims\": [{\"id\": \"tabs-wrap\", \"text\": \"Tabs wrap\"}, {\"id\": \"c7\", \"text\": \"B\"}, {\"text\": \"C\"}, {\"id\": \"tabs-wrap\", \"text\": \"D\"}, {\"id\": \"Not An ID\", \"text\": \"E\"}]}\nVERDICT: PASS"
	got := parseCase(answer, nil, nil)
	if got == nil {
		t.Fatal("no case")
	}
	var ids []string
	for _, c := range got.Claims {
		ids = append(ids, c.ID)
	}
	if strings.Join(ids, " ") != "tabs-wrap c2 c3 c4 c5" {
		t.Errorf("ids = %v", ids)
	}
}

func TestCheckClaim(t *testing.T) {
	for _, bad := range []api.AddClaimRequest{
		{ID: "", Text: "x"},
		{ID: "c1", Text: "x"},
		{ID: "has space", Text: "x"},
		{ID: "1st", Text: "x"},
		{ID: strings.Repeat("a", 41), Text: "x"},
		{ID: "ok", Text: "  "},
		{ID: "ok", Text: strings.Repeat("x", maxCaseText+1)},
		{ID: "ok", Text: "x", Kind: "pretty"},
	} {
		if _, err := checkClaim(bad); err == nil {
			t.Errorf("kept %+v", bad)
		}
	}
	c, err := checkClaim(api.AddClaimRequest{ID: " Tabs-Wrap ", Text: "Tabs\n wrap", Kind: "Behavior"})
	if err != nil || c.ID != "tabs-wrap" || c.Text != "Tabs wrap" || c.Kind != api.CaseBehaviour {
		t.Errorf("claim = %+v (%v)", c, err)
	}
}

// Claims are added, rewritten in place, listed and taken back over the
// API, and the case served is built from them.
func TestClaimsEndpoints(t *testing.T) {
	t.Parallel()
	w := newWakeTest(t)
	ctx := context.Background()
	a, err := w.srv.store.Agent(ctx, "hello-stack", "agent-02")
	if err != nil {
		t.Fatal(err)
	}
	if err := w.srv.store.AddMedia(ctx, state.Media{ID: "shot", Project: a.Project, Agent: a.Name, Kind: agent.MediaScreenshot, Name: "tabs", Source: "agent",
		Meta: `{"claims":["tabs-wrap"],"focus":{"x":0,"y":0,"w":1,"h":0.5}}`, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.client.AddClaim(ctx, a.Ref(), api.AddClaimRequest{ID: "c1", Text: "x"}); err == nil {
		t.Error("kept a claim called c1")
	}
	for _, req := range []api.AddClaimRequest{
		{ID: "tabs-wrap", Text: "Tabs wrap"},
		{ID: "saves", Text: "It saves"},
		{ID: "tabs-wrap", Text: "Settings' tabs wrap at 800x600", Kind: "visual"},
	} {
		if _, err := w.client.AddClaim(ctx, a.Ref(), req); err != nil {
			t.Fatal(err)
		}
	}
	claims, err := w.client.Claims(ctx, a.Ref())
	if err != nil || len(claims) != 2 || claims[0].ID != "tabs-wrap" || claims[0].Text != "Settings' tabs wrap at 800x600" || claims[1].ID != "saves" {
		t.Fatalf("claims = %+v (%v)", claims, err)
	}
	c, err := w.client.ReviewCase(ctx, a.Ref())
	if err != nil || len(c.Claims) != 2 || c.Claims[0].ID != "tabs-wrap" || c.Claims[0].Status != api.CaseShown || c.Claims[0].Evidence[0].Region == nil || c.Claims[1].Status != api.CaseSaid {
		t.Fatalf("case = %+v (%v)", c, err)
	}
	if err := w.client.RemoveClaim(ctx, a.Ref(), "saves"); err != nil {
		t.Fatal(err)
	}
	if err := w.client.RemoveClaim(ctx, a.Ref(), "saves"); err == nil {
		t.Error("took back a claim twice")
	}
	// The case moves on with the claims, cached or not.
	if c, _ = w.client.ReviewCase(ctx, a.Ref()); len(c.Claims) != 1 {
		t.Errorf("after taking one back, case = %+v", c.Claims)
	}
	for i := range maxCaseClaims - 1 {
		if _, err := w.client.AddClaim(ctx, a.Ref(), api.AddClaimRequest{ID: "more-" + string(rune('a'+i)), Text: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := w.client.AddClaim(ctx, a.Ref(), api.AddClaimRequest{ID: "one-too-many", Text: "x"}); err == nil {
		t.Error("kept more claims than a review shows")
	}
	if _, err := w.client.AddClaim(ctx, a.Ref(), api.AddClaimRequest{ID: "tabs-wrap", Text: "Rewritten"}); err != nil {
		t.Errorf("rewriting one at the limit: %v", err)
	}
}

// A claim's recording starts at its step (L2): a note naming the claim,
// made while a recording ran, starts the recording it already holds there,
// and brings in one it doesn't, at that moment; a screenshot naming it
// starts a recording the claim holds, but brings in none.
func TestAgentClaimStartsAtItsStep(t *testing.T) {
	t0 := time.Now()
	items := []state.Media{
		{ID: "take", Kind: agent.MediaRecording, Name: "saving", Meta: `{"claims":["saves"],"duration":20,"recorded":30,"cuts":[{"from":2,"to":6}]}`, CreatedAt: t0},
		{ID: "n1", Kind: agent.MediaNote, Name: "Blur the field", Meta: `{"claims":["saves"]}`, CreatedAt: t0.Add(10 * time.Second)},
		{ID: "n2", Kind: agent.MediaNote, Name: "The menu", Meta: `{"claims":["menu"]}`, CreatedAt: t0.Add(12 * time.Second)},
		{ID: "shot", Kind: agent.MediaScreenshot, Name: "export", Meta: `{"claims":["export"]}`, CreatedAt: t0.Add(14 * time.Second)},
	}
	claims := []api.AgentClaim{{ID: "saves", Text: "It saves on blur"}, {ID: "menu", Text: "The menu opens"}, {ID: "export", Text: "Export is there"}}
	got := withAgentClaims(inferCase(items, nil), claims, items)
	at := func(c api.CaseClaim, media string) float64 {
		for _, e := range c.Evidence {
			if e.Media == media && e.At != nil {
				return *e.At
			}
		}
		return -1
	}
	if a := at(got.Claims[0], "take"); a != 6 || len(got.Claims[0].Evidence) != 1 {
		t.Errorf("saves: %+v, at %v; want the recording alone, at 6s of video (10s less the 4s cut)", got.Claims[0].Evidence, a)
	}
	if a := at(got.Claims[1], "take"); a != 8 || got.Claims[1].Status != api.CaseShown {
		t.Errorf("menu: %+v; want the recording brought in at 8s, shown", got.Claims[1])
	}
	if ev := got.Claims[2].Evidence; len(ev) != 1 || ev[0].Media != "shot" {
		t.Errorf("export: %+v; want the screenshot alone", ev)
	}
}
