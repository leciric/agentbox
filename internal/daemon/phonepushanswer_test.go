package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/push"
	"agentbox/internal/state"
)

func TestPushAnswers(t *testing.T) {
	t.Parallel()
	q := state.Question{ID: "q1", Project: "web", Agent: "agent-3", Kind: state.QuestionDecision, Status: state.QuestionEscalated, Text: "Which?"}
	if a := questionAnswer(q); a == nil || a.category != pushCategoryQuestion || a.data["question"] != "q1" || a.data["answer"] != "question" {
		t.Errorf("questionAnswer(a decision) = %+v", a)
	}
	for _, kind := range []string{state.QuestionSecret, state.QuestionConnector} {
		if a := questionAnswer(state.Question{ID: "q2", Kind: kind, Status: state.QuestionPending}); a != nil {
			t.Errorf("a %s request can be answered with text from its notification: %+v", kind, a)
		}
	}
	if a := questionAnswer(state.Question{ID: "q3", Kind: state.QuestionDecision, Status: state.QuestionAnswered}); a != nil {
		t.Errorf("an answered question gets buttons: %+v", a)
	}

	opts := []api.ChatPermissionOption{{ID: "always", Kind: "allow_always"}, {ID: "once", Kind: "allow_once"}, {ID: "no", Kind: "reject_once"}}
	p := api.ChatAgentPermission{Ref: "web/agent-3", Item: "i1", Permission: api.ChatPermission{Options: opts}}
	if a := permissionAnswer(p); a == nil || a.category != pushCategoryPermission || a.data["item"] != "i1" || a.data["allow"] != "once" || a.data["deny"] != "no" {
		t.Errorf("permissionAnswer = %+v, want Allow once and Deny once", a)
	}
	noDeny := p
	noDeny.Permission.Options = opts[:2]
	plan := p
	plan.Permission.PlanApprove = "once"
	done := p
	done.Permission.Outcome = "once"
	for what, p := range map[string]api.ChatAgentPermission{"no reject_once": noDeny, "a plan": plan, "answered": done} {
		if a := permissionAnswer(p); a != nil {
			t.Errorf("permissionAnswer(%s) = %+v, want no buttons", what, a)
		}
	}

	// The buttons go only to a phone that may answer.
	n := pushNote{kind: api.PushNeedsYou, project: "web", agent: "agent-3", title: "t", answer: questionAnswer(q)}
	phone := func(scopes ...string) state.PhonePush {
		return state.PhonePush{Token: "ExponentPushToken[x]", Phone: state.Phone{ID: "ph1", Scopes: scopes}}
	}
	m := n.messageTo(phone(state.PhoneScopeRead, state.PhoneScopeAnswer))
	if m.CategoryID != pushCategoryQuestion || m.Data["phone"] != "ph1" || m.Data["question"] != "q1" || m.Data["ref"] != "web/agent-3" {
		t.Errorf("to a phone that answers = %+v", m)
	}
	if m := n.messageTo(phone(state.PhoneScopeRead, state.PhoneScopeChat)); m.CategoryID != "" || m.Data["question"] != "" || m.Data["phone"] != "ph1" {
		t.Errorf("to a phone that may only chat = %+v, want no buttons, and which computer it is from", m)
	}
	n.answer = permissionAnswer(p)
	if m := n.messageTo(phone(state.PhoneScopeRead, state.PhoneScopeChat)); m.CategoryID != pushCategoryPermission || m.Data["allow"] != "once" {
		t.Errorf("a permission to a phone that chats = %+v, want Allow and Deny", m)
	}
	if m := n.messageTo(phone(state.PhoneScopeRead)); m.CategoryID != "" || m.Data["item"] != "" {
		t.Errorf("a permission to a phone that only reads = %+v", m)
	}
}

// What the phone sends from a notification: the API it answers on already,
// where a second answer, or one after the computer's, is refused as settled.
func TestPhoneAnswersFromANotification(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), fakeIncus)
	ctx := context.Background()
	expo := &fakeExpo{}
	srv := httptest.NewServer(http.HandlerFunc(expo.serve))
	defer srv.Close()
	d.srv.phonePush.client = push.Client{URL: srv.URL}
	if err := d.srv.store.AddProject(ctx, state.Project{Name: "p", Root: t.TempDir(), CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	do, id := pairBearerPhone(t, d)
	if code, out := do("PUT", "/lan/push", `{"token":"ExponentPushToken[pixel]","kinds":["needs_you"]}`); code != http.StatusOK {
		t.Fatalf("PUT /lan/push = %d %s", code, out)
	}
	q := state.Question{ID: "1a2b3c4d", Project: "p", Agent: "agent-1", Kind: state.QuestionDecision, Text: "Paginate?", Status: state.QuestionEscalated, CreatedAt: time.Now()}
	if err := d.srv.store.AddQuestion(ctx, q); err != nil {
		t.Fatal(err)
	}
	if n := d.srv.sendPushes(ctx, pushNote{kind: api.PushNeedsYou, project: "p", agent: "agent-1", title: "t", answer: questionAnswer(q)}); n != 1 {
		t.Fatalf("sendPushes = %d", n)
	}
	m := expo.take()[0]
	if m.CategoryID != pushCategoryQuestion || m.Data["phone"] != id || m.Data["question"] != q.ID {
		t.Fatalf("the push = %+v", m)
	}

	path := "/api/v1/projects/p/questions/" + m.Data["question"] + "/answer"
	if code, out := do("POST", path, `{"answer":"Yes, 20 a page"}`); code != http.StatusOK {
		t.Fatalf("answering = %d %s", code, out)
	}
	code, out := do("POST", path, `{"answer":"No"}`)
	var e api.Error
	if code != http.StatusConflict || json.Unmarshal([]byte(out), &e) != nil || e.Code != api.ErrorSettled {
		t.Errorf("answering again = %d %s, want 409 %q", code, out, api.ErrorSettled)
	}
	if got, _ := d.srv.store.Question(ctx, q.ID); got.Answer != "Yes, 20 a page" {
		t.Errorf("the answer = %q, want the first", got.Answer)
	}

	// A phone without "answer" gets the notification without buttons.
	if _, err := d.client.UpdateLANPhone(ctx, id, api.UpdateLANPhoneRequest{Scopes: []string{state.PhoneScopeRead}}); err != nil {
		t.Fatal(err)
	}
	q2 := q
	q2.ID = "5e6f7a8b"
	if n := d.srv.sendPushes(ctx, pushNote{kind: api.PushNeedsYou, project: "p", agent: "agent-1", title: "t", answer: questionAnswer(q2)}); n != 1 {
		t.Fatalf("sendPushes = %d", n)
	}
	if m := expo.take()[0]; m.CategoryID != "" || m.Data["question"] != "" {
		t.Errorf("to a phone that only reads = %+v", m)
	}
}
