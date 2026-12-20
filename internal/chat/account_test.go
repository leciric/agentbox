package chat

import (
	"slices"
	"strings"
	"testing"

	"agentbox/internal/acp"
	"agentbox/internal/api"
)

// limitErr is Claude Code's usage limit, as the adapter fails a turn with it.
var limitErr = &acp.Error{Code: acp.CodeInternalError, Message: "Internal error: You've hit your session limit · resets 3pm"}

func (f *fakeTool) setTurnErr(err *acp.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.turnErr = err
}

// checkMoved checks that the adapter was launched on the old account and then
// on the new one, and that the second resumed the first's session.
func checkMoved(t *testing.T, f *fakeTool, th api.ChatThread) {
	t.Helper()
	if got := f.launchedOn(); !slices.Equal(got, []string{"old", "new"}) {
		t.Errorf("launched on %q, want old then new", got)
	}
	resumed := f.called(acp.MethodSessionResume)
	if len(resumed) != 1 || !strings.Contains(string(resumed[0]), `"sessionId":"session-1"`) || len(f.called(acp.MethodSessionNew)) != 1 {
		t.Errorf("resumed %s, started %d new sessions", resumed, len(f.called(acp.MethodSessionNew)))
	}
	if !slices.ContainsFunc(th.Items, func(it api.ChatItem) bool {
		return it.Kind == "notice" && strings.Contains(it.Text, `account "new"`)
	}) {
		t.Errorf("no notice names the new account: %v", kinds(th))
	}
}

// TestAnIdleChatRestartsOnItsNewAccount: the adapter reads its token only as
// it starts, so a chat moved to another account restarts on it at once,
// resuming the same session, rather than waiting for something else to.
func TestAnIdleChatRestartsOnItsNewAccount(t *testing.T) {
	t.Parallel()
	f := newFakeTool(answerHello)
	f.resume = true
	m, _ := newManager(t, openStore(t), f)
	a := testAgent
	a.ClaudeAccount = "old"
	if _, err := m.Send(a, "hi"); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, a, "the first turn", turnsEnded(1))
	a.ClaudeAccount = "new"
	if note := m.AccountChanged(a); !strings.Contains(note, "restarts on it and resumes this conversation") {
		t.Errorf("AccountChanged said %q", note)
	}
	th := waitThread(t, m, a, "the restarted session", sessionReady)
	checkMoved(t, f, th)
	// Telling it again changes nothing: it is on that account already.
	if note := m.AccountChanged(a); note != "" {
		t.Errorf("AccountChanged on the same account said %q", note)
	}
	if _, err := m.Send(a, "and now?"); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, a, "the second turn", turnsEnded(2))
	if n := len(f.launchedOn()); n != 2 {
		t.Errorf("the adapter started %d times, want 2", n)
	}
}

// TestACodexAgentRestartsOnItsNewAccount: switch_agent_account's path for a
// tool other than Claude Code, whose account is its CodexAccount.
func TestACodexAgentRestartsOnItsNewAccount(t *testing.T) {
	t.Parallel()
	f := newFakeTool(answerHello)
	f.resume = true
	m, _ := newManager(t, openStore(t), f)
	a := testAgent
	a.AI, a.CodexAccount = "codex", "old"
	if _, err := m.Send(a, "hi"); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, a, "the first turn", turnsEnded(1))
	a.CodexAccount = "new"
	if note := m.AccountChanged(a); !strings.Contains(note, `the Codex account "new"`) {
		t.Errorf("AccountChanged said %q", note)
	}
	checkMoved(t, f, waitThread(t, m, a, "the restarted session", sessionReady))
}

// TestABusyChatRestartsOnItsNewAccountBeforeItsNextTurn: a restart would end
// the running turn, so the move waits for the next one.
func TestABusyChatRestartsOnItsNewAccountBeforeItsNextTurn(t *testing.T) {
	t.Parallel()
	entered, release := make(chan struct{}), make(chan struct{})
	f := newFakeTool(func(f *fakeTool, s, text string) acp.PromptResponse {
		if text == "hi" {
			close(entered)
			<-release
		}
		return answerHello(f, s, text)
	})
	f.resume = true
	m, _ := newManager(t, openStore(t), f)
	a := testAgent
	a.ClaudeAccount = "old"
	if _, err := m.Send(a, "hi"); err != nil {
		t.Fatal(err)
	}
	<-entered
	a.ClaudeAccount = "new"
	m.AccountChanged(a)
	close(release)
	waitThread(t, m, a, "the turn to end", turnsEnded(1))
	if n := len(f.launchedOn()); n != 1 {
		t.Fatalf("the adapter started %d times while its turn ran, want 1", n)
	}
	if _, err := m.Send(a, "again"); err != nil {
		t.Fatal(err)
	}
	th := waitThread(t, m, a, "the second turn", turnsEnded(2))
	checkMoved(t, f, th)
	if last := th.Items[len(th.Items)-1]; last.Kind != "assistant" || last.Text != "Hello" {
		t.Errorf("the last item is %+v", last)
	}
}

// TestALimitedChatCarriesOnAtOnceOnItsNewAccount: a turn waiting out the old
// account's usage limit has nothing to wait for on the new one.
func TestALimitedChatCarriesOnAtOnceOnItsNewAccount(t *testing.T) {
	t.Parallel()
	f := newFakeTool(answerHello)
	f.resume = true
	f.setPromptErr(limitErr)
	m, clock := limitManager(t, f)
	a := testAgent
	a.ClaudeAccount = "old"
	if _, err := m.Send(a, "go"); err != nil {
		t.Fatal(err)
	}
	if th := waitThread(t, m, a, "the turn to fail", turnsEnded(1)); !th.Session.Limited || th.Session.ResumeAt == nil {
		t.Fatalf("the chat isn't waiting out the limit: %+v", th.Session)
	}
	f.setPromptErr(nil)
	a.ClaudeAccount = "new"
	if note := m.AccountChanged(a); !strings.Contains(note, "without waiting for the old account's limit") {
		t.Errorf("AccountChanged said %q", note)
	}
	th := waitThread(t, m, a, "the resumed turn", turnsEnded(2))
	checkMoved(t, f, th)
	if prompts := f.called(acp.MethodSessionPrompt); len(prompts) != 2 || !strings.Contains(string(prompts[1]), resumeNudge) {
		t.Errorf("prompts %s, want the original and the nudge", prompts)
	}
	if th.Session.Limited || th.Session.ResumeAt != nil {
		t.Errorf("the session still looks limited: %+v", th.Session)
	}
	if _, pending := clock.waiting(); pending {
		t.Error("the old account's wait is still armed")
	}
}

// TestATurnThatHitsTheOldAccountsLimitCarriesOnAtOnce: moved mid-turn, and the
// turn then fails on the old account's limit, the chat doesn't wait for it to
// reset: the resume restarts on the new account straight away.
func TestATurnThatHitsTheOldAccountsLimitCarriesOnAtOnce(t *testing.T) {
	t.Parallel()
	entered, release := make(chan struct{}), make(chan struct{})
	f := newFakeTool(func(f *fakeTool, s, text string) acp.PromptResponse {
		if text == "go" {
			close(entered)
			<-release
		}
		return answerHello(f, s, text)
	})
	f.resume = true
	f.setTurnErr(limitErr)
	m, clock := limitManager(t, f)
	a := testAgent
	a.ClaudeAccount = "old"
	if _, err := m.Send(a, "go"); err != nil {
		t.Fatal(err)
	}
	<-entered
	a.ClaudeAccount = "new"
	m.AccountChanged(a)
	f.setTurnErr(nil) // read as each prompt arrives: the running one still fails
	close(release)
	th := waitThread(t, m, a, "the turn to fail", func(th api.ChatThread) bool { return th.Session.ResumeAt != nil })
	if !th.Session.ResumeAt.Equal(noon) {
		t.Errorf("it carries on at %v, want now (%v)", th.Session.ResumeAt, noon)
	}
	clock.advance(0)
	th = waitThread(t, m, a, "the resumed turn", turnsEnded(2))
	checkMoved(t, f, th)
}

// TestAChatWithNoAdapterJustTakesTheAccount: nothing runs to restart, and the
// next adapter starts on the new account.
func TestAChatWithNoAdapterJustTakesTheAccount(t *testing.T) {
	t.Parallel()
	f := newFakeTool(answerHello)
	f.resume = true
	m, _ := newManager(t, openStore(t), f)
	a := testAgent
	a.ClaudeAccount = "old"
	m.AccountChanged(a) // a chat never opened: nothing held
	if _, err := m.Thread(a); err != nil {
		t.Fatal(err)
	}
	a.ClaudeAccount = "new"
	m.AccountChanged(a)
	th, _ := m.Thread(a)
	if th.Session.State != api.ChatOff || len(th.Items) != 0 {
		t.Errorf("state %s, items %v", th.Session.State, kinds(th))
	}
	if _, err := m.Send(a, "hi"); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, a, "the turn", turnsEnded(1))
	if got := f.launchedOn(); !slices.Equal(got, []string{"new"}) {
		t.Errorf("launched on %q, want new", got)
	}
}

// TestALimitedChatWithBackgroundWorkRestartsOnItsNewAccount is the lead that
// hit its 5-hour limit while a loop it had started ran in the background, and
// that the user then moved to another account: the move said it restarted
// "before its next turn", but a restart was refused while the background work
// ran, so every message went to the old account's adapter, failed on the old
// limit at once, and — the old account's tries already used up — stopped
// waiting again. The move now resets the old account's limit and tries, and
// the next turn restarts on the new account, ending the background work and
// saying so, rather than waiting on it for ever.
func TestALimitedChatWithBackgroundWorkRestartsOnItsNewAccount(t *testing.T) {
	t.Parallel()
	f := newFakeTool(func(f *fakeTool, s, text string) acp.PromptResponse {
		if text == "watch" {
			return watchingTurn(f, s, text)
		}
		return answerHello(f, s, text)
	})
	f.resume = true
	m, clock := limitManager(t, f)
	a := testAgent
	a.ClaudeAccount = "old"
	if _, err := m.Send(a, "watch"); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, a, "the watching turn", func(th api.ChatThread) bool {
		return len(th.Session.Background) == 1 && th.Session.State != api.ChatRunning
	})

	// The old account's limit, waited out until AgentBox gives up.
	f.setPromptErr(limitErr)
	if _, err := m.Send(a, "go"); err != nil {
		t.Fatal(err)
	}
	waitThread(t, m, a, "the turn to fail", turnsEnded(2))
	for try := 1; try <= resumeAttempts; try++ {
		wait, _ := clock.waiting()
		clock.advance(wait)
		waitThread(t, m, a, "another try", turnsEnded(try+2))
	}
	if th, _ := m.Thread(a); !th.Session.Limited || th.Session.ResumeAt != nil || len(th.Session.Background) != 1 {
		t.Fatalf("not the stuck chat of the report: %+v", th.Session)
	}

	f.setPromptErr(nil) // the new account has no limit
	a.ClaudeAccount = "new"
	note := m.AccountChanged(a)
	if !strings.Contains(note, "before its next turn") || !strings.Contains(note, "Watch CI run 42") {
		t.Errorf("AccountChanged said %q, want it to name the background work its restart ends", note)
	}
	th, _ := m.Thread(a)
	if th.Session.Limited || th.Session.LimitedUntil != nil || th.Session.ResumeAt != nil {
		t.Errorf("the old account's limit stayed on the session: %+v", th.Session)
	}

	if _, err := m.Send(a, "continue"); err != nil {
		t.Fatal(err)
	}
	th = waitThread(t, m, a, "the turn on the new account", turnsEnded(resumeAttempts+3))
	checkMoved(t, f, th)
	if last := th.Items[len(th.Items)-1]; last.Kind != "assistant" || last.Text != "Hello" {
		t.Errorf("the last item is %+v", last)
	}
	if th.Session.Limited || len(th.Session.Background) != 0 {
		t.Errorf("after the move: %+v", th.Session)
	}
	if !slices.ContainsFunc(th.Items, func(it api.ChatItem) bool {
		return it.Kind == "notice" && strings.Contains(it.Text, "ends what it had running in the background")
	}) {
		t.Errorf("no notice says the restart ended the background work: %v", kinds(th))
	}
}
