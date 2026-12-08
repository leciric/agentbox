package daemon

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/memory"
	"agentbox/internal/state"
)

// The case a review writes before its verdict is read loosely: fenced or
// not, images by number become their media (a frame its second), names
// their IDs, and what names nothing known is dropped; garbage is no case.
func TestParseCase(t *testing.T) {
	t0 := time.Now()
	items := []state.Media{
		{ID: "m-before", Kind: agent.MediaScreenshot, Name: "tabs-before", CreatedAt: t0},
		{ID: "m-after", Kind: agent.MediaScreenshot, Name: "tabs-after.png", CreatedAt: t0},
		{ID: "m-take", Kind: agent.MediaRecording, Name: "walkthrough", CreatedAt: t0},
		{ID: "m-note", Kind: agent.MediaNote, Name: "a note", CreatedAt: t0},
	}
	images := []reviewImage{{media: "m-after"}, {media: "m-take", at: ptr(2.5)}}
	verdict := "\n\nVERDICT: PASS"
	good := `{"claims": [
		{"text": "Tabs  sit\nin a row", "kind": "visual", "status": "shown", "evidence": [{"image": 1}, {"media": "tabs-before"}, "image 2", 7, {"media": "nope"}, {"media": "a note"}], "files": ["a.ts"], "reviewer": "Looks right."},
		{"text": "Saves on blur", "kind": "Behavior", "status": "verified"},
		{"text": "", "kind": "code"},
		{"text": "Claims a shot it lacks", "kind": "weird", "status": "shown", "evidence": [{"media": "nope"}]}
	], "gaps": ["no pt-BR frame"], "unlinked": ["go.sum"]}`
	for _, c := range []struct {
		name, answer string
		want         bool
	}{
		{"fenced", "Looked at it.\n\nCASE:\n```json\n" + good + "\n```" + verdict, true},
		{"bare", "CASE: " + good + verdict, true},
		{"fence alone", "```json\n" + good + "\n```" + verdict, true},
		{"none", "All good." + verdict, false},
		{"garbage", "CASE:\n```json\n{claims: oops\n```" + verdict, false},
		{"after the verdict", "VERDICT: PASS\nCASE: " + good, false},
	} {
		got := parseCase(c.answer, images, items)
		if (got != nil) != c.want {
			t.Errorf("%s: case = %+v, want one: %v", c.name, got, c.want)
			continue
		}
		if got == nil {
			continue
		}
		if len(got.Claims) != 3 || got.Source != api.CaseSourceReviewer {
			t.Fatalf("%s: claims = %+v", c.name, got.Claims)
		}
		first := got.Claims[0]
		if first.ID != "c1" || first.Text != "Tabs sit in a row" || first.By != api.CaseByReviewer || first.Reviewer != "Looks right." || len(first.Files) != 1 {
			t.Errorf("%s: first = %+v", c.name, first)
		}
		ev := first.Evidence
		if len(ev) != 3 || ev[0].Media != "m-after" || ev[1].Media != "m-before" || ev[2].Media != "m-take" || ev[2].At == nil || *ev[2].At != 2.5 {
			t.Errorf("%s: evidence = %+v", c.name, ev)
		}
		if s := got.Claims[1]; s.ID != "c2" || s.Kind != api.CaseBehaviour || s.Status != api.CaseChecked {
			t.Errorf("%s: second = %+v", c.name, s)
		}
		if s := got.Claims[2]; s.Kind != api.CaseCode || s.Status != api.CaseSaid || len(s.Evidence) != 0 {
			t.Errorf("%s: a claim shown by nothing = %+v, want said", c.name, s)
		}
		if len(got.Gaps) != 1 || len(got.Unlinked) != 1 {
			t.Errorf("%s: gaps %v, unlinked %v", c.name, got.Gaps, got.Unlinked)
		}
	}

	// Too long is cut: claims to maxCaseClaims, texts to maxCaseText.
	var many []map[string]any
	for range 20 {
		many = append(many, map[string]any{"text": strings.Repeat("word ", 200), "status": "said"})
	}
	data, _ := json.Marshal(map[string]any{"claims": many})
	got := parseCase("CASE:\n"+string(data)+verdict, nil, nil)
	if got == nil || len(got.Claims) != maxCaseClaims || got.Claims[11].ID != "c12" {
		t.Fatalf("a long case = %+v", got)
	}
	if n := len(got.Claims[0].Text); n > maxCaseText+10 {
		t.Errorf("a long claim is %d bytes", n)
	}
	// A review's problems still parse after a case.
	answer := "CASE:\n```json\n" + good + "\n```\n\nVERDICT: PROBLEMS\n- the tabs overlap"
	if v, problems, ok := parseReview(answer); !ok || v != api.AgentReviewProblems || len(problems) != 1 {
		t.Errorf("the verdict after a case = %q %v %v", v, problems, ok)
	}
}

// Where no review wrote a case, one is inferred: a claim of each pair, the
// after first, of each recording outside one, of a test report that failed,
// and of each bullet of the report's summary not about a pair.
func TestInferCase(t *testing.T) {
	t0 := time.Now()
	at := func(i int) time.Time { return t0.Add(time.Duration(i) * time.Second) }
	items := []state.Media{
		{ID: "a2", Kind: agent.MediaScreenshot, Name: "settings-tabs-800-after", CreatedAt: at(5)},
		{ID: "b1", Kind: agent.MediaScreenshot, Name: "settings-tabs-800-before", CreatedAt: at(1)},
		{ID: "a1", Kind: agent.MediaScreenshot, Name: "settings-tabs-800-after", CreatedAt: at(2)}, // retaken: a2 wins
		{ID: "rb", Kind: agent.MediaRecording, Name: "x", Meta: `{"pair":"Save flow","side":"before"}`, CreatedAt: at(3)},
		{ID: "ra", Kind: agent.MediaRecording, Name: "y", Meta: `{"pair":"Save flow","side":"after"}`, CreatedAt: at(4)},
		{ID: "lone", Kind: agent.MediaScreenshot, Name: "dark-before", CreatedAt: at(6)},
		{ID: "take", Kind: agent.MediaRecording, Name: "reminders_walkthrough.mp4", CreatedAt: at(7)},
		{ID: "tests", Kind: agent.MediaReport, Name: "unit", Meta: `{"tests":{"passed":8,"failed":2}}`, CreatedAt: at(8)},
		{ID: "ok", Kind: agent.MediaReport, Name: "e2e", Meta: `{"tests":{"passed":8}}`, CreatedAt: at(9)},
		{ID: "n", Kind: agent.MediaNote, Name: "checking", CreatedAt: at(10)},
	}
	report := &memory.Report{
		Summary:         "Did the work.\n- Settings tabs 800 wrap at narrow widths\n* Saves on blur\n2. Added a migration\nplain line",
		RemainingIssues: []string{"no pt-BR"},
	}
	c := inferCase(items, report)
	type want struct{ text, kind, status, first string }
	wants := []want{
		{"Settings tabs 800", api.CaseVisual, api.CaseShown, "a2"},
		{"Save flow", api.CaseVisual, api.CaseShown, "ra"},
		{"Reminders walkthrough", api.CaseBehaviour, api.CaseShown, "take"},
		{"Unit: 2 of 10 tests failed", api.CaseCode, api.CaseFailed, ""},
		{"Saves on blur", api.CaseCode, api.CaseSaid, ""},
		{"Added a migration", api.CaseCode, api.CaseSaid, ""},
	}
	if c.Source != api.CaseSourceInferred || len(c.Claims) != len(wants) {
		t.Fatalf("case = %+v", c)
	}
	for i, w := range wants {
		cl := c.Claims[i]
		first := ""
		if len(cl.Evidence) > 0 {
			first = cl.Evidence[0].Media
		}
		if cl.Text != w.text || cl.Kind != w.kind || cl.Status != w.status || first != w.first || cl.By != api.CaseByInferred || cl.ID != "c"+string(rune('1'+i)) {
			t.Errorf("claim %d = %+v, want %+v", i, cl, w)
		}
	}
	if ev := c.Claims[0].Evidence; len(ev) != 2 || ev[1].Media != "b1" {
		t.Errorf("a pair's evidence = %+v, want the after then the before", ev)
	}
	if len(c.Unlinked) != 0 {
		t.Errorf("unlinked = %v, want none inferred", c.Unlinked)
	}
	if empty := inferCase(nil, nil); empty.Claims == nil || len(empty.Claims) != 0 {
		t.Errorf("nothing to go on = %+v", empty)
	}
	for in, want := range map[string]string{"settings-tabs-800": "Settings tabs 800", "after_x.png": "After x", "  ": ""} {
		if got := humanName(in); got != want {
			t.Errorf("humanName(%q) = %q, want %q", in, got, want)
		}
	}
}

// The glance says what needs a look, which decides what it suggests.
func TestCaseGlance(t *testing.T) {
	claims := func(cs ...api.CaseClaim) api.ReviewCase {
		return api.ReviewCase{Source: api.CaseSourceInferred, Claims: cs}
	}
	shown := api.CaseClaim{Status: api.CaseShown}
	for _, c := range []struct {
		name        string
		c           api.ReviewCase
		review      *api.AgentReview
		adversarial *api.AdversarialReview
		pr          *api.PullRequest
		needs       []string
	}{
		{"all shown", claims(shown, api.CaseClaim{Status: api.CaseChecked}), nil, nil, &api.PullRequest{Checks: "passing"}, nil},
		{"failed", claims(api.CaseClaim{Status: api.CaseFailed}), nil, nil, nil, []string{api.CaseNeedFailed}},
		{"failed but marked y", claims(api.CaseClaim{Status: api.CaseFailed, Mark: "y"}), nil, nil, nil, nil},
		{"marked n", claims(api.CaseClaim{Status: api.CaseShown, Mark: "n"}), nil, nil, nil, []string{api.CaseNeedFailed}},
		{"said", claims(api.CaseClaim{Status: api.CaseSaid}), nil, nil, nil, []string{api.CaseNeedSaid}},
		{"said and marked", claims(api.CaseClaim{Status: api.CaseSaid, Mark: "y"}), nil, nil, nil, nil},
		{"gaps", api.ReviewCase{Gaps: []string{"x"}}, nil, nil, nil, []string{api.CaseNeedGap}},
		{"review problems", claims(shown), &api.AgentReview{Verdict: api.AgentReviewProblems}, nil, nil, []string{api.CaseNeedReview}},
		{"review passed", claims(shown), &api.AgentReview{Verdict: api.AgentReviewPass}, nil, nil, nil},
		{"adversarial concerns", claims(shown), nil, &api.AdversarialReview{Verdict: api.AdversarialConcerns}, nil, []string{api.CaseNeedAdversarial}},
		{"adversarial ok", claims(shown), nil, &api.AdversarialReview{Verdict: api.AdversarialOK}, nil, nil},
		{"ci failing", claims(shown), nil, nil, &api.PullRequest{Checks: "failing"}, []string{api.CaseNeedCI}},
		{"several, in order", claims(api.CaseClaim{Status: api.CaseSaid}, api.CaseClaim{Status: api.CaseFailed}), nil, nil, &api.PullRequest{Checks: "failing"}, []string{api.CaseNeedFailed, api.CaseNeedCI, api.CaseNeedSaid}},
	} {
		g := caseGlance(c.c, c.review, c.adversarial, c.pr)
		if strings.Join(g.Needs, ",") != strings.Join(c.needs, ",") {
			t.Errorf("%s: needs %v, want %v", c.name, g.Needs, c.needs)
		}
		want := api.CaseSuggestMerge
		if len(c.needs) > 0 {
			want = api.CaseSuggestLook
		}
		if g.Suggest != want || len(g.Claims) != len(c.c.Claims) || g.Gaps != len(c.c.Gaps) {
			t.Errorf("%s: glance %+v", c.name, g)
		}
	}
	g := caseGlance(claims(api.CaseClaim{Status: api.CaseShown, Mark: "y"}), nil, nil, nil)
	if g.Claims[0] != (api.CaseDot{Status: api.CaseShown, Mark: "y"}) {
		t.Errorf("dot = %+v", g.Claims[0])
	}
}

// What the agent reads of notes on its media and claims.
func TestChangesMessageOnMediaAndClaims(t *testing.T) {
	media := map[string]state.Media{
		"s": {ID: "s", Kind: agent.MediaScreenshot, Name: "tabs-after"},
		"r": {ID: "r", Kind: agent.MediaRecording, Name: "walkthrough"},
	}
	notes := []state.ReviewNote{
		{ID: 1, Path: "a.go", Side: "new", Start: 3, End: 3, Code: "+x", Body: "Name it."},
		{ID: 2, Target: api.ReviewTargetMedia, Media: "s", Rect: &api.CaseRect{X: 0.12, Y: 0.3, W: 0.4, H: 0.2}, Body: "The tabs overlap."},
		{ID: 3, Target: api.ReviewTargetMedia, Media: "r", At: ptr(64.4), Body: "It flickers here."},
		{ID: 4, Target: api.ReviewTargetMedia, Media: "gone", Body: "?"},
		{ID: 5, Target: api.ReviewTargetClaim, Claim: "c2", ClaimText: "Saves on blur", Body: "It doesn't."},
	}
	pictures := map[int64]notePicture{2: {n: 1}, 3: {why: "it couldn't be made: no ffmpeg"}, 4: {why: "the media is gone"}}
	msg := changesMessage("Also this.", notes, media, pictures)
	for _, want := range []string{
		"Also this.",
		"agentbox review answer <note>",
		"Notes on lines of your diff:\n\nNote 1: a.go:3",
		"Notes on your media",
		"Note 2: screenshot \"tabs-after\", the region 12%–52% across, 30%–50% down, picture 1 attached\n\nThe tabs overlap.",
		"Note 3: recording \"walkthrough\", at 1:04, no picture attached (it couldn't be made: no ffmpeg)\n\nIt flickers here.",
		"Note 4: media gone (since deleted)",
		"Notes on your claims:\n\nNote 5: on your claim \"Saves on blur\":\n\nIt doesn't.",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("the message lacks %q:\n%s", want, msg)
		}
	}
	summary := notesSummary("", notes, media)
	for _, want := range []string{"a.go:3 — Name it.", "tabs-after — The tabs overlap.", "walkthrough at 1:04 — It flickers here.", `"Saves on blur" — It doesn't.`} {
		if !strings.Contains(summary, want) {
			t.Errorf("the summary lacks %q:\n%s", want, summary)
		}
	}
}

// A note's picture is its region with some of the picture around it, the
// region outlined in red; without a region, the whole picture, scaled.
func TestCropOutline(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 2000, 1000))
	for y := range 1000 {
		for x := range 2000 {
			src.Set(x, y, color.RGBA{R: 40, G: 120, B: 200, A: 255})
		}
	}
	decode := func(b []byte) image.Image {
		t.Helper()
		im, format, err := image.Decode(bytes.NewReader(b))
		if err != nil || format != "jpeg" {
			t.Fatalf("not a JPEG: %v %s", err, format)
		}
		return im
	}
	whole, err := cropOutline(src, nil, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if b := decode(whole).Bounds(); b.Dx() != 1000 || b.Dy() != 500 {
		t.Errorf("the whole picture is %v, want 1000×500", b)
	}
	// The region is 400×200 at (800, 400); with 10% around it, 200 and 100
	// pixels, the crop is 800×400 from (600, 300), the region at (200, 100).
	pic, err := cropOutline(src, &api.CaseRect{X: 0.4, Y: 0.4, W: 0.2, H: 0.2}, 1568)
	if err != nil {
		t.Fatal(err)
	}
	im := decode(pic)
	if b := im.Bounds(); b.Dx() != 800 || b.Dy() != 400 {
		t.Fatalf("the crop is %v, want 800×400", b)
	}
	red := func(x, y int) bool {
		r, g, b, _ := im.At(x, y).RGBA()
		return r>>8 > 180 && g>>8 < 80 && b>>8 < 80
	}
	for _, p := range [][2]int{{201, 200}, {500, 101}, {598, 200}, {400, 298}} {
		if !red(p[0], p[1]) {
			t.Errorf("no outline at %v", p)
		}
	}
	for _, p := range [][2]int{{100, 50}, {400, 200}, {700, 350}} {
		if red(p[0], p[1]) {
			t.Errorf("red at %v, off the outline", p)
		}
	}
	// At the picture's edge the padding is clamped.
	if pic, err := cropOutline(src, &api.CaseRect{X: 0, Y: 0, W: 0.1, H: 0.1}, 1568); err != nil {
		t.Fatal(err)
	} else if b := decode(pic).Bounds(); b.Dx() != 400 || b.Dy() != 200 {
		t.Errorf("a corner's crop is %v, want 400×200", b)
	}
}

// The case is served for the latest finish, inferred where no review kept
// one and the kept one where it did, with the user's marks; notes go on
// media and claims, checked; and a media note goes to the agent with its
// picture.
func TestCaseEndpointsAndNotes(t *testing.T) {
	t.Parallel()
	w := newWakeTest(t)
	ctx := context.Background()
	a, err := w.srv.store.Agent(ctx, "hello-stack", "agent-02")
	if err != nil {
		t.Fatal(err)
	}
	dir := w.srv.manager(nil).MediaDir(a.Project, a.Name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var shot bytes.Buffer
	if err := png.Encode(&shot, image.NewRGBA(image.Rect(0, 0, 200, 100))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "after.png"), shot.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now().Add(-time.Hour)
	for _, m := range []state.Media{
		{ID: "before", Kind: agent.MediaScreenshot, Name: "tabs-before", File: "after.png", CreatedAt: t0},
		{ID: "after", Kind: agent.MediaScreenshot, Name: "tabs-after", File: "after.png", CreatedAt: t0.Add(time.Second)},
		{ID: "take", Kind: agent.MediaRecording, Name: "walkthrough", File: "take.mp4", Meta: `{"duration":5}`, CreatedAt: t0.Add(2 * time.Second)},
		{ID: "note", Kind: agent.MediaNote, Name: "checking", Text: "checking", CreatedAt: t0.Add(3 * time.Second)},
	} {
		m.Project, m.Agent, m.Source = a.Project, a.Name, "agent"
		m.Meta = cmp.Or(m.Meta, "{}")
		if err := w.srv.store.AddMedia(ctx, m); err != nil {
			t.Fatal(err)
		}
	}

	// No finish yet: inferred, of no finish.
	c, err := w.client.ReviewCase(ctx, a.Ref())
	if err != nil || c.Finish != "" || c.Source != api.CaseSourceInferred || len(c.Claims) != 2 {
		t.Fatalf("before a finish, case = %+v (%v)", c, err)
	}
	w.srv.record(ctx, finishedEvent(a, api.AgentChanges{}, nil, "Tabs.", time.Now()))
	ev, ok := w.srv.finishOf(ctx, a)
	finish := ev.ID
	if !ok || finish == "" {
		t.Fatal("no finish")
	}
	if c, err = w.client.ReviewCase(ctx, a.Ref()); err != nil || c.Finish != finish || c.Claims[0].Text != "Tabs" {
		t.Fatalf("case = %+v (%v)", c, err)
	}

	for _, bad := range []api.CaseMarkRequest{
		{Finish: finish, Claim: "c1", Mark: "maybe"},
		{Finish: "", Claim: "c1", Mark: "y"},
		{Finish: finish, Claim: " ", Mark: "y"},
	} {
		if err := w.client.MarkCase(ctx, a.Ref(), bad); err == nil {
			t.Errorf("marked %+v", bad)
		}
	}
	if err := w.client.MarkCase(ctx, a.Ref(), api.CaseMarkRequest{Finish: finish, Claim: "c1", Mark: "n"}); err != nil {
		t.Fatal(err)
	}
	if c, _ = w.client.ReviewCase(ctx, a.Ref()); c.Claims[0].Mark != "n" {
		t.Errorf("after a mark, claim = %+v", c.Claims[0])
	}
	if g := w.srv.glanceOf(ctx, a, ev, nil); g == nil || g.Suggest != api.CaseSuggestLook || len(g.Needs) != 1 || g.Needs[0] != api.CaseNeedFailed {
		t.Errorf("glance = %+v", g)
	}

	// The review keeps its case for this finish, which is then served.
	answer := "CASE:\n```json\n{\"claims\":[{\"text\":\"Tabs wrap\",\"kind\":\"visual\",\"status\":\"shown\",\"evidence\":[{\"image\":1}]}],\"gaps\":[\"no phone\"]}\n```\nVERDICT: PASS"
	w.srv.keepReviewCase(ctx, a, finish, "sonnet", answer, []reviewImage{{media: "after"}})
	c, err = w.client.ReviewCase(ctx, a.Ref())
	if err != nil || c.Source != api.CaseSourceReviewer || c.Model != "sonnet" || len(c.Claims) != 1 || c.Claims[0].Evidence[0].Media != "after" || c.Claims[0].Mark != "n" {
		t.Fatalf("the kept case = %+v (%v)", c, err)
	}
	if g := w.srv.glanceOf(ctx, a, ev, nil); g == nil || g.Source != api.CaseSourceReviewer || g.Gaps != 1 {
		t.Errorf("glance of the kept case = %+v", g)
	}

	for _, bad := range []api.AddReviewNoteRequest{
		{Target: "pixel", Body: "x"},
		{Target: api.ReviewTargetMedia, Media: "nope", Body: "x"},
		{Target: api.ReviewTargetMedia, Media: "note", Body: "x"},
		{Target: api.ReviewTargetMedia, Media: "after", Rect: &api.CaseRect{X: 0.8, Y: 0, W: 0.3, H: 0.1}, Body: "x"},
		{Target: api.ReviewTargetMedia, Media: "after", Rect: &api.CaseRect{X: 0.1, Y: 0, W: 0, H: 0.1}, Body: "x"},
		{Target: api.ReviewTargetMedia, Media: "after", At: ptr(1.0), Body: "x"},
		{Target: api.ReviewTargetMedia, Media: "take", At: ptr(-1.0), Body: "x"},
		{Target: api.ReviewTargetMedia, Media: "after", Body: " "},
		{Target: api.ReviewTargetClaim, Claim: "c1", Body: "x"},
		{Target: api.ReviewTargetClaim, ClaimText: "x", Body: "x"},
		{Target: api.ReviewTargetClaim, Claim: "c1", ClaimText: strings.Repeat("x", maxClaimText+1), Body: "x"},
	} {
		if _, err := w.client.AddReviewNote(ctx, a.Ref(), bad); err == nil {
			t.Errorf("added %+v", bad)
		}
	}
	onShot, err := w.client.AddReviewNote(ctx, a.Ref(), api.AddReviewNoteRequest{
		Target: api.ReviewTargetMedia, Media: "after", Rect: &api.CaseRect{X: 0.25, Y: 0.25, W: 0.5, H: 0.5}, Body: "The tabs overlap.",
	})
	if err != nil || onShot.Target != api.ReviewTargetMedia || onShot.Rect == nil || onShot.Status != api.ReviewNoteDraft {
		t.Fatalf("a note on a screenshot = %+v (%v)", onShot, err)
	}
	onTake, err := w.client.AddReviewNote(ctx, a.Ref(), api.AddReviewNoteRequest{Target: api.ReviewTargetMedia, Media: "take", At: ptr(3.0), Body: "It flickers."})
	if err != nil || onTake.At == nil || *onTake.At != 3 {
		t.Fatalf("a note on a recording = %+v (%v)", onTake, err)
	}
	onClaim, err := w.client.AddReviewNote(ctx, a.Ref(), api.AddReviewNoteRequest{Target: api.ReviewTargetClaim, Claim: "c1", ClaimText: "Tabs wrap", Body: "Only on wide screens."})
	if err != nil || onClaim.ClaimText != "Tabs wrap" {
		t.Fatalf("a note on a claim = %+v (%v)", onClaim, err)
	}
	if _, err := w.client.RequestChanges(ctx, a.Ref(), api.RequestChangesRequest{Notes: []int64{onShot.ID, onTake.ID, onClaim.ID}}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`screenshot \"tabs-after\", the region 25%–75% across, 25%–75% down, picture 1 attached`,
		`recording \"walkthrough\", at 0:03, no picture attached`,
		`on your claim \"Tabs wrap\"`,
	} {
		waitFor(t, "the notes to reach the AI tool: "+want, func() bool { return w.tool.got(want) })
	}
	// Its picture is on the message, whether or not this tool reads it.
	th, err := w.srv.chat.Thread(a)
	if err != nil {
		t.Fatal(err)
	}
	pictures := 0
	for _, it := range th.Items {
		if it.Kind == "user" && strings.Contains(it.Text, "Notes on your media") {
			pictures = len(it.Images)
		}
	}
	if pictures != 1 {
		t.Errorf("the message has %d pictures, want 1", pictures)
	}
	notes, err := w.client.ReviewNotes(ctx, a.Ref())
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range notes {
		if n.Status != api.ReviewNotePending {
			t.Errorf("a sent note on %s is %s, want pending", n.Target, n.Status)
		}
	}
}
