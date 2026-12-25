package daemon

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"agentbox/internal/api"
	"agentbox/internal/chat"
	"agentbox/internal/forge"
	"agentbox/internal/github"
	"agentbox/internal/state"
)

// Questions are the chain the user asked for: an agent that can't decide
// something asks its project's chat; the lead answers if it can, and passes it
// to the user when it can't. The agent waits, so every question ends with an
// answer or a cancellation.

var errNotAnAgent = errors.New("that is the project's chat, not one of its agents")

// askTimeout bounds how long an agent waits. Long, because a question may sit
// until somebody reads it, but not forever: an unanswered question would hold
// the agent's turn open indefinitely.
const askTimeout = 2 * time.Hour

// waiters wakes the agents whose questions were answered.
type waiters struct {
	mu sync.Mutex
	by map[string]chan state.Question
}

func newWaiters() *waiters { return &waiters{by: map[string]chan state.Question{}} }

func (w *waiters) add(id string) chan state.Question {
	w.mu.Lock()
	defer w.mu.Unlock()
	ch := make(chan state.Question, 1)
	w.by[id] = ch
	return ch
}

func (w *waiters) remove(id string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.by, id)
}

// resolve hands q to whoever waits on it, and reports whether anybody did.
func (w *waiters) resolve(q state.Question) bool {
	w.mu.Lock()
	ch := w.by[q.ID]
	delete(w.by, q.ID)
	w.mu.Unlock()
	if ch != nil {
		ch <- q
	}
	return ch != nil
}

// ask is the in-agent route: an agent asks its project's chat something and
// waits for the answer.
func (s *Server) ask(instance string) func(http.ResponseWriter, *http.Request) error {
	return func(w http.ResponseWriter, r *http.Request) error {
		a, err := s.store.AgentByInstance(r.Context(), instance)
		if err != nil {
			return err
		}
		var req api.AskRequest
		if err := readJSON(r, &req); err != nil {
			return err
		}
		if req.Question == "" {
			return errors.New("no question: say what you need decided")
		}
		answered, err := s.askAndWait(r.Context(), a, req.Question, req.Context)
		if err != nil {
			return err
		}
		return writeJSON(w, http.StatusOK, toAPIQuestion(answered))
	}
}

// askAndWait puts an agent's question to its project's chat and waits for the
// answer, as the in-agent route does.
//
// An agent that stops waiting has moved past its question: its ask was
// stopped with its turn or its machine, or timed out in its tool's shell,
// and whatever the lead or the user then says reaches it as a message. Left
// waiting, the question would mark its session as needing the user for good
// (sessionstatus.go), so it is closed there and then, unless the daemon is
// the one stopping: a question then waits for the next one, whose answer is
// told to the agent (answerQuestion).
func (s *Server) askAndWait(ctx context.Context, a state.Agent, question, about string) (state.Question, error) {
	if u := a.Untrusted; u != nil {
		about = strings.TrimSpace(untrustedLabel(*u) + " " + about)
	}
	q := state.Question{
		ID: newID(), Project: a.Project, Agent: a.Name,
		Text: question, Context: about,
		Status: state.QuestionPending, CreatedAt: time.Now(),
	}
	// Waiting before the question is stored, where it can be answered: an
	// answer that came in between would find nobody to give it to, and the
	// agent would wait out askTimeout for one it had already been sent.
	ch := s.waiting.add(q.ID)
	defer s.waiting.remove(q.ID)
	if err := s.store.AddQuestion(ctx, q); err != nil {
		return q, err
	}
	defer s.chat.Waits(a, api.PartQuestion)()
	s.captureEvent(ctx, a.Project, a.Name, "question_asked", map[string]any{
		"questionId": q.ID, "question": q.Text, "context": q.Context,
	}, "")
	s.events.publish(api.EventQuestion, toAPIQuestion(q))
	s.record(ctx, questionEvent(q, a.Title, api.AgentAsked, q.CreatedAt))
	s.logf("%s asks its project's chat: %s", a.Ref(), question)
	s.wakeSessionOf(ctx, a, "asks something")
	// Put it in front of the lead, and wake it: an agent waits on an answer,
	// so a question always starts a turn whatever finishNotices says.
	s.tellLeadAbout(ctx, a, questionNotice(q), chat.NoticeOptions{Act: true}, peerEvent{Status: state.RemoteAsking, Summary: q.Text, Question: q.ID})

	select {
	case answered := <-ch:
		if answered.Status == state.QuestionCancelled {
			return answered, fmt.Errorf("the question was closed without an answer (%s): decide it yourself, and say what you chose", answered.Answer)
		}
		return answered, nil
	case <-ctx.Done():
		if s.runCtx == nil || s.runCtx.Err() == nil {
			// Answered in the moment it stopped waiting, it stays answered.
			if _, err := s.closeQuestion(context.WithoutCancel(ctx), q.ID, questionAbandoned); err != nil {
				s.logf("closing %s's question %s nobody waits on: %v", a.Ref(), q.ID, err)
			}
		}
		return q, ctx.Err()
	case <-time.After(askTimeout):
		_ = s.store.CancelQuestions(context.WithoutCancel(ctx), a.Project, a.Name)
		// The app drops it from the questions waiting on the user.
		q.Status = state.QuestionCancelled
		s.events.publish(api.EventQuestion, toAPIQuestion(q))
		return q, fmt.Errorf("nobody answered within %s: decide it yourself, and say what you chose", askTimeout)
	}
}

// Why a question was closed without an answer, as its answer says.
const (
	questionAbandoned      = "the agent stopped waiting for an answer"
	questionResolvedInChat = "resolved in chat"
)

// closeQuestion closes a question still waiting without an answer, with why,
// wakes the agent if it still waits, and tells the app. A question already
// settled is left as it is, and returned with an error.
func (s *Server) closeQuestion(ctx context.Context, id, why string) (state.Question, error) {
	q, err := s.store.CancelQuestion(ctx, id, why)
	if err != nil {
		return q, err
	}
	s.captureEvent(ctx, q.Project, q.Agent, "question_closed", map[string]any{
		"questionId": q.ID, "question": q.Text, "why": why,
	}, "")
	s.closeAnchoredSoon(q.Project)
	s.waiting.resolve(q)
	s.events.publish(api.EventQuestion, toAPIQuestion(q))
	return q, nil
}

// askForTest runs the same path as the in-agent route, without HTTP.
func (s *Server) askForTest(ctx context.Context, a state.Agent, question, about string) (api.Question, error) {
	q, err := s.askAndWait(ctx, a, question, about)
	if err != nil {
		return api.Question{}, err
	}
	return toAPIQuestion(q), nil
}

func questionNotice(q state.Question) string {
	notice := fmt.Sprintf("%s asks: %s", q.Agent, q.Text)
	if q.Context != "" {
		notice += "\n\nWhat it was doing: " + q.Context
	}
	return notice + fmt.Sprintf("\n\nquestions answer (id %s), or escalate if it is genuinely the user's call.", q.ID)
}

// answerQuestion records an answer and hands it to the waiting agent.
func (s *Server) answerQuestion(ctx context.Context, id, answer, by string) (state.Question, error) {
	var q state.Question
	var err error
	if who := shareAuthor(ctx); who != nil && by == "user" {
		q, err = s.store.AnswerQuestionAs(ctx, id, answer, by, who.ID, who.Name)
	} else {
		q, err = s.store.AnswerQuestion(ctx, id, answer, by)
	}
	if err != nil {
		return q, err
	}
	s.captureEvent(ctx, q.Project, q.Agent, "question_answered", map[string]any{
		"questionId": q.ID, "question": q.Text, "answer": q.Answer, "answeredBy": q.AnsweredBy,
	}, "")
	s.closeAnchoredSoon(q.Project)
	if !s.waiting.resolve(q) && !q.Credential() {
		s.tellAnswer(ctx, q)
	}
	s.events.publish(api.EventQuestion, toAPIQuestion(q))
	s.record(ctx, questionEvent(q, s.titleOf(ctx, q.Project, q.Agent), api.AgentAnswered, q.AnsweredAt))
	return q, nil
}

// titleOf is what an agent is called now, for an event about it that doesn't
// have the agent in hand. An agent that has gone away has no title left.
func (s *Server) titleOf(ctx context.Context, project, agent string) string {
	a, err := s.store.Agent(ctx, project, agent)
	if err != nil {
		return ""
	}
	return a.Title
}

// leadQuestions lists what the lead still has to deal with.
func (s *Server) leadQuestions(w http.ResponseWriter, r *http.Request) error {
	questions, err := s.store.Questions(r.Context(), r.PathValue("project"), r.URL.Query().Get("all") == "")
	if err != nil {
		return err
	}
	out := make([]api.Question, 0, len(questions))
	for _, q := range questions {
		out = append(out, toAPIQuestion(q))
	}
	return writeJSON(w, http.StatusOK, out)
}

func (s *Server) leadAnswerQuestion(w http.ResponseWriter, r *http.Request) error {
	var req api.AnswerQuestionRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	if req.Answer == "" {
		return errors.New("no answer: say what the agent should do")
	}
	q, err := s.store.Question(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	if q.Project != r.PathValue("project") {
		return fmt.Errorf("question %s: %w", q.ID, state.ErrNotFound)
	}
	if q.Credential() {
		if s.leadManaged(r.Context(), q) {
			return fmt.Errorf("$%s is managed by you, but never answered with text: refresh it if needed, then call questions fulfil (id %s), "+
				"which gives %s the stored value by name", q.SecretName, q.ID, q.Agent)
		}
		return errOnlyTheUser(q)
	}
	answered, err := s.answerQuestion(r.Context(), q.ID, req.Answer, "lead")
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, toAPIQuestion(answered))
}

// leadEscalateQuestion passes a question the lead can't answer to the user.
func (s *Server) leadEscalateQuestion(w http.ResponseWriter, r *http.Request) error {
	var req api.EscalateQuestionRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	q, err := s.store.Question(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	if q.Project != r.PathValue("project") {
		return fmt.Errorf("question %s: %w", q.ID, state.ErrNotFound)
	}
	if q.Credential() {
		return errOnlyTheUser(q)
	}
	escalated, err := s.store.EscalateQuestion(r.Context(), q.ID, req.Why)
	if err != nil {
		return err
	}
	s.captureEvent(r.Context(), escalated.Project, escalated.Agent, "question_escalated", map[string]any{
		"question": escalated.Text, "why": escalated.Escalation,
	}, "")
	s.events.publish(api.EventQuestion, toAPIQuestion(escalated))
	s.notifyQuestion(r.Context(), escalated, s.titleOf(r.Context(), escalated.Project, escalated.Agent))
	s.logf("%s/%s's question went to the user: %s", q.Project, q.Agent, req.Why)
	return writeJSON(w, http.StatusOK, toAPIQuestion(escalated))
}

// projectQuestions is the user's view: what is waiting for them.
func (s *Server) projectQuestions(w http.ResponseWriter, r *http.Request) error {
	return s.leadQuestions(w, r)
}

// answerAsUser answers a question the lead escalated.
func (s *Server) answerAsUser(w http.ResponseWriter, r *http.Request) error {
	var req api.AnswerQuestionRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	if req.Answer == "" {
		return errors.New("no answer: say what the agent should do")
	}
	q, err := s.store.Question(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	if q.Project != r.PathValue("project") {
		return fmt.Errorf("question %s: %w", q.ID, state.ErrNotFound)
	}
	// A credential request is answered with the credential, which a written
	// answer can't carry: it would be told to the agent as text.
	if q.Credential() {
		return fmt.Errorf("%s asks for %s: answer it from its card in the app", q.Ref(), credentialWanted(q))
	}
	answered, err := s.answerQuestion(r.Context(), q.ID, req.Answer, "user")
	if err != nil {
		return err
	}
	s.countFeature(api.FeatureQuestionAnswer)
	if who := shareAuthor(r.Context()); who != nil {
		// A paired AgentBox answered from its side: the lead that heard the
		// question would answer it again (sharenotices.go).
		s.tellAnswered(r.Context(), answered, who)
	}
	return writeJSON(w, http.StatusOK, toAPIQuestion(answered))
}

// dismissQuestion answers POST /v1/projects/{project}/questions/{id}/dismiss:
// the user closes a question that waits on them, without an answer, because
// it was settled in the chat some other way (the lead told the agent instead
// of answering it, or the agent went on). An agent still waiting is told it
// was closed, and decides for itself.
func (s *Server) dismissQuestion(w http.ResponseWriter, r *http.Request) error {
	q, err := s.store.Question(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	if q.Project != r.PathValue("project") {
		return fmt.Errorf("question %s: %w", q.ID, state.ErrNotFound)
	}
	if q.Credential() {
		return fmt.Errorf("%s asks for %s: cancel it from its card in the app", q.Ref(), credentialWanted(q))
	}
	closed, err := s.closeQuestion(r.Context(), q.ID, questionResolvedInChat)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, toAPIQuestion(closed))
}

// errOnlyTheUser refuses the lead a credential request: the user answers it,
// in the app, so that the value never passes through a chat (D95).
func errOnlyTheUser(q state.Question) error {
	if q.Kind == state.QuestionConnector {
		return fmt.Errorf("%s asked the user to connect %s, which only the user can do, in the app", q.Ref(), q.Connector)
	}
	return fmt.Errorf("%s asked the user for %s, which only the user can answer, in the app: don't ask for the value in chat", q.Ref(), credentialWanted(q))
}

func toAPIQuestion(q state.Question) api.Question {
	out := api.Question{
		ID: q.ID, Project: q.Project, Agent: q.Agent, Ref: q.Ref(),
		Kind: q.Kind, SecretName: q.SecretName, Connector: q.Connector, ConnectorURL: q.ConnectorURL, Ports: q.Ports, Question: q.Text, Context: q.Context, Status: q.Status,
		Answer: q.Answer, AnsweredBy: q.AnsweredBy, Escalation: q.Escalation,
		CreatedAt: q.CreatedAt,
	}
	if !q.AnsweredAt.IsZero() {
		out.AnsweredAt = &q.AnsweredAt
	}
	if q.AuthorID != "" {
		out.Author = &api.Person{ID: q.AuthorID, Name: q.AuthorName}
	}
	return out
}

// tellLead puts something in front of a project's chat: of the session most
// recently active, since it is about no agent a session made (tellOwner is
// for one that is). With act it starts a turn too, so the lead reacts on its
// own; without, the notice waits in the conversation and the lead reads it
// the next time the user writes — the history still shows what happened, and
// nothing is spent on it.
//
// Autonomy governs what the lead then *does* about a notice it acts on — act,
// or propose and wait — not whether it notices at all: the lead's own brief
// tells it to read and decide either way.
// The prose is hidden from the app throughout: it is written for the lead's
// benefit, and the user reads the same thing as the agent's thread in the
// project chat's rail (see agentevents.go).
func (s *Server) tellLead(ctx context.Context, project, notice string, act bool) {
	s.tellLeadOf(ctx, project, notice, chat.NoticeOptions{Act: act})
}

// tellLeadOf is tellLead with the notice's options: Finished, say, for the
// app to show what the agents finished with. It is always hidden.
func (s *Server) tellLeadOf(ctx context.Context, project, notice string, opts chat.NoticeOptions) {
	s.tellSessionOf(ctx, project, "", notice, opts)
}

// tellSessionOf is tellLeadOf for one session of the project's chat: the one
// that made the agent a notice is about (tellOwnerOf). One deleted, or ""
// for none, is the session most recently active (leadOf). A project with no
// session at all opens one for a notice that starts a turn, titled after it;
// one that would only wait has nobody to read it.
//
// The Home chat's notices go the same way: to the session that caused them,
// else the one most recently active.
func (s *Server) tellSessionOf(ctx context.Context, project, session, notice string, opts chat.NoticeOptions) {
	if err := s.chatProject(ctx, project); err != nil {
		return
	}
	lead, err := s.leadOf(ctx, project, session, eventTopic(notice), opts.Act)
	if err != nil {
		if !errors.Is(err, state.ErrNotFound) {
			s.logf("telling %s's chat: %v", project, err)
		}
		return
	}
	if opts.Act {
		// The notice is about to start a turn, so this is a moment a full
		// session can be replaced (D73). The notice then waits for that, and
		// lands in the fresh session.
		s.rolloverIfNeeded(ctx, lead)
	}
	opts.Hidden = true
	if err := s.chat.Notice(lead, notice, opts); err != nil {
		s.logf("telling %s's chat: %v", project, err)
	}
}

// finishStartsTurn reports whether this agent's finish notice is worth a turn
// of the lead's, which is the setting's whole point: every finish costs a full
// turn even when there is nothing to decide, so a project can ask for the
// notice to be recorded and nothing more. A project that has gone missing
// keeps the default, which is to tell the chat.
func (s *Server) finishStartsTurn(ctx context.Context, a state.Agent) bool {
	p, err := s.store.Project(ctx, a.Project)
	if err != nil {
		return true
	}
	return resolveFinishStartsTurn(p.FinishNotices, a.FinishNotice)
}

// resolveFinishStartsTurn is finishStartsTurn's table. FinishNoticesOff never
// starts a turn and FinishNoticesChat always does, whatever the agent that
// finished chose or didn't: those two decide it for every agent of the
// project. FinishNoticesLead leaves it to that agent's own FinishNotice,
// defaulting to true — the same as FinishNoticesChat — so an agent that chose
// nothing, or was made before this existed, still wakes the lead. Anything
// unrecognised is treated like FinishNoticesChat, the setting's own default.
func resolveFinishStartsTurn(projectFinishNotices, agentFinishNotice string) bool {
	switch projectFinishNotices {
	case state.FinishNoticesOff:
		return false
	case state.FinishNoticesLead:
		return agentFinishNotice != state.FinishNoticesOff
	default:
		return true
	}
}

// finishedTask reports whether a turn's end means the agent is genuinely done
// with what it was asked, rather than merely pausing for breath: cancelled,
// failed, and a turn cut short by a limit or a refusal (see stopNotes in
// package chat) all need a nudge to continue, not a reaction from the lead.
// markToldWaiting records whether a's chat knows it waits on background work,
// and reports whether that changed.
func (s *Server) markToldWaiting(a state.Agent, told bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.toldWaiting[a.Ref()] == told {
		return false
	}
	if told {
		s.toldWaiting[a.Ref()] = true
	} else {
		delete(s.toldWaiting, a.Ref())
	}
	return true
}

// backgroundNotice tells the lead that an agent ended its turn with work still
// running in the background, so it isn't finished.
func backgroundNotice(a state.Agent, background []string) string {
	return fmt.Sprintf("[AgentBox: %s (%s) ended its turn but isn't finished: it is waiting on background work it left running (%s)."+
		" It carries on by itself when that ends, and you will hear when it finishes. Nothing to do now.]",
		a.Name, titleOrNone(a.Title), strings.Join(background, "; "))
}

// noticeAgentFinished judges how an agent's turn left it (outcome.go),
// records that, and tells the project's chat what it needs to hear: that the
// agent finished, asks a question, waits on work, or stopped on an error. A
// turn that ended any other way is left alone, so the lead isn't woken every
// time an agent stops to breathe. A finish quotes what the agent said last,
// which its brief asks it to make a summary of the work: read_agent is still
// there, but for the detail the lead may not need at all, rather than as the
// only way to learn what happened.
func (s *Server) noticeAgentFinished(ctx context.Context, a state.Agent, end chat.TurnEnd) {
	if a.IsLead() {
		return
	}
	// An agent whose create is still running has nothing to report yet: a
	// turn that failed because its machine was coming up is not a finish.
	if cur, err := s.store.Agent(ctx, a.Project, a.Name); err == nil && cur.Status == state.AgentCreating {
		return
	}
	defer s.freeAfterTurn(ctx, a)
	v, note := judgeTurn(end)
	if v == verdictEnded && end.LastMessage == "" {
		// Read only when the words are what decides: the conversation is
		// loaded to read them.
		if end.LastMessage = s.chat.LastMessage(a); end.LastMessage != "" {
			v, note = judgeTurn(end)
		}
	}
	switch v {
	case verdictWorking:
		return
	case verdictCancelled:
		// Stopped from its chat: whoever stopped it knows.
		s.markToldWaiting(a, false)
		if !s.stopExpected(a.Ref()) {
			// A stop, pause, retire or destroy cancels it too, and the agent
			// keeps what its last turn left: done, with its pull request.
			s.setOutcome(a, api.AgentOutcomeIdle, "")
		}
		return
	case verdictPaused:
		// Not a finish: leadWaits stays as it was, so the finish that follows
		// the resume reaches a lead that waits on it.
		s.pauseForLimit(ctx, a, end)
		return
	case verdictFailed:
		s.markToldWaiting(a, false)
		if s.stopExpected(a.Ref()) {
			// Its machine went down under it because somebody stopped,
			// paused, retired or destroyed it (expectStop): not a failure,
			// and the agent keeps the outcome of its last real turn.
			s.logf("%s: its turn ended as it was stopped on purpose: %s", a.Ref(), headWords(note, 200))
			return
		}
		s.setOutcome(a, api.AgentOutcomeFailed, note)
		s.pushFailed(a, note)
		if end.Lost {
			return // agentLost says so, with the exit status
		}
		s.record(ctx, api.AgentEvent{
			Project: a.Project, Agent: a.Name, Ref: a.Ref(), Title: a.Title,
			Kind: api.AgentFailed, Outcome: api.AgentOutcomeFailed, Summary: headWords(note, 200), At: time.Now(),
		})
		// Failing is how far a group's agent got: it is compared as it is.
		if group := s.groupMemberFinished(ctx, a); group != "" {
			defer s.groupMoved(ctx, group)
		}
		// It wakes the lead when the lead waits on this agent, and stays
		// still waiting for the finish. A turn somebody drove by hand is
		// theirs to see, and the lead reads it when it next looks.
		failed := peerEvent{Status: state.RemoteFailed, Summary: note}
		switch {
		case s.isPeerAgent(ctx, a):
			s.tellLeadAbout(ctx, a, failedNotice(a, headWords(note, 300)), chat.NoticeOptions{Act: s.leadIsWaiting(a)}, failed)
		case s.leadIsWaiting(a):
			s.stallTell(ctx, a, failedNotice(a, headWords(note, 300)))
			s.tellAsker(ctx, a, failed)
		default:
			s.tellOwner(ctx, a, failedNotice(a, headWords(note, 300)), false)
			s.tellAsker(ctx, a, failed)
		}
		return
	case verdictBackground:
		// It ended its turn on work it left running — a CI run it watches, a
		// monitor — and the session wakes when that ends: that turn is the
		// finish. The lead hears now that it is waiting, and still waits:
		// leadWaits stays set, so the finish that follows is news it acts on.
		// Once: a monitor wakes the session at every line it prints, and
		// each of those turns ends waiting too. Its goal is checked, though
		// not sent back (goalWhileWaiting); one it says is blocked is the
		// agent asking instead.
		blocked, met := s.goalWhileWaiting(ctx, a, end)
		if blocked {
			return
		}
		// Its goal met is its work done, whatever it still waits on: it is
		// recorded as a finish, to review, rather than left for a turn that
		// may never end otherwise.
		if met && s.lateFinish(ctx, a, lateGoalMet, false) {
			return
		}
		s.setOutcome(a, "", "")
		if s.markToldWaiting(a, true) {
			s.tellLeadAbout(ctx, a, backgroundNotice(a, end.Background), chat.NoticeOptions{}, peerEvent{Status: state.RemoteWorking})
		}
		return
	}
	s.markToldWaiting(a, false)
	// A goal the daemon drives sends the agent back while its checks fail,
	// or stops it blocked, rather than reporting a finish (goals.go).
	if s.goalAfterTurn(ctx, a, end) {
		return
	}
	closing := closingWords(end.LastMessage)
	pr := s.prFor(ctx, a)
	changes := s.finishChanges(ctx, a, prBase(pr)...)
	if v == verdictUnsure {
		v = verdictEnded
		if !shows(changes, pr) {
			v = s.askTurnModel(ctx, a, closing)
		}
	}
	if v == verdictPromise {
		if s.nudge(a) {
			// Told to wait inside a turn, which starts one: still working.
			s.setOutcome(a, "", "")
			if err := s.chat.Notice(a, promiseNudge(a, end.Open), chat.NoticeOptions{Act: true}); err != nil {
				s.logf("telling %s to wait on its work: %v", a.Ref(), err)
			} else {
				return
			}
		}
		s.setOutcome(a, api.AgentOutcomeIdle, "Says it waits on work, and nothing will wake it")
		s.tellLeadAbout(ctx, a, unwokenNotice(a), chat.NoticeOptions{Act: s.leadWasWaiting(a)}, peerEvent{Status: state.RemoteDone})
		return
	}
	s.clearNudge(a)
	if v == verdictAsking && !shows(changes, pr) {
		// A question with nothing to show is the agent waiting on an answer.
		// One asked after a pull request is a finish that offers more, and
		// the finish notice quotes it.
		q := question(closing)
		s.setOutcome(a, api.AgentOutcomeAsking, q)
		s.record(ctx, api.AgentEvent{
			Project: a.Project, Agent: a.Name, Ref: a.Ref(), Title: a.Title,
			Kind: api.AgentAsking, Outcome: api.AgentOutcomeAsking, Summary: q, At: time.Now(),
		})
		// Only the lead's own request wakes it: a question asked in a chat
		// somebody drives by hand is theirs to see.
		// It still waits for the finish that follows the answer.
		s.tellLeadAbout(ctx, a, askingNotice(a, q), chat.NoticeOptions{Act: s.leadIsWaiting(a)}, peerEvent{Status: state.RemoteAsking, Summary: q})
		return
	}
	s.recordFinish(ctx, a, finishedEvent(a, changes, pr, end.LastMessage, time.Now()))
}

// recordFinish records ev, a's finish, and takes it on from there: the
// review's headline, the chat's notice, the review of the work. A turn's end
// comes here (noticeAgentFinished), and so does a finish recorded after it,
// once the agent has work to review that its turn's end didn't (lateFinish).
func (s *Server) recordFinish(ctx context.Context, a state.Agent, ev api.AgentEvent) {
	changes, pr := api.AgentChanges{}, ev.PR
	if ev.Changes != nil {
		changes = *ev.Changes
	}
	// An agent that finished has often just pushed: the watch looks now, and
	// the Pull requests tab re-reads GitHub rather than waiting out its cache.
	s.prWatch.poke(a.Project)
	s.pullsMoved(a.Project)
	files, err := flaggedFilesOf(a, pr)
	ev.Flagged, ev.FlaggedUnread = files, err != nil
	ev.Untrusted = a.Untrusted
	ev.Outcome = api.AgentOutcomeIdle
	if shows(changes, pr) {
		ev.Outcome = api.AgentOutcomeDone
	}
	s.setOutcome(a, ev.Outcome, "")
	ev = s.record(ctx, ev)
	s.captureAgentFinished(ctx, a, changes, pr, ev.Summary)
	// The review's title and description, made once (reviewheadline.go).
	s.headlineAtFinish(a, ev)
	if pr != nil {
		s.setupStep(ctx, setupFirstPR)
	}
	// Whether the lead reacts to this now is the project's to say, or the
	// agent's when the project leaves it to whichever agent finished — and
	// only ever for work the lead asked for (D87). A turn somebody drove from
	// the agent's own chat is theirs: it is recorded all the same, and waking
	// the lead to read it would cost a turn of its whole context for nothing.
	// Taking what the chat waited on and starting this finish's generation
	// happen in one hold (acceptFinish): a review of an older finish handing
	// its wait on (lose) sees either the wait still there or this finish.
	gen, waiting := s.acceptFinishWaiting(a.Ref())
	// One of a group's agents waits for the rest: the lead hears once, as
	// the last one finishes (groupMaybeDone), rather than at each.
	group := s.groupMemberFinished(ctx, a)
	if group != "" {
		s.tellFinish(ctx, a, ev, waiting, group, nil, nil)
		return
	}
	// Work it asked for is reviewed before the chat hears of it, and may go
	// back to the agent first (finishreview.go).
	s.finishWithReview(ctx, a, ev, waiting, gen)
}

// nudge claims the one reminder an agent gets to wait on its work inside a
// turn, and reports whether it was still there to claim. It comes back once
// the agent's turn ends any other way, or the lead asks for more.
func (s *Server) nudge(a state.Agent) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.nudged[a.Ref()] {
		return false
	}
	s.nudged[a.Ref()] = true
	return true
}

func (s *Server) clearNudge(a state.Agent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.nudged, a.Ref())
}

// leadAsked records that a project's chat asked an agent for something — its
// first task, or a message since — so the agent's next finish is news the
// chat is waiting for (D87). It lives in memory only: a daemon that stops
// ends every running turn, and the chat asks again.
func (s *Server) leadAsked(a state.Agent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.leadWaits[a.Ref()] = true
	delete(s.nudged, a.Ref())
	delete(s.adversarialSent, a.Ref())
}

// isToldWaiting reports whether a's chat was told it waits on background
// work, and hasn't ended a turn otherwise since (markToldWaiting).
func (s *Server) isToldWaiting(a state.Agent) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.toldWaiting[a.Ref()]
}

// leadWasWaiting reports whether the chat was waiting on the agent, and stops
// it waiting: one finish answers one request.
func (s *Server) leadWasWaiting(a state.Agent) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	waiting := s.leadWaits[a.Ref()]
	delete(s.leadWaits, a.Ref())
	return waiting
}

// leadIsWaiting is leadWasWaiting that leaves the chat waiting.
func (s *Server) leadIsWaiting(a state.Agent) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.leadWaits[a.Ref()]
}

// prFor looks up the agent's pull request, if it has one. It answers
// quietly with nothing when GitHub isn't configured or the lookup fails: a
// finish notice shouldn't fail over it.
func (s *Server) prFor(ctx context.Context, a state.Agent) *api.PullRequest {
	if a.Branch == "" {
		return nil
	}
	if onPool(a) {
		// Its commits live in its runner pod and on GitHub: its branch here
		// stays at its base until the pushed one is fetched, and a branch
		// that hasn't moved has no commit of its own to find a pull request by.
		if err := s.manager(nil).FetchPoolBranch(ctx, a); err != nil {
			s.logf("%s: fetching its branch from GitHub: %v", a.Ref(), err)
		}
	}
	p, err := s.store.Project(ctx, a.Project)
	if err != nil {
		return nil
	}
	client, repo, err := s.forgeForAgent(ctx, p, a.GitHubAccount)
	if err != nil {
		return nil
	}
	// Read fresh rather than from the pull request cache: an agent that has
	// just finished may have opened its pull request seconds ago, and the
	// cache remembers "this agent has none" for longer than that. It is
	// found by the agent's commits, whatever branch they were pushed to.
	// Each of its branches, should it have opened a follow-up from another.
	var best *api.PullRequest
	branches, _ := agentBranches(a, nil) // what it could read; nil stays the safe answer
	for _, branch := range branches {
		h := agentHeadOf(p.Root, a, branch, nil)
		if h.tip == "" {
			continue
		}
		l := lookUp(ctx, client, repo, h)
		for i := range l.prs {
			if h.claims(l.prs[i]) {
				if laterPR(&l.prs[i], best) {
					best = &l.prs[i]
				}
				break
			}
		}
	}
	if best == nil {
		best = prFromBranches(ctx, client, repo, a, branches)
	}
	if best == nil {
		return nil
	}
	return &api.PullRequest{Number: best.Number, Title: best.Title, State: best.State, URL: best.URL, Draft: best.Draft}
}

// agentFinished is what package chat calls when an agent's turn ends. The
// time it allows covers the cheap model's look at a turn the rules can't
// place (askTurnModel).
func (s *Server) agentFinished(a state.Agent, end chat.TurnEnd) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.runCtx), 30*time.Second+turnCheckTimeout)
	defer cancel()
	s.noticeAgentFinished(ctx, a, end)
	// A turn's end may make room in the queue, and may have changed files
	// another agent changed too.
	s.kickQueue()
	s.overlapScan(ctx, a.Project)
}

// tellAnswer sends an answer nobody waits on to the agent that asked, as a
// message: its `agentbox ask` ended without it, because the agent was
// stopped while it waited, or the daemon restarted. A stopped agent is
// started for it, as for any message (wake.go).
func (s *Server) tellAnswer(ctx context.Context, q state.Question) {
	a, err := s.store.Agent(ctx, q.Project, q.Agent)
	if err != nil {
		return // gone: nobody left to tell
	}
	from := "your project's chat"
	if q.AnsweredBy == "user" {
		from = "the user"
	}
	text := fmt.Sprintf("[AgentBox: you asked %q and stopped waiting before the answer came. The answer, from %s:]\n\n%s",
		q.Text, from, q.Answer)
	if _, err := s.tellUnlessRetired(context.WithoutCancel(ctx), a, text); err != nil {
		s.logf("%s: telling it the answer to its question: %v", a.Ref(), err)
	}
}

// prOpenedBefore is how much earlier than its agent a pull request from the
// agent's branch may say it was opened and still be the agent's: the two
// clocks, GitHub's and this machine's, needn't agree.
const prOpenedBefore = 5 * time.Minute

// prFromBranches is prFor's last resort: the pull request GitHub has from one
// of a's branches by name, when none was found by its commits — a pool
// agent's branch that couldn't be fetched back here, or that came back
// somewhere this machine's git doesn't count as the agent's own. Its
// branch is its own (agentbox/<slug>), so a pull request from it opened
// since the agent was made is its; an older one is from a branch of that
// name before it, reused.
func prFromBranches(ctx context.Context, client forge.Forge, repo github.Repo, a state.Agent, branches []string) *api.PullRequest {
	finder, ok := client.(interface {
		PullRequestsFrom(ctx context.Context, repo github.Repo, branch string) ([]github.PullRequest, error)
	})
	if !ok {
		return nil
	}
	var best *api.PullRequest
	for _, branch := range branches {
		if branch == "" || branch == a.BaseRef {
			continue
		}
		found, err := finder.PullRequestsFrom(ctx, repo, branch)
		if err != nil {
			continue
		}
		for i, pr := range toAPIPullRequests(found) {
			if created := found[i].CreatedAt; created != nil && !a.CreatedAt.IsZero() && created.Before(a.CreatedAt.Add(-prOpenedBefore)) {
				continue
			}
			if laterPR(&pr, best) {
				best = &pr
			}
		}
	}
	return best
}
