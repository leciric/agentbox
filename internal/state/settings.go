package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"agentbox/internal/api"
)

// Settings that belong to the installation rather than to one project. Unlike
// a project's Claude Code account or media retention, the model new agents
// start on says what you want your agents to cost and be capable of, which
// doesn't change from one repository to the next — and the control for it
// lives on the overview, a page that spans every project.
const (
	// SettingDefaultClaudeModel is the "model" chat option new Claude Code
	// agents are seeded with. Empty means DefaultClaudeModel. It is the
	// agents' half of Settings: the lead's chat has its own,
	// SettingDefaultLeadModel. The key keeps its old name because it has
	// always been the agents' — the lead never read it — so splitting the two
	// moved nothing.
	SettingDefaultClaudeModel = "default_claude_model"
	// SettingCloneFolder is where projects added from a link are cloned
	// (Settings.CloneFolder); empty is ~/src.
	SettingCloneFolder = "clone_folder"
	// SettingDefaultAgentContextWindow is the context window (D91) new Claude
	// Code agents start with: "" for the installation's compact window, which
	// is what every agent had before this setting, or ClaudeFullWindow as a
	// count of tokens for the model's whole window. Like the model it is
	// applied once, at creation.
	SettingDefaultAgentContextWindow = "default_agent_context_window"
	// SettingDefaultLeadModel is the model a project's lead chats on when its
	// composer hasn't chosen one. Empty means Claude Code's own default, which
	// is what every lead ran on before this setting existed. Unlike the
	// agents' default it isn't copied into the chat: a lead is made once and
	// lives as long as its project, so a change here reaches it the next time
	// its adapter starts.
	SettingDefaultLeadModel = "default_lead_model"
	// SettingDefaultLeadContextWindow is SettingDefaultAgentContextWindow for
	// the lead's chat, read the way SettingDefaultLeadModel is.
	SettingDefaultLeadContextWindow = "default_lead_context_window"
	// SettingDefaultLeadEffort is the "effort" chat option the lead's chat
	// falls back to, and SettingDefaultLeadMode its permission mode ("mode"),
	// both read the way SettingDefaultLeadModel is. Empty means Claude Code's
	// own default.
	SettingDefaultLeadEffort = "default_lead_effort"
	SettingDefaultLeadMode   = "default_lead_mode"
	// SettingClaudeModelChoices is the model menu the Claude Code adapter last
	// advertised, as JSON. AgentBox never invents a model list here — it
	// arrives over ACP, per account — so this remembers the real one between
	// sessions and gives the overview something true to offer. A reader of
	// this setting sees only what the adapter sent; MergePinnedClaudeModels
	// adds AgentBox's small pinned list (D69) on top, at every place the menu
	// is shown.
	SettingClaudeModelChoices = "claude_model_choices"
	// SettingEnforceAgentDefaults says whether the lead must create every
	// Claude Code agent on exactly SettingDefaultClaudeModel and
	// SettingDefaultAgentContextWindow ("1"), or may go cheaper for an easy
	// task, never above them (off, the default). agent.CheckLeadChoice.
	SettingEnforceAgentDefaults = "enforce_agent_defaults"
	// SettingDefaultClaudeEffort is the "effort" chat option new Claude Code
	// agents are seeded with. Empty means DefaultClaudeEffort.
	SettingDefaultClaudeEffort = "default_claude_effort"
	// SettingClaudeEffortChoices is the effort menu the Claude Code adapter
	// last advertised, as JSON, remembered for the same reason as the model
	// menu and with one caveat the model list doesn't have: the adapter sends
	// the levels "available for this model", and a model can have none at all
	// (Haiku 4.5 sent none; Haiku 5.5 sends them all). So this is the levels Claude Code
	// has been seen to name, not a promise about one model.
	SettingClaudeEffortChoices = "claude_effort_choices"
	// SettingClaudeModeChoices is the permission-mode menu the Claude Code
	// adapter last advertised, as JSON, remembered so Settings can offer the
	// lead's default mode with no chat running.
	SettingClaudeModeChoices = "claude_mode_choices"
	// SettingOpenCodeModelChoices is the model menu OpenCode last advertised,
	// as JSON, remembered for the same reason as the Claude Code menus: which
	// models OpenCode can run depends on which providers the login has keys
	// for, so the only honest list is one OpenCode itself named. It arrives
	// either from an OpenCode chat's ACP session or from `opencode models`
	// (internal/opencode), and its values are OpenCode's "provider/model" ids.
	SettingOpenCodeModelChoices = "opencode_model_choices"
	// SettingOpenCodeVersion is which OpenCode an installation runs: "1" for
	// the one the base image pins, "2" for OpenCode 2, installed beside it as
	// `opencode2`. Empty is "1", which is what every installation ran before
	// the setting existed, so an installation that does not choose stays
	// exactly where it was. "2" needs nothing from the image: each agent installs
	// OpenCode 2 itself the first time it starts on it.
	SettingOpenCodeVersion = "opencode_version"
	// SettingCursorModelChoices is Cursor's model menu, as JSON, remembered
	// for the same reason: which models a Cursor account can run is Cursor's
	// answer. It arrives from a Cursor chat's ACP session or from the
	// adapter's `models` command run on the host (internal/cursor), and each
	// choice carries the effort levels that model takes (in its Description,
	// see daemon.cursorChoices), since Cursor's levels differ by model.
	SettingCursorModelChoices = "cursor_model_choices"
	// SettingDefaultCursorModel and SettingDefaultCursorEffort are the model
	// and effort new Cursor agents start on, in Cursor's own names. Empty is
	// Cursor's "Auto" and the model's own default level.
	SettingDefaultCursorModel  = "default_cursor_model"
	SettingDefaultCursorEffort = "default_cursor_effort"
	// SettingGeminiModelChoices is Gemini CLI's model menu, as JSON,
	// remembered for the same reason: it is the one a Gemini CLI session
	// names, which arrives from a chat's ACP session or from asking Gemini
	// CLI on the host for one (daemon/gemini.go).
	SettingGeminiModelChoices = "gemini_model_choices"
	// SettingDefaultGeminiModel is the model new Gemini CLI agents start on,
	// in Gemini CLI's own ids. Empty is its "auto".
	SettingDefaultGeminiModel = "default_gemini_model"
	// SettingCopilotModelChoices and SettingDefaultCopilotModel are the same
	// for GitHub Copilot CLI (daemon/copilot.go). Empty is Copilot's own
	// default model.
	SettingCopilotModelChoices = "copilot_model_choices"
	SettingDefaultCopilotModel = "default_copilot_model"
	// SettingCodexModelChoices is Codex's model menu, as JSON, each model
	// with the reasoning efforts it takes: the catalog of the Codex agents
	// run, asked of it on the host (agent.CodexModels, daemon/codex.go), the
	// way Cursor's is, since a session's menu has only its running model's
	// levels.
	SettingCodexModelChoices = "codex_model_choices"
	// SettingLastAgentPick is the tool, model and effort the app's New agent
	// dialog last created an agent with, as JSON ({"ai", "model", "effort"}),
	// which the dialog opens on in a project that names no tool. It is the
	// installation's, like the Settings → Models defaults it comes before.
	SettingLastAgentPick = "last_agent_pick"
	// SettingFirstRun is "1" while the app's first-run screen is still to be
	// gone through: written only into a database made just now
	// (freshInstallSettings), so an installation that already existed never
	// shows it, and removed once it is finished or skipped.
	SettingFirstRun = "first_run"
	// SettingImageAndroid, SettingImageCodex, SettingImageOpenCode and
	// SettingImageDevCaches are the
	// optional components the base image is built with, stored as flags. They
	// belong to the installation for the same reason the model does: there is
	// one base image, and every project's agents are copied from it. All are
	// off until someone turns them on, so a first build is the small one.
	SettingImageAndroid   = "image_android"
	SettingImageCodex     = "image_codex"
	SettingImageOpenCode  = "image_opencode"
	SettingImageDevCaches = "image_dev_caches"
	// SettingImageIncus is whether the base image is built with Incus itself,
	// so a project that turns on nesting (Project.Nesting) has something to
	// nest: an agent can then run a real Incus daemon of its own inside its
	// container, to test AgentBox features that touch agent machines.
	SettingImageIncus = "image_incus"
	// SettingAppearance is what AgentBox wears: api.AppearanceFollow (the
	// desktop theme this machine is running, in its own window and on every
	// agent's desktop), api.AppearanceLight or api.AppearanceDark for its
	// own colours one way round or the other, or api.AppearanceDracula or
	// api.AppearanceDeepOcean, the themes AgentBox carries itself. Unlike the image flags above it
	// has a default that isn't the zero value, which is why it is read with
	// Appearance rather than Setting: a machine running Omarchy should match
	// the desktop around it without anyone having found a switch, and a
	// machine running anything else sees no difference, because there is then
	// no theme to follow.
	//
	// The key is still follow_host_theme, and so are its two old values: this
	// used to be a yes/no flag, and "0" — the switch turned off — is exactly
	// what api.AppearanceDark means. An installation that turned it off before
	// this setting grew keeps the look it chose, with nothing to migrate.
	SettingAppearance = "follow_host_theme"
	// SettingResumeAfterLimit says whether a chat whose turn was cut short by
	// a Claude usage limit carries on by itself once the limit resets. It
	// belongs to the installation because the limit does: it is the account's,
	// shared by every agent on it, so waiting for it is not a per-project
	// choice. On until somebody turns it off, so it is read with FlagOn rather
	// than Flag.
	SettingResumeAfterLimit = "resume_after_limit"
	// SettingContinueAfterRestart says whether the chats AgentBox stopped in
	// the middle of a turn — an update, a crash, a quit, a reboot — carry
	// that turn on when the daemon starts again (running_turns). Like
	// SettingResumeAfterLimit it is the installation's and on until turned
	// off, read with FlagOn.
	SettingContinueAfterRestart = "continue_after_restart"
	// SettingCompactIdleChats says whether a Claude Code chat left idle past
	// its prompt cache's lifetime carries on from a summary, so the next
	// message doesn't re-send the whole context uncached
	// (internal/chat/idlecompact.go). Installation-wide, like the two above,
	// and on until turned off (FlagOn).
	SettingCompactIdleChats = "compact_idle_chats"
	// SettingFewerWorkersForMemory says whether a heavy command (a build, a
	// test run) starts with fewer workers when the VM's memory is short
	// (agent.MemoryWorkers). On until turned off, read with FlagOn; off, a
	// command's workers are its share of the cores alone.
	SettingFewerWorkersForMemory = "fewer_workers_for_memory"
	// SettingCreditAITool says whether agents' commits and pull requests may
	// credit the AI tool that wrote them: its Co-authored-by trailer and its
	// "Generated with …" line. Off until somebody turns it on (Flag), and
	// written into each agent's tool configuration and git hooks as it starts
	// (internal/agent/attribution.go).
	SettingCreditAITool = "credit_ai_tool"
	// SettingBuiltWithBadge says whether agents end their pull requests'
	// descriptions with a small "Built with AgentBox" line and badge. Off
	// until somebody turns it on (Flag), and read as an agent's brief is
	// rendered.
	SettingBuiltWithBadge = "built_with_badge"
	// SettingBuiltWithBadgeOffer is where the one-time offer of the setting
	// above stands: BadgeOfferReady once an agent's pull request has been
	// merged through AgentBox, BadgeOfferDone once the user has answered it
	// (by turning the setting on or off, or by dismissing the card). Empty
	// until the first merge, so the offer is made once and never again.
	SettingBuiltWithBadgeOffer = "built_with_badge_offer"
	// SettingSeenFeatures is the ids of the new features whose dot the app
	// has cleared, one per line (SeeFeature).
	SettingSeenFeatures = "seen_features"
	// SettingForgeGitLab turns GitLab on as a forge (internal/forges): a
	// project whose origin is on gitlab.com, or on a GitLab host AgentBox has
	// a token for, gets its merge requests read, watched and merged, and its
	// agents get GITLAB_TOKEN. Off until somebody turns it on (Flag), until it
	// has run against a real gitlab.com repository.
	SettingForgeGitLab = "forge_gitlab"
	// SettingClaudeCompactWindow is how full a chat's context may get before
	// its AI tool compacts it (D83), as a count of tokens. Empty means
	// DefaultClaudeCompactWindow and "0" means the model's whole window. Named
	// for Claude Code, which it governed first, it now drives Codex's
	// model_auto_compact_token_limit the same way; OpenCode has no absolute
	// compact window to set at all, only knobs relative to the model's own
	// context, so this doesn't reach it. It belongs to the installation
	// because what it saves is the account's usage limit, which every project
	// shares; unlike the model and the effort it applies to agents that
	// already exist, from their next chat.
	SettingClaudeCompactWindow = "claude_compact_window"
	// SettingUpdateCheck says whether the daemon asks once a day whether a
	// newer AgentBox is out. On until somebody turns it off (FlagOn).
	SettingUpdateCheck = "update_check"
	// SettingUpdateChannel is which releases the update check offers:
	// update.ChannelStable or update.ChannelNightly. Empty means the channel
	// the running build came from (update.DefaultChannel).
	SettingUpdateChannel = "update_channel"
	// SettingUsageStats says whether the update check also sends the
	// feature_usage counts. On until somebody turns it off (FlagOn), and
	// never sent while SettingUpdateCheck is off.
	SettingUsageStats = "usage_stats"
	// SettingErrorReports says whether the app sends a report of each
	// uncaught error by itself. On until somebody turns it off (FlagOn).
	SettingErrorReports = "error_reports"
	// SettingPRWatch says whether the daemon watches every agent's open pull
	// request and tells the agent when it breaks: a conflict with its base,
	// failing checks, changes requested. On until somebody turns it off
	// (FlagOn); a project can override it (Project.PRWatch).
	SettingPRWatch = "pr_watch"
	// SettingMergeWhenGreen says whether the review offers "Resolved — merge
	// when CI is green" (state.MergeWhenGreen), and whether the daemon acts
	// on those marks. Off until somebody turns it on (Flag).
	SettingMergeWhenGreen = "merge_when_green"
	// SettingAgentGPU says whether every agent gets the GPU of AgentBox's VM
	// (agent.FindVMGPU), when it has one. Off until somebody turns it on
	// (Flag). Not #66's gpu_for_agents, which a migration deletes.
	SettingAgentGPU = "agent_gpu"
	// SettingAgentFreezeFrozen is the agents whose machines the experimental
	// "Pause whole agents for memory" (agent_freeze, gone, a migration
	// deletes it) had frozen when a daemon before this one stopped, a JSON
	// list of refs. The daemon thaws them as it starts and deletes it
	// (daemon/leftfrozen.go); nothing writes it any more.
	SettingAgentFreezeFrozen = "agent_freeze_frozen"
	// SettingRestartHold is why what AgentBox didn't carry on as it started
	// waits for the user (daemon/restart.go), a JSON object, until they
	// resume it.
	SettingRestartHold = "restart_hold"
	// SettingBlockFullSuite says whether a Claude Code agent's whole test
	// suite (`go test ./...`, a bare `npm test`) is refused before it runs,
	// with what to run instead (internal/cli/fullsuite.go), unless its
	// project allows them (Project.FullTestSuite). Experimental: off until
	// somebody turns it on (Flag).
	SettingBlockFullSuite = "block_full_suite"
	// SettingCockpitMode says whether the desktop app offers cockpit mode, a
	// view of every project's lead and agent at once for very wide screens.
	// Experimental: off until somebody turns it on (Flag).
	SettingCockpitMode = "cockpit_mode"
	// SettingAdversarialReview says whether an agent's finish with commits
	// gets an adversarial review (api.AdversarialReview,
	// daemon/adversarial.go). Experimental: off until somebody turns it on
	// (Flag).
	SettingAdversarialReview = "adversarial_review"
	// SettingAdversarialReviewRoute is where a failing adversarial verdict
	// goes, an api.AdversarialRoute* value; empty means the lead.
	SettingAdversarialReviewRoute = "adversarial_review_route"
	// SettingAdversarialReviewModel is the model the adversarial reviewer
	// runs on; empty means the finish review's model for the agent's tool.
	SettingAdversarialReviewModel = "adversarial_review_model"
	// SettingMediaRetention is how long a removed agent's media is kept: one
	// of the api.MediaRetention values, empty meaning
	// DefaultMediaRetention. It belongs to the installation rather than to a
	// project, and it replaced projects.media_retention_days, which is no
	// longer read.
	SettingMediaRetention = "media_retention"
	// SettingMaxRunning is how many agents a project runs at once before
	// new ones queue, for every project that hasn't its own number
	// (Project max_running). Empty means DefaultMaxRunning.
	SettingMaxRunning = "max_running_agents"
	// SettingAgentQueue says whether the daemon holds a project to its
	// number of agents at once and gates on file overlap (daemon queue.go).
	// Off until somebody turns it on (Flag): with it off, every create starts
	// at once and nothing scans for overlapping files.
	SettingAgentQueue = "agent_queue"
	// SettingSidebarLayout is UI v2's sidebar's hidden projects,
	// an api.SidebarLayout as JSON; empty is none.
	SettingSidebarLayout = "sidebar_layout"
	// SettingLanguage is the language tag the desktop app speaks
	// (Settings.Language). Empty means api.DefaultLanguage.
	SettingLanguage = "language"
	// SettingTimezone is the IANA timezone the app runs in
	// (Settings.Timezone). Empty means the daemon's own.
	SettingTimezone = "timezone"
	// SettingInstallID is the random UUID the update check sends, so the
	// server can count installations without anything that identifies the
	// machine. Made on the first check or problem report, so an installation
	// that never sends either never has one.
	SettingInstallID = "install_id"
	// SettingComputerID is this computer's ID for its clients (api.LANComputer):
	// random, made the first time a client asks, and kept. Not the install ID,
	// which only the update server sees.
	SettingComputerID = "computer_id"
	// SettingDiskFloorMin and SettingDiskFloorPercent are the free space the
	// disk guard keeps on every disk AgentBox writes to (agent.DiskFloor):
	// bytes, and a percentage of the disk, the larger of the two. Empty means
	// agent.DefaultDiskFloor's.
	SettingDiskFloorMin     = "disk_floor_min"
	SettingDiskFloorPercent = "disk_floor_percent"
	// SettingAgentMemoryShare is the share of the VM's memory, in percent, one
	// agent's machine may have before its processes are killed
	// (agent.MemoryLimit). Empty means agent.DefaultAgentMemoryShare.
	SettingAgentMemoryShare = "agent_memory_share"
	// SettingDiskGuardPaused are the agents the disk guard paused and hasn't
	// resumed yet, as a JSON list of refs, so a daemon restarted while a disk
	// was at its floor still resumes them when there's room again.
	SettingDiskGuardPaused = "disk_guard_paused"
	// SettingAutoStopIdle says whether the daemon stops a running or paused
	// agent once it has gone SettingIdleTime with nothing happening: no chat
	// turn in progress, no running job, no pending question or credential
	// request, no terminal input and no recording. A paused agent counts as
	// idle from when it was paused (state.Agent.PausedAt), since it still
	// holds its RAM and swap either way. Stopping keeps its worktree and
	// branch, like stopping by hand. Off until somebody turns it on, so an
	// installation that has never touched it keeps exactly the behaviour it
	// had before this setting existed.
	SettingAutoStopIdle = "auto_stop_idle"
	// SettingRemoveStopped says whether the daemon removes the machine and
	// worktree of an agent stopped for SettingRemoveStoppedDays, when nothing
	// would be lost (internal/daemon/removestopped.go). The agent stays as a
	// past agent, with its branch, pull request and chat. Off until somebody
	// turns it on.
	SettingRemoveStopped     = "remove_stopped"
	SettingRemoveStoppedDays = "remove_stopped_days"
	// SettingDockerPruneOnStop says whether stopping an agent first frees its
	// Docker space: its build cache and every image no container uses, never
	// its volumes (agent.Manager.PruneDocker). On until somebody turns it off
	// (FlagOn).
	SettingDockerPruneOnStop = "docker_prune_on_stop"
	// SettingIdleTime is how long SettingAutoStopIdle waits, as a count of
	// seconds. Empty means DefaultIdleTime.
	SettingIdleTime = "idle_time"
	// SettingLeadRecheck says whether the daemon wakes each project's chat
	// every SettingLeadRecheckMinutes with a short status of its running
	// agents and its queue, when there is something to act on. Off until the
	// user turns it on.
	SettingLeadRecheck        = "lead_recheck"
	SettingLeadRecheckMinutes = "lead_recheck_minutes"
	// SettingLeadSleep says whether a chat (a project's or an agent's) that
	// sat idle SettingLeadSleepMinutes has its AI tool stopped, until its next turn
	// resumes the session (internal/chat/idle.go). On until somebody turns
	// it off (FlagOn); empty minutes is DefaultLeadSleep.
	SettingLeadSleep        = "lead_sleep"
	SettingLeadSleepMinutes = "lead_sleep_minutes"
	// SettingImageCache says whether agents' Docker pulls Docker Hub's images
	// through the daemon's shared cache. On until somebody turns it off
	// (FlagOn).
	SettingImageCache = "image_cache"
	// SettingImageCacheMax is the most the shared image cache may hold, in
	// bytes. Empty means DefaultImageCacheMax.
	SettingImageCacheMax = "image_cache_max"
	// SettingPackageCache says whether agents' package managers (pnpm, npm,
	// Go, pip, Playwright…) share their caches. On until somebody turns it off
	// (FlagOn).
	SettingPackageCache = "package_cache"
	// SettingPackageCacheMax is the most the shared package caches may hold,
	// in bytes. Empty means DefaultPackageCacheMax.
	SettingPackageCacheMax = "package_cache_max"
	// SettingLocalNodeModules says whether new agents' node_modules are on
	// the VM's disk rather than in their worktrees, where worktrees are in a
	// shared folder. On until somebody turns it off (FlagOn).
	SettingLocalNodeModules = "local_node_modules"
	// SettingIdleReclaim says whether the daemon reclaims idle agents'
	// memory (daemon/idlereclaim.go): an agent idle SettingIdleFreezeAfter has
	// what it left running frozen and its unused file cache given back, woken
	// when touched,
	// and one that finished and stayed idle SettingIdleStopAfter has its
	// machine stopped, On hold (Agent.Hold), started again by the next
	// message or by opening it. On until somebody turns it off (FlagOn): it
	// replaced SettingAutoStopIdle as what frees idle agents' memory.
	SettingIdleReclaim = "idle_reclaim"
	// SettingIdleFreezeAfter and SettingIdleStopAfter are SettingIdleReclaim's
	// waits, as counts of seconds. Empty means DefaultIdleFreezeAfter and
	// DefaultIdleStopAfter.
	SettingIdleFreezeAfter = "idle_freeze_after"
	SettingIdleStopAfter   = "idle_stop_after"
	// SettingAutoCleanup says whether the daemon removes finished agents on
	// its own (daemon/cleanup.go): one whose pull request or branch was
	// merged, or that finished having changed nothing, once it has been idle
	// SettingAutoCleanupIdle, never one with work that is only in it. On until
	// somebody turns it off (FlagOn). A removed agent can be restored.
	SettingAutoCleanup = "auto_cleanup"
	// SettingAutoCleanupIdle is SettingAutoCleanup's wait, as a count of
	// seconds. Empty means DefaultAutoCleanupIdle.
	SettingAutoCleanupIdle = "auto_cleanup_idle"
)

// DefaultAutoCleanupIdle is how long a finished agent stays idle before
// automatic cleanup removes it, when nobody chose: an hour, the time idle
// reclaim gives it before stopping its machine, so a merged agent goes
// about when it would have stopped anyway. Restoring brings one back.
const DefaultAutoCleanupIdle = time.Hour

// AutoCleanup reads "clean up finished agents": on until somebody turns it
// off, and how long an agent must be idle first.
func (s *Store) AutoCleanup(ctx context.Context) (on bool, idle time.Duration, err error) {
	if on, err = s.FlagOn(ctx, SettingAutoCleanup); err != nil {
		return false, 0, err
	}
	raw, err := s.Setting(ctx, SettingAutoCleanupIdle)
	if err != nil {
		return false, 0, err
	}
	idle = DefaultAutoCleanupIdle
	if secs, err := strconv.Atoi(raw); err == nil && secs > 0 {
		idle = time.Duration(secs) * time.Second
	}
	return on, idle, nil
}

// SettingRestoreSnapshotDays is how many days a past agent's restore
// snapshot (package agent's keptRef: its worktree's files, uncommitted ones
// included, as a commit) is kept after it was removed, as a count of days.
// Empty means DefaultRestoreSnapshotDays; 0 keeps them for good.
const SettingRestoreSnapshotDays = "restore_snapshot_days"

// DefaultRestoreSnapshotDays is SettingRestoreSnapshotDays' default.
const DefaultRestoreSnapshotDays = 30

// RestoreSnapshotRetention reads SettingRestoreSnapshotDays: how long a past
// agent's restore snapshot is kept, 0 for for good.
func (s *Store) RestoreSnapshotRetention(ctx context.Context) (time.Duration, error) {
	raw, err := s.Setting(ctx, SettingRestoreSnapshotDays)
	if err != nil {
		return 0, err
	}
	days := DefaultRestoreSnapshotDays
	if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
		days = n
	}
	return time.Duration(days) * 24 * time.Hour, nil
}

// The stages of SettingBuiltWithBadgeOffer.
const (
	BadgeOfferReady = "ready"
	BadgeOfferDone  = "done"
)

// OfferBuiltWithBadge makes the offer of the badge setting, once: it does
// nothing when the offer has already been made or answered.
func (s *Store) OfferBuiltWithBadge(ctx context.Context) error {
	v, err := s.Setting(ctx, SettingBuiltWithBadgeOffer)
	if err != nil || v != "" {
		return err
	}
	return s.SetSetting(ctx, SettingBuiltWithBadgeOffer, BadgeOfferReady)
}

// validFeature is what a feature's id in the app's registry looks like.
var validFeature = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// SeeFeature adds id to SettingSeenFeatures, once. One statement, so two
// dots cleared at the same moment can't lose either.
func (s *Store) SeeFeature(ctx context.Context, id string) error {
	if !validFeature.MatchString(id) {
		return fmt.Errorf("invalid feature id %q", id)
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = CASE
			WHEN instr(char(10) || value || char(10), char(10) || ? || char(10)) > 0 THEN value
			ELSE value || char(10) || ? END`, SettingSeenFeatures, id, id, id)
	return err
}

// SeenFeatures reads SettingSeenFeatures, never nil.
func (s *Store) SeenFeatures(ctx context.Context) ([]string, error) {
	v, err := s.Setting(ctx, SettingSeenFeatures)
	if err != nil {
		return nil, err
	}
	seen := []string{}
	for _, id := range strings.Split(v, "\n") {
		if id != "" {
			seen = append(seen, id)
		}
	}
	return seen, nil
}

// The idle reclaim waits, when nobody chose. They were 2, 5 and 10 minutes,
// set when an idle agent's memory went to swap and came back by itself;
// with no swap (19 Nov 2026) freezing gives no memory back, and a stop is a
// machine to boot again and every dev server gone, so each now waits for an
// agent whose user has really left rather than stepped away: a coffee is ten
// minutes, a meeting half an hour, lunch an hour.

// DefaultIdleReclaimAfter is how long an agent's chat is idle before idle
// reclaim takes the file cache its machine hasn't used lately, the first
// tier: nothing is stopped or frozen, and what it reads again comes from the
// disk. Ten minutes, as it costs the agent next to nothing, but two had it
// drop what a user reading a reply was about to have it read again.
const DefaultIdleReclaimAfter = 10 * time.Minute

// DefaultIdleFreezeAfter is how long an agent's chat is idle before idle
// reclaim freezes what it left running: half an hour, so a dev server the
// user is trying by hand, in a browser AgentBox doesn't see, outlives a
// coffee and most meetings.
const DefaultIdleFreezeAfter = 30 * time.Minute

// DefaultIdleStopAfter is how long a finished agent stays idle before idle
// reclaim stops its machine: an hour, time to read what it did, try it and
// ask for a change after lunch without waiting on its machine to start.
const DefaultIdleStopAfter = time.Hour

// IdleReclaim reads "reclaim idle agents' memory": on until somebody turns
// it off, and its two waits, the defaults when nobody chose.
func (s *Store) IdleReclaim(ctx context.Context) (on bool, freezeAfter, stopAfter time.Duration, err error) {
	if on, err = s.FlagOn(ctx, SettingIdleReclaim); err != nil {
		return false, 0, 0, err
	}
	freezeAfter, stopAfter = DefaultIdleFreezeAfter, DefaultIdleStopAfter
	for key, d := range map[string]*time.Duration{SettingIdleFreezeAfter: &freezeAfter, SettingIdleStopAfter: &stopAfter} {
		raw, err := s.Setting(ctx, key)
		if err != nil {
			return false, 0, 0, err
		}
		if secs, err := strconv.Atoi(raw); err == nil && secs > 0 {
			*d = time.Duration(secs) * time.Second
		}
	}
	return on, freezeAfter, stopAfter, nil
}

// DefaultPackageCacheMax is the shared package caches' cap when nobody chose,
// on a disk big enough for it: a few projects' dependencies, Go modules and
// Playwright browsers.
const DefaultPackageCacheMax int64 = 10 << 30

// PackageCache reads the shared package caches' settings: whether they're
// on, and the cap chosen for them in bytes, 0 when nobody chose. The daemon
// fits it to their disk (daemon.fitCacheMax).
func (s *Store) PackageCache(ctx context.Context) (on bool, maxBytes int64, err error) {
	if on, err = s.FlagOn(ctx, SettingPackageCache); err != nil {
		return false, 0, err
	}
	raw, err := s.Setting(ctx, SettingPackageCacheMax)
	if err != nil {
		return false, 0, err
	}
	if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 0 {
		maxBytes = n
	}
	return on, maxBytes, nil
}

// DefaultImageCacheMax is the shared image cache's cap when nobody chose, on
// a disk big enough for it: a handful of development stacks' images, a fraction of what agents pulling
// their own copies used to take.
const DefaultImageCacheMax int64 = 20 << 30

// ImageCache reads the shared image cache's settings: whether it's on, and
// the cap chosen for it in bytes, 0 when nobody chose. The daemon fits it to
// its disk (daemon.fitCacheMax).
func (s *Store) ImageCache(ctx context.Context) (on bool, maxBytes int64, err error) {
	if on, err = s.FlagOn(ctx, SettingImageCache); err != nil {
		return false, 0, err
	}
	raw, err := s.Setting(ctx, SettingImageCacheMax)
	if err != nil {
		return false, 0, err
	}
	if n, err := strconv.ParseInt(raw, 10, 64); err == nil && n > 0 {
		maxBytes = n
	}
	return on, maxBytes, nil
}

// DefaultLeadRecheck is how often the lead is rechecked when nobody chose.
const DefaultLeadRecheck = 20 * time.Minute

// LeadRecheck reads "lead rechecks agents": whether it's on, and how often.
func (s *Store) LeadRecheck(ctx context.Context) (on bool, every time.Duration, err error) {
	if on, err = s.Flag(ctx, SettingLeadRecheck); err != nil {
		return false, 0, err
	}
	every = DefaultLeadRecheck
	raw, err := s.Setting(ctx, SettingLeadRecheckMinutes)
	if err != nil {
		return false, 0, err
	}
	if n, err := strconv.Atoi(raw); err == nil && n > 0 {
		every = time.Duration(n) * time.Minute
	}
	return on, every, nil
}

// DefaultLeadSleep is how long a chat sits idle before its AI tool is
// stopped, when nobody chose: past the five-minute prompt cache, short enough
// that a day of chats nobody writes to doesn't hold the VM's memory.
const DefaultLeadSleep = 15 * time.Minute

// LeadSleep reads "stop idle chats": whether it's on, and after how long.
func (s *Store) LeadSleep(ctx context.Context) (on bool, after time.Duration, err error) {
	if on, err = s.FlagOn(ctx, SettingLeadSleep); err != nil {
		return false, 0, err
	}
	after = DefaultLeadSleep
	raw, err := s.Setting(ctx, SettingLeadSleepMinutes)
	if err != nil {
		return false, 0, err
	}
	if n, err := strconv.Atoi(raw); err == nil && n > 0 {
		after = time.Duration(n) * time.Minute
	}
	return on, after, nil
}

// DefaultIdleTime is how long an agent may go idle before "auto-stop idle
// agents" stops it, when nobody has chosen a time of their own: long enough
// that stepping away for a coffee doesn't lose a running agent, short enough
// that a machine nobody came back to doesn't sit paying rent all night.
const DefaultIdleTime = 2 * time.Hour

// AutoStopIdle reads "auto-stop idle agents": off until somebody turns it on,
// and how long an agent may be idle before it is stopped, DefaultIdleTime
// when nobody chose.
func (s *Store) AutoStopIdle(ctx context.Context) (on bool, idleTime time.Duration, err error) {
	on, err = s.Flag(ctx, SettingAutoStopIdle)
	if err != nil {
		return false, 0, err
	}
	idleTime = DefaultIdleTime
	raw, err := s.Setting(ctx, SettingIdleTime)
	if err != nil {
		return false, 0, err
	}
	if secs, err := strconv.Atoi(raw); err == nil && secs > 0 {
		idleTime = time.Duration(secs) * time.Second
	}
	return on, idleTime, nil
}

// DefaultRemoveStoppedDays is how many days an agent stays stopped before
// "remove stopped agents' machines" removes it, when nobody chose: a week
// is long enough to come back to an agent after a weekend.
const DefaultRemoveStoppedDays = 7

// RemoveStopped reads "remove stopped agents' machines": off until somebody
// turns it on, and after how many days, DefaultRemoveStoppedDays when nobody
// chose.
func (s *Store) RemoveStopped(ctx context.Context) (on bool, days int, err error) {
	on, err = s.Flag(ctx, SettingRemoveStopped)
	if err != nil {
		return false, 0, err
	}
	raw, err := s.Setting(ctx, SettingRemoveStoppedDays)
	if err != nil {
		return false, 0, err
	}
	days = DefaultRemoveStoppedDays
	if n, err := strconv.Atoi(raw); err == nil && n > 0 {
		days = n
	}
	return on, days, nil
}

// DefaultMediaRetention is how long a removed agent's media is kept when
// nobody chose: long enough to look at what it did the day after, short
// enough that a busy installation doesn't pile up recordings.
const DefaultMediaRetention = api.MediaRetentionDay

// MediaRetention reads SettingMediaRetention. Anything that isn't one of the
// choices — never written, or written by a build with other ones — is the
// default.
func (s *Store) MediaRetention(ctx context.Context) (string, error) {
	value, err := s.Setting(ctx, SettingMediaRetention)
	if err != nil {
		return DefaultMediaRetention, err
	}
	if _, _, ok := MediaRetentionPeriod(value); !ok {
		return DefaultMediaRetention, nil
	}
	return value, nil
}

// Language reads SettingLanguage, api.DefaultLanguage when it was never set.
func (s *Store) Language(ctx context.Context) (string, error) {
	value, err := s.Setting(ctx, SettingLanguage)
	if err != nil || value == "" {
		return api.DefaultLanguage, err
	}
	return value, nil
}

// languageTag is the shape of a language tag the app may store: a language
// and an optional region or script, "pt", "pt-BR", "zh-Hant". The daemon
// checks the shape only, never a list: the app owns which languages exist.
var languageTag = regexp.MustCompile(`^[a-z]{2,3}(-[A-Za-z0-9]{2,8})*$`)

// ValidLanguage refuses what can't be a language tag.
func ValidLanguage(tag string) error {
	if !languageTag.MatchString(tag) || len(tag) > 35 {
		return fmt.Errorf("%q isn't a language tag like en-US or pt-BR", tag)
	}
	return nil
}

// MediaRetentionPeriod is how long a retention choice keeps media after its
// agent is gone, and whether it keeps it forever. ok is false for anything
// that isn't a choice. Immediately is a zero period: the media goes with the
// agent.
func MediaRetentionPeriod(value string) (period time.Duration, forever, ok bool) {
	const day = 24 * time.Hour
	switch value {
	case api.MediaRetentionImmediately:
		return 0, false, true
	case api.MediaRetentionDay:
		return day, false, true
	case api.MediaRetentionWeek:
		return 7 * day, false, true
	case api.MediaRetentionMonth:
		return 30 * day, false, true
	case api.MediaRetentionForever:
		return 0, true, true
	}
	return 0, false, false
}

// DefaultClaudeCompactWindow is the context a Claude Code or Codex chat
// compacts at when nobody chose (D83). Every model call sends the whole context
// again, so a session that is left to fill a 1M window costs up to twice as
// much per call as one held here — for an agent working alone for hours, that
// is most of what it spends. It was 200,000 before the installation's own
// settings moved it.
const DefaultClaudeCompactWindow int64 = 500_000

// MinClaudeCompactWindow and MaxClaudeCompactWindow are the bounds Claude Code
// itself holds CLAUDE_CODE_AUTO_COMPACT_WINDOW to. A setting outside them
// would be clamped or ignored behind AgentBox's back, so it is refused here —
// the same bounds are asked of Codex's model_auto_compact_token_limit, which
// has no bounds of its own to violate.
const (
	MinClaudeCompactWindow int64 = 100_000
	MaxClaudeCompactWindow int64 = 1_000_000
)

// ClaudeCompactWindow is the compact window Claude Code and Codex chats run
// with: the setting, or the default when nobody chose. 0 is the model's whole
// window. A value that doesn't parse — written by hand, or by a build that
// stored it differently — is the default rather than an error: a chat must
// still start.
func (s *Store) ClaudeCompactWindow(ctx context.Context) (int64, error) {
	raw, err := s.Setting(ctx, SettingClaudeCompactWindow)
	if err != nil {
		return 0, err
	}
	if raw == "" {
		return DefaultClaudeCompactWindow, nil
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 0 {
		return DefaultClaudeCompactWindow, nil
	}
	return n, nil
}

// ValidClaudeCompactWindow says why a compact window can't be used, or nil.
func ValidClaudeCompactWindow(n int64) error {
	if n == 0 || (n >= MinClaudeCompactWindow && n <= MaxClaudeCompactWindow) {
		return nil
	}
	return fmt.Errorf("a compact window is 0, for the model's whole window, or between %d and %d tokens; %d isn't", MinClaudeCompactWindow, MaxClaudeCompactWindow, n)
}

// DefaultClaudeModel is the model a new Claude Code agent starts on when you
// haven't chosen one: Opus. It was "opus[1m]" until the context window became
// a choice of its own (D91); a stored "opus[1m]" still works, and reads as
// "opus" (ClaudeWindows.NormalizeClaudeModel).
const DefaultClaudeModel = "opus"

// DefaultLeadModel is the model a project's lead is started on in a fresh
// installation. It is seeded into the settings rather than read as a fallback,
// because "" for the lead's model is a choice of its own — Claude Code's own
// default — that the Settings picker still offers (see freshInstallSettings).
const DefaultLeadModel = "opus"

// freshInstallSettings are written once, when the database is created, and
// never on an upgrade (migrate): an installation that already exists keeps
// each setting as it is, unset ones included. They are the settings whose ""
// is not the value a new install should start with. For the context windows
// "" is the installation's compact window, a choice the Settings picker still
// offers as "with default", and for the lead's model it is Claude Code's own
// default, which the picker offers too. Everything else takes its built-in
// default from the code above.
var freshInstallSettings = [][2]string{
	{SettingDefaultAgentContextWindow, strconv.FormatInt(ClaudeFullWindow, 10)},
	{SettingDefaultLeadModel, DefaultLeadModel},
	{SettingDefaultLeadContextWindow, strconv.FormatInt(ClaudeFullWindow, 10)},
	{SettingFirstRun, "1"},
}

// DefaultContextWindow checks a context window chosen as a default in
// Settings, for the chats of a role whose default model is model, and gives
// the value to store: "" for the installation's compact window, which is the
// size it is written as here, or ClaudeFullWindow for the model's whole window,
// which a model without one, like Haiku, can't have. Anything else isn't a
// default a role can hold: the windows between are the compact window's own
// setting.
func (w ClaudeWindows) DefaultContextWindow(model, value string, installation int64) (string, error) {
	n, err := ParseContextWindow(value)
	if err != nil {
		return "", err
	}
	windows := w.ContextWindows(model, installation)
	switch n {
	case 0, windows[0]:
		return "", nil
	case ClaudeFullWindow:
		if windows[len(windows)-1] < ClaudeFullWindow {
			return "", fmt.Errorf("%s has no 1M context window: it only has %s", modelName(model), FormatContextWindow(windows[len(windows)-1]))
		}
		return strconv.FormatInt(ClaudeFullWindow, 10), nil
	}
	return "", fmt.Errorf("a default context window is %s or 1m; %s isn't", FormatContextWindow(windows[0]), FormatContextWindow(n))
}

// DefaultClaudeEffort is how hard a new Claude Code agent thinks when you
// haven't chosen: medium, the setting the installation's owner runs on (it was
// high, one step below the most, D83). Thinking is billed as output, on every
// call of every agent, so the default is the cheapest level that still thinks.
// Unlike the model, the adapter resolves no aliases here — an effort it doesn't
// advertise is refused outright — so this is a value the tool really offers,
// not a preference it works out.
const DefaultClaudeEffort = "medium"

// ChoiceValues reads the values out of a remembered menu, as stored under
// SettingClaudeModelChoices, SettingClaudeEffortChoices or
// SettingOpenCodeModelChoices. Only the values are decoded, so this stays out of the way of whatever else a choice carries. A
// menu written by another build that can't be read is treated as no menu at
// all: there is then nothing true to check against, which is the same position
// as an installation whose chat has never started.
func ChoiceValues(raw string) []string {
	if raw == "" {
		return nil
	}
	var choices []struct {
		Value string `json:"value"`
	}
	if err := json.Unmarshal([]byte(raw), &choices); err != nil {
		return nil
	}
	values := make([]string, 0, len(choices))
	for _, c := range choices {
		if c.Value != "" {
			values = append(values, c.Value)
		}
	}
	return values
}

// pinnedClaudeModel is a model AgentBox knows about and offers on every
// Claude model menu, whether or not a Claude Code adapter has ever
// advertised it for this account. Unlike the remembered menu — otherwise the
// only list AgentBox composes (D45) — this one is fixed and small: adding an
// entry here is a commitment to keep offering it, not a guess at what an
// account can run.
//
// Fable is the model this exists for: the account gates it, so it can never
// earn a place on the remembered menu the way an ordinary model does before
// someone has already typed it once (see ModelByName.tsx). opus[1m] was
// pinned too, until the window became a choice of its own (D91).
//
// Alias is the short name Claude Code's own menu lists it by once the account
// does offer it, like "fable": that entry is the same model, so the pinned
// one would be a second "Fable 5.2" beside it.
type pinnedClaudeModel struct{ Value, Alias, Name string }

var pinnedClaudeModels = []pinnedClaudeModel{
	{Value: "claude-fable-5-2", Alias: "fable", Name: "Fable 5.2"},
}

// offers reports whether a menu already has the pinned model, by its value,
// its alias or its name.
func (p pinnedClaudeModel) offers(c api.ChatOptionChoice) bool {
	return c.Value == p.Value || c.Value == p.Alias || c.Name == p.Name
}

// pinnedClaudeModelNote marks a pinned choice in the UI: pinning one here is
// not a promise it runs, and the account still decides that.
const pinnedClaudeModelNote = "may not be enabled for this account"

// pinnedClaudeChoice is the api.ChatOptionChoice AgentBox itself contributes
// for a pinned model, or ok=false when value isn't one.
func pinnedClaudeChoice(value string) (choice api.ChatOptionChoice, ok bool) {
	i := slices.IndexFunc(pinnedClaudeModels, func(p pinnedClaudeModel) bool { return p.Value == value })
	if i < 0 {
		return api.ChatOptionChoice{}, false
	}
	p := pinnedClaudeModels[i]
	return api.ChatOptionChoice{Value: p.Value, Name: p.Name, Description: pinnedClaudeModelNote}, true
}

// IsPinnedClaudeChoice reports whether choice is exactly the entry
// MergePinnedClaudeModels would add for its value — AgentBox's own, not one a
// Claude Code adapter sent. rememberChoices (internal/chat) uses this to keep
// the remembered menu the adapter's alone: a pinned entry earns a real place
// on it only once the adapter actually advertises it, same as any model
// named outside the menu (D46).
func IsPinnedClaudeChoice(choice api.ChatOptionChoice) bool {
	pinned, ok := pinnedClaudeChoice(choice.Value)
	return ok && len(choice.Efforts) == 0 && pinned.Value == choice.Value && pinned.Name == choice.Name &&
		pinned.Description == choice.Description && pinned.Group == choice.Group && pinned.Kind == choice.Kind
}

// MergePinnedClaudeModels adds AgentBox's pinned models to a menu a Claude
// Code adapter really advertised, skipping any value already on it — so an
// account that does offer Fable, or its own 1M Opus, shows the adapter's own
// entry rather than AgentBox's placeholder for it.
//
// It also folds a "[1m]" variant into its model when the menu has both, like
// "opus[1m]" beside "opus": the window is chosen on its own (D91), and two
// entries for one model would be the duplicate that replaced.
func MergePinnedClaudeModels(choices []api.ChatOptionChoice) []api.ChatOptionChoice {
	out := slices.DeleteFunc(slices.Clone(choices), func(c api.ChatOptionChoice) bool {
		base, oneM := SplitClaudeModel(c.Value)
		return oneM && slices.ContainsFunc(choices, func(o api.ChatOptionChoice) bool { return o.Value == base })
	})
	for _, p := range pinnedClaudeModels {
		if slices.ContainsFunc(choices, p.offers) {
			continue
		}
		choice, _ := pinnedClaudeChoice(p.Value)
		out = append(out, choice)
	}
	return out
}

// MergePinnedClaudeModelValues is MergePinnedClaudeModels for a bare list of
// values, like ChoiceValues returns — used where there's no choice metadata
// to carry, such as the lead's brief (internal/agent/lead.go).
func MergePinnedClaudeModelValues(values []string) []string {
	out := slices.Clone(values)
	for _, p := range pinnedClaudeModels {
		if !slices.Contains(values, p.Value) && !slices.Contains(values, p.Alias) {
			out = append(out, p.Value)
		}
	}
	return out
}

// Setting returns a setting's value, or "" when it was never set.
func (s *Store) Setting(ctx context.Context, key string) (string, error) {
	var value string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return value, err
}

// SettingValue returns a setting's value and whether it is stored at all.
// Most settings use "" for "nobody chose"; the resource limits can't, because
// "" is how you say "no limit", so they need the difference.
func (s *Store) SettingValue(ctx context.Context, key string) (string, bool, error) {
	var value string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return value, err == nil, err
}

// SetSetting stores a setting's value, replacing whatever was there.
func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// DeleteSetting forgets key, which then reads as "".
func (s *Store) DeleteSetting(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, key)
	return err
}

// Appearance reads SettingAppearance: api.AppearanceFollow, AppearanceLight,
// AppearanceDark, AppearanceDracula or AppearanceDeepOcean. Anything else — never written, or the "1" this setting used
// to be stored as — is following, which is the default. See the constant for
// why "0" reads as dark.
func (s *Store) Appearance(ctx context.Context) (string, error) {
	value, err := s.Setting(ctx, SettingAppearance)
	switch value {
	case api.AppearanceLight, api.AppearanceDark, api.AppearanceDracula, api.AppearanceDeepOcean:
		return value, err
	case "0":
		return api.AppearanceDark, err
	default:
		return api.AppearanceFollow, err
	}
}

// Flag reads a setting stored as a yes/no choice. Anything but "1" is off,
// so a setting never written yet is off — which is what the image options
// want: a build nobody has configured is the small one.
func (s *Store) Flag(ctx context.Context, key string) (bool, error) {
	value, err := s.Setting(ctx, key)
	return value == "1", err
}

// FlagOn reads a yes/no setting that is on unless it was turned off: "0" is
// off, and everything else — including a setting nobody has ever written — is
// on. It is the opposite default to Flag, for settings whose useful state is
// the one you get without choosing: an image nobody has configured should be
// the small one, but a chat nobody has configured should still pick itself up
// after a usage limit, and a desktop nobody has configured should still match
// the one around it.
func (s *Store) FlagOn(ctx context.Context, key string) (bool, error) {
	value, err := s.Setting(ctx, key)
	return value != "0", err
}

// SetFlag stores a yes/no setting.
func (s *Store) SetFlag(ctx context.Context, key string, on bool) error {
	value := "0"
	if on {
		value = "1"
	}
	return s.SetSetting(ctx, key, value)
}
