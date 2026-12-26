package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentbox/internal/acp"
	"agentbox/internal/api"
	"agentbox/internal/chat"
	"agentbox/internal/credentials"
	"agentbox/internal/state"
)

// quietTool is a lead's AI tool that answers with the lead socket's
// message_user route when its brief told it to, and with plain text otherwise.
type quietTool struct {
	bgTool
	lead *api.Client
	// brief and servers are what each launch would have read.
	brief, servers func() string
	launched       []string
}

func (q *quietTool) launch(ctx context.Context, a state.Agent, status func(string)) (*chat.Process, error) {
	mode := "plain"
	if strings.Contains(q.brief(), "message_user") {
		mode = "told"
	}
	if strings.Contains(q.servers(), "AGENTBOX_QUIET_LEAD") {
		mode += "+tool"
	}
	q.launched = append(q.launched, mode)
	q.handler = q
	return q.bgTool.launch(ctx, a, status)
}

func (q *quietTool) Request(method string, params json.RawMessage, reply func(any, error)) {
	switch method {
	case acp.MethodInitialize:
		reply(map[string]any{"protocolVersion": 1, "agentCapabilities": map[string]any{"sessionCapabilities": map[string]any{"resume": map[string]any{}}}}, nil)
	case acp.MethodSessionResume:
		reply(map[string]any{}, nil)
	case acp.MethodSessionPrompt:
		q.say(`{"sessionUpdate":"agent_message_chunk","messageId":"a","content":{"type":"text","text":"Checking the agents."}}`)
		if err := q.lead.SayToUser(context.Background(), "Everything is merged."); err != nil {
			q.say(`{"sessionUpdate":"agent_message_chunk","messageId":"b","content":{"type":"text","text":"Refused, so here it is."}}`)
		}
		reply(map[string]any{"stopReason": "end_turn"}, nil)
	default:
		q.bgTool.Request(method, params, reply)
	}
}

// The setting, end to end: a project's chat is what it was until it is turned
// on, then the running lead is restarted before its next turn with the brief
// and the tool together, and what previews read is what it sent.
func TestQuietLeadSetting(t *testing.T) {
	t.Parallel()
	d := startTestDaemon(t, t.TempDir(), readyOneAgentIncus)
	ctx := context.Background()
	if err := (credentials.Store{Dir: d.paths.Credentials()}).SaveClaudeToken("default", "sk-ant-oat01-default"); err != nil {
		t.Fatal(err)
	}
	d.srv.cfg.Binary = "/usr/local/bin/agentbox"
	addProjectAllowingEvery(t, d, d.fixtureRepo(t, "hello-stack"))
	home := d.paths.LeadHome("hello-stack")
	read := func(rel string) string {
		b, _ := os.ReadFile(filepath.Join(home, rel))
		return string(b)
	}
	tool := &quietTool{
		lead:  api.NewClient(d.srv.leadSocketPath("hello-stack")),
		brief: func() string { return read(".claude/CLAUDE.md") }, servers: func() string { return read(".claude.json") },
	}
	d.srv.chat.Launch, d.srv.chat.Prepare = tool.launch, nil
	settings, err := d.client.Settings(ctx)
	if err != nil || settings.QuietLead {
		t.Fatalf("quietLead = %v, %v; want it off", settings.QuietLead, err)
	}
	ref := "hello-stack/" + state.LeadName
	turn := func(n int, text string) api.ChatThread {
		t.Helper()
		if _, err := d.client.SendChat(ctx, ref, text); err != nil {
			t.Fatal(err)
		}
		var th api.ChatThread
		waitFor(t, "turn "+text, func() bool {
			var err error
			if th, err = d.client.Chat(ctx, ref); err != nil {
				t.Fatal(err)
			}
			ended := 0
			for _, it := range th.Items {
				if it.Kind == "user" && it.Result != nil {
					ended++
				}
			}
			return ended == n && th.Session.State == api.ChatReady
		})
		return th
	}
	last := func() string {
		t.Helper()
		c, err := d.client.ProjectChat(ctx, "hello-stack")
		if err != nil || c.Last == nil {
			t.Fatalf("the chat's last line: %+v, %v", c.Last, err)
		}
		return c.Last.Text
	}
	turn(1, "one")
	if got := last(); got != "Refused, so here it is." {
		t.Errorf("with it off, the last line is %q", got)
	}
	if settings, err = d.client.UpdateSettings(ctx, api.UpdateSettingsRequest{QuietLead: new(true)}); err != nil || !settings.QuietLead {
		t.Fatalf("turning it on: %v, %v", settings.QuietLead, err)
	}
	// Anything that rewrites a running lead's files leaves it the brief and
	// tools it was started with.
	d.srv.reconfigureLeads(ctx)
	if strings.Contains(tool.brief(), "message_user") || strings.Contains(tool.servers(), "AGENTBOX_QUIET_LEAD") {
		t.Error("a running lead was told of a tool it doesn't have")
	}
	th := turn(2, "two")
	if got := last(); got != "Everything is merged." {
		t.Errorf("with it on, the last line is %q", got)
	}
	for _, it := range th.Items {
		if it.Kind == "assistant" && it.Text == "Checking the agents." && it.Turn == th.Items[0].ID && it.Work {
			t.Error("the turn before it was turned on was rewritten")
		}
	}
	if _, err = d.client.UpdateSettings(ctx, api.UpdateSettingsRequest{QuietLead: new(false)}); err != nil {
		t.Fatal(err)
	}
	d.srv.reconfigureLeads(ctx)
	if !strings.Contains(tool.brief(), "message_user") || !strings.Contains(tool.servers(), "AGENTBOX_QUIET_LEAD") {
		t.Error("a running quiet lead lost its tool or what tells it to use it")
	}
	turn(3, "three")
	if got := last(); got != "Refused, so here it is." {
		t.Errorf("with it off again, the last line is %q", got)
	}
	if got := strings.Join(tool.launched, " "); got != "plain told+tool plain" {
		t.Errorf("the lead was launched as %q", got)
	}
}

// What reads a chat for somebody else, another machine's model or the one
// that names a session, reads what a quiet lead said and not its work.
func TestQuietLeadsWorkIsntReadAsWhatItSaid(t *testing.T) {
	t.Parallel()
	items := []api.ChatItem{
		{ID: "u1", Turn: "u1", Kind: "user", Text: "How is it going?", Quiet: true},
		{ID: "a1", Turn: "u1", Kind: "assistant", Text: "Checking the agents.", Work: true},
		{ID: "a2", Turn: "u1", Kind: "assistant", Text: "Everything is merged.", ToUser: true},
	}
	var b strings.Builder
	if n := writeMessages(&b, items); n != 2 || strings.Contains(b.String(), "Checking") || !strings.Contains(b.String(), "Everything is merged.") {
		t.Errorf("%d messages written:\n%s", n, b.String())
	}
	d := startTestDaemon(t, t.TempDir(), readyOneAgentIncus)
	lead := state.Agent{Project: "hello-stack", Name: state.LeadName, Role: state.RoleLead, AI: "claude"}
	var rows []state.ChatItem
	for i, it := range items {
		data, err := json.Marshal(it)
		if err != nil {
			t.Fatal(err)
		}
		rows = append(rows, state.ChatItem{ID: it.ID, Position: int64(i), Data: data})
	}
	if err := d.srv.store.SaveChatItems(context.Background(), lead.Project, lead.Name, rows); err != nil {
		t.Fatal(err)
	}
	if opening, _ := d.srv.sessionOpening(context.Background(), lead); strings.Contains(opening, "Checking") || !strings.Contains(opening, "Everything is merged.") {
		t.Errorf("the session is named from %q", opening)
	}
}
