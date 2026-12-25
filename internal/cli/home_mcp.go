package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"agentbox/internal/api"
	"agentbox/internal/mcp"
)

// homeTools are the Home chat's tools: the user's main chat, across every
// project, so each tool names the project it acts on. Its socket serves only
// what these need (homeRoutes in internal/daemon), at the user's own paths.
func homeTools(ctx context.Context, c *api.Client) []mcp.Tool {
	decode := func(args json.RawMessage, into any) error {
		if len(args) == 0 {
			return nil
		}
		return json.Unmarshal(args, into)
	}
	project := str("the project's name, exactly as list_projects gives it")
	return []mcp.Tool{
		{
			Name:        "list_projects",
			Description: "List the user's projects: each one's name, folder, branch, and how many agents it has.",
			Run: func(json.RawMessage) (string, error) {
				projects, err := c.Projects(ctx)
				if err != nil {
					return "", err
				}
				return describeProjects(ctx, c, projects), nil
			},
		},
		{
			Name: "list_agents",
			Description: "List one project's agents: what each one is for, what it is doing now, how much it has " +
				"changed, its pull request, and whether it has finished. With archived, its past agents instead: " +
				"ones whose machine was removed, kept with their branch, pull request and chat, which read_agent still reads.",
			Schema: object([]string{"project"}, withProjectParam(project)),
			Run: func(args json.RawMessage) (string, error) {
				var in struct {
					Project string
					archivedArgs
				}
				if err := decode(args, &in); err != nil {
					return "", err
				}
				if in.Archived {
					past, err := c.ArchivedAgents(ctx, in.options(in.Project))
					if err != nil {
						return "", err
					}
					return describeArchived(past), nil
				}
				fleet, err := c.Fleet(ctx, in.Project)
				if err != nil {
					return "", err
				}
				return describeFleet(fleet), nil
			},
		},
		{
			Name:        "read_agent",
			Description: "Read what one of a project's agents has been doing: its conversation, newest last.",
			Schema: object([]string{"project", "agent"}, map[string]any{
				"project": project,
				"agent":   str("its name, like agent-03"),
				"last":    map[string]any{"type": "integer", "description": "how many entries to read; 20 by default"},
			}),
			Run: func(args json.RawMessage) (string, error) {
				var in struct {
					Project, Agent string
					Last           int
				}
				if err := decode(args, &in); err != nil {
					return "", err
				}
				if in.Last <= 0 {
					in.Last = 20
				}
				thread, err := c.HomeAgentChat(ctx, in.Project, in.Agent)
				if err != nil {
					return "", err
				}
				return describeThread(in.Agent, thread, in.Last), nil
			},
		},
		{
			Name: "create_agent",
			Description: "Create an agent in a project and give it a task. It gets its own machine and its own " +
				"branch, and runs the AI tool that project's own chat runs (Claude Code when its agents can't), on the model new agents " +
				"start on there. Write the " +
				"task directly: what to do, what done looks like, what to leave alone. When the work needs the " +
				"project's judgement — splitting it up, following it through — use tell_lead instead.",
			Schema: object([]string{"project", "title", "task"}, merge(map[string]any{
				"project": project,
				"title":   str("a short name the user will recognise in the sidebar, like \"Reminders page\""),
				"task":    str("what to do, directly: usually a few lines"),
				"branch":  str("its branch, after the project's prefix: short lowercase kebab-case naming the work, like \"fix-login-redirect\""),
			}, goalParams())),
			Run: func(args json.RawMessage) (string, error) {
				var in struct {
					Project, Title, Task, Branch string
					Goal                         string
					GoalChecks                   []string `json:"goal_checks"`
					GoalBudget                   int      `json:"goal_budget"`
				}
				if err := decode(args, &in); err != nil {
					return "", err
				}
				if strings.TrimSpace(in.Project) == "" {
					return "", errors.New("name the project to create the agent in")
				}
				if strings.TrimSpace(in.Title) == "" || strings.TrimSpace(in.Task) == "" {
					return "", errors.New("an agent needs a title and a task")
				}
				autonomous := true
				job, err := c.CreateAgent(ctx, api.CreateAgentRequest{
					Project: in.Project, Title: in.Title, Task: in.Task, Branch: in.Branch,
					Autonomous: &autonomous, Goal: goalSpec(in.Goal, in.GoalChecks, in.GoalBudget),
				})
				if err != nil {
					return "", err
				}
				return fmt.Sprintf("Creating %q in %s%s; it starts on the task by itself. Job %s.%s",
					in.Title, in.Project, describeChoices(job.AI, nil, nil, true, "", ""), job.ID, toolNotice(job.Notice)), nil
			},
		},
		homeSetGoalTool(ctx, c, project),
		appearanceTool(ctx, c),
		profilesTool(ctx, c),
		{
			Name: "fan_out",
			Description: "Run one task on several agents of a project at once (2 to 6), each on the AI tool and model you give it, " +
				"as a group the user compares side by side in the app and keeps one of; the others are retired with their branches " +
				"kept. Use it when the user asks to try a task several ways, such as on two models. The project's lead sees the group " +
				"in its chat and hears when they have all finished.",
			Schema: object([]string{"project", "title", "task", "variants"}, map[string]any{
				"project": project,
				"title":   str("a short name for the group, like \"Login page\"; each agent gets its letter after it"),
				"task":    str("what to do, directly, the same for every agent"),
				"branch":  str("the slug every agent's branch starts with, each getting its letter after it; made from the title when left out"),
				"judge":   map[string]any{"type": "boolean", "description": "ask the project's lead to recommend one once they have all finished"},
				"variants": map[string]any{"type": "array", "minItems": 2, "maxItems": 6,
					"description": "one entry per agent, in order (A, B, C…)",
					"items": object([]string{"ai"}, map[string]any{
						"ai":    choiceOf("the AI tool: claude (Claude Code), codex, opencode, cursor, gemini (Gemini CLI) or copilot (GitHub Copilot CLI)", "claude", "codex", "opencode", "cursor", "gemini", "copilot"),
						"model": str("its model, like \"opus\" or \"sonnet\" for Claude Code; or one of Codex's for codex; leave it out for the default"),
					})},
			}),
			Run: func(args json.RawMessage) (string, error) {
				var in struct {
					Project, Title, Task, Branch string
					Judge                        bool
					Variants                     []struct {
						AI    string
						Model *string
					}
				}
				if err := decode(args, &in); err != nil {
					return "", err
				}
				if strings.TrimSpace(in.Project) == "" {
					return "", errors.New("name the project to run the task in")
				}
				req := api.FanOutRequest{Project: in.Project, Title: in.Title, Task: in.Task, Branch: in.Branch, Judge: in.Judge}
				for _, v := range in.Variants {
					req.Variants = append(req.Variants, api.FanOutVariant{AI: cmp.Or(strings.ToLower(strings.TrimSpace(v.AI)), "claude"), Model: v.Model})
				}
				out, err := c.FanOut(ctx, req)
				if err != nil {
					return "", err
				}
				return describeGroup(out.Group, "Started group "+out.Group.ID+" in "+in.Project+": "), nil
			},
		},
		{
			Name: "tell_lead",
			Description: "Pass something to a project's own chat, its lead, which wakes and acts on it: the usual way " +
				"to get work done in a project, since its lead knows it, briefs its agents and follows them. The " +
				"user sees the message in that project's chat too. Its lead answers once, when it has the answer " +
				"or the work is done, and the answer comes into this chat by itself and wakes it.",
			Schema: object([]string{"project", "message"}, map[string]any{
				"project": project,
				"message": str("what the user wants done or known, in their terms; up to 4000 characters"),
			}),
			Run: func(args json.RawMessage) (string, error) {
				var in struct{ Project, Message string }
				if err := decode(args, &in); err != nil {
					return "", err
				}
				t, err := c.HomeTellLead(ctx, in.Project, in.Message)
				if err != nil {
					return "", err
				}
				return fmt.Sprintf("Asked %s's lead (thread %s). Its answer will arrive in this chat by itself: "+
					"carry on meanwhile, and don't check for it.", in.Project, t.ID), nil
			},
		},
		{
			Name: "reply_lead",
			Description: "Answer what a project's lead asked you (it comes fenced in <project-message> with a thread id), " +
				"once: what you ran or checked and what came back, cut to what it needs. Only this reaches it.",
			Schema: object([]string{"thread_id", "message"}, map[string]any{
				"thread_id": str("the thread's id, from the message you are answering"),
				"message":   str("your answer; up to 4000 characters"),
			}),
			Run: func(args json.RawMessage) (string, error) {
				var in struct {
					ThreadID string `json:"thread_id"`
					Message  string
				}
				if err := decode(args, &in); err != nil {
					return "", err
				}
				t, err := c.HomeReplyLead(ctx, in.ThreadID, in.Message)
				if err != nil {
					return "", err
				}
				return fmt.Sprintf("Answered %s's lead (thread %s).", t.Project, t.ID), nil
			},
		},
		{
			Name: "search_memory",
			Description: "Search what a project remembers: its memories, the events its agents recorded and the " +
				"reports they filed, with what is remembered for all projects beside them. Exact words work: a " +
				"filename, a port, an error string. Leave project out to search every project, and what is " +
				"remembered for all of them.",
			Schema: object([]string{"query"}, map[string]any{
				"project": str("the project to search, as list_projects names it; every project when left out"),
				"query":   str("what you are looking for"),
				"limit":   map[string]any{"type": "integer", "description": "how many of each kind to return per project; 10 by default"},
			}),
			Run: func(args json.RawMessage) (string, error) {
				var in struct {
					Project, Query string
					Limit          int
				}
				if err := decode(args, &in); err != nil {
					return "", err
				}
				if in.Limit <= 0 {
					in.Limit = 10
				}
				if in.Project != "" {
					results, err := c.ProjectMemory(in.Project).Search(ctx, in.Query, in.Limit)
					if err != nil {
						return "", err
					}
					return describeSearch(in.Query, results), nil
				}
				projects, err := c.Projects(ctx)
				if err != nil {
					return "", err
				}
				var b strings.Builder
				// What holds everywhere first, once: each project's search
				// returns it too, and it is left out of theirs below.
				if global, err := c.GlobalMemory().Search(ctx, in.Query, in.Limit); err == nil && len(global.Memories) > 0 {
					fmt.Fprintf(&b, "## All projects\n\n%s\n\n", strings.TrimSpace(describeSearch(in.Query, global)))
				}
				for _, p := range projects {
					results, err := c.ProjectMemory(p.Name).Search(ctx, in.Query, in.Limit)
					if err != nil {
						continue
					}
					results.Memories = slices.DeleteFunc(results.Memories, func(m api.Memory) bool { return m.Global })
					if len(results.Memories)+len(results.Events)+len(results.Reports) == 0 {
						continue
					}
					fmt.Fprintf(&b, "## %s\n\n%s\n\n", p.Name, strings.TrimSpace(describeSearch(in.Query, results)))
				}
				if b.Len() == 0 {
					return fmt.Sprintf("No project remembers anything about %q.", in.Query), nil
				}
				return strings.TrimSpace(b.String()), nil
			},
		},
		{
			Name: "remember",
			Description: "Write down something that holds in every project: a standing instruction for every " +
				"project's chat (\"one agent at a time\"), a convention they want everywhere. Every project's chat and " +
				"agents read it beside their own memory, and the user sees it in Settings → Memory. Only what the " +
				"user asked for, in their words; something about one project is that project's, so pass it to its " +
				"chat with tell_lead instead. When this corrects something already remembered, pass supersedes.",
			Schema: object([]string{"title"}, map[string]any{
				"title":   str("one line somebody would recognise this by, like \"Sonnet for small fixes\""),
				"content": str("the preference or convention in full, in the user's words"),
				"kind": choiceOf("\"instruction\" for something the user wants every project's chat to always or never "+
					"do (how many agents, which model or account, what to review or merge), which each chat's brief then "+
					"carries in full; \"decision\" for a choice the user made; \"project\" for a standing fact or "+
					"convention (the default)", "project", "decision", "instruction"),
				"importance": map[string]any{"type": "integer", "description": "1 to 5; 4 for a preference the user " +
					"stated, which is what decides it is read before a project's own knowledge, and ranks it among " +
					"the instructions a chat's brief has room for"},
				"supersedes": str("the id of the memory for all projects this replaces, from search_memory"),
			}),
			Run: func(args json.RawMessage) (string, error) {
				var in struct {
					Title, Content, Kind, Supersedes string
					Importance                       int
				}
				if err := decode(args, &in); err != nil {
					return "", err
				}
				if strings.TrimSpace(in.Title) == "" {
					return "", errors.New("a memory needs a title: one line somebody would recognise it by")
				}
				m, err := c.GlobalMemory().AddMemory(ctx, api.AddMemoryRequest{
					Kind: in.Kind, Title: in.Title, Content: in.Content,
					Importance: in.Importance, SupersedesID: in.Supersedes,
				})
				if err != nil {
					return "", err
				}
				return describeRemembered(m, in.Supersedes), nil
			},
		},
		{
			Name: "resolve_memory",
			Description: "Close something remembered for all projects that no longer holds — the user dropped the " +
				"preference — with nothing to put in its place. It stops coming back from every project's searches.",
			Schema: object([]string{"id"}, map[string]any{
				"id":  str("the id of the memory to close, from search_memory, marked \"all projects\""),
				"why": str("what closed it, in a line"),
			}),
			Run: func(args json.RawMessage) (string, error) {
				var in struct{ ID, Why string }
				if err := decode(args, &in); err != nil {
					return "", err
				}
				if strings.TrimSpace(in.ID) == "" {
					return "", errors.New("say which memory to close, by its id from search_memory")
				}
				m, err := c.GlobalMemory().ResolveMemory(ctx, in.ID, in.Why)
				if err != nil {
					return "", err
				}
				return describeResolved(m), nil
			},
		},
		{
			Name: "add_project",
			Description: "Add a project: a git repository already on this machine (path), or one cloned from a git " +
				"URL first (url), into ~/src/<name> unless path says where. A folder that isn't a git repository " +
				"is refused, saying what making it one would commit and leave out: tell the user, and only once " +
				"they agree, call again with init, which runs git init there and commits its files.",
			Schema: object(nil, map[string]any{
				"path": str("the repository's folder; with url, the folder to clone into"),
				"url":  str("a git URL to clone, like https://github.com/owner/repo"),
				"name": str("the project's name: lowercase letters, digits and hyphens; the folder's or repository's name by default"),
				"init": map[string]any{"type": "boolean", "description": "make path, a folder that isn't a git repository, one (git init, its files as the first commit); only once the user agreed"},
			}),
			Run: func(args json.RawMessage) (string, error) {
				var in struct {
					Path, URL, Name string
					Init            bool
				}
				if err := decode(args, &in); err != nil {
					return "", err
				}
				p, err := c.HomeAddProject(ctx, api.HomeAddProjectRequest{Path: in.Path, URL: in.URL, Name: in.Name, Init: in.Init})
				if err != nil {
					return "", fmt.Errorf("%w%s", err, skippedLines(err))
				}
				return fmt.Sprintf("Added %s, at %s, on %s.", p.Name, p.Root, p.Branch), nil
			},
		},
	}
}

// describeProjects is list_projects' answer: one line a project, with what
// its agents are doing.
// homeSetGoalTool is the Home chat's set_goal: tell_agent's goal, naming
// the project.
func homeSetGoalTool(ctx context.Context, c *api.Client, project map[string]any) mcp.Tool {
	return mcp.Tool{
		Name: "set_goal",
		Description: "Set, change or clear the goal of one of a project's agents that already exists. A working agent reads it " +
			"mid-work; an idle or finished one goes back to work on it. A new goal replaces the one it had, with its whole budget.",
		Schema: object([]string{"project", "agent"}, merge(map[string]any{
			"project":    project,
			"agent":      str("its name, like agent-03"),
			"clear_goal": map[string]any{"type": "boolean", "description": "clear its goal instead: AgentBox stops checking it"},
		}, goalParams())),
		Run: func(args json.RawMessage) (string, error) {
			var in struct {
				Project, Agent string
				goalArgs
			}
			if len(args) > 0 {
				if err := json.Unmarshal(args, &in); err != nil {
					return "", err
				}
			}
			if strings.TrimSpace(in.Project) == "" || strings.TrimSpace(in.Agent) == "" {
				return "", errors.New("name the project and the agent")
			}
			ref := in.Project + "/" + in.Agent
			return runSetGoal(in.goalArgs, in.Agent,
				func(spec api.GoalSpec) (api.GoalResult, error) { return c.SetGoal(ctx, ref, spec) },
				func() (api.GoalResult, error) { return c.ClearGoal(ctx, ref) })
		},
	}
}

func describeProjects(ctx context.Context, c *api.Client, projects []api.Project) string {
	if len(projects) == 0 {
		return "There are no projects yet. Add one with add_project."
	}
	var b strings.Builder
	for _, p := range projects {
		fmt.Fprintf(&b, "- %s: %s, on %s", p.Name, p.Root, dash(p.Branch))
		if fleet, err := c.Fleet(ctx, p.Name); err == nil {
			running := 0
			for _, f := range fleet.Agents {
				if f.State == "running" {
					running++
				}
			}
			fmt.Fprintf(&b, "; %d agents, %d running", len(fleet.Agents), running)
		}
		b.WriteString("\n")
	}
	return strings.TrimSpace(b.String())
}
