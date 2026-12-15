package agent_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentbox/internal/gitrepo"
)

// A machine made before .git was read-only moves to that layout before its
// next boot; while it runs, its config and hooks are made read-only at least.
// One guarded already, or with no checkout, is left as it is.
func TestStartGuardsTheRepositorysGitDir(t *testing.T) {
	for _, tc := range []struct {
		name, status, devices string
		readOnly, configHooks bool
	}{
		{"stopped older machine", "Stopped", `{"gitdir": {"type": "disk"}, "gitconfig": {"type": "disk"}}`, true, false},
		{"running older machine", "Running", `{"gitdir": {"type": "disk"}}`, false, true},
		{"guarded already", "Stopped", `{"gitdir": {"type": "disk", "readonly": "true"}}`, false, false},
		{"no checkout", "Stopped", `{}`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("BOOTED", filepath.Join(dir, "booted"))
			t.Setenv("GUARDED", filepath.Join(dir, "guarded"))
			inc, calls := loggingIncus(t, `case "$1" in
  list)
    if [ "`+tc.status+`" = Running ] || [ -f "$BOOTED" ]; then
      echo '[{"name":"ab-hello-stack-agent-01","status":"Running","state":{"network":{"eth0":{"addresses":[{"family":"inet","address":"10.0.0.5"}]}}}}]'
    else
      echo '[{"name":"ab-hello-stack-agent-01","status":"Stopped"}]'
    fi ;;
  start) touch "$BOOTED" ;;
  config) case "$*" in *"add"*" gitdir "*"readonly=true"*) touch "$GUARDED" ;; esac ;;
  query)
    if [ -f "$GUARDED" ]; then
      echo '{"config": {}, "devices": {"gitdir": {"type": "disk", "readonly": "true"}}}'
    else
      echo '{"config": {}, "devices": `+tc.devices+`}'
    fi ;;
esac
exit 0`)
			f := setup(t, inc)
			a := destroyFixture(t, f)
			if _, err := f.m.Start(context.Background(), a); err != nil {
				t.Fatal(err)
			}
			got := strings.Join(calls(), "\n")
			gitDir := f.repo.GitDir
			admin, err := f.repo.WorktreeAdminDir(a.Worktree)
			if err != nil {
				t.Fatal(err)
			}
			dev := func(name, path, ro string) string {
				return "config device add ab-hello-stack-agent-01 " + name + " disk source=" + path + " path=" + path + ro
			}
			readOnly := []string{
				"config device remove ab-hello-stack-agent-01 gitdir",
				"config device remove ab-hello-stack-agent-01 gitconfig",
				dev("gitdir", gitDir, " readonly=true"),
				dev("gitrw-objects", filepath.Join(gitDir, "objects"), "\n"),
				dev("gitrw-refs", filepath.Join(gitDir, "refs"), "\n"),
				dev("gitrw-packed", filepath.Join(gitDir, gitrepo.PackedRefsDir), "\n"),
				dev("gitrw-worktree", admin, "\n"),
			}
			for _, want := range readOnly {
				if strings.Contains(got+"\n", want) != tc.readOnly {
					t.Errorf("%q: %t, want %t\n%s", want, !tc.readOnly, tc.readOnly, got)
				}
			}
			if tc.readOnly {
				if i, j := strings.Index(got, "gitrw-worktree"), strings.Index(got, "\nstart "); i < 0 || j < i {
					t.Errorf("the machine booted before its .git was read-only:\n%s", got)
				}
				if link, _ := os.Readlink(filepath.Join(gitDir, "packed-refs")); link != filepath.Join(gitrepo.PackedRefsDir, "packed-refs") {
					t.Errorf("packed-refs is a symlink to %q", link)
				}
			}
			for _, want := range []string{
				dev("gitconfig", filepath.Join(gitDir, "config"), " readonly=true"),
				dev("githooks", filepath.Join(gitDir, "hooks"), " readonly=true"),
			} {
				if strings.Contains(got, want) != tc.configHooks {
					t.Errorf("%q: %t, want %t\n%s", want, !tc.configHooks, tc.configHooks, got)
				}
			}
		})
	}
}
