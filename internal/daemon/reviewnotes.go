package daemon

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/state"

	"golang.org/x/image/draw"
)

// Notes on lines of an agent's diff, left in the review's Changes view and
// sent all at once with Request changes (requestChanges). They are kept by
// the daemon, not the app, so closing the review loses none, and once sent
// they stay as what the agent was asked, shown in its next review as
// pending or resolved.

// listReviewNotes is GET /v1/agents/{project}/{agent}/review-notes.
func (s *Server) listReviewNotes(w http.ResponseWriter, r *http.Request) error {
	a, err := s.agentFromPath(r)
	if err != nil {
		return err
	}
	notes, err := s.store.ReviewNotes(r.Context(), a.Project, a.Name)
	if err != nil {
		return err
	}
	out := make([]api.ReviewNote, 0, len(notes))
	for _, n := range notes {
		out = append(out, toAPIReviewNote(n, a.Worktree))
	}
	return writeJSON(w, http.StatusOK, out)
}

// addReviewNote is POST /v1/agents/{project}/{agent}/review-notes.
func (s *Server) addReviewNote(w http.ResponseWriter, r *http.Request) error {
	a, err := s.agentFromPath(r)
	if err != nil {
		return err
	}
	var req api.AddReviewNoteRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	body := strings.TrimSpace(req.Body)
	if body == "" {
		return errors.New("say what the note is")
	}
	switch req.Target {
	case "", api.ReviewTargetDiff:
	case api.ReviewTargetMedia, api.ReviewTargetClaim:
		n, err := s.checkCaseNote(r.Context(), a, req)
		if err != nil {
			return err
		}
		n.Body = body
		if n, err = s.store.AddReviewNote(r.Context(), n); err != nil {
			return err
		}
		return writeJSON(w, http.StatusCreated, toAPIReviewNote(n, a.Worktree))
	default:
		return fmt.Errorf("target must be %q, %q or %q", api.ReviewTargetDiff, api.ReviewTargetMedia, api.ReviewTargetClaim)
	}
	switch {
	case !filepath.IsLocal(filepath.FromSlash(req.Path)):
		return fmt.Errorf("%q isn't a file in the agent's worktree", req.Path)
	case req.Side != api.ReviewSideNew && req.Side != api.ReviewSideOld:
		return fmt.Errorf("side must be %q or %q", api.ReviewSideNew, api.ReviewSideOld)
	case req.Start < 1 || req.End < req.Start:
		return fmt.Errorf("lines %d to %d aren't a range of lines", req.Start, req.End)
	}
	n, err := s.store.AddReviewNote(r.Context(), state.ReviewNote{
		Project: a.Project, Agent: a.Name, Path: req.Path, Side: req.Side, Start: req.Start, End: req.End, Code: req.Code, Body: body,
	})
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusCreated, toAPIReviewNote(n, a.Worktree))
}

// editReviewNote is PATCH /v1/agents/{project}/{agent}/review-notes/{id}:
// a draft rewritten, or a sent note resolved.
func (s *Server) editReviewNote(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	a, id, err := s.reviewNoteFromPath(r)
	if err != nil {
		return err
	}
	var req api.EditReviewNoteRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	if req.Body != nil {
		body := strings.TrimSpace(*req.Body)
		if body == "" {
			return errors.New("say what the note is")
		}
		if err := s.store.SetReviewNoteBody(ctx, a.Project, a.Name, id, body); err != nil {
			return sentNote(err)
		}
	}
	if req.Resolved != nil {
		if err := s.store.SetReviewNoteResolved(ctx, a.Project, a.Name, id, *req.Resolved, time.Now()); err != nil {
			return err
		}
	}
	n, err := s.store.ReviewNote(ctx, a.Project, a.Name, id)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, toAPIReviewNote(n, a.Worktree))
}

// sentNote says why a note couldn't be rewritten: the agent already has it.
func sentNote(err error) error {
	if errors.Is(err, state.ErrNotFound) {
		return fmt.Errorf("no draft note to change, it may have been sent: %w", err)
	}
	return err
}

// deleteReviewNote is DELETE /v1/agents/{project}/{agent}/review-notes/{id}.
func (s *Server) deleteReviewNote(w http.ResponseWriter, r *http.Request) error {
	a, id, err := s.reviewNoteFromPath(r)
	if err != nil {
		return err
	}
	if err := s.store.DeleteReviewNote(r.Context(), a.Project, a.Name, id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) reviewNoteFromPath(r *http.Request) (state.Agent, int64, error) {
	a, err := s.agentFromPath(r)
	if err != nil {
		return state.Agent{}, 0, err
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return state.Agent{}, 0, fmt.Errorf("note %q: %w", r.PathValue("id"), state.ErrNotFound)
	}
	return a, id, nil
}

// draftNotes are the agent's drafts by ids, in the order they were written,
// or an error naming one that isn't a draft of the agent's.
func (s *Server) draftNotes(ctx context.Context, a state.Agent, ids []int64) ([]state.ReviewNote, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	all, err := s.store.ReviewNotes(ctx, a.Project, a.Name)
	if err != nil {
		return nil, err
	}
	want := map[int64]bool{}
	for _, id := range ids {
		want[id] = true
	}
	var out []state.ReviewNote
	for _, n := range all {
		if want[n.ID] {
			if !n.SentAt.IsZero() {
				return nil, fmt.Errorf("note %d was already sent", n.ID)
			}
			out = append(out, n)
			delete(want, n.ID)
		}
	}
	for id := range want {
		return nil, fmt.Errorf("note %d: %w", id, state.ErrNotFound)
	}
	return out, nil
}

// markNotesSent records notes as sent now, each with its file's hash.
func (s *Server) markNotesSent(ctx context.Context, a state.Agent, notes []state.ReviewNote) error {
	now := time.Now()
	for _, n := range notes {
		if err := s.store.MarkReviewNoteSent(ctx, a.Project, a.Name, n.ID, fileHash(a.Worktree, n.Path), now); err != nil {
			return err
		}
	}
	return nil
}

// checkCaseNote is a note on media or a claim as the store keeps it, or why
// it can't be one: media must be one of the agent's screenshots or
// recordings, its region inside the picture, and a moment only a
// recording's; a claim needs its ID and what it said.
func (s *Server) checkCaseNote(ctx context.Context, a state.Agent, req api.AddReviewNoteRequest) (state.ReviewNote, error) {
	n := state.ReviewNote{Project: a.Project, Agent: a.Name, Target: req.Target}
	if req.Target == api.ReviewTargetClaim {
		claim, text := strings.TrimSpace(req.Claim), strings.TrimSpace(req.ClaimText)
		switch {
		case claim == "" || len(claim) > 64:
			return n, errors.New("say which claim the note is on")
		case text == "":
			return n, errors.New("say what the claim said")
		case len(text) > maxClaimText:
			return n, fmt.Errorf("the claim's text is longer than %d bytes", maxClaimText)
		}
		n.Claim, n.ClaimText = claim, text
		return n, nil
	}
	items, err := s.store.Media(ctx, a.Project, a.Name)
	if err != nil {
		return n, err
	}
	i := slices.IndexFunc(items, func(m state.Media) bool { return m.ID == req.Media })
	if req.Media == "" || i < 0 {
		return n, fmt.Errorf("%q isn't one of %s's media", req.Media, a.Name)
	}
	kind := items[i].Kind
	if kind != agent.MediaScreenshot && kind != agent.MediaRecording {
		return n, fmt.Errorf("a note can be on a screenshot or a recording, not a %s", kind)
	}
	if req.Rect != nil && !validRect(*req.Rect) {
		return n, errors.New("the region must be inside the picture: x, y, w and h are fractions of it, x+w and y+h at most 1, w and h above 0")
	}
	if req.At != nil {
		if kind != agent.MediaRecording {
			return n, errors.New("only a recording has a moment")
		}
		if *req.At < 0 || math.IsNaN(*req.At) || math.IsInf(*req.At, 0) {
			return n, errors.New("the moment must be seconds into the recording")
		}
	}
	n.Media, n.Rect, n.At = req.Media, req.Rect, req.At
	return n, nil
}

func toAPIReviewNote(n state.ReviewNote, worktree string) api.ReviewNote {
	out := api.ReviewNote{
		ID: n.ID, Target: n.Target, Path: n.Path, Side: n.Side, Start: n.Start, End: n.End, Code: n.Code, Body: n.Body,
		Media: n.Media, Rect: n.Rect, At: n.At, Claim: n.Claim, ClaimText: n.ClaimText,
		Status: noteStatus(n, worktree), CreatedAt: n.CreatedAt,
	}
	if !n.SentAt.IsZero() {
		out.SentAt = &n.SentAt
	}
	if !n.ResolvedAt.IsZero() {
		out.ResolvedAt = &n.ResolvedAt
	}
	if !n.AnsweredAt.IsZero() {
		out.Answer, out.AnsweredAt = n.Answer, &n.AnsweredAt
	}
	return out
}

// noteStatus is where a note is: a draft, or sent and pending until the
// user resolves it or the code it quotes changes. A note on added or
// unchanged lines is resolved once those lines, together, are nowhere in
// the file in the agent's worktree (moved is still there); one on removed
// lines, which the worktree no longer has, once the file is any different
// from how it was when the note was sent.
func noteStatus(n state.ReviewNote, worktree string) string {
	switch {
	case n.SentAt.IsZero():
		return api.ReviewNoteDraft
	case !n.ResolvedAt.IsZero():
		return api.ReviewNoteResolved
	case !isDiffNote(n):
		// No code to have changed: pending until the user says.
		return api.ReviewNotePending
	}
	if n.Side == api.ReviewSideNew {
		if quoted := newSide(n.Code); quoted != "" {
			content, err := readWorktreeFile(worktree, n.Path)
			if err != nil || !hasLines(content, quoted) {
				return api.ReviewNoteResolved
			}
			return api.ReviewNotePending
		}
	}
	if fileHash(worktree, n.Path) != n.SentHash {
		return api.ReviewNoteResolved
	}
	return api.ReviewNotePending
}

// newSide is the lines of a quote, as diff lines, that the file has after
// the change: the added and unchanged ones, without their signs.
func newSide(code string) string {
	var lines []string
	for line := range strings.SplitSeq(code, "\n") {
		if strings.HasPrefix(line, "+") || strings.HasPrefix(line, " ") {
			lines = append(lines, strings.TrimRight(line[1:], "\r"))
		}
	}
	return strings.Join(lines, "\n")
}

// hasLines is whether content has lines, whole lines one after another.
func hasLines(content, lines string) bool {
	content = strings.ReplaceAll(content, "\r\n", "\n")
	return strings.Contains("\n"+content+"\n", "\n"+lines+"\n")
}

func readWorktreeFile(worktree, path string) (string, error) {
	rel := filepath.FromSlash(path)
	if worktree == "" || !filepath.IsLocal(rel) {
		return "", os.ErrNotExist
	}
	b, err := os.ReadFile(filepath.Join(worktree, rel))
	return string(b), err
}

// fileHash is the hash of a file in a worktree, or "" when there is none.
func fileHash(worktree, path string) string {
	content, err := readWorktreeFile(worktree, path)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

// isDiffNote is whether a note is on lines of the diff, as every note was
// before notes on media and claims.
func isDiffNote(n state.ReviewNote) bool {
	return n.Target == "" || n.Target == api.ReviewTargetDiff
}

// noteLines is where a note is, as the agent is told it: path:12 or
// path:12-14, and for removed lines that they were the old file's.
func noteLines(n state.ReviewNote) string {
	where := n.Path + ":" + strconv.Itoa(n.Start)
	if n.End > n.Start {
		where += "-" + strconv.Itoa(n.End)
	}
	if n.Side == api.ReviewSideOld {
		where += " (removed lines, numbered as in the old file)"
	}
	return where
}

// notesText is the notes as the agent reads them: each one's place, the code
// it quotes as a diff, and what the user wrote.
func notesText(notes []state.ReviewNote) string {
	var b strings.Builder
	for i, n := range notes {
		if i > 0 {
			b.WriteString("\n\n")
		}
		fmt.Fprintf(&b, "Note %d: %s\n", n.ID, noteLines(n))
		if code := strings.TrimRight(n.Code, "\n"); code != "" {
			fence := "```"
			for strings.Contains(code, fence) {
				fence += "`"
			}
			fmt.Fprintf(&b, "\n%sdiff\n%s\n%s\n", fence, code, fence)
		}
		b.WriteString("\n" + n.Body)
	}
	return b.String()
}

// notesSummary is the notes in a line each, for what the app shows was asked
// (Agent.ChangesRequested): where each is, its media by name, or the claim
// it is on.
func notesSummary(text string, notes []state.ReviewNote, media map[string]state.Media) string {
	parts := []string{}
	if text != "" {
		parts = append(parts, text)
	}
	for _, n := range notes {
		var where string
		switch n.Target {
		case api.ReviewTargetMedia:
			where = cmp.Or(media[n.Media].Name, n.Media)
			if n.At != nil {
				where += " at " + clockOf(*n.At)
			}
		case api.ReviewTargetClaim:
			where = strconv.Quote(headBytes(n.ClaimText, 80))
		default:
			where = n.Path + ":" + strconv.Itoa(n.Start)
			if n.End > n.Start {
				where += "-" + strconv.Itoa(n.End)
			}
		}
		parts = append(parts, where+" — "+n.Body)
	}
	return strings.Join(parts, "\n")
}

// clockOf is seconds into a recording as m:ss.
func clockOf(sec float64) string {
	s := int(math.Round(max(0, sec)))
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// regionWords is a region of a picture in words: "the region 12%–52%
// across, 30%–50% down".
func regionWords(r api.CaseRect) string {
	pct := func(f float64) int { return int(math.Round(f * 100)) }
	return fmt.Sprintf("the region %d%%–%d%% across, %d%%–%d%% down", pct(r.X), pct(r.X+r.W), pct(r.Y), pct(r.Y+r.H))
}

// notePicture is what a media note is sent with: the number of its picture
// among the message's, or why it has none.
type notePicture struct {
	n   int
	why string
}

// mediaNotesText is notes on media as the agent reads them: the media by
// kind and name, the region and moment, its picture, and what the user
// wrote.
func mediaNotesText(notes []state.ReviewNote, media map[string]state.Media, pictures map[int64]notePicture) string {
	var b strings.Builder
	for i, n := range notes {
		if i > 0 {
			b.WriteString("\n\n")
		}
		it, ok := media[n.Media]
		what := fmt.Sprintf("media %s (since deleted)", n.Media)
		if ok {
			what = fmt.Sprintf("%s %q", it.Kind, it.Name)
		}
		where := []string{what}
		if n.Rect != nil {
			where = append(where, regionWords(*n.Rect))
		}
		if n.At != nil {
			where = append(where, "at "+clockOf(*n.At))
		}
		if p := pictures[n.ID]; p.n > 0 {
			where = append(where, fmt.Sprintf("picture %d attached", p.n))
		} else if p.why != "" {
			where = append(where, "no picture attached ("+p.why+")")
		}
		fmt.Fprintf(&b, "Note %d: %s\n\n%s", n.ID, strings.Join(where, ", "), n.Body)
	}
	return b.String()
}

// claimNotesText is notes on claims of the case as the agent reads them: the
// claim quoted, then what the user wrote.
func claimNotesText(notes []state.ReviewNote) string {
	var b strings.Builder
	for i, n := range notes {
		if i > 0 {
			b.WriteString("\n\n")
		}
		fmt.Fprintf(&b, "Note %d: on your claim \"%s\":\n\n%s", n.ID, n.ClaimText, n.Body)
	}
	return b.String()
}

// notePictures makes a picture of what each media note is on, in order, up
// to api.MaxChatImages: the screenshot, or the recording's frame at the
// note's moment, cropped to its region with some of what is around it and
// the region outlined. It answers with each note's picture number, or why
// it has none, and the pictures to attach.
func (s *Server) notePictures(ctx context.Context, a state.Agent, notes []state.ReviewNote, media map[string]state.Media) (map[int64]notePicture, []api.ChatImageUpload) {
	out := map[int64]notePicture{}
	var images []api.ChatImageUpload
	m := s.manager(nil)
	for _, n := range notes {
		if n.Target != api.ReviewTargetMedia {
			continue
		}
		if len(images) == api.MaxChatImages {
			out[n.ID] = notePicture{why: fmt.Sprintf("a message takes at most %d pictures", api.MaxChatImages)}
			continue
		}
		it, ok := media[n.Media]
		if !ok {
			out[n.ID] = notePicture{why: "the media is gone"}
			continue
		}
		var src image.Image
		var err error
		switch it.Kind {
		case agent.MediaScreenshot:
			src, err = decodeImageFile(m.MediaPath(it))
		case agent.MediaRecording:
			at := 0.0
			if n.At != nil {
				at = *n.At
			}
			var frames []frame
			frames, err = s.recordingFramesAt(ctx, a, m.MediaPath(it), it.Size, []float64{at})
			if err == nil && len(frames) == 0 {
				err = errNoFrames
			}
			if err == nil {
				src, _, err = image.Decode(bytes.NewReader(frames[0].jpeg))
			}
		default:
			err = fmt.Errorf("a %s has no picture", it.Kind)
		}
		var pic []byte
		if err == nil {
			pic, err = cropOutline(src, n.Rect, reviewImageEdge)
		}
		if err != nil {
			s.logf("%s: a picture of review note %d: %v", a.Ref(), n.ID, err)
			out[n.ID] = notePicture{why: "it couldn't be made: " + headWords(err.Error(), 80)}
			continue
		}
		images = append(images, api.ChatImageUpload{
			MimeType: "image/jpeg", Data: base64.StdEncoding.EncodeToString(pic), Name: fmt.Sprintf("note-%d.jpg", n.ID),
		})
		out[n.ID] = notePicture{n: len(images)}
	}
	return out, images
}

func decodeImageFile(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	src, _, err := image.Decode(f)
	return src, err
}

const (
	notePadding = 0.10 // of the picture's size, kept around a region for context
	noteOutline = 3    // pixels
)

// cropOutline is a JPEG of src, no larger than edge on its longer side:
// with a region, of the region and notePadding of the picture around it,
// the region outlined in red; without, the whole picture.
func cropOutline(src image.Image, rect *api.CaseRect, edge int) ([]byte, error) {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, errors.New("it is empty")
	}
	crop := b
	var region image.Rectangle
	if rect != nil {
		px := func(f float64, size int) int { return int(math.Round(f * float64(size))) }
		region = image.Rect(b.Min.X+px(rect.X, w), b.Min.Y+px(rect.Y, h), b.Min.X+px(rect.X+rect.W, w), b.Min.Y+px(rect.Y+rect.H, h)).Intersect(b)
		if region.Empty() {
			return nil, errors.New("its region is empty")
		}
		padX, padY := px(notePadding, w), px(notePadding, h)
		crop = image.Rect(region.Min.X-padX, region.Min.Y-padY, region.Max.X+padX, region.Max.Y+padY).Intersect(b)
	}
	cw, ch := crop.Dx(), crop.Dy()
	dw, dh := cw, ch
	if long := max(cw, ch); long > edge {
		dw, dh = max(1, cw*edge/long), max(1, ch*edge/long)
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, crop, draw.Over, nil)
	if rect != nil {
		// The region in the scaled picture's pixels, outlined inside its edge.
		sx, sy := float64(dw)/float64(cw), float64(dh)/float64(ch)
		r := image.Rect(
			int(float64(region.Min.X-crop.Min.X)*sx), int(float64(region.Min.Y-crop.Min.Y)*sy),
			int(math.Ceil(float64(region.Max.X-crop.Min.X)*sx)), int(math.Ceil(float64(region.Max.Y-crop.Min.Y)*sy)),
		).Intersect(dst.Bounds())
		red := image.NewUniform(color.RGBA{R: 230, A: 255})
		t := noteOutline
		for _, side := range []image.Rectangle{
			image.Rect(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+t),
			image.Rect(r.Min.X, r.Max.Y-t, r.Max.X, r.Max.Y),
			image.Rect(r.Min.X, r.Min.Y, r.Min.X+t, r.Max.Y),
			image.Rect(r.Max.X-t, r.Min.Y, r.Max.X, r.Max.Y),
		} {
			draw.Draw(dst, side.Intersect(r), red, image.Point{}, draw.Src)
		}
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: 85}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
