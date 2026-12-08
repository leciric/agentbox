package desktop

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestActionTitles(t *testing.T) {
	for _, c := range []struct {
		w    actionWords
		want string
	}{
		{actionWords{Do: "click", What: "Settings tab"}, "Click Settings tab"},
		{actionWords{Do: "click", Double: true, What: "report.pdf"}, "Double-click report.pdf"},
		{actionWords{Do: "click", Button: "right", Window: "Settings — AgentBox - Chromium"}, "Right-click in Settings — AgentBox"},
		{actionWords{Do: "click"}, "Click"},
		{actionWords{Do: "type", Text: "dark mode", Key: "Return", What: "Search"}, "Type “dark mode” in Search and press Enter"},
		{actionWords{Do: "key", Combo: "ctrl+l"}, "Press Ctrl+L"},
		{actionWords{Do: "scroll", Direction: "Down"}, "Scroll down"},
		{actionWords{Do: "move"}, ""},
		{actionWords{Do: "move", What: "the help icon"}, "Point at the help icon"},
		{actionWords{Do: "focus", Window: "Terminal"}, "Switch to Terminal"},
		{actionWords{Do: "wait"}, ""},
		{actionWords{Do: "type", Text: "a very long sentence that goes on well past forty characters"}, "Type “a very long sentence that goes on well…”"},
	} {
		if got := c.w.title(); got != c.want {
			t.Errorf("%+v: %q, want %q", c.w, got, c.want)
		}
	}
}

// Actions are written down only while a recording runs, and Playwright's
// calls are put in words by what they name.
func TestActionsLoggedWhileRecording(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	log := filepath.Join(home, ActionsFile)
	logAction(context.Background(), time.Now(), actionWords{Do: "click", What: "Save"})
	LogPlaywrightCall("browser_click", json.RawMessage(`{"element":"Save button","ref":"e3"}`))
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatalf("logged with no recording running: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(log), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, recordingFile), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	logAction(context.Background(), time.Now(), actionWords{Do: "click", What: "Save"})
	logAction(context.Background(), time.Now(), actionWords{Do: "wait"})
	LogPlaywrightCall("browser_navigate", json.RawMessage(`{"url":"http://localhost:5173/settings?tab=2"}`))
	LogPlaywrightCall("browser_type", json.RawMessage(`{"element":"Name field","text":"Ada","submit":true}`))
	LogPlaywrightCall("browser_snapshot", json.RawMessage(`{}`))
	LogPlaywrightCall("browser_resize", json.RawMessage(`{"width":800,"height":600}`))
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, a := range ReadActions(data) {
		got = append(got, a.Do+": "+a.Title)
	}
	want := []string{"click: Click Save", "open: Open localhost:5173/settings", "type: Type “Ada” in Name field and press Enter", "resize: Resize to 800×600"}
	if len(got) != len(want) {
		t.Fatalf("logged %q; want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("action %d = %q; want %q", i, got[i], want[i])
		}
	}
}
