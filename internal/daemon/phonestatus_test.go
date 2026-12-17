package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/push"
	"agentbox/internal/state"
)

// The words as the app's catalogs have them (desktop/src/shared/i18n,
// mobile.pushStatus.*).
var (
	enLabels = map[string]string{
		"needYou":   "{count, plural, one {# needs you} other {# need you}}",
		"checksRed": "{count, plural, one {# PR failing checks} other {# PRs failing checks}}",
		"toReview":  "{count} to review",
		"working":   "{count} working",
		"failed":    "{count, plural, one {# stopped on an error} other {# stopped on errors}}",
		"finished":  "{count} done",
		"todos":     "Todos {done}/{total}",
	}
	ptLabels = map[string]string{
		"needYou":  "{count, plural, one {# precisa de você} other {# precisam de você}}",
		"working":  "{count, plural, one {# trabalhando} other {# trabalhando}}",
		"finished": "{count, plural, one {# concluído} other {# concluídos}}",
		"todos":    "Tarefas {done}/{total}",
	}
)

func TestFormatLabel(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		msg  string
		args map[string]int
		want string
	}{
		{enLabels["needYou"], map[string]int{"count": 1}, "1 needs you"},
		{enLabels["needYou"], map[string]int{"count": 3}, "3 need you"},
		{ptLabels["finished"], map[string]int{"count": 2}, "2 concluídos"},
		{enLabels["toReview"], map[string]int{"count": 4}, "4 to review"},
		{enLabels["todos"], map[string]int{"done": 3, "total": 8}, "Todos 3/8"},
		{"{count, plural, =1 {one PR} other {# PRs}}", map[string]int{"count": 1}, "one PR"},
		// What can't be filled gives no words rather than wrong ones.
		{"{count, plural, one {# x}", map[string]int{"count": 1}, ""},
		{"{missing} working", map[string]int{"count": 1}, ""},
		{"{count, select, a {x} other {y}}", map[string]int{"count": 1}, ""},
		{"{count, plural, one {# x}}", map[string]int{"count": 2}, ""},
	} {
		if got := formatLabel(c.msg, c.args); got != c.want {
			t.Errorf("formatLabel(%q, %v) = %q, want %q", c.msg, c.args, got, c.want)
		}
	}
}

func TestProjectLine(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		st     api.PushStatus
		labels map[string]string
		want   string
	}{
		{api.PushStatus{Working: 2}, nil, ""},
		{api.PushStatus{}, enLabels, ""},
		{api.PushStatus{Working: 2, NeedYou: 1}, enLabels, "1 needs you · 2 working"},
		// Three counts at most, what needs the user first; todos after.
		{api.PushStatus{Working: 2, NeedYou: 1, ChecksRed: 1, ToReview: 3, Finished: 4, TodosDone: 3, TodosTotal: 8}, enLabels,
			"1 needs you · 1 PR failing checks · 3 to review · Todos 3/8"},
		// Todos all done say nothing.
		{api.PushStatus{Finished: 2, TodosDone: 8, TodosTotal: 8}, enLabels, "2 done"},
		{api.PushStatus{Working: 1, NeedYou: 2, Finished: 1, TodosDone: 1, TodosTotal: 2}, ptLabels, "2 precisam de você · 1 trabalhando · 1 concluído · Tarefas 1/2"},
		// A key the phone has no words for is left out.
		{api.PushStatus{ToReview: 1, Working: 1}, ptLabels, "1 trabalhando"},
	} {
		if got := projectLine(c.st, c.labels); got != c.want {
			t.Errorf("projectLine(%+v) = %q, want %q", c.st, got, c.want)
		}
	}
}

func TestAgentTone(t *testing.T) {
	t.Parallel()
	now := time.Now()
	for _, c := range []struct {
		a    api.Agent
		want tone
	}{
		{api.Agent{State: "initializing"}, toneLive},
		{api.Agent{State: "queued"}, toneLive},
		{api.Agent{State: "running", Chat: "waiting"}, toneUrgent},
		{api.Agent{State: "running", Chat: "running"}, toneLive},
		{api.Agent{State: "running", Chat: "running", StalledSince: &now}, toneError},
		{api.Agent{State: "missing"}, toneError},
		{api.Agent{State: "running", Chat: "error"}, toneError},
		{api.Agent{State: "running", Chat: "ready", Outcome: "asking"}, toneUrgent},
		{api.Agent{State: "running", Chat: "ready", Outcome: "failed"}, toneError},
		{api.Agent{State: "running", Chat: "ready", Outcome: "done"}, toneDone},
		{api.Agent{State: "running", Chat: "ready", Outcome: "limited"}, toneWarning},
		{api.Agent{State: "running", Chat: "starting", Outcome: "done"}, toneMuted},
		{api.Agent{State: "paused", Outcome: "resuming"}, toneMuted},
		{api.Agent{State: "stopped", Outcome: "resuming"}, toneLive},
		{api.Agent{State: "stopped"}, toneMuted},
	} {
		if got := agentTone(c.a); got != c.want {
			t.Errorf("agentTone(%+v) = %v, want %v", c.a, got, c.want)
		}
	}
}

func TestWithStatus(t *testing.T) {
	t.Parallel()
	st := api.PushStatus{Working: 2, NeedYou: 1}
	n := pushNote{kind: api.PushNeedsYou, title: "Fix login needs you", body: "Which?", project: "web", agent: "agent-3"}

	ios := withStatus(n.message("ExponentPushToken[i]"), n, state.PhonePush{Platform: "ios", Labels: enLabels}, st, "Web")
	if ios.Subtitle != "Web · 1 needs you · 2 working" || ios.Body != "Which?" || ios.ThreadID != "web" || ios.CollapseID != "web/agent-3" || ios.Tag != "web/agent-3" {
		t.Errorf("on an iPhone = %+v", ios)
	}
	var got api.PushStatus
	if json.Unmarshal([]byte(ios.Data["status"]), &got) != nil || got != st || ios.Data["projectTitle"] != "Web" || ios.Data["line"] != "1 needs you · 2 working" || ios.Data["ref"] != "web/agent-3" {
		t.Errorf("the data = %v", ios.Data)
	}

	android := withStatus(n.message("ExponentPushToken[a]"), n, state.PhonePush{Platform: "android", Labels: enLabels}, st, "Web")
	if android.Subtitle != "" || android.Body != "Which?\nWeb · 1 needs you · 2 working" || android.CollapseID != "" || android.Tag != "web/agent-3" {
		t.Errorf("on Android = %+v", android)
	}

	// An app that sent no words gets the project's name; a pull request
	// with no agent is its own notification.
	pr := pushNote{kind: api.PushCIFailed, title: "Checks failed on PR #7", project: "web", pr: 7}
	old := withStatus(pr.message("ExponentPushToken[o]"), pr, state.PhonePush{}, st, "Web")
	if old.Subtitle != "Web" || old.Tag != "web#7" || old.CollapseID != "web#7" {
		t.Errorf("an older app's = %+v", old)
	}
	// A project the daemon doesn't have: grouped and replaced, no line.
	if m := withStatus(n.message("ExponentPushToken[i]"), n, state.PhonePush{Platform: "ios", Labels: enLabels}, api.PushStatus{}, ""); m.Subtitle != "" || m.Data["status"] != "" || m.ThreadID != "web" {
		t.Errorf("an unknown project's = %+v", m)
	}
}

// A push about a project says where it stands, from what the home reads: its
// questions passed on to the user and its todos here.
func TestPushProjectStatus(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	expo := &fakeExpo{}
	srv := httptest.NewServer(http.HandlerFunc(expo.serve))
	defer srv.Close()
	s := d.srv
	s.phonePush.client = push.Client{URL: srv.URL}
	if err := s.store.SetFlag(ctx, state.SettingLAN, true); err != nil {
		t.Fatal(err)
	}
	if err := s.store.AddProject(ctx, state.Project{Name: "web", DisplayName: "Web shop", Root: t.TempDir(), CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	for i, done := range []bool{true, false, false} {
		if _, err := s.store.AddTodo(ctx, state.Todo{ID: "t" + string(rune('a'+i)), Project: "web", Text: "x", Done: done, CreatedBy: "user", CreatedAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []state.Question{
		{ID: "q1", Project: "web", Agent: "agent-1", Text: "Which?", Status: state.QuestionEscalated, CreatedAt: time.Now()},
		{ID: "q2", Project: "web", Agent: "agent-2", Text: "Lead's", Status: state.QuestionPending, CreatedAt: time.Now()},
	} {
		if err := s.store.AddQuestion(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	for i, plat := range []string{"ios", "android"} {
		p, _, err := s.store.AddPhone(ctx, plat)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.store.SetPhonePush(ctx, state.PhonePush{PhoneID: p.ID, Token: "ExponentPushToken[" + plat + "]", Kinds: api.PushKinds, Platform: plat, Labels: enLabels}); err != nil {
			t.Fatal(err)
		}
		_ = i
	}
	n := pushNote{kind: api.PushNeedsYou, title: "agent-1 needs you", body: "Which?", project: "web", agent: "agent-1"}
	if got := s.sendPushes(ctx, n); got != 2 {
		t.Fatalf("sendPushes = %d, want 2", got)
	}
	sent := expo.take()
	byTo := map[string]push.Message{}
	for _, m := range sent {
		byTo[m.To] = m
	}
	if m := byTo["ExponentPushToken[ios]"]; m.Subtitle != "Web shop · 1 needs you · Todos 1/3" || m.ThreadID != "web" {
		t.Errorf("the iPhone's = %+v", m)
	}
	if m := byTo["ExponentPushToken[android]"]; !strings.HasSuffix(m.Body, "\nWeb shop · 1 needs you · Todos 1/3") {
		t.Errorf("the Android phone's = %+v", m)
	}
}

// The words a phone registers are kept across a PUT that leaves them out,
// and only the line's keys are kept.
func TestPushLabels(t *testing.T) {
	t.Parallel()
	got, err := pushLabels(api.PhonePush{Platform: "ios", Labels: map[string]string{"working": "{count} working", "future": "x"}})
	if err != nil || len(got) != 1 || got["working"] == "" {
		t.Errorf("pushLabels = %v, %v", got, err)
	}
	if _, err := pushLabels(api.PhonePush{Platform: "windows"}); err == nil {
		t.Error("a platform that isn't a phone's was taken")
	}
	if _, err := pushLabels(api.PhonePush{Labels: map[string]string{"working": strings.Repeat("x", 201)}}); err == nil {
		t.Error("words too long were taken")
	}
	if got, err := pushLabels(api.PhonePush{}); err != nil || got != nil {
		t.Errorf("no words = %v, %v", got, err)
	}
}
