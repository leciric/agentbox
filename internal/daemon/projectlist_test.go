package daemon

import (
	"context"
	"reflect"
	"testing"

	"agentbox/internal/api"
	"agentbox/internal/state"
)

// The projects list reads what its projects share once, and says of each what
// asking about that project alone does.
func TestProjectsListSaysWhatEachProjectDoes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	st := d.srv.store
	for _, name := range []string{"follows", "own", "unwatched"} {
		if err := st.AddProject(ctx, state.Project{Name: name, Root: t.TempDir()}); err != nil {
			t.Fatal(err)
		}
	}
	for _, err := range []error{
		st.SetMaxRunning(ctx, 5), st.SetProjectMaxRunning(ctx, "own", 3),
		st.SetFlag(ctx, state.SettingPRWatch, false),
		st.SetProjectPRWatch(ctx, "own", state.PRWatchOn), st.SetProjectPRWatch(ctx, "unwatched", state.PRWatchOff),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	list, err := d.client.Projects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	type shown struct {
		watching bool
		max, now int
	}
	got := map[string]shown{}
	for _, p := range list {
		got[p.Name] = shown{p.PRWatching, p.MaxRunning, p.MaxRunningNow}
		var one api.Project
		if one, err = d.client.Project(ctx, p.Name); err != nil {
			t.Fatal(err)
		}
		one.EnvFiles = p.EnvFiles // the list leaves these out
		if !reflect.DeepEqual(one, p) {
			t.Errorf("the list says\n%+v\nand the project itself\n%+v", p, one)
		}
	}
	want := map[string]shown{"follows": {false, 0, 5}, "own": {true, 3, 3}, "unwatched": {false, 0, 5}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the list shows %+v, want %+v", got, want)
	}
}
