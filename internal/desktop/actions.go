package desktop

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"agentbox/internal/mcp"
)

// While a recording runs, every action the agent takes on its display is
// written down, one JSON line each, with when it was taken and what it was in
// words: "Click Settings", "Type “hello” and press Return", "Open
// localhost:5173/settings". The review cuts a recording into steps titled
// with these when the agent left no notes (internal/daemon/media_steps.go),
// so a walkthrough reads as what was done rather than as a bar of minutes.
// They come from the desktop tools (Tools, the steps tool and a replayed
// script, Script.Run) and from Playwright's tool calls, which pass through
// its guard (LogPlaywrightCall). Nothing is written while nothing records:
// the log is kept only when the recording's own file is there, and stopping
// the recording takes it and removes it with the rest.

// ActionsFile is the log, under the agent user's home, beside the
// recording's other files (internal/agent's agentStateDir).
const ActionsFile = ".local/state/agentbox/recording.actions"

// recordingFile is there while a recording runs (internal/agent's
// startRecordingScript writes it).
const recordingFile = ".local/state/agentbox/recording.json"

// maxActions is the most one recording's log keeps: past that, an agent
// looping on something isn't adding steps worth titling.
const maxActions = 2000

// An Action is one thing done on the display while it recorded.
type Action struct {
	// T is when it was done, in seconds since the Unix epoch, as
	// InputEvent.T.
	T float64 `json:"t"`
	// Do is what kind of thing it was: click, type, key, scroll, drag, move,
	// open, resize or focus.
	Do string `json:"do"`
	// Title is it in words, as a step is titled.
	Title string `json:"title"`
}

// actionWords is what an action's title is made from.
type actionWords struct {
	Do        string
	What      string // what it acted on, as the agent named it: "Settings tab"
	Text      string // what was typed
	Key       string // a key pressed after typing
	Combo     string // keys pressed
	Direction string
	Button    string
	Double    bool
	Window    string // the window it happened in, when nothing names its target
}

// title is an action in words, or "" for one that isn't a step (a wait, a
// look, the pointer moved over nothing named).
func (w actionWords) title() string {
	what := oneLine(w.What, 60)
	in := ""
	if what == "" && w.Window != "" {
		in = " in " + oneLine(windowTitle(w.Window), 50)
	}
	switch w.Do {
	case "click":
		verb := "Click"
		switch {
		case w.Double:
			verb = "Double-click"
		case w.Button == "right":
			verb = "Right-click"
		case w.Button == "middle":
			verb = "Middle-click"
		}
		if what != "" {
			return verb + " " + what
		}
		return verb + in
	case "type":
		s := "Type “" + oneLine(w.Text, 40) + "”"
		if what != "" {
			s += " in " + what
		}
		if k := strings.TrimSpace(w.Key); k != "" {
			s += " and press " + keyWords(k)
		}
		return s
	case "key":
		if c := strings.TrimSpace(w.Combo); c != "" {
			return "Press " + keyWords(c)
		}
	case "scroll":
		s := "Scroll " + cmp.Or(strings.ToLower(strings.TrimSpace(w.Direction)), "down")
		if what != "" {
			return s + " " + what
		}
		return s + in
	case "drag":
		if what != "" {
			return "Drag " + what
		}
		return "Drag" + in
	case "move":
		if what != "" {
			return "Point at " + what
		}
	case "focus":
		if w.Window != "" {
			return "Switch to " + oneLine(windowTitle(w.Window), 50)
		}
	}
	return ""
}

// keyWords is a key combination as a person says it: Return as Enter.
func keyWords(combo string) string {
	parts := strings.Fields(combo)
	for i, p := range parts {
		keys := strings.Split(p, "+")
		for j, k := range keys {
			switch strings.ToLower(k) {
			case "return", "kp_enter":
				keys[j] = "Enter"
			case "ctrl", "control":
				keys[j] = "Ctrl"
			case "alt":
				keys[j] = "Alt"
			case "shift":
				keys[j] = "Shift"
			case "super":
				keys[j] = "Super"
			case "backspace":
				keys[j] = "Backspace"
			case "escape":
				keys[j] = "Esc"
			default:
				if len(k) == 1 {
					keys[j] = strings.ToUpper(k)
				}
			}
		}
		parts[i] = strings.Join(keys, "+")
	}
	return strings.Join(parts, " ")
}

// windowTitle is a window's name without its browser's: "Settings —
// AgentBox - Chromium" is "Settings — AgentBox".
func windowTitle(name string) string {
	for _, suffix := range []string{" - Chromium", " — Chromium", " - Google Chrome", " - Mozilla Firefox"} {
		name = strings.TrimSuffix(name, suffix)
	}
	return name
}

func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return strings.TrimSpace(string(r[:n-1])) + "…"
	}
	return s
}

// recording says whether a recording is running, and where its log is.
func recording() (string, bool) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", false
	}
	if _, err := os.Stat(filepath.Join(home, recordingFile)); err != nil {
		return "", false
	}
	return filepath.Join(home, ActionsFile), true
}

// Recording says whether a recording is running on this machine, which is
// when actions are worth putting into words.
func Recording() bool {
	_, ok := recording()
	return ok
}

// logAction writes an action into the running recording's log, when one is
// running; one with no title isn't a step and isn't written.
func logAction(ctx context.Context, at time.Time, w actionWords) {
	path, ok := recording()
	if !ok {
		return
	}
	if w.What == "" && w.Window == "" && (w.Do == "click" || w.Do == "scroll" || w.Do == "drag") {
		w.Window = activeWindowName(ctx)
	}
	title := w.title()
	if title == "" {
		return
	}
	appendAction(path, Action{T: float64(at.UnixMicro()) / 1e6, Do: w.Do, Title: title})
}

func appendAction(path string, a Action) {
	if info, err := os.Stat(path); err == nil && info.Size() > maxActions*200 {
		return
	}
	b, err := json.Marshal(a)
	if err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	_, _ = f.Write(append(b, '\n'))
}

// ReadActions reads a recording's log, at most maxActions of it, skipping
// lines it can't read.
func ReadActions(data []byte) []Action {
	var out []Action
	for line := range bytes.SplitSeq(data, []byte("\n")) {
		var a Action
		if len(bytes.TrimSpace(line)) == 0 || json.Unmarshal(line, &a) != nil || a.T <= 0 || strings.TrimSpace(a.Title) == "" {
			continue
		}
		a.Title = oneLine(a.Title, 120)
		out = append(out, a)
		if len(out) == maxActions {
			break
		}
	}
	return out
}

// activeWindowName is the name of the window with the focus, or "".
func activeWindowName(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	name, err := run(ctx, "xdotool", "getactivewindow", "getwindowname")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(name)
}

// toolWords is a desktop tool call in words, for the log; ok is false for
// a tool that doesn't act (screenshot, windows, cursor, wait, steps, whose
// steps are logged one by one as they run).
func toolWords(tool string, in args) (actionWords, bool) {
	w := actionWords{What: in.What}
	switch tool {
	case "click":
		w.Do, w.Button, w.Double = "click", in.Button, in.Double
	case "mouse_move":
		w.Do = "move"
	case "drag":
		w.Do = "drag"
	case "scroll":
		w.Do, w.Direction = "scroll", in.Direction
	case "type":
		w.Do, w.Text, w.Key = "type", in.Text, in.Key
	case "key":
		w.Do, w.Combo = "key", in.Combo
	case "focus":
		w.Do, w.Window = "focus", in.Window
	default:
		return w, false
	}
	return w, true
}

// stepWords is a script's step in words.
func stepWords(st Step) actionWords {
	return actionWords{Do: st.Do, What: st.Label, Text: st.Text, Key: st.Key, Combo: st.Combo, Direction: st.Direction, Button: st.Button, Double: st.Double}
}

// LogPlaywrightCall writes one of Playwright's tool calls into the running
// recording's log, when it acts on the page: what it names its element
// ("Settings tab") is the step's title.
func LogPlaywrightCall(tool string, raw json.RawMessage) {
	path, ok := recording()
	if !ok {
		return
	}
	var in struct {
		URL          string   `json:"url"`
		Element      string   `json:"element"`
		Text         string   `json:"text"`
		Key          string   `json:"key"`
		Submit       bool     `json:"submit"`
		Values       []string `json:"values"`
		Width        int      `json:"width"`
		Height       int      `json:"height"`
		StartElement string   `json:"startElement"`
		EndElement   string   `json:"endElement"`
		Double       bool     `json:"doubleClick"`
		Button       string   `json:"button"`
	}
	_ = json.Unmarshal(raw, &in)
	tool = strings.TrimPrefix(tool, "browser_")
	a := Action{T: float64(time.Now().UnixMicro()) / 1e6}
	switch tool {
	case "navigate":
		a.Do, a.Title = "open", "Open "+pageWords(in.URL)
	case "navigate_back":
		a.Do, a.Title = "open", "Go back"
	case "click":
		w := actionWords{Do: "click", What: in.Element, Double: in.Double, Button: in.Button}
		a.Do, a.Title = "click", w.title()
	case "type":
		key := ""
		if in.Submit {
			key = "Return"
		}
		a.Do, a.Title = "type", actionWords{Do: "type", What: in.Element, Text: in.Text, Key: key}.title()
	case "press_key":
		a.Do, a.Title = "key", actionWords{Do: "key", Combo: in.Key}.title()
	case "hover":
		a.Do, a.Title = "move", actionWords{Do: "move", What: in.Element}.title()
	case "select_option":
		a.Do, a.Title = "click", "Choose "+oneLine(strings.Join(in.Values, ", "), 40)
		if e := oneLine(in.Element, 50); e != "" {
			a.Title += " in " + e
		}
	case "drag":
		a.Do, a.Title = "drag", "Drag "+oneLine(in.StartElement, 40)
		if e := oneLine(in.EndElement, 40); e != "" {
			a.Title += " to " + e
		}
	case "resize":
		if in.Width > 0 && in.Height > 0 {
			a.Do, a.Title = "resize", fmt.Sprintf("Resize to %d×%d", in.Width, in.Height)
		}
	case "fill_form":
		a.Do, a.Title = "type", "Fill in the form"
	case "file_upload":
		a.Do, a.Title = "click", "Upload a file"
	}
	if strings.TrimSpace(a.Title) == "" || a.Title == "Click" {
		return
	}
	appendAction(path, a)
}

// pageWords is a URL as a step names it: its host and path, without the
// scheme or the query.
func pageWords(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return oneLine(raw, 60)
	}
	return oneLine(u.Host+strings.TrimSuffix(u.Path, "/"), 60)
}

// loggingActions has each of tools that acts on the display write itself
// into a running recording's log once it has done so.
func loggingActions(ctx context.Context, tools []mcp.Tool) []mcp.Tool {
	for i, t := range tools {
		name := t.Name
		logged := func(raw json.RawMessage, began time.Time) {
			in, err := decodeArgs(raw)
			if err != nil {
				return
			}
			if w, ok := toolWords(name, in); ok {
				logAction(ctx, began, w)
			}
		}
		if run := t.RunContent; run != nil {
			tools[i].RunContent = func(raw json.RawMessage) ([]mcp.Content, error) {
				began := time.Now()
				out, err := run(raw)
				if err == nil {
					logged(raw, began)
				}
				return out, err
			}
		}
		if run := t.Run; run != nil {
			tools[i].Run = func(raw json.RawMessage) (string, error) {
				began := time.Now()
				out, err := run(raw)
				if err == nil {
					logged(raw, began)
				}
				return out, err
			}
		}
	}
	return tools
}
