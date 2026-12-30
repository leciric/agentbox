package api

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"agentbox/internal/toolcreds"
)

// tsFile is the desktop app's copy of the API types, generated from this
// package so the two can't drift apart.
const tsFile = "../../desktop/src/shared/api.ts"

var tsTypes = []any{
	SpeechModel{}, SpeechVoice{}, SpeechSettings{}, SpeechCloud{}, SpeechStatus{}, UpdateSpeechRequest{}, SpeechKeyRequest{}, TranscribeRequest{}, Transcription{}, SynthesizeRequest{}, Synthesis{},
	Project{}, PRSteering{}, PRSteerUser{}, PullFork{}, UntrustedPull{}, ForkAuthors{}, AllowForkPullRequest{}, UpdatePRSteeringRequest{}, AddPRSteerUserRequest{}, OverviewItem{}, ProjectActivity{}, ProjectIcon{}, ProjectIconCandidate{}, SetProjectIconRequest{}, AddProjectRequest{}, SkippedPath{}, MergeAgentRequest{}, MergeAgentResult{}, CloneProjectRequest{}, UpdateProjectRequest{}, Section{}, SectionIcon{}, SetSectionIconRequest{}, AddSectionRequest{}, UpdateSectionRequest{},
	ProjectLayout{}, SectionProjects{}, SidebarLayout{}, Notes{}, NotesRequest{}, AgentFiles{}, AgentFile{}, SkippedFile{}, AgentFilesRequest{}, Instructions{}, InstructionsRequest{}, Settings{}, UncopiedMigration{}, AgentPick{}, ToolAutoUpdate{}, ClaudeModel{}, NewClaudeModel{}, AddClaudeModel{}, UpdateSettingsRequest{}, Agent{}, WorktreeFiles{}, FileEntry{}, FileList{}, FileStatus{}, FileContent{}, SQLiteTable{}, SQLiteQuery{}, FilesChange{}, ArchivedAgent{}, DeleteArchivedRequest{}, DeleteArchivedResult{}, ContinueArchivedRequest{}, CreateAgentRequest{}, ForkRequest{}, MoveRequest{}, MoveResult{}, SyncedAgent{}, UpdateAgentRequest{},
	Snapshot{}, SnapshotRequest{}, RestoreRequest{}, Checkpoint{}, RollbackRequest{}, RollbackResult{}, Base{}, BaseBehind{}, BaseImageChange{}, BaseToolChange{}, SaveBaseRequest{},
	StopAgentsRequest{}, StopAgentsResult{}, StoppedAgent{}, StopAgentFailure{},
	MemoryHold{}, PressureStatus{}, HeavyRun{}, HeavyWorkers{}, HeavyEnd{}, HostLoad{}, AgentsMemory{},
	TimingTotals{}, AgentTiming{}, ToolTiming{}, TimedCall{}, TimedCommand{}, TimingPart{}, TimedWait{}, TimingReport{},
	ResourceSplit{}, ResourceStall{}, ResourceStalls{}, ResourceCall{}, AgentResourceTime{}, AgentResourceReport{}, ProjectResourceReport{}, VMResourceReport{},
	Job{}, HostUsage{}, HostPressure{}, AgentUsage{}, PodResources{}, PodProcess{}, Usage{}, DiskUsageItem{}, DiskUsageCategory{}, DiskTrim{}, DatabaseSpace{}, DatabaseReclaimed{}, DiskUsage{}, ReclaimItem{}, ReclaimKept{}, ReclaimPlan{}, ReclaimRequest{}, ReclaimResult{}, AgentDisk{}, ProcessTree{}, ProcessMember{}, AgentProcesses{}, ProcessList{}, KillProcessResult{}, StoppedMachine{}, StoppedMachines{}, RemoveStoppedRequest{}, RemoveStoppedResult{}, ToolCredential{}, DiskGuard{}, DiskGuardDisk{}, RestartHold{}, ResumeAllResult{},
	MemoryUsageAgent{}, ZramUsage{}, MemoryUsage{}, HostMemory{}, CPUUsageAgent{}, CPUUsage{}, TerminalTail{}, TerminalTails{}, ClaudeAccount{}, GitHubAccount{}, AuthStatus{},
	Event{}, JobLogLine{}, AgentChange{}, FileOverlap{}, AgentContext{}, AgentStuck{}, QueuedAgentRequest{}, Theme{}, UpdateThemeRequest{}, Customization{}, CustomTheme{}, CustomColors{}, CustomFonts{}, CustomSidebar{}, CustomizationStatus{}, UpdateStatus{}, UpdateAvailable{}, UpdateRelease{}, ReleaseAsset{}, IncusStatus{}, ProjectChange{}, PullsChange{}, IssuesChange{}, Self{}, Error{}, TerminalResize{},
	BrowserStatus{}, BrowserPage{}, BrowserOpenRequest{}, GPUReport{}, VulkanDevice{}, VMGPU{}, ElementPickRequest{}, ElementPickResult{}, ElementPick{}, ElementStyle{}, ElementBox{}, ElementSize{}, PreviewInfo{}, DesktopUse{},
	MediaItem{}, MediaMeta{}, MediaCut{}, Notification{}, SeeNotificationsRequest{}, SeeNotificationsResult{}, TestCounts{}, ScreenshotRequest{}, RecordRequest{}, RecordingStatus{}, Timeline{}, TimelineStep{}, TimelinePage{}, Replay{}, ReplayMark{}, ReplayChange{}, ReplayPage{}, ReplayMoment{},
	AddMediaRequest{}, NoteRequest{}, LogsRequest{}, ExportRequest{}, ExportResult{}, DeleteMediaRequest{}, DeleteMediaResult{}, UpdateMediaRequest{}, MediaPage{}, NotificationPage{}, ReviewPage{}, ReviewRisk{}, RiskReason{}, ReviewOrderRequest{}, WorkPage{}, WorkItem{}, MediaCounts{}, MediaAgentCount{}, MediaProjectCount{},
	VersionInfo{}, ServerInfo{}, SetupCheck{}, SetupStatus{}, ImageComponents{}, ImageBuild{}, ImageDownload{}, BuildImageRequest{}, ImageStatus{},
	ClaudeTokenRequest{}, ClaudeLoginRequest{}, ClaudeLogin{}, ClaudeLoginCodeRequest{}, CodexLoginRequest{}, CodexLogin{}, RenameClaudeAccountRequest{}, RenamedClaudeAccount{}, GitHubTokenRequest{}, GitHubLoginRequest{}, GitHubLogin{}, GitHubRepo{}, GitHubRepoSearch{}, CursorKeyRequest{}, CursorKeyResponse{}, CursorLogin{}, CursorLoginRequest{}, ToolAccount{}, ToolAccountRequest{}, RenameToolAccountRequest{}, RenamedToolAccount{}, AccountProfile{}, Places{}, Place{}, PlacePool{}, PlaceLoad{}, PlaceProfile{}, PlaceProject{}, ProfilePlaces{}, ProjectPlaces{}, UpdateProfilePlaces{}, UpdateProjectPlaces{}, CreateAccountProfileRequest{}, UpdateAccountProfileRequest{}, AssignAccountProfileRequest{}, RenameGitHubAccountRequest{}, RenamedGitHubAccount{}, GitLabHost{}, GitLabTokenRequest{},
	Secret{}, SecretDelivery{}, SetSecretRequest{}, SecretSettingsRequest{}, ChatSecretApproval{},
	Skill{}, SkillFile{}, SkillDetail{}, SaveSkillRequest{}, UpdateSkillRequest{}, SkillOverrideRequest{}, ScanSkillsRequest{}, SkillCandidate{}, ImportSkillsRequest{}, OrgSkill{},
	BrowserCookies{}, BrowserCookiesPreviewRequest{}, BrowserCookiesPreview{}, CookieDomain{}, ImportBrowserCookiesRequest{},
	BrowserProfile{}, BrowserProfiles{}, ImportFromBrowserRequest{}, ImportedCookie{}, ImportDecryptedCookiesRequest{},
	SnapRequest{}, Snap{}, SnapSendRequest{},
	TransferCategory{}, InstanceExportPreview{}, InstanceExportProjectPreview{}, InstanceExportLoginPreview{}, InstanceExportRequest{}, InstanceExportProjectChoice{}, InstanceExportResult{},
	InstanceImportInspectRequest{}, InstanceImportContents{}, InstanceImportProjectContents{}, InstanceImportRequest{}, InstanceImportProjectChoice{}, InstanceImportReport{}, InstanceImportEntryReport{}, TransferConflict{}, TransferConflictField{},
	Connector{}, ConnectorCommand{}, SetConnectorCommand{}, HostConnector{}, ApproveHostConnectorRequest{}, SetConnectorRequest{}, ConnectorOverrideRequest{}, ConnectResult{}, SelfConnector{}, ConnectorTool{}, ConnectorRequest{},
	ScanConnectorsRequest{}, ConnectorScan{}, ConnectorUnreadable{}, ConnectorCandidate{}, ConnectorSource{}, ImportConnectorsRequest{}, ImportConnector{}, ImportConnectorsResult{}, ImportConnectorFailure{},
	PullRequest{}, Label{}, ProjectLabels{}, EditLabelsRequest{}, GitHubError{}, ProjectPullRequests{}, Issue{}, IssueHandoff{}, IssuePullRequest{}, ProjectIssues{}, MergePullRequestRequest{}, MergeWhenGreenRequest{}, MergeWhenGreen{}, PullRequestDetail{}, ForgeLink{}, PullCheck{}, PullRequestFiles{}, PullFile{}, PullFileDiff{}, SelfForge{}, SelfPullRequest{}, CreatePullRequestRequest{}, PullRequestAttachment{}, PullRequestComment{}, PullRequestComments{}, AddPullRequestCommentRequest{}, AgentChanges{}, RetireAdvice{}, FleetAgent{}, Fleet{}, RemoteAgent{}, Machine{}, RemoteAgentsChange{},
	RetireRequest{}, RetiredAgent{}, RetireResult{},
	Question{}, AskRequest{}, AnswerQuestionRequest{}, EscalateQuestionRequest{}, CredentialRequest{}, AnswerCredentialRequest{}, AgentEvent{}, FlaggedFile{}, AgentReview{}, ReviewPushback{}, AdversarialReview{}, AdversarialFinding{}, ReviewItem{}, ReviewHeadline{}, SetReviewHeadlineRequest{}, ReviewRequest{}, ReviewResult{}, RequestChangesRequest{}, DeclineRequest{}, DeclineResult{}, ReviewNote{}, AddReviewNoteRequest{}, EditReviewNoteRequest{}, ReviewCase{}, CaseClaim{}, CaseEvidence{}, CaseRect{}, MediaSteps{}, MediaStep{}, MediaSpan{}, CaseMarkRequest{}, ReviewRound{}, RoundCommit{}, RoundEvidence{}, AnswerNoteRequest{}, CaseGlance{}, CaseDot{},
	AndroidStatus{}, AndroidStartRequest{}, AndroidInstallRequest{}, AndroidInstallResult{},
	IOSStatus{}, IOSDevice{}, IOSDeviceRequest{}, IOSInput{}, IOSInstallRequest{}, IOSLaunchRequest{}, IOSOpenURLRequest{}, IOSResult{},
	HubUser{}, HubInfo{}, HubLoginRequest{}, HubSetupRequest{}, HubSession{}, HubPairRequest{}, HubPairing{}, HubPairTokenRequest{}, HubPairResult{}, HubPairingInfo{}, HubDevice{}, HubEnvironment{}, HubCreateEnvironmentRequest{}, HubEnvironmentToken{}, HubPoolInfo{}, HubPoolDescriptor{},
	Pool{}, PoolEncryption{}, HubPoolsRequest{}, HubPools{}, PoolConnectRequest{}, PoolQueue{}, PoolRunner{}, RemoteStatus{}, RemoteConnectRequest{}, RemotePairRequest{}, RemotePairing{}, MCPPairing{}, MCPPairings{}, MCPLocal{}, MCPTunnel{}, UpdateMCPRequest{}, MCPLocalHost{}, MCPLocalHostReport{}, MCPPairRequest{}, MCPPairingSecret{}, UsageStatsPending{},
	LANStatus{}, LANTunnel{}, LANPhone{}, PhonePush{}, PhonePushTest{}, PushStatus{}, UpdateLANRequest{}, LANPairing{}, LANHostReport{}, LANPairRequest{}, LANSession{}, LANComputer{}, ComputerRoute{}, ComputerHello{}, UpdateLANPhoneRequest{}, LANAuditEntry{}, LANAudit{},
	ConnectStatus{}, ConnectAccount{}, ConnectLink{}, ConnectPending{}, ConnectDevice{}, ConnectLinkRequest{}, ConnectDeletion{}, UpdateConnectRequest{}, ConnectApproveRequest{}, ConnectRedeemRequest{}, ConnectRedeemRefusal{}, ConnectMachines{}, ConnectMachine{}, ConnectOpen{}, ConnectHubs{}, ConnectHub{}, ConnectHubAdding{}, AddConnectHubRequest{}, PoolKeyRequest{}, ProjectSync{}, ProjectSyncComputer{}, ProjectSyncRequest{},
	ShareStatus{}, SharePeer{}, UpdateShareRequest{}, UpdateSharePeerRequest{}, SharePairing{}, ShareRemote{}, AddShareRemoteRequest{}, UpdateShareRemoteRequest{}, ProjectRemote{}, ShareRunOn{}, SharePeerUsage{}, Person{}, Here{}, HereRequest{}, PersonHere{}, ProjectHere{}, ShareActivity{}, ShareActivityEvent{}, ShareQueued{}, SyncPlanRequest{}, SyncPlan{}, SyncPlanRemote{}, SyncPlanProject{}, SyncConflict{}, SyncConflictVersion{}, SyncRequest{}, SyncReport{}, SyncRemoteReport{},
	ChatThread{}, ChatSearch{}, ChatSearchHit{}, ChatSnippetPart{}, ChatSession{}, ChatOption{}, ChatOptionChoice{}, ChatCommand{}, ChatItem{}, ChatTool{}, ChatBackgroundTask{}, ChatBackgroundDetail{}, ChatPage{}, ChatDiff{}, ChatPlanEntry{},
	ChatPermission{}, ChatSteer{}, ChatPermissionOption{}, ChatSubagent{}, ChatCompaction{}, ChatCacheExpired{}, ChatStatus{}, ChatRead{}, ReadChatRequest{}, UnreadChatRequest{}, ChatsUnread{}, AgentGoal{}, GoalSpec{}, GoalCheck{}, GoalResult{}, ChatProjectMessage{}, ChatScheduledRun{}, Schedule{}, ScheduleRun{}, ScheduleRequest{}, ScheduleChange{}, Hook{}, HookRun{}, HookRequest{}, HookTestRequest{}, Todo{}, TodoRequest{}, TodoOrder{}, TodoStartRequest{}, TodoStart{}, TodoCounts{}, TodoChange{}, QuotaPlan{}, QuotaPlanSettings{}, QuotaTodo{}, QuotaPlanRequest{}, ChatAgentPermission{}, ChatTurnResult{}, ChatMessageRequest{}, ChatMessageEdit{}, ChatImage{}, ChatImageUpload{}, ChatFile{}, ChatFileUpload{}, ChatAnswerRequest{}, ChatOptionRequest{}, ChatEvent{}, ChatAppend{}, ProjectChat{}, LeadSession{}, OnComputer{}, LeadSessionParent{}, LeadSessionFork{}, NewLeadSessionRequest{}, LeadSessionPatch{}, AgentSessionRequest{}, LeadSessionsChange{}, LeadSessionStatusChange{}, SeeLeadSessionRequest{}, LeadSessionSnooze{}, SessionsSettled{}, SessionOutput{}, SessionAgent{}, ChatLine{}, ChatCache{}, ChatCacheChoice{}, LeadRunners{}, LeadRunner{}, ToolInstall{}, ToolInstalls{}, LeadRunnerRequest{}, LeadAccount{}, LeadSessionOrder{}, LeadSessionGroup{}, NewLeadSessionGroup{}, LeadSessionGroupPatch{}, LeadSessionGroupOrder{},
	MemoryEvent{}, AddMemoryEventRequest{}, Memory{}, MemoryLoss{}, AddMemoryRequest{}, MemorySearchRequest{}, MemorySearchResults{},
	ShareMemoriesRequest{}, ShareMemoriesResult{},
	WorkingMemory{}, SimilarMemory{}, WorkingMemoryPatch{}, MemoryArtifact{}, AddArtifactRequest{}, AgentReport{}, AddReportRequest{},
	ContextRequest{}, ContextResult{}, ContextSection{}, ContextStats{}, ContextAccount{},
	ResolveMemoryRequest{}, ConsolidateRequest{}, TidyMemoryRequest{}, TidyMemoryResult{}, MemoryMerge{}, MemoryScrub{}, ConsolidationPass{}, MemoryConsolidation{}, MemoryDuplicate{},
	TokenCounts{}, ModelTokens{}, AgentTokens{}, TokenBucket{}, TokenReport{}, TokenTurn{}, ClaudeLimit{}, ClaudeLimitWindow{},
	Recap{}, RecapDay{}, RecapProject{}, RecapAgent{}, RecapModel{},
	VMStatus{}, VMMemory{}, VMDisk{}, VMDiskImage{}, VMHomeDisk{}, VMSwap{}, VMLimits{}, VMResizeRequest{}, VMStopRequest{},
	ReportSection{}, ReportDraftRequest{}, ReportDraft{}, ReportRequest{}, ReportSent{},
	SearchResults{}, SearchGroup{}, SearchHit{},
	Artifact{}, Artifacts{}, ArtifactPreview{}, PublishRenderRequest{}, PublishRenderResult{},
	FanOutRequest{}, FanOutVariant{}, FanOutResult{}, Group{}, GroupMember{}, KeepRequest{}, RecommendRequest{}, GroupChange{},
	Graph{}, GraphNode{}, GraphEdge{},
	TraceSpan{}, SpanStats{}, DiagnosticsSpans{}, DiagnosticsStalls{}, DiagnosticsCreates{}, AgentCreate{}, CreateStep{}, VMResourceSample{}, AgentResourceSample{}, AgentResources{}, DiagnosticsResources{}, PresenceRequest{}, PresenceView{}, HostPower{}, PresenceResponse{}, PresenceState{}, PresenceLease{}, AgentResourcePoint{}, AgentResourceHistory{}, AgentResourcesEvent{}, PackageCachePart{}, DiagnosticsPackageCache{}, ClientSpansRequest{},
	ShareReport{}, FileCount{}, DiagnosticsFiles{},
	DoctorCheck{}, DoctorReport{}, DoctorFixRequest{}, DoctorFix{}, DoctorFixResult{}, DoctorHomeRequest{}, DoctorHomeResult{},
}

var tsConstants = [][2]string{
	{"JobRunning", JobRunning}, {"JobSucceeded", JobSucceeded}, {"JobFailed", JobFailed}, {"JobCancelled", JobCancelled},
	{"EventJob", EventJob}, {"EventJobLog", EventJobLog}, {"EventAgent", EventAgent}, {"EventUsage", EventUsage}, {"EventAgentResources", EventAgentResources}, {"EventProject", EventProject}, {"EventMedia", EventMedia}, {"EventNotification", EventNotification}, {"EventNotificationsSeen", EventNotificationsSeen}, {"NotifyQuestion", NotifyQuestion}, {"NotifyMedia", NotifyMedia}, {"NotifyFinished", NotifyFinished}, {"NotifyFailed", NotifyFailed}, {"EventPulls", EventPulls}, {"EventIssues", EventIssues}, {"ForkUntrusted", ForkUntrusted}, {"ForkAllowed", ForkAllowed}, {"ForkAuthor", ForkAuthor}, {"ForkOwn", ForkOwn}, {"EventRemoteAgents", EventRemoteAgents}, {"EventTheme", EventTheme}, {"EventSettings", EventSettings}, {"EventUpdate", EventUpdate}, {"EventDisk", EventDisk}, {"EventRestartHold", EventRestartHold}, {"DiskOK", DiskOK}, {"DiskLow", DiskLow}, {"DiskFull", DiskFull}, {"EventLAN", EventLAN}, {"EventShare", EventShare}, {"ErrorShareSlotsFull", ErrorShareSlotsFull}, {"ShareAccessView", ShareAccessView}, {"ShareAccessChat", ShareAccessChat}, {"ShareAccessFull", ShareAccessFull}, {"EventHere", EventHere}, {"EventShareActivity", EventShareActivity}, {"EventShareOutbox", EventShareOutbox}, {"ChatAsideAway", ChatAsideAway}, {"ShareQueuedPrefix", ShareQueuedPrefix}, {"ShareDidCreateAgent", ShareDidCreateAgent}, {"ShareDidStartAgent", ShareDidStartAgent}, {"ShareDidStopAgent", ShareDidStopAgent}, {"ShareDidRemoveAgent", ShareDidRemoveAgent}, {"ShareDidMessage", ShareDidMessage}, {"ShareDidPrompt", ShareDidPrompt}, {"ShareDidAnswer", ShareDidAnswer}, {"ShareDidMerge", ShareDidMerge}, {"ShareDidReview", ShareDidReview}, {"ShareDidOpenDesktop", ShareDidOpenDesktop}, {"ShareDidOpenTerminal", ShareDidOpenTerminal}, {"EventSnap", EventSnap}, {"EventFiles", EventFiles},
	{"EventConnect", EventConnect},
	{"PushFinished", PushFinished}, {"PushNeedsYou", PushNeedsYou}, {"PushPRReady", PushPRReady}, {"PushCIFailed", PushCIFailed},
	{"FileModified", FileModified}, {"FileAdded", FileAdded}, {"FileDeleted", FileDeleted}, {"FileUntracked", FileUntracked},
	{"DoctorOK", DoctorOK}, {"DoctorWarn", DoctorWarn}, {"DoctorFail", DoctorFail}, {"DoctorAILogin", DoctorAILogin},
	{"SetupOK", SetupOK}, {"SetupMissing", SetupMissing}, {"SetupOutdated", SetupOutdated}, {"SetupOptional", SetupOptional}, {"SetupUpdating", SetupUpdating}, {"SetupBuilding", SetupBuilding},
	{"ImageBuildIdle", ImageBuildIdle}, {"ImageBuilding", ImageBuilding}, {"ImageBuildFailed", ImageBuildFailed},
	{"InAgentSocket", InAgentSocket}, {"ErrorFolderNotEmpty", ErrorFolderNotEmpty}, {"ErrorNotOnServer", ErrorNotOnServer}, {"ServerFeatureSnapshots", ServerFeatureSnapshots}, {"ServerFeatureFork", ServerFeatureFork}, {"ServerFeatureRecreate", ServerFeatureRecreate}, {"ServerFeatureAndroid", ServerFeatureAndroid}, {"ServerFeatureIOS", ServerFeatureIOS}, {"ServerFeatureMachineDisk", ServerFeatureMachineDisk}, {"ServerFeatureProjectBase", ServerFeatureProjectBase}, {"ServerFeatureBaseImage", ServerFeatureBaseImage}, {"ServerFeatureStoppedMachines", ServerFeatureStoppedMachines}, {"ServerFeatureTransfer", ServerFeatureTransfer}, {"ServerFeaturePastAgentRestore", ServerFeaturePastAgentRestore}, {"ServerFeatureDiskTrim", ServerFeatureDiskTrim}, {"ReclaimAgentless", ReclaimAgentless}, {"ReclaimSnapshot", ReclaimSnapshot}, {"ReclaimBuildOutput", ReclaimBuildOutput}, {"ServerFeaturePackageCache", ServerFeaturePackageCache}, {"ServerFeatureHostCommands", ServerFeatureHostCommands}, {"ServerFeatureVMShare", ServerFeatureVMShare}, {"ServerFeatureAddFolder", ServerFeatureAddFolder}, {"ServerFeatureCloneFolder", ServerFeatureCloneFolder}, {"ServerFeatureNesting", ServerFeatureNesting}, {"ServerFeaturePlacement", ServerFeaturePlacement}, {"ErrorNotARepository", ErrorNotARepository}, {"ErrorMergeConflict", ErrorMergeConflict}, {"ErrorFolderExists", ErrorFolderExists}, {"ErrorBadRepoURL", ErrorBadRepoURL}, {"ErrorProtectedProcess", ErrorProtectedProcess}, {"ProcessTreeAgent", ProcessTreeAgent}, {"ProcessTreeTool", ProcessTreeTool}, {"ProcessTreeSystem", ProcessTreeSystem},
	{"ErrorPassphraseNeeded", ErrorPassphraseNeeded}, {"ErrorWrongPassphrase", ErrorWrongPassphrase}, {"ErrorNewerExport", ErrorNewerExport},
	{"DefaultLanguage", DefaultLanguage},
	{"PRStateOpen", PRStateOpen}, {"PRStateMerged", PRStateMerged}, {"PRStateClosed", PRStateClosed}, {"PRStateNone", PRStateNone},
	{"GraphProject", GraphProject}, {"GraphAgent", GraphAgent}, {"GraphSession", GraphSession}, {"GraphGroup", GraphGroup}, {"GraphStack", GraphStack}, {"GraphFanOut", GraphFanOut}, {"GraphMade", GraphMade}, {"GraphMessages", GraphMessages}, {"GraphLocal", GraphLocal}, {"GraphPoolPrefix", GraphPoolPrefix}, {"GraphMachinePrefix", GraphMachinePrefix},
	{"LeadName", LeadName}, {"HomeProject", HomeProject}, {"AgentModelAuto", AgentModelAuto}, {"DefaultFinishCheck", DefaultFinishCheck},
	{"ConsolidationModelCheap", ConsolidationModelCheap}, {"ConsolidationModelChat", ConsolidationModelChat},
	{"OverviewLead", OverviewLead}, {"OverviewSessions", OverviewSessions}, {"OverviewQuestions", OverviewQuestions}, {"OverviewIcon", OverviewIcon}, {"OverviewFleet", OverviewFleet}, {"EventGroup", EventGroup}, {"EventChat", EventChat}, {"EventChatCache", EventChatCache}, {"EventChatRead", EventChatRead}, {"EventLeadSessions", EventLeadSessions}, {"EventSessionsSettled", EventSessionsSettled}, {"EventLeadSessionStatus", EventLeadSessionStatus}, {"SessionNeedsYou", SessionNeedsYou}, {"SessionFailed", SessionFailed}, {"SessionWorking", SessionWorking}, {"SessionIdle", SessionIdle}, {"EventQuestion", EventQuestion}, {"EventSchedule", EventSchedule}, {"EventHooks", EventHooks}, {"HookBeforeCreate", HookBeforeCreate}, {"HookAfterRetire", HookAfterRetire}, {"EventTodo", EventTodo}, {"EventAgentEvent", EventAgentEvent},
	{"ReachOnline", ReachOnline}, {"ReachOffline", ReachOffline}, {"ReachUnknown", ReachUnknown},
	{"ReviewByRisk", ReviewByRisk}, {"ReviewNewest", ReviewNewest}, {"RiskCIFiles", RiskCIFiles}, {"RiskHookFiles", RiskHookFiles}, {"RiskAIToolFiles", RiskAIToolFiles}, {"RiskEditorFiles", RiskEditorFiles}, {"RiskChecksFailing", RiskChecksFailing}, {"RiskChecksFlaky", RiskChecksFlaky}, {"RiskChecksPending", RiskChecksPending}, {"RiskProblems", RiskProblems}, {"RiskAdversarial", RiskAdversarial}, {"RiskFailedClaims", RiskFailedClaims}, {"RiskLarge", RiskLarge}, {"RiskMedium", RiskMedium}, {"RiskNoProof", RiskNoProof}, {"RiskNoTests", RiskNoTests}, {"RiskNoMedia", RiskNoMedia}, {"RiskUnproven", RiskUnproven}, {"RiskUnknown", RiskUnknown}, {"RiskClear", RiskClear}, {"RiskOfFiles", RiskOfFiles}, {"RiskOfSize", RiskOfSize}, {"RiskOfChecks", RiskOfChecks}, {"RiskOfProof", RiskOfProof},
	{"ReviewReviewed", ReviewReviewed}, {"ReviewDismissed", ReviewDismissed}, {"EventReview", EventReview},
	{"AgentCreated", AgentCreated}, {"AgentFinished", AgentFinished}, {"AgentAsked", AgentAsked}, {"AgentAnswered", AgentAnswered},
	{"AgentReviewed", AgentReviewed}, {"AgentReviewPass", AgentReviewPass}, {"AgentReviewProblems", AgentReviewProblems}, {"AgentReviewError", AgentReviewError},
	{"AgentAdversarialReviewed", AgentAdversarialReviewed}, {"AdversarialOK", AdversarialOK}, {"AdversarialConcerns", AdversarialConcerns}, {"AdversarialFail", AdversarialFail}, {"AdversarialError", AdversarialError}, {"AdversarialRouteLead", AdversarialRouteLead}, {"AdversarialRouteAgent", AdversarialRouteAgent},
	{"CredentialGitHub", CredentialGitHub}, {"CredentialSecret", CredentialSecret}, {"CredentialIOSPorts", CredentialIOSPorts},
	{"ClaudeCredentialVariables", toolcreds.Joined("claude")}, {"CodexCredentialVariables", toolcreds.Joined("codex")}, {"OpenCodeCredentialVariables", toolcreds.Joined("opencode")}, {"GeminiCredentialVariables", toolcreds.Joined("gemini")}, {"CopilotCredentialVariables", toolcreds.Joined("copilot")},
	{"ConnectorOAuth", ConnectorOAuth}, {"ConnectorSecret", ConnectorSecret}, {"ConnectorNone", ConnectorNone}, {"ConnectorWide", ConnectorWide},
	{"ConnectorConnected", ConnectorConnected}, {"ConnectorDisconnected", ConnectorDisconnected}, {"ConnectorConnecting", ConnectorConnecting}, {"ConnectorError", ConnectorError},
	{"EventConnector", EventConnector}, {"QuestionConnector", QuestionConnector},
	{"TransportHTTP", TransportHTTP}, {"TransportSSE", TransportSSE}, {"TransportStdio", TransportStdio},
	{"ConnectorProblemStdio", ConnectorProblemStdio}, {"ConnectorProblemCommand", ConnectorProblemCommand}, {"ConnectorApproval", ConnectorApproval}, {"CommandStopped", CommandStopped}, {"CommandStarting", CommandStarting}, {"CommandRunning", CommandRunning}, {"HostConnectorsPath", HostConnectorsPath}, {"ConnectorProblemSSE", ConnectorProblemSSE}, {"ConnectorProblemURL", ConnectorProblemURL}, {"ConnectorProblemVariable", ConnectorProblemVariable},
	{"ArtifactActive", ArtifactActive}, {"ArtifactExpired", ArtifactExpired}, {"ArtifactUnavailable", ArtifactUnavailable},
	{"GitHubNoAccount", GitHubNoAccount}, {"GitHubNoAccess", GitHubNoAccess}, {"GitHubBadToken", GitHubBadToken}, {"GitHubRateLimited", GitHubRateLimited}, {"GitHubOtherErr", GitHubOtherErr},
	{"ChatOff", ChatOff}, {"ChatStarting", ChatStarting}, {"ChatReady", ChatReady}, {"ChatRunning", ChatRunning}, {"ChatWaiting", ChatWaiting}, {"ChatError", ChatError}, {"ChatOptionPlan", ChatOptionPlan},
	{"MemoryKindProject", MemoryKindProject}, {"MemoryKindEpisodic", MemoryKindEpisodic}, {"MemoryKindDecision", MemoryKindDecision},
	{"MemoryKindDiscovery", MemoryKindDiscovery}, {"MemoryKindIssue", MemoryKindIssue},
	{"MemoryKindInstruction", MemoryKindInstruction},
	{"MemorySourceRepository", MemorySourceRepository},
	{"MemoryAuthorUser", MemoryAuthorUser}, {"MemoryAuthorLead", MemoryAuthorLead},
	{"MemoryAuthorAgent", MemoryAuthorAgent}, {"MemoryAuthorDistilled", MemoryAuthorDistilled},
	{"ReportKindProblem", ReportKindProblem}, {"ReportKindError", ReportKindError},
	{"ReportSectionSystem", ReportSectionSystem}, {"ReportSectionDaemonLog", ReportSectionDaemonLog}, {"ReportSectionVMLog", ReportSectionVMLog},
	{"ReportSectionAppLog", ReportSectionAppLog}, {"ReportSectionAppErrors", ReportSectionAppErrors}, {"ReportSectionError", ReportSectionError},
	{"ReportDone", ReportDone}, {"ReportPartial", ReportPartial}, {"ReportBlocked", ReportBlocked}, {"ReportFailed", ReportFailed},
	{"ContextForLead", ContextForLead}, {"ContextForAgent", ContextForAgent}, {"ContextForTool", ContextForTool},
	{"ConsolidationMechanical", ConsolidationMechanical}, {"ConsolidationDistill", ConsolidationDistill},
	{"SearchProjects", SearchProjects}, {"SearchSessions", SearchSessions}, {"SearchAgents", SearchAgents}, {"SearchChats", SearchChats}, {"SearchMemories", SearchMemories},
	{"SearchEvents", SearchEvents}, {"SearchReports", SearchReports}, {"SearchMedia", SearchMedia}, {"SearchSkills", SearchSkills},
	{"SearchConnectors", SearchConnectors}, {"SearchNotes", SearchNotes}, {"SearchPulls", SearchPulls},
	{"TokensTurn", TokensTurn}, {"TokensBackground", TokensBackground}, {"TokensCompaction", TokensCompaction}, {"TokensConsolidation", TokensConsolidation}, {"TokensKeepalive", TokensKeepalive}, {"TokensReview", TokensReview}, {"TokensStatus", TokensStatus},
	{"ChatStatusAnswering", ChatStatusAnswering}, {"ChatStatusAnswered", ChatStatusAnswered}, {"ChatStatusFailed", ChatStatusFailed}, {"ChatStatusSteered", ChatStatusSteered},
	{"ChatIntentTell", ChatIntentTell}, {"ChatIntentAsk", ChatIntentAsk}, {"ChatIntentAuto", ChatIntentAuto},
	{"FeatureDesktopOpen", FeatureDesktopOpen}, {"FeatureTerminalOpen", FeatureTerminalOpen}, {"FeatureAndroidOpen", FeatureAndroidOpen}, {"FeatureAgentMediaView", FeatureAgentMediaView},
	{"FeatureProjectMediaView", FeatureProjectMediaView}, {"FeaturePullList", FeaturePullList}, {"FeatureMemoryView", FeatureMemoryView}, {"FeatureTokensView", FeatureTokensView},
	{"FeatureSettingsEnvironment", FeatureSettingsEnvironment}, {"FeatureSettingsAccounts", FeatureSettingsAccounts}, {"FeatureSettingsLead", FeatureSettingsLead}, {"FeatureSettingsAgents", FeatureSettingsAgents},
	{"FeatureSettingsGeneral", FeatureSettingsGeneral}, {"FeatureSettingsModels", FeatureSettingsModels}, {"FeatureSettingsResources", FeatureSettingsResources}, {"FeatureSettingsProject", FeatureSettingsProject}, {"FeatureSettingsSearch", FeatureSettingsSearch}, {"FeatureChatFind", FeatureChatFind}, {"FeatureSearchOpen", FeatureSearchOpen},
	{"FeatureMenuOpenChat", FeatureMenuOpenChat}, {"FeatureMenuOpenTerminal", FeatureMenuOpenTerminal}, {"FeatureMenuInfo", FeatureMenuInfo}, {"FeatureMenuLifecycle", FeatureMenuLifecycle}, {"FeatureMenuRetire", FeatureMenuRetire}, {"FeatureMenuReplay", FeatureMenuReplay}, {"FeatureMenuMove", FeatureMenuMove},
	{"FeatureMenuCopyBranch", FeatureMenuCopyBranch}, {"FeatureMenuOpenPullRequest", FeatureMenuOpenPullRequest}, {"FeatureMenuDestroy", FeatureMenuDestroy},
	{"ModeHost", ModeHost}, {"ModeVM", ModeVM}, {"VMDriverLima", VMDriverLima}, {"VMDriverCloudHypervisor", VMDriverCloudHypervisor},
	{"VMOff", VMOff}, {"VMStarting", VMStarting}, {"VMRunning", VMRunning}, {"VMPaused", VMPaused}, {"VMStopping", VMStopping}, {"VMMissing", VMMissing},
	{"SpanLevelWarn", SpanLevelWarn}, {"SpanSourceApp", SpanSourceApp},
	{"EventCustomization", EventCustomization}, {"EventProfiles", EventProfiles}, {"PlaceLocal", PlaceLocal}, {"EventSpeech", EventSpeech}, {"SpeechEngineLocal", SpeechEngineLocal}, {"SpeechEngineOpenAI", SpeechEngineOpenAI}, {"SpeechEngineElevenLabs", SpeechEngineElevenLabs}, {"SpeechVoiceSystem", SpeechVoiceSystem}, {"DensityCompact", DensityCompact}, {"DensityComfortable", DensityComfortable}, {"DensitySpacious", DensitySpacious},
	{"RadiusSharp", RadiusSharp}, {"RadiusSubtle", RadiusSubtle}, {"RadiusDefault", RadiusDefault}, {"RadiusRound", RadiusRound},
	{"FontSizeDefault", strconv.Itoa(FontSizeDefault)}, {"SidebarSettings", SidebarSettings},
	{"SidebarTopItems", strings.Join(SidebarTopItems, " ")}, {"SidebarFootItems", strings.Join(SidebarFootItems, " ")},
}

func TestTypeScriptTypesAreUpToDate(t *testing.T) {
	want := typeScript()
	if os.Getenv("UPDATE_TS") != "" {
		if err := os.MkdirAll(filepath.Dir(tsFile), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(tsFile, []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(tsFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("%s is out of date: run UPDATE_TS=1 go test ./internal/api", tsFile)
	}
}

// writeFields renders a struct's fields. An embedded struct without a json tag
// is inlined, because that is what encoding/json does with it: FleetAgent
// embeds Agent, and its JSON has Agent's fields at the top level.
func writeFields(b *strings.Builder, t reflect.Type) {
	for i := range t.NumField() {
		f := t.Field(i)
		name, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "-" || !f.IsExported() {
			continue
		}
		if f.Anonymous && name == "" && f.Type.Kind() == reflect.Struct {
			writeFields(b, f.Type)
			continue
		}
		if name == "" {
			name = f.Name
		}
		optional := ""
		if strings.Contains(opts, "omitempty") || f.Type.Kind() == reflect.Pointer {
			optional = "?"
		}
		fmt.Fprintf(b, "  %s%s: %s;\n", name, optional, tsType(f.Type))
	}
}

func typeScript() string {
	var b strings.Builder
	b.WriteString("// Generated from internal/api/types.go. Don't edit: run UPDATE_TS=1 go test ./internal/api\n")
	for _, v := range tsTypes {
		t := reflect.TypeOf(v)
		fmt.Fprintf(&b, "\nexport interface %s {\n", t.Name())
		writeFields(&b, t)
		b.WriteString("}\n")
	}
	b.WriteString("\n")
	for _, c := range tsConstants {
		fmt.Fprintf(&b, "export const %s = %q;\n", c[0], c[1])
	}
	return b.String()
}

func tsType(t reflect.Type) string {
	switch t {
	case reflect.TypeFor[time.Time]():
		return "string"
	case reflect.TypeFor[json.RawMessage]():
		return "unknown"
	}
	switch t.Kind() {
	case reflect.Pointer:
		return tsType(t.Elem())
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "boolean"
	case reflect.Int, reflect.Int64, reflect.Uint16, reflect.Float64:
		return "number"
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			return "string" // []byte, as base64
		}
		return tsType(t.Elem()) + "[]"
	case reflect.Map:
		return "Record<" + tsType(t.Key()) + ", " + tsType(t.Elem()) + ">"
	case reflect.Struct:
		return t.Name()
	case reflect.Interface:
		return "unknown"
	}
	panic("no TypeScript type for " + t.String())
}
