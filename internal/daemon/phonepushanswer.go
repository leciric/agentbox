package daemon

import (
	"maps"

	"agentbox/internal/api"
	"agentbox/internal/push"
	"agentbox/internal/state"
)

// Answering from the notification itself (mobile/src/features/notifications/
// answer.ts): a push about a question or a permission request names a
// notification category the app registered, whose buttons answer it without
// opening the app, and carries what the answer needs. The app sends it on the
// API a phone already answers on, with its own token, so nothing new is
// reachable from a phone:
//
//   - a question: a Reply button that takes text, sent to
//     POST /v1/projects/{project}/questions/{id}/answer ("answer" scope).
//     AgentBox's questions are free-form: they have no choices to offer as
//     buttons. A credential or connector request is answered from its card
//     in the app, never with text, so it gets no button.
//   - an agent's permission request: Allow and Deny, its allow_once and
//     reject_once options, sent to
//     POST /v1/agents/{project}/{agent}/chat/permissions/{item} ("answer" or
//     "chat"). One without both, or a plan's approval, which also chooses the
//     mode it runs on, gets none.
//
// Only a phone whose scopes allow the answer gets the buttons; others get the
// notification as it was. One answered already, here or on the computer,
// answers 409 api.ErrorSettled (state.ErrSettled), which the app shows as
// answered already: answering twice changes nothing.

// The categories the app registers (answer.ts), with their buttons' IDs.
const (
	pushCategoryQuestion   = "agentbox-question"
	pushCategoryPermission = "agentbox-permission"
)

// pushAnswer is how a push's notification can be answered: its category and
// what the app needs to send the answer.
type pushAnswer struct {
	category string
	data     map[string]string
	// scopes are the phone scopes, any of which allows the answer.
	scopes []string
}

// allows says phone p may send the answer.
func (a *pushAnswer) allows(p state.Phone) bool {
	for _, sc := range a.scopes {
		if p.Can(sc) {
			return true
		}
	}
	return false
}

// questionAnswer is how a question's push is answered: with text, unless it
// asks for a credential or a connector.
func questionAnswer(q state.Question) *pushAnswer {
	if q.Credential() || !q.Waiting() {
		return nil
	}
	return &pushAnswer{
		category: pushCategoryQuestion,
		data:     map[string]string{"answer": "question", "question": q.ID},
		scopes:   []string{state.PhoneScopeAnswer},
	}
}

// permissionAnswer is how a permission request's push is answered: Allow and
// Deny, when it has a one-off option of each.
func permissionAnswer(p api.ChatAgentPermission) *pushAnswer {
	if p.Permission.Outcome != "" || p.Permission.PlanApprove != "" {
		return nil
	}
	var allow, deny string
	for _, o := range p.Permission.Options {
		switch {
		case o.Kind == "allow_once" && allow == "":
			allow = o.ID
		case o.Kind == "reject_once" && deny == "":
			deny = o.ID
		}
	}
	if allow == "" || deny == "" || p.Item == "" {
		return nil
	}
	return &pushAnswer{
		category: pushCategoryPermission,
		data:     map[string]string{"answer": "permission", "item": p.Item, "allow": allow, "deny": deny},
		scopes:   []string{state.PhoneScopeAnswer, state.PhoneScopeChat},
	}
}

// messageTo is n's message for one phone: with the phone's ID, which tells the
// app which of its computers it is from, to open it there or answer with that
// pairing, and with its buttons when the phone may answer it.
func (n pushNote) messageTo(p state.PhonePush) push.Message {
	m := n.message(p.Token)
	m.Data["phone"] = p.Phone.ID
	if n.answer == nil || !n.answer.allows(p.Phone) {
		return m
	}
	m.CategoryID = n.answer.category
	maps.Copy(m.Data, n.answer.data)
	return m
}
