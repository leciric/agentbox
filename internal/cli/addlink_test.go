package cli

import "testing"

// agentbox add takes a repository's link where a folder would go, and clones
// it, as --clone does; a folder stays a folder, colon or not.
func TestAddTellsALinkFromAFolder(t *testing.T) {
	for arg, want := range map[string]bool{
		"https://github.com/acme/my-app":     true,
		"https://github.com/acme/my-app.git": true,
		"ssh://git@github.com/acme/my-app":   true,
		"git@github.com:acme/my-app.git":     true,
		"~/code/my-app":                      false,
		"/home/me/code/my-app":               false,
		"./a:b":                              false,
		"my-app":                             false,
		"me@host:folder":                     false,
		"file:///home/me/my-app":             false,
		`C:\code\my-app`:                     false,
	} {
		if got := repoLink(arg); got != want {
			t.Errorf("repoLink(%q) = %v, want %v", arg, got, want)
		}
	}
}
