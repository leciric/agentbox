package daemon

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/desktop"
	"agentbox/internal/state"
)

// A recording is cut into steps and its idle stretches found once, the first
// time the review asks (GET /v1/media/{id}/steps), and kept beside the item's
// thumbnail as .steps.json, so it moves and goes with the item (L2 of the
// Case Review: recordings that cut themselves).
//
// Steps come, in this order, from the notes the agent saved while it
// recorded (`agentbox media note`, one step each, as the review always took
// them), from what it did on its display (desktop.Action: the desktop tools'
// clicks and typing, a replayed script's steps, Playwright's pages and
// clicks, which the recording kept beside itself as .actions.json), or from
// the screenshots it took. Idle stretches are where the encoded video's
// frames stop changing, found by ffmpeg's freezedetect: the recorder's own
// trimming (desktop/trim.go) leaves stills of up to about two seconds, and a
// recording made with --no-trim, on a phone or added as a file keeps them
// all.

// mediaStepsName is the file the steps are kept in, in the item's directory.
const mediaStepsName = ".steps.json"

// mediaStepsVersion is bumped when the way steps are made changes, so ones
// kept by an older daemon are made again.
const mediaStepsVersion = 1

const (
	// maxSteps is the most a recording is cut into: past that, the bar's
	// titles are too narrow to read, so the closest steps are merged.
	maxSteps = 24
	// stepJoin is how close in the video two actions are for the second to
	// be part of the first's step.
	stepJoin = 1.2
	// typingJoin is how long after a click typing still belongs to it:
	// click a field, type into it, press Enter is one step.
	typingJoin = 6.0
	// stepLead starts an action's step a moment before it, so the pointer
	// is seen travelling to what it clicks.
	stepLead = 0.3
	// idleMin is the shortest still stretch called idle.
	idleMin = 1.0
)

type keptSteps struct {
	Version int `json:"version"`
	api.MediaSteps
}

func (s *Server) mediaSteps(w http.ResponseWriter, r *http.Request) error {
	item, err := s.store.MediaItem(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	if item.Kind != agent.MediaRecording {
		return writeJSON(w, http.StatusOK, api.MediaSteps{Steps: []api.MediaStep{}, Idle: []api.MediaSpan{}})
	}
	steps, err := s.recordingStepsOf(r.Context(), item)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, steps)
}

// warmSteps works a recording's steps out as soon as it is kept, in the
// background, so the review that opens on it doesn't wait for ffmpeg.
func (s *Server) warmSteps(item state.Media) {
	if item.Kind != agent.MediaRecording {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		_, _ = s.recordingStepsOf(ctx, item)
	}()
}

// recordingStepsOf is a recording's steps and idle stretches: the ones
// kept beside it, or worked out and kept.
func (s *Server) recordingStepsOf(ctx context.Context, item state.Media) (api.MediaSteps, error) {
	file := s.manager(nil).MediaPath(item)
	dir := filepath.Dir(file)
	if file == "" || filepath.Base(dir) != item.ID {
		return api.MediaSteps{}, errNoThumb
	}
	kept := filepath.Join(dir, mediaStepsName)
	read := func() (api.MediaSteps, bool) {
		b, err := os.ReadFile(kept)
		if err != nil {
			return api.MediaSteps{}, false
		}
		var k keptSteps
		return k.MediaSteps, json.Unmarshal(b, &k) == nil && k.Version == mediaStepsVersion
	}
	if k, ok := read(); ok {
		return k, nil
	}
	select {
	case thumbGate <- struct{}{}:
		defer func() { <-thumbGate }()
	case <-ctx.Done():
		return api.MediaSteps{}, ctx.Err()
	}
	// Worked out while this one waited for the gate.
	if k, ok := read(); ok {
		return k, nil
	}
	others, err := s.store.Media(ctx, item.Project, item.Agent)
	if err != nil {
		return api.MediaSteps{}, err
	}
	var actions []desktop.Action
	if b, err := os.ReadFile(filepath.Join(dir, agent.RecordingActionsName)); err == nil {
		_ = json.Unmarshal(b, &actions)
	}
	var meta agent.MediaMeta
	_ = json.Unmarshal([]byte(item.Meta), &meta)
	out := api.MediaSteps{Idle: []api.MediaSpan{}, Duration: meta.Duration}
	out.Steps, out.From = recordingSteps(item, meta, others, actions)
	idle, length, err := idleSpans(ctx, file)
	switch {
	case err == nil:
		out.Idle = idle
		if length > 0 {
			out.Duration = length
		}
	case errors.Is(err, exec.ErrNotFound):
		// Without ffmpeg there are no idle stretches to skip; kept all the
		// same, since there won't be on the next ask either.
	default:
		// Answered, not kept: it may well work next time.
		return out, nil
	}
	if b, err := json.Marshal(keptSteps{Version: mediaStepsVersion, MediaSteps: out}); err == nil {
		tmp := kept + ".tmp" + strconv.Itoa(os.Getpid())
		if os.WriteFile(tmp, b, 0o644) == nil && os.Rename(tmp, kept) != nil {
			_ = os.Remove(tmp)
		}
	}
	return out, nil
}

// recordedFor is how long a recording took on the wall clock, in seconds:
// longer than its video when it was trimmed (lib/recording.ts).
func recordedFor(meta agent.MediaMeta) float64 {
	return cmp.Or(meta.Recorded, meta.Duration)
}

// videoAt is where the wall clock's at seconds since a recording started
// land in its video: earlier by all that was cut before (lib/recording.ts).
func videoAt(cuts []desktop.Cut, at float64) float64 {
	v := at
	for _, c := range cuts {
		if at >= c.To {
			v -= c.To - c.From
		} else if at > c.From {
			v -= at - c.From
		}
	}
	return v
}

// during says when, in seconds into rec's video, something made at t
// happened, and whether that was while rec recorded.
func during(rec state.Media, meta agent.MediaMeta, t time.Time) (float64, bool) {
	wall := t.Sub(rec.CreatedAt).Seconds()
	length := recordedFor(meta)
	if wall < 0 || length <= 0 || wall > length {
		return 0, false
	}
	return math.Max(0, videoAt(meta.Cuts, wall)), true
}

// recordingSteps cuts a recording into steps: by the notes made while it
// recorded, else by the actions taken on its display, else by the
// screenshots taken; and says which.
func recordingSteps(rec state.Media, meta agent.MediaMeta, items []state.Media, actions []desktop.Action) ([]api.MediaStep, string) {
	sorted := slices.Clone(items)
	slices.SortStableFunc(sorted, func(a, b state.Media) int { return a.CreatedAt.Compare(b.CreatedAt) })
	var notes, shots []api.MediaStep
	for _, it := range sorted {
		at, ok := during(rec, meta, it.CreatedAt)
		if !ok || it.Agent != rec.Agent || it.Project != rec.Project {
			continue
		}
		switch it.Kind {
		case agent.MediaNote:
			notes = append(notes, api.MediaStep{At: at, Title: it.Name, Detail: noteDetail(it)})
		case agent.MediaScreenshot:
			shots = append(shots, api.MediaStep{At: at, Title: readableMediaName(it.Name)})
		}
	}
	if len(notes) > 0 {
		return notes, "notes"
	}
	if steps := actionSteps(rec, meta, actions); len(steps) > 0 {
		return steps, "actions"
	}
	if len(shots) > 0 {
		return shots, "shots"
	}
	return []api.MediaStep{}, ""
}

// actionSteps groups a recording's actions into steps: a click, a page
// opened, a scroll or a key pressed starts one; typing, and pressing a key,
// soon after a click is part of its step; and actions closer than stepJoin
// are one step, the first's title, the rest its detail.
func actionSteps(rec state.Media, meta agent.MediaMeta, actions []desktop.Action) []api.MediaStep {
	acts := slices.Clone(actions)
	slices.SortStableFunc(acts, func(a, b desktop.Action) int { return cmp.Compare(a.T, b.T) })
	type step struct {
		api.MediaStep
		do   string
		last float64 // when its latest action was
		more []string
	}
	var steps []step
	for _, a := range acts {
		at, ok := during(rec, meta, time.UnixMicro(int64(a.T*1e6)))
		title := strings.TrimSpace(a.Title)
		if !ok || title == "" {
			continue
		}
		if n := len(steps); n > 0 {
			s := &steps[n-1]
			typing := (a.Do == "type" || a.Do == "key") && (s.do == "click" || s.do == "type") && at-s.last < typingJoin
			scrolling := a.Do == "scroll" && s.do == "scroll" && at-s.last < typingJoin
			if typing || scrolling || at-s.last < stepJoin {
				if title != s.Title && !slices.Contains(s.more, title) {
					s.more = append(s.more, title)
				}
				s.last = at
				if a.Do == "type" {
					s.do = "type"
				}
				continue
			}
		}
		steps = append(steps, step{MediaStep: api.MediaStep{At: math.Max(0, at-stepLead), Title: title}, do: a.Do, last: at})
	}
	// Too many to title: the two closest together are one, until they fit.
	for len(steps) > maxSteps {
		best, gap := 1, math.Inf(1)
		for i := 1; i < len(steps); i++ {
			if g := steps[i].At - steps[i-1].At; g < gap {
				best, gap = i, g
			}
		}
		prev := &steps[best-1]
		prev.more = append(append(prev.more, steps[best].Title), steps[best].more...)
		steps = slices.Delete(steps, best, best+1)
	}
	out := make([]api.MediaStep, 0, len(steps))
	for _, s := range steps {
		if len(s.more) > 3 {
			s.more = append(s.more[:3], "…")
		}
		s.Detail = strings.Join(s.more, " · ")
		out = append(out, s.MediaStep)
	}
	return out
}

// noteDetail is what a note says past its title, when it says more
// (lib/review.ts noteDetail).
func noteDetail(n state.Media) string {
	text := strings.TrimSpace(n.Text)
	if text == "" || text == n.Name {
		return ""
	}
	if rest, ok := strings.CutPrefix(text, n.Name); ok {
		return strings.TrimSpace(rest)
	}
	return text
}

// readableMediaName turns a media name like "settings-at-1024.png" into
// words (lib/review.ts readableName).
func readableMediaName(name string) string {
	if ext := filepath.Ext(name); ext != "" && len(ext) <= 5 {
		name = strings.TrimSuffix(name, ext)
	}
	words := strings.Join(strings.FieldsFunc(name, func(r rune) bool { return r == '-' || r == '_' }), " ")
	if words == "" {
		return name
	}
	return strings.ToUpper(words[:1]) + words[1:]
}

// idleSpans finds the stretches of a video where its frames stop changing,
// at least idleMin long, and its length, with ffmpeg's freezedetect on a
// small copy of each frame: a text cursor blinking, or the clock in the
// dock, moves too little of it to count.
func idleSpans(ctx context.Context, file string) ([]api.MediaSpan, float64, error) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-nostdin", "-i", file, "-an",
		"-vf", "scale=320:-2,freezedetect=n=0.003:d="+strconv.FormatFloat(idleMin, 'f', -1, 64), "-f", "null", "-")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, 0, err
	}
	spans, length := parseFreezes(stderr.Bytes())
	return spans, length, nil
}

// parseFreezes reads freezedetect's lines from ffmpeg's log, and the
// video's length from its last progress line; a freeze still on at the end
// lasts to it.
func parseFreezes(log []byte) ([]api.MediaSpan, float64) {
	spans := []api.MediaSpan{}
	open := -1.0
	length := 0.0
	value := func(line, key string) (float64, bool) {
		_, rest, ok := strings.Cut(line, key)
		if !ok {
			return 0, false
		}
		f, err := strconv.ParseFloat(strings.Fields(strings.TrimSpace(rest))[0], 64)
		return f, err == nil
	}
	sc := bufio.NewScanner(bytes.NewReader(log))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	sc.Split(scanLinesOrCR)
	for sc.Scan() {
		line := sc.Text()
		if v, ok := value(line, "freeze_start:"); ok {
			open = v
		} else if v, ok := value(line, "freeze_end:"); ok && open >= 0 {
			// A freeze that starts as the last ends (freezedetect cuts a
			// long one where a frame barely moved) is the same stretch.
			if n := len(spans); n > 0 && open-spans[n-1].To < 0.1 {
				spans[n-1].To = v
			} else {
				spans = append(spans, api.MediaSpan{From: open, To: v})
			}
			open = -1
		} else if _, rest, ok := strings.Cut(line, " time="); ok {
			if d, ok := clockSeconds(strings.Fields(rest)[0]); ok {
				length = d
			}
		}
	}
	if open >= 0 && length > open {
		if n := len(spans); n > 0 && open-spans[n-1].To < 0.1 {
			spans[n-1].To = length
		} else if length > open+idleMin {
			spans = append(spans, api.MediaSpan{From: open, To: length})
		}
	}
	return spans, length
}

// scanLinesOrCR splits ffmpeg's log at newlines and at the carriage
// returns its progress lines end with.
func scanLinesOrCR(data []byte, atEOF bool) (int, []byte, error) {
	if i := bytes.IndexAny(data, "\r\n"); i >= 0 {
		return i + 1, data[:i], nil
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

// clockSeconds reads ffmpeg's hh:mm:ss.cc.
func clockSeconds(s string) (float64, bool) {
	parts := strings.Split(s, ":")
	if len(parts) != 3 {
		return 0, false
	}
	total := 0.0
	for _, p := range parts {
		f, err := strconv.ParseFloat(p, 64)
		if err != nil {
			return 0, false
		}
		total = total*60 + f
	}
	return total, true
}
