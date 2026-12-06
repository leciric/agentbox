package agent_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// A machine made before .git/config and .git/hooks were mounted read-only
// gets them when it next starts; one that has them is left as it is.
func TestStartMakesTheRepositorysConfigAndHooksReadOnly(t *testing.T) {
	for _, tc := range []struct {
		name, devices string
		want          bool
	}{
		{"older machine", `{"gitdir": {"type": "disk"}}`, true},
		{"guarded already", `{"gitdir": {"type": "disk"}, "gitconfig": {"type": "disk"}, "githooks": {"type": "disk"}}`, false},
		{"no checkout", `{}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inc, calls := loggingIncus(t, `case "$1" in
  list) echo '[{"name":"ab-hello-stack-agent-01","status":"Running","state":{"network":{"eth0":{"addresses":[{"family":"inet","address":"10.0.0.5"}]}}}}]' ;;
  query) echo '{"config": {}, "devices": `+tc.devices+`}' ;;
esac
exit 0`)
			f := setup(t, inc)
			a := destroyFixture(t, f)
			if _, err := f.m.Start(context.Background(), a); err != nil {
				t.Fatal(err)
			}
			got := strings.Join(calls(), "\n")
			gitDir := f.repo.GitDir
			for _, want := range []string{
				"config device add ab-hello-stack-agent-01 gitconfig disk source=" + filepath.Join(gitDir, "config") + " path=" + filepath.Join(gitDir, "config") + " readonly=true",
				"config device add ab-hello-stack-agent-01 githooks disk source=" + filepath.Join(gitDir, "hooks") + " path=" + filepath.Join(gitDir, "hooks") + " readonly=true",
			} {
				if strings.Contains(got, want) != tc.want {
					t.Errorf("%q added: %t, want %t\n%s", want, !tc.want, tc.want, got)
				}
			}
		})
	}
}
