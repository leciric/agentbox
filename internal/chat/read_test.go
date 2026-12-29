package chat

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"agentbox/internal/api"
)

// TestUnreadAfter is testdata/unread.json, which the app's own count is
// tested on too (desktop/src/renderer/lib/chatRead.test.ts).
func TestUnreadAfter(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("testdata/unread.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name     string
		Position int64
		Marked   string
		First    string
		Unread   int
		Gone     []string // groups that left the list
		Items    []*api.ChatItem
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		if first, n := unreadAfter(c.Items, c.Position, c.Marked, func(g string) bool { return slices.Contains(c.Gone, g) }); first != c.First || n != c.Unread {
			t.Errorf("%s: %d unread from %q, want %d from %q", c.Name, n, first, c.Unread, c.First)
		}
	}
}
