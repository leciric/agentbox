package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"agentbox/internal/acp"
	"agentbox/internal/api"
	"agentbox/internal/chat"
	"agentbox/internal/github"
	"agentbox/internal/pool"
	"agentbox/internal/state"
)

// wakeIncus is statefulIncus that logs every command it is given, in order,
// so a test can see when the machine started against what came after.
// A goal's command check naming failingGoalCheck fails in it; every other
// exec passes.
const wakeIncus = "exec 9>\"$INCUS_INSTANCES_FILE.lock\"; flock 9\necho \"incus $*\" >> \"$INCUS_LOG\"\n" +
	"case \"$*\" in exec*\"" + failingGoalCheck + "\"*) echo 'not there yet' >&2; exit 1 ;; esac\n" + statefulIncus

// failingGoalCheck is a goal command check that fails under wakeIncus.
const failingGoalCheck = "test -e done.txt"

// promptTool is an AI tool that starts a session and ends every turn at
// once, keeping the prompts it was given.
type promptTool struct {
	mu      sync.Mutex
	prompts []string
}

func (p *promptTool) launch(context.Context, state.Agent, func(string)) (*chat.Process, error) {
	toTool, fromChat := io.Pipe()
	toChat, fromTool := io.Pipe()
	exited := make(chan struct{})
	var once sync.Once
	acp.NewConn(toTool, fromTool, p)
	return &chat.Process{
		Stdin: fromChat, Stdout: toChat,
		Stop: func() {
			once.Do(func() {
				_ = fromTool.Close()
				_ = toTool.Close()
				close(exited)
			})
		},
		Wait:   func() error { <-exited; return nil },
		Stderr: func() string { return "" },
	}, nil
}

func (p *promptTool) Notify(string, json.RawMessage) {}

func (p *promptTool) Request(method string, params json.RawMessage, reply func(any, error)) {
	switch method {
	case acp.MethodInitialize:
		reply(map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{}}, nil)
	case acp.MethodSessionNew:
		reply(map[string]any{"sessionId": "s1"}, nil)
	case acp.MethodSessionPrompt:
		p.mu.Lock()
		p.prompts = append(p.prompts, string(params))
		p.mu.Unlock()
		reply(map[string]any{"stopReason": "end_turn"}, nil)
	default:
		reply(nil, &acp.Error{Code: acp.CodeMethodNotFound, Message: method})
	}
}

func (p *promptTool) got(text string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, prompt := range p.prompts {
		if strings.Contains(prompt, text) {
			return true
		}
	}
	return false
}

// wakeTest is a daemon with one project and agent-01, whose machine is
// stopped, and agent-02, whose machine runs. Its chats run promptTool, and
// preparing one's model is logged beside Incus's commands, and fails if the
// machine isn't running.
type wakeTest struct {
	testDaemon
	tool  *promptTool
	agent state.Agent
	log   string
}

func newWakeTest(t *testing.T) *wakeTest {
	t.Helper()
	return newWakeTestWith(t, wakeIncus)
}

// newWakeTestWith is newWakeTest with another fake Incus.
func newWakeTestWith(t *testing.T, incus string) *wakeTest {
	t.Helper()
	w := &wakeTest{tool: &promptTool{}}
	instance := func(name, status string) string {
		// The address is there whatever the status, which is all WaitReady
		// waits for once the machine has started.
		return fmt.Sprintf(`{"name":%q,"status":%q,"config":{},"expanded_config":{},`+
			`"state":{"network":{"eth0":{"addresses":[{"family":"inet","address":"10.8.8.2"}]}}}}`, name, status)
	}
	instances := "[" + instance("ab-hello-stack-agent-01", "Stopped") + "," + instance("ab-hello-stack-agent-02", "Running") + "]"
	w.testDaemon = startTestDaemon(t, t.TempDir(), incus, testConfig{instances: instances})
	w.log = w.root + "/incus.log"
	ctx := context.Background()
	repo := w.fixtureRepo(t, "hello-stack")
	if _, err := w.client.AddProject(ctx, api.AddProjectRequest{Path: repo}); err != nil {
		t.Fatal(err)
	}
	w.agent = addAgent(t, w.testDaemon, repo, "hello-stack", "agent-01", "Reminders page")
	addAgent(t, w.testDaemon, repo, "hello-stack", "agent-02", "Settings page")
	w.srv.chat.Launch = w.tool.launch
	w.srv.chat.Prepare = func(ctx context.Context, a state.Agent, _ string, _ int64) error {
		f, err := os.OpenFile(w.log, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o644)
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintf(f, "prepare %s\n", a.Ref())
		_ = f.Close()
		inst, err := w.srv.cfg.Incus.Instance(ctx, a.Instance)
		if err != nil {
			return err
		}
		if inst.Status != "Running" {
			return fmt.Errorf("%s is %s", a.Ref(), inst.Status)
		}
		return nil
	}
	return w
}

// order says where in the log each line starting with one of these first
// appears, -1 where none does.
func (w *wakeTest) order(t *testing.T, prefixes ...string) []int {
	t.Helper()
	data, _ := os.ReadFile(w.log)
	lines := strings.Split(string(data), "\n")
	out := make([]int, len(prefixes))
	for i, prefix := range prefixes {
		out[i] = -1
		for n, line := range lines {
			if strings.HasPrefix(line, prefix) {
				out[i] = n
				break
			}
		}
	}
	return out
}

// The lead tells a stopped agent something: its machine starts, the way
// `agentbox start` starts it, before its chat prepares the model and starts
// the AI tool, which then gets the message.
func TestTellingAStoppedAgentStartsItsMachineFirst(t *testing.T) {
	t.Parallel()
	w := newWakeTest(t)
	ctx := context.Background()
	lead := api.NewClient(w.srv.leadSocketPath("hello-stack"))
	res, err := lead.TellAgent(ctx, "agent-01", "Add a test for the second page.")
	if err != nil {
		t.Fatal(err)
	}
	if res.Woke != "started" || res.Kind != "user" {
		t.Errorf("tell_agent = woke %q, a %s item; want its machine started and the message a turn", res.Woke, res.Kind)
	}
	waitFor(t, "the message to reach the AI tool", func() bool { return w.tool.got("Add a test for the second page.") })
	at := w.order(t, "incus start ab-hello-stack-agent-01", "prepare hello-stack/agent-01")
	if at[0] < 0 || at[1] < 0 || at[0] > at[1] {
		t.Errorf("start at line %d, the chat's preparation at %d: the machine has to start first", at[0], at[1])
	}
	if items := w.notices(t); len(items) != 0 {
		t.Errorf("the chat said %q", items)
	}

	// A running one is told without being started again.
	res, err = lead.TellAgent(ctx, "agent-02", "Look at the settings page.")
	if err != nil || res.Woke != "" {
		t.Fatalf("telling a running agent = woke %q, %v", res.Woke, err)
	}
	waitFor(t, "the message to reach agent-02", func() bool { return w.tool.got("Look at the settings page.") })
	if at := w.order(t, "incus start ab-hello-stack-agent-02"); at[0] >= 0 {
		t.Error("a running agent's machine was started")
	}
}

// A message typed into a stopped agent's chat starts its machine too, at
// once, however many agents already run.
func TestAChatMessageToAStoppedAgentStartsItsMachine(t *testing.T) {
	t.Parallel()
	w := newWakeTest(t)
	ctx := context.Background()
	if _, err := w.client.SendChat(ctx, w.agent.Ref(), "Carry on with the reminders page."); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the message to reach the AI tool", func() bool { return w.tool.got("Carry on with the reminders page.") })
	at := w.order(t, "incus start ab-hello-stack-agent-01", "prepare hello-stack/agent-01")
	if at[0] < 0 || at[0] > at[1] {
		t.Errorf("start at line %d, the chat's preparation at %d: the machine has to start first", at[0], at[1])
	}
}

// notices are what agent-01's chat said on its own: a failure to prepare its
// model, for one.
func (w *wakeTest) notices(t *testing.T) []string {
	t.Helper()
	th, err := w.srv.chat.Thread(w.agent)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, it := range th.Items {
		if it.Kind == "notice" || it.Kind == "error" {
			out = append(out, it.Text)
		}
	}
	return out
}

// An answer to a question the agent stopped waiting on — its machine was
// stopped while it asked — is told to it as a message, starting it first.
func TestAnAnswerNobodyWaitsOnIsToldToTheAgent(t *testing.T) {
	t.Parallel()
	w := newWakeTest(t)
	ctx := context.Background()
	q := state.Question{ID: newID(), Project: "hello-stack", Agent: "agent-01", Text: "Paginate the reminders?",
		Status: state.QuestionPending, CreatedAt: time.Now()}
	if err := w.srv.store.AddQuestion(ctx, q); err != nil {
		t.Fatal(err)
	}
	if _, err := w.srv.answerQuestion(ctx, q.ID, "Yes, twenty a page.", "lead"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the answer to reach the AI tool", func() bool { return w.tool.got("Yes, twenty a page.") })
	at := w.order(t, "incus start ab-hello-stack-agent-01", "prepare hello-stack/agent-01")
	if at[0] < 0 || at[0] > at[1] {
		t.Errorf("start at line %d, the chat's preparation at %d: the machine has to start first", at[0], at[1])
	}
}

// An answer to a question of an agent that was retired with how=stop doesn't
// start its machine again; a deliberate start does, and clears the mark.
func TestAnAnswerDoesNotRestartARetiredAgent(t *testing.T) {
	t.Parallel()
	w := newWakeTest(t)
	ctx := context.Background()
	w.srv.markRetired(w.agent.Ref(), true)
	q := state.Question{ID: newID(), Project: "hello-stack", Agent: "agent-01", Text: "Paginate the reminders?",
		Status: state.QuestionPending, CreatedAt: time.Now()}
	if err := w.srv.store.AddQuestion(ctx, q); err != nil {
		t.Fatal(err)
	}
	if _, err := w.srv.answerQuestion(ctx, q.ID, "Yes, twenty a page.", "lead"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if at := w.order(t, "incus start ab-hello-stack-agent-01"); at[0] >= 0 {
		t.Fatal("a retired agent's machine was started by an answer")
	}
	// The lead telling it something is deliberate.
	lead := api.NewClient(w.srv.leadSocketPath("hello-stack"))
	if res, err := lead.TellAgent(ctx, "agent-01", "Carry on."); err != nil || res.Woke != "started" {
		t.Fatalf("tell_agent = woke %q, %v; want the machine started", res.Woke, err)
	}
	if w.srv.retired[w.agent.Ref()] {
		t.Error("starting the machine left it marked as retired")
	}
}

// slowStopIncus is wakeIncus whose `incus stop` takes until the test creates
// the instances file's .release beside it: a machine that is stopping, still
// Running to anyone who looks.
const slowStopIncus = "echo \"incus $*\" >> \"$INCUS_LOG\"\n" +
	"if [ \"$1\" = stop ]; then while [ ! -e \"$INCUS_INSTANCES_FILE.release\" ]; do sleep 0.02; done; fi\n" +
	"exec 9>\"$INCUS_INSTANCES_FILE.lock\"; flock 9\n" + statefulIncus

// The race the pull request watch lost: an agent finishes and its machine
// starts stopping; the watch sees its pull request conflict in that window
// and tells it. The machine still said Running, so the message went to the
// chat the stop then killed, with no error, and the watch, which speaks only
// when something turns bad, saved the conflict as told and never said it
// again. The tell now waits for the stop and starts the machine, as for one
// that was stopped already.
func TestAPRWatchTellWhileTheMachineStopsWaitsAndStartsIt(t *testing.T) {
	t.Parallel()
	w := newWakeTestWith(t, slowStopIncus)
	ctx := context.Background()
	a, err := w.srv.store.Agent(ctx, "hello-stack", "agent-02")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.srv.tellAgent(ctx, a, "Open the pull request."); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "agent-02's chat to run", func() bool { return w.tool.got("Open the pull request.") })

	// It finished: its machine stops, and takes a while.
	stopped := make(chan error, 1)
	go func() { stopped <- w.srv.stopAgent(ctx, w.srv.manager(w.srv.cfg.Log), a, "the agent was retired") }()
	waitFor(t, "the stop to begin", func() bool { return w.order(t, "incus stop ab-hello-stack-agent-02")[0] >= 0 })

	// The watch sees the conflict now.
	var leads []string
	var mu sync.Mutex
	w.srv.prLead = func(_ context.Context, _ string, _ string, notice string, _ bool) {
		mu.Lock()
		defer mu.Unlock()
		leads = append(leads, notice)
	}
	p, err := w.srv.store.Project(ctx, "hello-stack")
	if err != nil {
		t.Fatal(err)
	}
	pr := github.WatchedPR{Number: 7, URL: "https://github.com/o/r/pull/7", State: "open", Mergeable: "conflicting", HeadSHA: "abc1234"}
	broke := make(chan struct{})
	go func() {
		defer close(broke)
		w.srv.prBroken(ctx, p, github.Repo{Owner: "o", Name: "r"}, state.PRWatch{Project: p.Name, Number: 7, Agent: a.Name, AgentID: a.ID}, pr, []prProblem{prConflict}, nil)
	}()
	time.Sleep(200 * time.Millisecond)
	if w.tool.got("conflict") {
		t.Fatal("the fix message went to the chat of a machine that is stopping")
	}

	if err := os.WriteFile(w.root+"/instances.json.release", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	<-broke
	waitFor(t, "the fix message to reach the AI tool", func() bool { return w.tool.got("conflict") })
	at := w.order(t, "incus stop ab-hello-stack-agent-02", "incus start ab-hello-stack-agent-02")
	if at[1] < 0 || at[1] < at[0] {
		t.Errorf("stop at line %d, start at %d: the machine has to start again after its stop", at[0], at[1])
	}
	mu.Lock()
	defer mu.Unlock()
	if len(leads) != 1 || !strings.Contains(leads[0], "starting its machine, which was stopped") {
		t.Errorf("the project's chat heard %q; want agent-02 told, its machine started", leads)
	}
}

// A message to a pool agent whose machine is stopped (idle reclaim handed its
// pod back, say) starts it, as one to a machine on Incus does, aside since a
// runner can take minutes: Incus, which knows nothing of the machine, isn't
// what is asked, and the message isn't left in a chat with no machine.
func TestTellingAStoppedPoolAgentStartsItsMachine(t *testing.T) {
	t.Parallel()
	w := newWakeTest(t)
	ctx := context.Background()
	a := state.Agent{Project: "hello-stack", Name: "agent-03", Instance: "ab-hello-stack-agent-03", AI: "claude", Status: state.AgentReady,
		CreatedAt: time.Now(), Placement: "pool:gke", Branch: "agentbox/agent-03", Worktree: "/workspace"}
	if err := w.srv.store.AddAgent(ctx, a); err != nil {
		t.Fatal(err)
	}
	w.srv.pools.Add(a.Instance, pool.Machine{Pool: "gke"}) // no placement: stopped
	res, err := w.srv.tellAgent(ctx, a, "Carry on with the tests.")
	if err != nil {
		t.Fatal(err)
	}
	if res.woke != "started" {
		t.Errorf("telling a stopped pool agent: woke %q, want its machine started", res.woke)
	}
}

// A phone that lost the answer sends its message again. One its chat has
// doesn't start a machine stopped since; one the chat lost isn't called
// delivered.
func TestAMessageSentAgainDoesNotStartItsMachine(t *testing.T) {
	t.Parallel()
	w := newWakeTest(t)
	ctx := context.Background()
	const arrived, lost = "00112233445566778899aabbccddeeff", "ffeeddccbbaa99887766554433221100"
	now := time.Now()
	var rows []state.ChatItem
	for i, it := range []api.ChatItem{
		{ID: arrived, Turn: arrived, Kind: "user", Text: "Fix the login", Result: &api.ChatTurnResult{}, CreatedAt: now, UpdatedAt: now},
		{ID: lost, Turn: arrived, Kind: "aside", Text: "And the logout", Delivery: api.ChatAsideLost, CreatedAt: now, UpdatedAt: now},
	} {
		data, err := json.Marshal(it)
		if err != nil {
			t.Fatal(err)
		}
		rows = append(rows, state.ChatItem{ID: it.ID, Position: int64(i + 1), Data: string(data)})
	}
	if err := w.srv.store.SaveChatItems(ctx, w.agent.Project, w.agent.Name, rows); err != nil {
		t.Fatal(err)
	}
	got, err := w.srv.tellAgentMessage(ctx, w.agent, api.ChatMessageRequest{ID: arrived, Text: "Fix the login"})
	if err != nil || got.item.ID != arrived || got.woke != "" {
		t.Errorf("sent again = %+v, %v; want the item the chat has", got, err)
	}
	if _, err := w.srv.tellAgentMessage(ctx, w.agent, api.ChatMessageRequest{ID: lost, Text: "And the logout"}); !errors.Is(err, errMessageLost) {
		t.Errorf("a lost message sent again: %v, want errMessageLost", err)
	}
	if at := w.order(t, "incus start ab-hello-stack-agent-01"); at[0] >= 0 {
		t.Error("the stopped machine was started for a message that had arrived")
	}
}
