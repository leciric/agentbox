package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strings"
	"sync"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/image"
	"agentbox/internal/state"
)

// "Keep Claude Code up to date" and "Keep Codex up to date" (each on by
// default): new releases without an AgentBox release. While one is on, the
// daemon asks npm for the newest Claude Code and claude-agent-acp (or Codex
// and codex-acp) as it starts, every hour and when
// you press Check now, and moves the base image's copies on in place the way
// a tools.txt bump is (image.UpdateTools): a copy of the base gets them, every
// tool's check from tools.txt runs, and the copy is swapped in only if all
// pass. The versions it moved to are recorded in state (tool_versions), never
// in tools.txt, whose pins stay the floor (image.Overrides): a pin moved past
// them takes over. A failure leaves the base and the recorded versions as
// they were and says why in Settings; unlike a failed tools.txt bump it asks
// for no rebuild, since the base works as it is. The versions that failed are
// remembered (toolFailure), and the hourly check leaves them alone until npm
// has others or you press Check now: trying them copies the whole base image,
// or downloads Claude Code again for the leads. Turning it off forgets the
// versions, which puts the base back on the pins (updateBaseTools).
//
// Agents made after an update start on the new base. One that already exists
// gets the versions when its chat starts its adapter (agent.ChatCommand), and
// a running chat restarts on them before its next turn, never during one
// (chat.ToolUpdated).
//
// Leads, the Home chat among them, run the tool's adapter from AgentBox's
// tools directory on the host, not from the base image. Once the versions are
// recorded, the same job moves the adapter there to them too
// (agent.Manager.UpdateLeadTools): installed beside the one in use, checked,
// and swapped in only if it passes, after which a lead's running chat
// restarts on it between turns (chat.LeadToolUpdated). That runs whether or
// not the base needed moving, so a host whose update failed, or whose
// adapter was installed after, catches up at the next check. Turning the
// setting off puts it back on the pin as well. A lead's update that fails
// leaves its adapter as it was and says why in Settings beside the agents'.
// The model menu of the Claude Code they then run is read next (claudemenu.go).

// autoUpdate is an AI tool AgentBox can keep up to date past its pins.
// OpenCode could join with an entry, and a setting.
type autoUpdate struct {
	tool    string // as agents name it: "claude"
	setting string // the flag that turns it on, on unless turned off (FlagOn)
	// packages are what it moves on, by mise's name and npm's. The first is
	// the tool itself, whose version Settings shows.
	packages []autoPackage
}

type autoPackage struct{ name, npm string }

var claudeAutoUpdate = autoUpdate{
	tool:    "claude",
	setting: state.SettingClaudeCodeAutoUpdate,
	packages: []autoPackage{
		{"claude", "@anthropic-ai/claude-code"},
		{"npm:@agentclientprotocol/claude-agent-acp", "@agentclientprotocol/claude-agent-acp"},
	},
}

// codexAutoUpdate: mise's "codex" is the aqua build of OpenAI's GitHub
// releases, which carry the same version numbers as @openai/codex on npm.
var codexAutoUpdate = autoUpdate{
	tool:    "codex",
	setting: state.SettingCodexAutoUpdate,
	packages: []autoPackage{
		{"codex", "@openai/codex"},
		{"npm:@agentclientprotocol/codex-acp", "@agentclientprotocol/codex-acp"},
	},
}

var autoUpdates = []autoUpdate{claudeAutoUpdate, codexAutoUpdate}

func (u autoUpdate) names() []string {
	names := make([]string, 0, len(u.packages))
	for _, p := range u.packages {
		names = append(names, p.name)
	}
	return names
}

const (
	// toolUpdateInterval is how often the daemon looks for newer versions.
	// A check that finds nothing new is two small requests a tool and a look
	// at the image's record: no copy of the image, no chat restarted.
	toolUpdateInterval = time.Hour
	// toolUpdateRetry is how soon it looks again when another job held the
	// base image.
	toolUpdateRetry = 5 * time.Minute
	// defaultNPMRegistry is where it looks (Config.NPMRegistry).
	defaultNPMRegistry = "https://registry.npmjs.org"
)

// toolUpdates is what the daemon is doing about them, by autoUpdate.tool.
type toolUpdates struct {
	mu       sync.Mutex
	checking map[string]bool   // a check, or the update it started, runs
	job      map[string]string // the update's job
	// leadErr is why moving the leads' adapter last failed, "" when it
	// didn't: kept until the next try.
	leadErr map[string]string
	now     chan struct{} // pokes watchToolUpdates to check at once
}

func newToolUpdates() *toolUpdates {
	return &toolUpdates{checking: map[string]bool{}, job: map[string]string{}, leadErr: map[string]string{}, now: make(chan struct{}, 1)}
}

func (t *toolUpdates) poke() {
	select {
	case t.now <- struct{}{}:
	default:
	}
}

// begin marks a check of tool as running: false when one already is.
func (t *toolUpdates) begin(tool string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.checking[tool] {
		return false
	}
	t.checking[tool] = true
	return true
}

func (t *toolUpdates) end(tool string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.checking, tool)
	delete(t.job, tool)
}

// watchToolUpdates checks as the daemon starts, every toolUpdateInterval
// after, and when poked: by Check now, turning a setting on, or a retry.
func (s *Server) watchToolUpdates(ctx context.Context) {
	tick := time.NewTicker(toolUpdateInterval)
	defer tick.Stop()
	for {
		for _, u := range autoUpdates {
			s.checkToolUpdate(ctx, u)
		}
		// Whether or not that is on: the pins move too, with an AgentBox
		// release. While an update runs, it reads the menu as it ends.
		s.refreshClaudeMenu(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-s.toolUpdates.now:
		}
	}
}

// checkToolUpdate looks for newer versions of u's packages, while u is on
// and no check of it runs, and starts moving the base image to them when
// there are.
func (s *Server) checkToolUpdate(ctx context.Context, u autoUpdate) {
	if s.beginToolCheck(ctx, u) {
		s.runToolCheck(ctx, u, false)
	}
}

// checkToolUpdateNow is Check now, which tries versions that failed again:
// the check is marked running before this returns, so the settings it answers
// with say so.
func (s *Server) checkToolUpdateNow(u autoUpdate) {
	if ctx := s.background(); s.beginToolCheck(ctx, u) {
		go func() {
			s.runToolCheck(ctx, u, true)
			s.refreshClaudeMenu(ctx)
		}()
	}
}

// toolFailure is the versions of a tool that failed to install or to pass
// their checks, by package, and why: kept in a setting so that a daemon
// starting again doesn't try them either.
type toolFailure struct {
	Versions map[string]string `json:"versions"`
	Error    string            `json:"error"`
}

// The two places an update can fail, each with a failure of its own: the
// agents' base image and what leads run on the host.
const (
	toolFailedBase  = "tool_update_failed_base_"
	toolFailedLeads = "tool_update_failed_leads_"
)

// versionsOf are u's packages' versions among want, "" for one on its pin.
func (u autoUpdate) versionsOf(want map[string]string) map[string]string {
	out := map[string]string{}
	for _, p := range u.packages {
		out[p.name] = want[p.name]
	}
	return out
}

// toolFailed is why want failed at where before, or "" when it didn't: other
// versions, a newer release among them, are worth trying.
func (s *Server) toolFailed(ctx context.Context, where string, u autoUpdate, want map[string]string) string {
	raw, err := s.store.Setting(ctx, where+u.tool)
	if err != nil || raw == "" {
		return ""
	}
	var f toolFailure
	if json.Unmarshal([]byte(raw), &f) != nil || !maps.Equal(f.Versions, u.versionsOf(want)) {
		return ""
	}
	return cmp.Or(f.Error, "these versions failed before")
}

// recordToolFailure remembers that want failed at where, or with a nil err
// that nothing does. ctx is the job's: one that was cancelled, as the daemon
// stopping does, says nothing about the versions.
func (s *Server) recordToolFailure(ctx context.Context, where string, u autoUpdate, want map[string]string, failed error) {
	if failed != nil && ctx.Err() != nil {
		return
	}
	ctx = context.WithoutCancel(ctx)
	if failed == nil {
		if err := s.store.DeleteSetting(ctx, where+u.tool); err != nil {
			s.logf("forgetting %s's failed versions: %v", u.tool, err)
		}
		return
	}
	raw, err := json.Marshal(toolFailure{Versions: u.versionsOf(want), Error: failed.Error()})
	if err == nil {
		err = s.store.SetSetting(ctx, where+u.tool, string(raw))
	}
	if err != nil {
		s.logf("recording %s's failed versions: %v", u.tool, err)
	}
}

func (s *Server) beginToolCheck(ctx context.Context, u autoUpdate) bool {
	if on, err := s.store.FlagOn(ctx, u.setting); err != nil || !on {
		return false
	}
	return s.toolUpdates.begin(u.tool)
}

// runToolCheck is the check beginToolCheck began, and ends it. force tries
// versions that failed before again.
func (s *Server) runToolCheck(ctx context.Context, u autoUpdate, force bool) {
	started := false
	defer func() {
		if !started {
			s.toolUpdates.end(u.tool)
		}
	}()
	now := time.Now()
	latest := map[string]string{}
	for _, p := range u.packages {
		v, err := s.npmLatest(ctx, p.npm)
		if err != nil {
			s.recordToolCheck(ctx, u, nil, now, fmt.Errorf("asking npm for the newest %s: %w", p.npm, err))
			return
		}
		latest[p.name] = v
	}
	// What the base would have: the newest of each, where it is newer than
	// its pin.
	want, err := s.store.ToolOverrides(ctx)
	if err != nil {
		return
	}
	before := maps.Clone(want)
	for _, p := range u.packages {
		if v := latest[p.name]; image.NewerVersion(v, image.Overrides(nil).Version(p.name)) {
			want[p.name] = v
		} else {
			delete(want, p.name)
		}
	}
	// moved says the versions recorded for u change, which the Home chat on
	// the user's computer, sent them as it starts, restarts for.
	moved := false
	for _, p := range u.packages {
		moved = moved || want[p.name] != before[p.name]
	}
	plan, _, err := s.basePlanWith(ctx, want)
	if err != nil {
		s.recordToolCheck(ctx, u, latest, now, fmt.Errorf("reading the base image: %w", err))
		return
	}
	switch plan.Action {
	case image.NeedsBuild, image.NeedsRebuild:
		s.recordToolCheck(ctx, u, latest, now, errors.New("the agents' base image needs building first: Setup offers it"))
		return
	case image.UpToDate:
		s.recordToolVersions(ctx, u, want, latest, now, nil)
		if !s.manager(nil).LeadToolsBehind(ctx, u.tool) {
			return
		}
		// The agents have them; the leads' adapter is behind.
		if why := s.toolFailed(ctx, toolFailedLeads, u, want); why != "" && !force {
			s.toolUpdates.setLeadErr(u.tool, why)
			return
		}
		j, err := s.jobs.start("tool-update", u.tool, func(ctx context.Context, log io.Writer) (any, error) {
			defer s.toolUpdates.end(u.tool)
			s.logf("job tool-update started")
			return nil, s.updateLeadTools(ctx, u, log, false)
		})
		if err != nil {
			return
		}
		started = true
		s.toolUpdates.setJob(u.tool, j.info.ID)
		return
	}
	if why := s.toolFailed(ctx, toolFailedBase, u, want); why != "" && !force {
		s.recordToolCheck(ctx, u, latest, now, errors.New(why))
		return
	}
	if err := s.refuseGuest("updating the base image"); err != nil {
		s.recordToolCheck(ctx, u, latest, now, err)
		return
	}
	if s.disk != nil && s.diskStatus().Level == agent.DiskFull {
		s.recordToolCheck(ctx, u, latest, now, errors.New("the disk is too full to copy the base image"))
		return
	}
	if !s.claimImage() {
		// A build, or tools.txt's own update, has it: once it's done.
		time.AfterFunc(toolUpdateRetry, s.toolUpdates.poke)
		return
	}
	j, err := s.jobs.start("tool-update", image.SnapshotRef(), func(ctx context.Context, log io.Writer) (any, error) {
		revert := false
		defer func() {
			s.releaseImage()
			s.toolUpdates.end(u.tool)
			if revert {
				// Turned off while it ran: back to the pins, now the image is free.
				s.updateBaseTools(s.background())
				_ = s.updateLeadTools(s.background(), u, io.Discard, false)
			}
		}()
		s.logf("job tool-update started")
		// Another job may have changed the image since the plan was made.
		plan, _, err := s.basePlanWith(ctx, want)
		if err == nil && plan.Action == image.NeedsTools {
			err = image.UpdateTools(ctx, s.cfg.Incus, s.cfg.User, plan, log)
		}
		if err != nil {
			s.logf("job tool-update failed: %v", err)
			_, _ = fmt.Fprintf(log, "==> %v\n==> Agents keep the versions they have\n", err)
			s.recordToolFailure(ctx, toolFailedBase, u, want, err)
			s.recordToolCheck(context.WithoutCancel(ctx), u, latest, now, err)
			return nil, err
		}
		s.recordToolFailure(ctx, toolFailedBase, u, want, nil)
		if on, err := s.store.FlagOn(ctx, u.setting); err == nil && !on {
			revert = true
			return nil, fmt.Errorf("keeping %s up to date was turned off while it updated", u.tool)
		}
		s.recordToolVersions(ctx, u, want, latest, now, nil)
		s.chat.ToolUpdated(u.tool)
		// The agents have them; now the leads. Theirs failing leaves the
		// agents' update done, and Settings says so.
		_ = s.updateLeadTools(ctx, u, log, moved)
		return map[string]string{"snapshot": image.SnapshotRef(), "toolsVersion": plan.ToolsVersion}, nil
	})
	if err != nil {
		s.releaseImage()
		s.recordToolCheck(ctx, u, latest, now, err)
		return
	}
	started = true
	s.toolUpdates.setJob(u.tool, j.info.ID)
}

// setJob records the job a running check of tool started.
func (t *toolUpdates) setJob(tool, id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.checking[tool] {
		t.job[tool] = id
	}
}

// updateLeadTools moves what leads run on the host to the versions recorded
// for u (agent.Manager.UpdateLeadTools), remembers why it failed for
// Settings, and has leads' running chats restart on the new versions between
// turns, only when a version did change: something here was moved, or moved
// says the recorded versions did, which the Home chat on the user's computer
// is sent as it starts (agent.Manager.LeadPackage).
func (s *Server) updateLeadTools(ctx context.Context, u autoUpdate, log io.Writer, moved bool) error {
	want, werr := s.store.ToolOverrides(ctx)
	changed, err := s.manager(s.cfg.Log).UpdateLeadTools(ctx, u.tool, log)
	if werr == nil {
		s.recordToolFailure(ctx, toolFailedLeads, u, want, err)
	}
	why := ""
	if err != nil {
		why = err.Error()
		s.logf("keeping %s up to date for project chats: %v", u.tool, err)
	}
	s.toolUpdates.setLeadErr(u.tool, why)
	if changed || moved {
		s.chat.LeadToolUpdated(u.tool)
	}
	if err == nil && u.tool == claudeAutoUpdate.tool {
		// The menu the models of this Claude Code are chosen from.
		s.refreshClaudeMenu(ctx)
	}
	return err
}

// setLeadErr says why the leads' tools are behind, or with "" that they
// aren't.
func (t *toolUpdates) setLeadErr(tool, why string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if why == "" {
		delete(t.leadErr, tool)
	} else {
		t.leadErr[tool] = why
	}
}

// recordToolVersions records that the base image runs want, which latest
// found at the check made at.
func (s *Server) recordToolVersions(ctx context.Context, u autoUpdate, want, latest map[string]string, at time.Time, failed error) {
	for _, p := range u.packages {
		v := state.ToolVersion{Name: p.name, Version: want[p.name], Latest: latest[p.name], CheckedAt: at}
		if failed != nil {
			v.Error = failed.Error()
		}
		if err := s.store.SetToolVersion(ctx, v); err != nil {
			s.logf("recording %s's version: %v", p.name, err)
		}
	}
}

// recordToolCheck records a check that changed nothing, failed saying why:
// the versions the base runs stay what they were. latest is nil when the
// check didn't get as far as finding them.
func (s *Server) recordToolCheck(ctx context.Context, u autoUpdate, latest map[string]string, at time.Time, failed error) {
	s.logf("keeping %s up to date: %v", u.tool, failed)
	known, err := s.store.ToolVersions(ctx)
	if err != nil {
		return
	}
	want := map[string]string{}
	newest := map[string]string{}
	for _, p := range u.packages {
		want[p.name] = known[p.name].Version
		newest[p.name] = cmp.Or(latest[p.name], known[p.name].Latest)
	}
	s.recordToolVersions(ctx, u, want, newest, at, failed)
}

// setToolAutoUpdate turns u on, which checks at once, or off, which forgets
// the versions it moved to and puts the base image back on the pins.
func (s *Server) setToolAutoUpdate(ctx context.Context, u autoUpdate, on bool) error {
	if err := s.store.SetFlag(ctx, u.setting, on); err != nil {
		return err
	}
	if on {
		s.checkToolUpdateNow(u)
		return nil
	}
	before, err := s.store.ToolOverrides(ctx)
	if err != nil {
		return err
	}
	moved := false
	for _, name := range u.names() {
		moved = moved || before[name] != ""
	}
	if err := s.store.ForgetToolVersions(ctx, u.names()...); err != nil {
		return err
	}
	s.chat.ToolUpdated(u.tool)
	go s.updateBaseTools(s.background())
	go func() { _ = s.updateLeadTools(s.background(), u, io.Discard, moved) }()
	return nil
}

// npmLatest is the version npm's latest tag points at for pkg.
func (s *Server) npmLatest(ctx context.Context, pkg string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	url := strings.TrimSuffix(cmp.Or(s.cfg.NPMRegistry, defaultNPMRegistry), "/") + "/" + pkg + "/latest"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s answered %s", url, resp.Status)
	}
	var body struct {
		Version string `json:"version"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return "", fmt.Errorf("reading %s: %w", url, err)
	}
	if !image.NewerVersion(body.Version, "0.0.0") {
		return "", fmt.Errorf("%s gave no version", url)
	}
	return body.Version, nil
}

// toolAutoUpdate is u as Settings shows it.
func (s *Server) toolAutoUpdate(ctx context.Context, u autoUpdate) (api.ToolAutoUpdate, error) {
	on, err := s.store.FlagOn(ctx, u.setting)
	if err != nil {
		return api.ToolAutoUpdate{}, err
	}
	known, err := s.store.ToolVersions(ctx)
	if err != nil {
		return api.ToolAutoUpdate{}, err
	}
	name := u.packages[0].name
	v := known[name]
	out := api.ToolAutoUpdate{On: on, Pinned: image.Overrides(nil).Version(name), Latest: v.Latest, Error: v.Error}
	if !v.CheckedAt.IsZero() {
		out.CheckedAt = &v.CheckedAt
	}
	// What the base image really has, which is what new agents get.
	read, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if installed, err := image.InstalledBuild(read, s.cfg.Incus); err == nil {
		for _, spec := range installed.Tools {
			if (image.Tool{Spec: spec}).Name() == name {
				out.Installed = strings.TrimPrefix(spec, name+"@")
			}
		}
	}
	// What leads run from AgentBox's tools directory on the host.
	out.Leads = s.manager(nil).LeadToolVersion(ctx, u.tool)
	s.toolUpdates.mu.Lock()
	out.Checking, out.Job = s.toolUpdates.checking[u.tool], s.toolUpdates.job[u.tool]
	out.LeadsError = s.toolUpdates.leadErr[u.tool]
	s.toolUpdates.mu.Unlock()
	return out, nil
}
