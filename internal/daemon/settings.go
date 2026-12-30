package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"agentbox/internal/agent"
	"agentbox/internal/api"
	"agentbox/internal/opencode"
	"agentbox/internal/schedule"
	"agentbox/internal/state"
)

// settings reports the installation's own settings, with the model menu the
// Claude Code adapter last advertised. That menu is remembered rather than
// listed by AgentBox: which models an account may use arrives over ACP and
// differs between accounts, so the only honest list is one an adapter really
// sent (see rememberChoices in internal/chat, and claudemenu.go), as the user
// changed it: with the models they added, without the ones they hid.
func (s *Server) settings(w http.ResponseWriter, r *http.Request) error {
	out, err := s.currentSettings(r)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, out)
}

func (s *Server) updateSettings(w http.ResponseWriter, r *http.Request) error {
	var req api.UpdateSettingsRequest
	if err := readJSON(r, &req); err != nil {
		return err
	}
	// The models are stored as typed, with no check against the menu above: a
	// model preference is passed to the adapter even when it isn't literally
	// one of this account's choices, because the adapter resolves aliases
	// itself ("opus[1m]" becomes plain "opus" where there's no 1M entry). A
	// pre-check here would reject exactly the values that do work. The window
	// is checked, though, against the model it goes with — whichever of them
	// this request moves — so that a Haiku default can't hold a 1M window.
	if err := s.updateRoleDefaults(r.Context(), []roleDefaults{
		{"new agents", state.SettingDefaultClaudeModel, state.DefaultClaudeModel, req.DefaultClaudeModel,
			state.SettingDefaultAgentContextWindow, req.DefaultAgentContextWindow},
		{"the lead", state.SettingDefaultLeadModel, "default", req.DefaultLeadModel,
			state.SettingDefaultLeadContextWindow, req.DefaultLeadContextWindow},
	}); err != nil {
		return err
	}
	if req.CloneFolder != nil {
		dir := ""
		if strings.TrimSpace(*req.CloneFolder) != "" {
			var err error
			if dir, err = fullPath(*req.CloneFolder); err != nil {
				return err
			}
		}
		if err := s.store.SetSetting(r.Context(), state.SettingCloneFolder, dir); err != nil {
			return err
		}
	}
	if err := s.updateClaudeModels(r.Context(), req); err != nil {
		return err
	}
	if req.EnforceAgentDefaults != nil {
		if err := s.store.SetFlag(r.Context(), state.SettingEnforceAgentDefaults, *req.EnforceAgentDefaults); err != nil {
			return err
		}
	}
	for _, choice := range []struct {
		what, key, menu string
		value           *string
	}{
		{"effort", state.SettingDefaultClaudeEffort, state.SettingClaudeEffortChoices, req.DefaultClaudeEffort},
		{"effort", state.SettingDefaultLeadEffort, state.SettingClaudeEffortChoices, req.DefaultLeadEffort},
		{"permission mode", state.SettingDefaultLeadMode, state.SettingClaudeModeChoices, req.DefaultLeadMode},
	} {
		if choice.value == nil {
			continue
		}
		// Checked, unlike the model: the adapter resolves no aliases for these
		// options and refuses anything outside the list it advertised, so a
		// value that has never been on this account's menu can only end in a
		// setting silently doing nothing. Nothing is rejected before a menu
		// has ever arrived, since there is then nothing true to check against.
		want := strings.TrimSpace(*choice.value)
		menu, err := s.store.Setting(r.Context(), choice.menu)
		if err != nil {
			return err
		}
		offered := state.ChoiceValues(menu)
		if want != "" && len(offered) > 0 && !slices.Contains(offered, want) {
			return fmt.Errorf("this agent's Claude Code doesn't offer the %s %q: it offers %s", choice.what, want, strings.Join(offered, ", "))
		}
		if err := s.store.SetSetting(r.Context(), choice.key, want); err != nil {
			return err
		}
	}
	// Gemini CLI's is stored as chosen too, for the same reason, and so is
	// Copilot's.
	if req.DefaultGeminiModel != nil {
		if err := s.store.SetSetting(r.Context(), state.SettingDefaultGeminiModel, strings.TrimSpace(*req.DefaultGeminiModel)); err != nil {
			return err
		}
	}
	if req.DefaultCopilotModel != nil {
		if err := s.store.SetSetting(r.Context(), state.SettingDefaultCopilotModel, strings.TrimSpace(*req.DefaultCopilotModel)); err != nil {
			return err
		}
	}
	// Cursor's are stored as chosen: its menu is the account's, and a model or
	// level it doesn't offer is reported by the chat that tries it. Choosing
	// a model clears an effort it didn't come with, since levels belong to
	// models and the old one may mean nothing to the new.
	if req.DefaultCursorModel != nil {
		if err := s.store.SetSetting(r.Context(), state.SettingDefaultCursorModel, strings.TrimSpace(*req.DefaultCursorModel)); err != nil {
			return err
		}
		if req.DefaultCursorEffort == nil {
			if err := s.store.SetSetting(r.Context(), state.SettingDefaultCursorEffort, ""); err != nil {
				return err
			}
		}
	}
	if req.DefaultCursorEffort != nil {
		if err := s.store.SetSetting(r.Context(), state.SettingDefaultCursorEffort, strings.TrimSpace(*req.DefaultCursorEffort)); err != nil {
			return err
		}
	}
	if req.LastAgentPick != nil {
		pick := *req.LastAgentPick
		if pick.AI != "" && pick.AI != "none" && !slices.Contains(state.AgentTools, pick.AI) {
			return fmt.Errorf("%q isn't an AI tool", pick.AI)
		}
		raw, err := json.Marshal(pick)
		if err != nil {
			return err
		}
		if err := s.store.SetSetting(r.Context(), state.SettingLastAgentPick, string(raw)); err != nil {
			return err
		}
	}
	if req.FirstRunDone != nil && *req.FirstRunDone {
		if err := s.store.DeleteSetting(r.Context(), state.SettingFirstRun); err != nil {
			return err
		}
	}
	// OpenCode's version is one choice for the installation: the agents and
	// their chat all read it, so a change reaches them the next time their
	// tool starts. A menu belongs to a version's providers, so a switch
	// forgets it and the next read asks the version now in effect.
	if req.OpenCodeVersion != nil {
		want := strings.TrimSpace(*req.OpenCodeVersion)
		switch want {
		case opencode.V1.String(), opencode.V2.String():
		default:
			return fmt.Errorf("unknown OpenCode version %q: use 1 or 2", want)
		}
		was, err := s.store.Setting(r.Context(), state.SettingOpenCodeVersion)
		if err != nil {
			return err
		}
		if opencode.ReleaseOf(was) != opencode.ReleaseOf(want) {
			// The menu belongs to the version that named it. Dropped first,
			// so a failed write below can't leave the version moved with the
			// old menu still answering for it.
			if err := s.store.DeleteSetting(r.Context(), state.SettingOpenCodeModelChoices); err != nil {
				return err
			}
		}
		if err := s.store.SetSetting(r.Context(), state.SettingOpenCodeVersion, want); err != nil {
			return err
		}
		if opencode.ReleaseOf(was) != opencode.ReleaseOf(want) {
			// The hourly limit was for one version's answers; the other one's
			// menu has never been asked for.
			s.mu.Lock()
			s.openCodeModels.last = time.Time{}
			s.mu.Unlock()
			// A project's chat reads opencode.json from its HOME, and the two
			// versions read different shapes: rewrite it now rather than at
			// some later change to the project.
			s.reconfigureLeads(r.Context())
			// A chat already running is on the old release: it starts its
			// adapter again before its next message, on the one in effect now.
			s.chat.ToolsChanged("", "")
			if projects, err := s.store.Projects(r.Context()); err == nil {
				for _, p := range projects {
					s.chat.ToolsChanged(p.Name, "")
				}
			}
		}
	}
	if req.ResumeAfterLimit != nil {
		// Stored as a flag rather than as "" / "1", because this one is on
		// until it is turned off: see state.FlagOn. Turning it off leaves any
		// chat already waiting alone in the store, and the wait itself checks
		// the setting again before it does anything (planResume in
		// internal/chat).
		if err := s.store.SetFlag(r.Context(), state.SettingResumeAfterLimit, *req.ResumeAfterLimit); err != nil {
			return err
		}
	}
	if req.ContinueAfterRestart != nil {
		// A flag too, on until turned off. Read once, as the daemon starts.
		if err := s.store.SetFlag(r.Context(), state.SettingContinueAfterRestart, *req.ContinueAfterRestart); err != nil {
			return err
		}
	}
	if req.CompactIdleChats != nil {
		// A flag, on until turned off. A chat reads it again when its cache
		// expires (internal/chat/idlecompact.go), so turning it off also calls
		// off the compactions already waiting.
		if err := s.store.SetFlag(r.Context(), state.SettingCompactIdleChats, *req.CompactIdleChats); err != nil {
			return err
		}
	}
	if req.FewerWorkersForMemory != nil {
		// On until turned off. Each heavy command reads it as it starts.
		if err := s.store.SetFlag(r.Context(), state.SettingFewerWorkersForMemory, *req.FewerWorkersForMemory); err != nil {
			return err
		}
	}
	if req.SlowHeavyWriters != nil {
		if err := s.store.SetFlag(r.Context(), state.SettingSlowHeavyWriters, *req.SlowHeavyWriters); err != nil {
			return err
		}
		s.diskCaps.off.Store(!*req.SlowHeavyWriters)
	}
	if req.CreditAITool != nil {
		// Off until turned on, so a plain flag. Agents read it as they start.
		if err := s.store.SetFlag(r.Context(), state.SettingCreditAITool, *req.CreditAITool); err != nil {
			return err
		}
	}
	if req.BuiltWithBadge != nil {
		if err := s.store.SetFlag(r.Context(), state.SettingBuiltWithBadge, *req.BuiltWithBadge); err != nil {
			return err
		}
		if err := s.store.SetSetting(r.Context(), state.SettingBuiltWithBadgeOffer, state.BadgeOfferDone); err != nil {
			return err
		}
	}
	if req.DismissBuiltWithBadgeOffer != nil && *req.DismissBuiltWithBadgeOffer {
		if err := s.store.SetSetting(r.Context(), state.SettingBuiltWithBadgeOffer, state.BadgeOfferDone); err != nil {
			return err
		}
	}
	if req.SeeFeature != nil {
		if err := s.store.SeeFeature(r.Context(), *req.SeeFeature); err != nil {
			return err
		}
	}
	if req.ForgeGitLab != nil {
		// Off until turned on. Which forge a project is on is read on every
		// look, so the pull requests cached under the old answer go.
		if err := s.store.SetFlag(r.Context(), state.SettingForgeGitLab, *req.ForgeGitLab); err != nil {
			return err
		}
		s.forgetForgeReads()
	}
	if req.ClaudeCompactWindow != nil {
		// Stored as a count, and checked against the bounds Claude Code holds
		// its own variable to: past them, it would clamp or ignore the value
		// and the setting would quietly mean something else (D83).
		if err := state.ValidClaudeCompactWindow(*req.ClaudeCompactWindow); err != nil {
			return err
		}
		if err := s.store.SetSetting(r.Context(), state.SettingClaudeCompactWindow, strconv.FormatInt(*req.ClaudeCompactWindow, 10)); err != nil {
			return err
		}
	}
	if req.MaxRunning != nil {
		if err := s.store.SetMaxRunning(r.Context(), *req.MaxRunning); err != nil {
			return err
		}
		s.kickQueue()
	}
	if req.AgentQueue != nil {
		if err := s.store.SetFlag(r.Context(), state.SettingAgentQueue, *req.AgentQueue); err != nil {
			return err
		}
		// Off lets everything queued start; on gates the next create.
		s.kickQueue()
		if !*req.AgentQueue {
			s.forgetOverlaps("")
		}
	}
	if req.MediaRetention != nil {
		want := strings.TrimSpace(*req.MediaRetention)
		if _, _, ok := state.MediaRetentionPeriod(want); !ok {
			return fmt.Errorf("invalid media retention %q: use %s, %s, %s, %s or %s", want,
				api.MediaRetentionImmediately, api.MediaRetentionDay, api.MediaRetentionWeek, api.MediaRetentionMonth, api.MediaRetentionForever)
		}
		if err := s.store.SetSetting(r.Context(), state.SettingMediaRetention, want); err != nil {
			return err
		}
		// A shorter period can make kept media due now, so the sweep doesn't
		// wait out its hour to act on it.
		go s.sweepExpiredMedia(s.background(), time.Now())
	}
	if req.Language != nil {
		want := strings.TrimSpace(*req.Language)
		if want != "" {
			if err := state.ValidLanguage(want); err != nil {
				return err
			}
		}
		if err := s.store.SetSetting(r.Context(), state.SettingLanguage, want); err != nil {
			return err
		}
	}
	if req.Timezone != nil {
		want := strings.TrimSpace(*req.Timezone)
		if _, err := schedule.LoadLocation(want, time.Local); err != nil {
			return err
		}
		if err := s.store.SetSetting(r.Context(), state.SettingTimezone, want); err != nil {
			return err
		}
	}
	if req.AgentMemoryShare != nil {
		if err := s.setAgentMemoryShare(r.Context(), *req.AgentMemoryShare); err != nil {
			return err
		}
	}
	if req.DiskFloorMin != nil || req.DiskFloorPercent != nil {
		if err := s.setDiskFloor(r.Context(), req.DiskFloorMin, req.DiskFloorPercent); err != nil {
			return err
		}
	}
	if req.ImageCache != nil || req.ImageCacheMaxBytes != nil || req.ClearImageCache {
		if err := s.setImageCache(r.Context(), req.ImageCache, req.ImageCacheMaxBytes, req.ClearImageCache); err != nil {
			return err
		}
	}
	if req.PackageCache != nil || req.PackageCacheMaxBytes != nil || req.ClearPackageCache {
		if err := s.setPackageCache(r.Context(), req.PackageCache, req.PackageCacheMaxBytes, req.ClearPackageCache); err != nil {
			return err
		}
	}
	if req.LocalNodeModules != nil {
		if err := s.store.SetFlag(r.Context(), state.SettingLocalNodeModules, *req.LocalNodeModules); err != nil {
			return err
		}
	}
	if req.IdleTimeSeconds != nil {
		if *req.IdleTimeSeconds < 60 {
			return fmt.Errorf("idle time is at least 60 seconds; %d isn't", *req.IdleTimeSeconds)
		}
		if err := s.store.SetSetting(r.Context(), state.SettingIdleTime, strconv.Itoa(*req.IdleTimeSeconds)); err != nil {
			return err
		}
	}
	for key, secs := range map[string]*int{state.SettingIdleFreezeAfter: req.IdleFreezeSeconds, state.SettingIdleStopAfter: req.IdleStopSeconds} {
		if secs == nil {
			continue
		}
		if *secs < 60 || *secs > 24*60*60 {
			return fmt.Errorf("idle reclaim waits 60 seconds to a day; %d seconds isn't", *secs)
		}
		if err := s.store.SetSetting(r.Context(), key, strconv.Itoa(*secs)); err != nil {
			return err
		}
	}
	if secs := req.AutoCleanupIdleSeconds; secs != nil {
		if *secs < 60 || *secs > 30*24*60*60 {
			return fmt.Errorf("cleanup waits 60 seconds to 30 days; %d seconds isn't", *secs)
		}
		if err := s.store.SetSetting(r.Context(), state.SettingAutoCleanupIdle, strconv.Itoa(*secs)); err != nil {
			return err
		}
	}
	if days := req.RestoreSnapshotDays; days != nil {
		if *days < 0 || *days > 3650 {
			return fmt.Errorf("restore snapshots are kept 0 to 3650 days; %d isn't", *days)
		}
		if err := s.store.SetSetting(r.Context(), state.SettingRestoreSnapshotDays, strconv.Itoa(*days)); err != nil {
			return err
		}
	}
	if req.AutoCleanup != nil {
		if err := s.store.SetFlag(r.Context(), state.SettingAutoCleanup, *req.AutoCleanup); err != nil {
			return err
		}
	}
	if req.IdleReclaim != nil {
		if err := s.store.SetFlag(r.Context(), state.SettingIdleReclaim, *req.IdleReclaim); err != nil {
			return err
		}
		// Turned off, what it froze wakes now rather than at the next step.
		go s.stepIdleReclaim(s.background(), time.Now())
	}
	if req.AutoStopIdle != nil {
		if err := s.store.SetFlag(r.Context(), state.SettingAutoStopIdle, *req.AutoStopIdle); err != nil {
			return err
		}
	}
	if req.RemoveStoppedDays != nil {
		if n := *req.RemoveStoppedDays; n < 1 || n > 365 {
			return fmt.Errorf("stopped agents are removed after 1 to 365 days; %d isn't", n)
		}
		if err := s.store.SetSetting(r.Context(), state.SettingRemoveStoppedDays, strconv.Itoa(*req.RemoveStoppedDays)); err != nil {
			return err
		}
	}
	if req.RemoveStopped != nil {
		if err := s.store.SetFlag(r.Context(), state.SettingRemoveStopped, *req.RemoveStopped); err != nil {
			return err
		}
	}
	if req.DockerPruneOnStop != nil {
		if err := s.store.SetFlag(r.Context(), state.SettingDockerPruneOnStop, *req.DockerPruneOnStop); err != nil {
			return err
		}
	}
	if req.LeadRecheckMinutes != nil {
		if n := *req.LeadRecheckMinutes; n < 5 || n > 1440 {
			return fmt.Errorf("the recheck is every 5 to 1440 minutes; %d isn't", n)
		}
		if err := s.store.SetSetting(r.Context(), state.SettingLeadRecheckMinutes, strconv.Itoa(*req.LeadRecheckMinutes)); err != nil {
			return err
		}
	}
	if req.LeadRecheck != nil {
		if err := s.store.SetFlag(r.Context(), state.SettingLeadRecheck, *req.LeadRecheck); err != nil {
			return err
		}
	}
	if req.LeadSleepMinutes != nil {
		if n := *req.LeadSleepMinutes; n < 5 || n > 1440 {
			return fmt.Errorf("an idle chat stops after 5 to 1440 minutes; %d isn't", n)
		}
		if err := s.store.SetSetting(r.Context(), state.SettingLeadSleepMinutes, strconv.Itoa(*req.LeadSleepMinutes)); err != nil {
			return err
		}
	}
	if req.LeadSleep != nil {
		// Read by each chat as its idle wait ends, so it reaches running
		// chats without anything restarting.
		if err := s.store.SetFlag(r.Context(), state.SettingLeadSleep, *req.LeadSleep); err != nil {
			return err
		}
	}
	if req.LeadRecheck != nil {
		// Every chat's brief says whether it has rechecks.
		if projects, err := s.store.Projects(r.Context()); err == nil {
			for _, p := range projects {
				if err := s.manager(nil).ReconfigureLead(r.Context(), p.Name); err != nil {
					s.logf("reconfiguring the %s chat: %v", p.Name, err)
				}
			}
		}
	}
	if req.AutoStopIdle != nil || req.IdleTimeSeconds != nil {
		// Turning this on, or shortening the idle time, can make an agent idle
		// now rather than at the next tick, so check right away instead of
		// leaving it stuck until the next sweep.
		go s.stopIdleAgents(s.background(), time.Now())
	}
	if req.RemoveStopped != nil || req.RemoveStoppedDays != nil {
		// As above: what the setting now allows needn't wait for the hour.
		go s.removeStoppedMachines(s.background(), time.Now())
	}
	if req.UpdateCheck != nil {
		if err := s.setUpdateCheck(r.Context(), *req.UpdateCheck); err != nil {
			return err
		}
	}
	if req.UpdateChannel != nil {
		if err := s.setUpdateChannel(r.Context(), *req.UpdateChannel); err != nil {
			return err
		}
	}
	if req.UsageStats != nil {
		if err := s.setUsageStats(r.Context(), *req.UsageStats); err != nil {
			return err
		}
	}
	if req.AgentGPU != nil {
		if err := s.store.SetFlag(r.Context(), state.SettingAgentGPU, *req.AgentGPU); err != nil {
			return err
		}
		// It reaches the agents you already have at once. A Mac's VM may have
		// to ready its GPU first, which gives it to them when it's done.
		if _, err := s.manager(nil).ApplyGPU(r.Context()); err != nil {
			return err
		}
		if *req.AgentGPU {
			s.readyVMGPU(s.runCtx, true)
		}
	}
	if req.CockpitMode != nil {
		if err := s.store.SetFlag(r.Context(), state.SettingCockpitMode, *req.CockpitMode); err != nil {
			return err
		}
	}
	if req.ChatReadMarker != nil {
		if err := s.setChatReadMarker(r.Context(), *req.ChatReadMarker); err != nil {
			return err
		}
	}
	if req.QuietLead != nil {
		if err := s.store.SetFlag(r.Context(), state.SettingQuietLead, *req.QuietLead); err != nil {
			return err
		}
		// A running chat keeps the brief and tools it was started with until
		// its next turn, which restarts it first (chat/quiet.go): that writes
		// the brief it starts on, so none is rewritten here.
		s.chat.QuietChanged()
	}
	if req.AdversarialReviewRoute != nil {
		switch *req.AdversarialReviewRoute {
		case "", api.AdversarialRouteLead, api.AdversarialRouteAgent:
		default:
			return fmt.Errorf("adversarialReviewRoute must be %q or %q", api.AdversarialRouteLead, api.AdversarialRouteAgent)
		}
		if err := s.store.SetSetting(r.Context(), state.SettingAdversarialReviewRoute, *req.AdversarialReviewRoute); err != nil {
			return err
		}
	}
	if req.AdversarialReviewModel != nil {
		model := strings.TrimSpace(*req.AdversarialReviewModel)
		if len(model) > 100 || strings.ContainsAny(model, " \t\n") {
			return fmt.Errorf("adversarialReviewModel %q isn't a model name", model)
		}
		if err := s.store.SetSetting(r.Context(), state.SettingAdversarialReviewModel, model); err != nil {
			return err
		}
	}
	if req.AdversarialReview != nil {
		if err := s.store.SetFlag(r.Context(), state.SettingAdversarialReview, *req.AdversarialReview); err != nil {
			return err
		}
	}
	if err := s.setAutoApprove(r.Context(), req); err != nil {
		return err
	}
	if req.BlockFullSuite != nil {
		if err := s.store.SetFlag(r.Context(), state.SettingBlockFullSuite, *req.BlockFullSuite); err != nil {
			return err
		}
		// A project that allows whole suites says so in its agents' briefs
		// only while they are blocked.
		if projects, err := s.store.Projects(r.Context()); err == nil {
			for _, p := range projects {
				if p.FullTestSuite {
					if err := s.manager(nil).RewriteBriefs(r.Context(), p.Name); err != nil {
						s.logf("rewriting %s's briefs after a full test suite change: %v", p.Name, err)
					}
				}
			}
		}
	}
	if req.ErrorReports != nil {
		if err := s.store.SetFlag(r.Context(), state.SettingErrorReports, *req.ErrorReports); err != nil {
			return err
		}
	}
	if req.PRWatch != nil {
		if err := s.setPRWatch(r.Context(), *req.PRWatch); err != nil {
			return err
		}
	}
	if req.MergeWhenGreen != nil {
		if err := s.store.SetFlag(r.Context(), state.SettingMergeWhenGreen, *req.MergeWhenGreen); err != nil {
			return err
		}
	}
	if req.ClaudeCodeAutoUpdate != nil {
		if err := s.setToolAutoUpdate(r.Context(), claudeAutoUpdate, *req.ClaudeCodeAutoUpdate); err != nil {
			return err
		}
	}
	if req.CheckClaudeCode {
		s.checkToolUpdateNow(claudeAutoUpdate)
	}
	if req.CodexAutoUpdate != nil {
		if err := s.setToolAutoUpdate(r.Context(), codexAutoUpdate, *req.CodexAutoUpdate); err != nil {
			return err
		}
	}
	if req.CheckCodex {
		s.checkToolUpdateNow(codexAutoUpdate)
	}
	out, err := s.currentSettings(r)
	if err != nil {
		return err
	}
	s.countFeature(api.FeatureSettingsChange)
	return writeJSON(w, http.StatusOK, out)
}

// roleDefaults are one Settings section's default model and context window,
// and what a request asks of them. builtin is the model an empty setting
// means: AgentBox's own default for agents, Claude Code's for the lead.
type roleDefaults struct {
	role              string
	modelKey, builtin string
	model             *string
	windowKey         string
	window            *string
}

// updateRoleDefaults checks every role's model and window together, and only
// then stores any of them, so a refused window leaves the model it came with
// unchanged too.
func (s *Server) updateRoleDefaults(ctx context.Context, roles []roleDefaults) error {
	windows, err := s.store.ClaudeWindows(ctx)
	if err != nil {
		return err
	}
	installation, err := s.store.ClaudeCompactWindow(ctx)
	if err != nil {
		return err
	}
	var writes [][2]string
	for _, role := range roles {
		if role.model == nil && role.window == nil {
			continue
		}
		model, err := s.store.Setting(ctx, role.modelKey)
		if err != nil {
			return err
		}
		if role.model != nil {
			model = strings.TrimSpace(*role.model)
			writes = append(writes, [2]string{role.modelKey, model})
		}
		window, err := s.store.Setting(ctx, role.windowKey)
		if err != nil {
			return err
		}
		if role.window != nil {
			window = *role.window
		}
		if model == "" {
			model = role.builtin
		}
		stored, err := windows.DefaultContextWindow(windows.NormalizeClaudeModel(model), window, installation)
		if err != nil {
			if role.window == nil {
				return fmt.Errorf("%s start with a 1M context window, which %s doesn't have: choose the compact window for them too", role.role, model)
			}
			return fmt.Errorf("the context window for %s: %w", role.role, err)
		}
		if role.window != nil {
			writes = append(writes, [2]string{role.windowKey, stored})
		}
	}
	for _, w := range writes {
		if err := s.store.SetSetting(ctx, w[0], w[1]); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) currentSettings(r *http.Request) (api.Settings, error) {
	model, err := s.store.Setting(r.Context(), state.SettingDefaultClaudeModel)
	if err != nil {
		return api.Settings{}, err
	}
	effort, err := s.store.Setting(r.Context(), state.SettingDefaultClaudeEffort)
	if err != nil {
		return api.Settings{}, err
	}
	enforce, err := s.store.Flag(r.Context(), state.SettingEnforceAgentDefaults)
	if err != nil {
		return api.Settings{}, err
	}
	uncopied, err := s.store.UncopiedMigration(r.Context())
	if err != nil {
		return api.Settings{}, err
	}
	var agentWindow, leadModel, leadWindow, leadEffort, leadMode string
	for key, into := range map[string]*string{
		state.SettingDefaultAgentContextWindow: &agentWindow,
		state.SettingDefaultLeadModel:          &leadModel,
		state.SettingDefaultLeadContextWindow:  &leadWindow,
		state.SettingDefaultLeadEffort:         &leadEffort,
		state.SettingDefaultLeadMode:           &leadMode,
	} {
		if *into, err = s.store.Setting(r.Context(), key); err != nil {
			return api.Settings{}, err
		}
	}
	models, err := s.rememberedMenu(r, state.SettingClaudeModelChoices)
	if err != nil {
		return api.Settings{}, err
	}
	menuKnown := len(models) > 0
	models, claudeModels, newModels, err := s.claudeMenuSettings(r.Context(), models, model)
	if err != nil {
		return api.Settings{}, err
	}
	efforts, err := s.rememberedMenu(r, state.SettingClaudeEffortChoices)
	if err != nil {
		return api.Settings{}, err
	}
	modes, err := s.rememberedMenu(r, state.SettingClaudeModeChoices)
	if err != nil {
		return api.Settings{}, err
	}
	openCodeModels, err := s.rememberedMenu(r, state.SettingOpenCodeModelChoices)
	if err != nil {
		return api.Settings{}, err
	}
	openCodeReady, err := s.manager(nil).OpenCodeReady(r.Context())
	if err != nil {
		return api.Settings{}, err
	}
	openCodeVersion, err := s.store.Setting(r.Context(), state.SettingOpenCodeVersion)
	if err != nil {
		return api.Settings{}, err
	}
	// Asked for in the background, and only when there is nothing true to show
	// yet: the answer lands in the setting for the next read rather than
	// holding this one up behind another process.
	if len(openCodeModels) == 0 && openCodeReady {
		s.refreshOpenCodeModels()
	}
	// Cursor's menu is asked for the same way, and kept fresh hourly, since
	// it is the only place the menu comes from (rememberChoices leaves it
	// alone: a session's menu has no effort levels per model).
	cursorModels, err := s.rememberedMenu(r, state.SettingCursorModelChoices)
	if err != nil {
		return api.Settings{}, err
	}
	cursorReady := s.manager(nil).CursorReady()
	if cursorReady {
		s.refreshCursorModels(false)
	}
	cursorModel, err := s.store.Setting(r.Context(), state.SettingDefaultCursorModel)
	if err != nil {
		return api.Settings{}, err
	}
	cursorEffort, err := s.store.Setting(r.Context(), state.SettingDefaultCursorEffort)
	if err != nil {
		return api.Settings{}, err
	}
	// Gemini CLI's menu comes from its chats' sessions (rememberChoices) and,
	// until one has run, from asking Gemini CLI on this machine.
	geminiModels, err := s.rememberedMenu(r, state.SettingGeminiModelChoices)
	if err != nil {
		return api.Settings{}, err
	}
	geminiReady := s.manager(nil).GeminiReady()
	if geminiReady && len(geminiModels) == 0 {
		s.refreshGeminiModels(false)
	}
	geminiModel, err := s.store.Setting(r.Context(), state.SettingDefaultGeminiModel)
	if err != nil {
		return api.Settings{}, err
	}
	// Copilot's the same way, asked of Copilot on this machine.
	copilotModels, err := s.rememberedMenu(r, state.SettingCopilotModelChoices)
	if err != nil {
		return api.Settings{}, err
	}
	copilotReady := s.manager(nil).CopilotReady()
	if copilotReady && len(copilotModels) == 0 {
		s.refreshCopilotModels(false)
	}
	copilotModel, err := s.store.Setting(r.Context(), state.SettingDefaultCopilotModel)
	if err != nil {
		return api.Settings{}, err
	}
	// Codex's catalog, asked of the Codex agents run (refreshCodexModels).
	codexModels, err := s.rememberedMenu(r, state.SettingCodexModelChoices)
	if err != nil {
		return api.Settings{}, err
	}
	codexReady := s.manager(nil).CodexReady()
	if codexReady {
		s.refreshCodexModels(false)
	}
	var lastPick api.AgentPick
	if raw, err := s.store.Setting(r.Context(), state.SettingLastAgentPick); err != nil {
		return api.Settings{}, err
	} else if raw != "" {
		// A pick that no longer reads is only a start value lost.
		_ = json.Unmarshal([]byte(raw), &lastPick)
	}
	firstRun, err := s.store.Flag(r.Context(), state.SettingFirstRun)
	if err != nil {
		return api.Settings{}, err
	}
	resumeAfterLimit, err := s.store.FlagOn(r.Context(), state.SettingResumeAfterLimit)
	if err != nil {
		return api.Settings{}, err
	}
	continueAfterRestart, err := s.store.FlagOn(r.Context(), state.SettingContinueAfterRestart)
	if err != nil {
		return api.Settings{}, err
	}
	compactIdleChats, err := s.store.FlagOn(r.Context(), state.SettingCompactIdleChats)
	if err != nil {
		return api.Settings{}, err
	}
	fewerWorkers, err := s.store.FlagOn(r.Context(), state.SettingFewerWorkersForMemory)
	if err != nil {
		return api.Settings{}, err
	}
	slowHeavyWriters, err := s.store.FlagOn(r.Context(), state.SettingSlowHeavyWriters)
	if err != nil {
		return api.Settings{}, err
	}
	creditAITool, err := s.store.Flag(r.Context(), state.SettingCreditAITool)
	if err != nil {
		return api.Settings{}, err
	}
	builtWithBadge, err := s.store.Flag(r.Context(), state.SettingBuiltWithBadge)
	if err != nil {
		return api.Settings{}, err
	}
	badgeOffer, err := s.store.Setting(r.Context(), state.SettingBuiltWithBadgeOffer)
	if err != nil {
		return api.Settings{}, err
	}
	seenFeatures, err := s.store.SeenFeatures(r.Context())
	if err != nil {
		return api.Settings{}, err
	}
	forgeGitLab, err := s.store.Flag(r.Context(), state.SettingForgeGitLab)
	if err != nil {
		return api.Settings{}, err
	}
	updateCheck, err := s.store.FlagOn(r.Context(), state.SettingUpdateCheck)
	if err != nil {
		return api.Settings{}, err
	}
	usageStats, err := s.store.FlagOn(r.Context(), state.SettingUsageStats)
	if err != nil {
		return api.Settings{}, err
	}
	agentGPU, err := s.store.Flag(r.Context(), state.SettingAgentGPU)
	if err != nil {
		return api.Settings{}, err
	}
	blockFullSuite, err := s.store.Flag(r.Context(), state.SettingBlockFullSuite)
	if err != nil {
		return api.Settings{}, err
	}
	cockpitMode, err := s.store.Flag(r.Context(), state.SettingCockpitMode)
	if err != nil {
		return api.Settings{}, err
	}
	quietLead, err := s.store.Flag(r.Context(), state.SettingQuietLead)
	if err != nil {
		return api.Settings{}, err
	}
	chatReadMarker, err := s.store.Flag(r.Context(), state.SettingChatReadMarker)
	if err != nil {
		return api.Settings{}, err
	}
	adversarial, err := s.adversarialSettings(r.Context())
	if err != nil {
		return api.Settings{}, err
	}
	autoApprove, err := s.autoApproveScope(r.Context())
	if err != nil {
		return api.Settings{}, err
	}
	vmGPU := s.vmGPU(agentGPU)
	errorReports, err := s.store.FlagOn(r.Context(), state.SettingErrorReports)
	if err != nil {
		return api.Settings{}, err
	}
	prWatch, err := s.store.FlagOn(r.Context(), state.SettingPRWatch)
	if err != nil {
		return api.Settings{}, err
	}
	mergeWhenGreen, err := s.store.Flag(r.Context(), state.SettingMergeWhenGreen)
	if err != nil {
		return api.Settings{}, err
	}
	compactWindow, err := s.store.ClaudeCompactWindow(r.Context())
	if err != nil {
		return api.Settings{}, err
	}
	windows, err := s.store.ClaudeWindows(r.Context())
	if err != nil {
		return api.Settings{}, err
	}
	contextWindows := map[string][]int64{"default": windows.ContextWindows("default", compactWindow)}
	for _, c := range models {
		contextWindows[c.Value] = windows.ContextWindows(windows.NormalizeClaudeModel(c.Value), compactWindow)
	}
	// The hidden ones too: a project or a default may still be on one.
	for _, c := range claudeModels {
		contextWindows[c.Value] = windows.ContextWindows(windows.NormalizeClaudeModel(c.Value), compactWindow)
	}
	// And the models the two roles default to, which Settings looks up here
	// even before any chat has remembered the adapter's menu: without them a
	// fresh installation's opus fell back to the first window alone, and
	// Settings offered it no 1M.
	for _, m := range []string{state.DefaultClaudeModel, model, leadModel} {
		if _, ok := contextWindows[m]; m != "" && !ok {
			contextWindows[m] = windows.ContextWindows(windows.NormalizeClaudeModel(m), compactWindow)
		}
	}
	mediaRetention, err := s.store.MediaRetention(r.Context())
	if err != nil {
		return api.Settings{}, err
	}
	maxRunning, err := s.store.MaxRunning(r.Context())
	if err != nil {
		return api.Settings{}, err
	}
	agentQueue, err := s.store.Flag(r.Context(), state.SettingAgentQueue)
	if err != nil {
		return api.Settings{}, err
	}
	timezone, _ := s.store.Setting(r.Context(), state.SettingTimezone)
	language, err := s.store.Language(r.Context())
	if err != nil {
		return api.Settings{}, err
	}
	diskFloor := s.diskFloor(r.Context())
	memoryShare := s.agentMemoryShare(r.Context())
	vmMemory := s.vmMemory()
	idleReclaim, idleFreeze, idleStop, err := s.store.IdleReclaim(r.Context())
	if err != nil {
		return api.Settings{}, err
	}
	autoCleanup, autoCleanupIdle, err := s.store.AutoCleanup(r.Context())
	if err != nil {
		return api.Settings{}, err
	}
	snapshotRetention, err := s.store.RestoreSnapshotRetention(r.Context())
	if err != nil {
		return api.Settings{}, err
	}
	removeStopped, removeStoppedDays, err := s.store.RemoveStopped(r.Context())
	if err != nil {
		return api.Settings{}, err
	}
	autoStopIdle, idleTime, err := s.store.AutoStopIdle(r.Context())
	if err != nil {
		return api.Settings{}, err
	}
	dockerPrune, err := s.store.FlagOn(r.Context(), state.SettingDockerPruneOnStop)
	if err != nil {
		return api.Settings{}, err
	}
	leadRecheck, recheckEvery, err := s.store.LeadRecheck(r.Context())
	if err != nil {
		return api.Settings{}, err
	}
	leadSleep, sleepAfter, err := s.store.LeadSleep(r.Context())
	if err != nil {
		return api.Settings{}, err
	}
	imageCache, imageCacheChosen, err := s.store.ImageCache(r.Context())
	if err != nil {
		return api.Settings{}, err
	}
	imageCacheMax, imageCacheDefault := s.cacheMax(r.Context(), s.cfg.Paths.ImageCache(), imageCacheChosen, state.DefaultImageCacheMax)
	packageCache, packageCacheChosen, err := s.store.PackageCache(r.Context())
	if err != nil {
		return api.Settings{}, err
	}
	packageCacheMax, packageCacheDefault := s.cacheMax(r.Context(), s.cfg.Paths.PackageCache(), packageCacheChosen, state.DefaultPackageCacheMax)
	localNodeModules, err := s.store.FlagOn(r.Context(), state.SettingLocalNodeModules)
	if err != nil {
		return api.Settings{}, err
	}
	claudeUpdate, err := s.toolAutoUpdate(r.Context(), claudeAutoUpdate)
	if err != nil {
		return api.Settings{}, err
	}
	codexUpdate, err := s.toolAutoUpdate(r.Context(), codexAutoUpdate)
	if err != nil {
		return api.Settings{}, err
	}
	cloneFolder, err := s.cloneFolder(r.Context())
	if err != nil {
		return api.Settings{}, err
	}
	return api.Settings{
		CloneFolder:               cloneFolder,
		UncopiedMigration:         uncopied,
		DefaultClaudeModel:        model,
		DefaultAgentContextWindow: agentWindow,
		EnforceAgentDefaults:      enforce,
		DefaultLeadModel:          leadModel,
		DefaultLeadContextWindow:  leadWindow,
		DefaultLeadEffort:         leadEffort,
		DefaultLeadMode:           leadMode,
		ClaudeModelChoices:        models,
		ClaudeModels:              claudeModels,
		NewClaudeModels:           newModels,
		ClaudeContextWindows:      contextWindows,
		ClaudeMenuKnown:           menuKnown,
		DefaultClaudeEffort:       effort,
		ClaudeEffortChoices:       efforts,
		ClaudeModeChoices:         modes,

		OpenCodeModelChoices: openCodeModels,
		OpenCodeReady:        openCodeReady,
		OpenCodeVersion:      opencode.ReleaseOf(openCodeVersion).String(),

		CursorModelChoices:  cursorModels,
		CursorReady:         cursorReady,
		DefaultCursorModel:  cursorModel,
		DefaultCursorEffort: cursorEffort,
		GeminiModelChoices:  geminiModels,
		GeminiReady:         geminiReady,
		DefaultGeminiModel:  geminiModel,
		CopilotModelChoices: copilotModels,
		CopilotReady:        copilotReady,
		CodexModelChoices:   codexModels,
		CodexReady:          codexReady,
		DefaultCopilotModel: copilotModel,
		LastAgentPick:       lastPick,
		FirstRun:            firstRun,

		ResumeAfterLimit:       resumeAfterLimit,
		ContinueAfterRestart:   continueAfterRestart,
		CompactIdleChats:       compactIdleChats,
		FewerWorkersForMemory:  fewerWorkers,
		SlowHeavyWriters:       slowHeavyWriters,
		CreditAITool:           creditAITool,
		ForgeGitLab:            forgeGitLab,
		BuiltWithBadge:         builtWithBadge,
		BuiltWithBadgeOffer:    badgeOffer == state.BadgeOfferReady,
		SeenFeatures:           seenFeatures,
		UpdateCheck:            updateCheck,
		UsageStats:             usageStats,
		AgentGPU:               agentGPU,
		BlockFullSuite:         blockFullSuite,
		CockpitMode:            cockpitMode,
		QuietLead:              quietLead,
		ChatReadMarker:         chatReadMarker,
		AdversarialReview:      adversarial.on,
		AdversarialReviewRoute: adversarial.route,
		AdversarialReviewModel: adversarial.model,
		AutoApproveBypass:      autoApprove.On,
		AutoApproveAgents:      autoApprove.Agents,
		AutoApproveLeads:       autoApprove.Leads,
		AutoApproveExcluded:    autoApprove.Excluded,
		VMGPU:                  vmGPU,
		ErrorReports:           errorReports,
		PRWatch:                prWatch,
		MergeWhenGreen:         mergeWhenGreen,
		MediaRetention:         mediaRetention,
		MaxRunning:             maxRunning,
		AgentQueue:             agentQueue,
		Language:               language,
		Timezone:               timezone,

		ClaudeCompactWindow:        compactWindow,
		DefaultClaudeCompactWindow: state.DefaultClaudeCompactWindow,

		DiskFloorMin:     diskFloor.Min,
		DiskFloorPercent: diskFloor.Percent,

		AgentMemoryShare:        memoryShare,
		DefaultAgentMemoryShare: agent.DefaultAgentMemoryShare,
		MinAgentMemoryShare:     agent.MinAgentMemoryShare,
		MaxAgentMemoryShare:     agent.MaxAgentMemoryShare,
		AgentMemoryLimit:        agent.MemoryLimit(vmMemory, memoryShare),
		VMMemory:                vmMemory,

		AutoStopIdle:      autoStopIdle,
		RemoveStopped:     removeStopped,
		RemoveStoppedDays: removeStoppedDays,
		IdleTimeSeconds:   int(idleTime / time.Second),

		IdleReclaim:            idleReclaim,
		AutoCleanup:            autoCleanup,
		AutoCleanupIdleSeconds: int(autoCleanupIdle / time.Second),
		RestoreSnapshotDays:    int(snapshotRetention / (24 * time.Hour)),
		IdleFreezeSeconds:      int(idleFreeze / time.Second),
		IdleStopSeconds:        int(idleStop / time.Second),

		DockerPruneOnStop: dockerPrune,

		LeadRecheck:        leadRecheck,
		LeadRecheckMinutes: int(recheckEvery / time.Minute),

		LeadSleep:        leadSleep,
		LeadSleepMinutes: int(sleepAfter / time.Minute),

		ImageCache:                imageCache,
		ImageCacheMaxBytes:        imageCacheMax,
		DefaultImageCacheMaxBytes: imageCacheDefault,
		ImageCacheBytes:           s.imageCache.Size(),

		PackageCache:                packageCache,
		PackageCacheMaxBytes:        packageCacheMax,
		DefaultPackageCacheMaxBytes: packageCacheDefault,
		PackageCacheBytes:           s.packageCache.Size(),
		LocalNodeModules:            localNodeModules,

		ClaudeCodeUpdate: claudeUpdate,
		CodexUpdate:      codexUpdate,
	}, nil
}

// rememberedMenu reads one of the menus a tool's adapter really advertised. A menu stored by an older build that can't be read is no reason
// to fail the whole request: the app just shows no choices yet.
func (s *Server) rememberedMenu(r *http.Request, key string) ([]api.ChatOptionChoice, error) {
	value, err := s.store.Setting(r.Context(), key)
	if err != nil {
		return nil, err
	}
	choices := []api.ChatOptionChoice{}
	if value != "" {
		if err := json.Unmarshal([]byte(value), &choices); err != nil {
			choices = []api.ChatOptionChoice{}
		}
	}
	return choices, nil
}
