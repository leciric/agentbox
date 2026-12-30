// Generated from internal/api/types.go. Don't edit: run UPDATE_TS=1 go test ./internal/api

export interface SpeechModel {
  id: string;
  kind: string;
  name: string;
  description: string;
  size: number;
  languages: string[];
  recommended: boolean;
  state: string;
  downloaded: number;
  error?: string;
  voices: SpeechVoice[];
}

export interface SpeechVoice {
  id: string;
  name: string;
  language: string;
}

export interface SpeechSettings {
  engine: string;
  model: string;
  language: string;
  voice: string;
  systemVoice: string;
}

export interface SpeechCloud {
  provider: string;
  name: string;
  keySet: boolean;
}

export interface SpeechStatus {
  settings: SpeechSettings;
  local: boolean;
  runtime: SpeechModel;
  models: SpeechModel[];
  cloud: SpeechCloud[];
  model: string;
  dictation: boolean;
  readAloud: boolean;
}

export interface UpdateSpeechRequest {
  engine?: string;
  model?: string;
  language?: string;
  voice?: string;
  systemVoice?: string;
}

export interface SpeechKeyRequest {
  value: string;
}

export interface TranscribeRequest {
  audio: string;
  language?: string;
}

export interface Transcription {
  text: string;
  engine: string;
}

export interface SynthesizeRequest {
  text: string;
  voice?: string;
}

export interface Synthesis {
  audio: string;
}

export interface Project {
  name: string;
  displayName: string;
  root: string;
  branch: string;
  envFiles: string[];
  android: boolean;
  ios: boolean;
  claudeAccount: string;
  claudeAccounts: string[];
  githubAccount: string;
  codexAccount: string;
  openCodeAccounts: Record<string, string>;
  cursorAccount: string;
  geminiAccount: string;
  copilotAccount: string;
  allowedAccounts: Record<string, string[]>;
  accountProfile: number;
  accountProfileName: string;
  accountOverrides: string[];
  autonomy: string;
  agentModel: string;
  agentTool: string;
  agentEffort: string;
  agentContextWindow: string;
  agentMode: string;
  branchPrefix: string;
  commitName: string;
  commitEmail: string;
  finishCheck: string;
  finishCheckSet: boolean;
  finishNotices: string;
  rolloverThreshold: number;
  contextBudget: number;
  consolidation: number;
  consolidationModel: string;
  section: string;
  position: number;
  nesting: boolean;
  iosForwardPorts: number[];
  agentPRs: boolean;
  noRemote: boolean;
  githubRepo?: string;
  prWatch: string;
  maxRunning: number;
  maxRunningNow: number;
  syncBase: boolean;
  settleHours: number;
  fullTestSuite: boolean;
  pickUpIssues: boolean;
  pullRequests: boolean;
  reviewFinishes: boolean;
  reviewModel: string;
  reviewRounds: number;
  placement?: string;
  places: ProjectPlaces;
  prWatching: boolean;
  prSteering: boolean;
  createdAt: string;
  iconVersion: number;
  remote?: ProjectRemote;
}

export interface PRSteering {
  on: boolean;
  prefix: string;
  watching: boolean;
  problem?: string;
  users: PRSteerUser[];
  own: string[];
}

export interface PRSteerUser {
  id: number;
  login: string;
  addedAt: string;
}

export interface PullFork {
  repo?: string;
  ownerId?: number;
  authorId?: number;
  trust: string;
  moved?: boolean;
}

export interface UntrustedPull {
  number: number;
  url?: string;
  title?: string;
  repo?: string;
  author?: string;
  ref?: string;
}

export interface ForkAuthors {
  problem?: string;
  users: PRSteerUser[];
}

export interface AllowForkPullRequest {
  headSha: string;
}

export interface UpdatePRSteeringRequest {
  on: boolean;
}

export interface AddPRSteerUserRequest {
  login: string;
}

export interface OverviewItem {
  project: string;
  part: string;
  status: number;
  body?: unknown;
  late?: boolean;
}

export interface ProjectActivity {
  project: string;
  lastActivity?: string;
  lastMessage?: string;
}

export interface ProjectIcon {
  source: string;
  emoji?: string;
  image?: string;
  detectedFrom?: string;
  hasDetected?: boolean;
}

export interface ProjectIconCandidate {
  from: string;
  image: string;
  chosen?: boolean;
}

export interface SetProjectIconRequest {
  emoji?: string;
  candidate?: string;
  image?: string;
}

export interface AddProjectRequest {
  path: string;
  name?: string;
  claudeAccount?: string;
  githubAccount?: string;
  codexAccount?: string;
  openCodeAccounts?: Record<string, string>;
  cursorAccount?: string;
  geminiAccount?: string;
  copilotAccount?: string;
  accountProfile?: number;
  copyToLinux?: boolean;
  create?: boolean;
  commitFiles?: boolean;
  init?: boolean;
  agentPRs?: boolean;
}

export interface SkippedPath {
  path: string;
  bytes: number;
  reason: string;
}

export interface MergeAgentRequest {
  message?: string;
}

export interface MergeAgentResult {
  branch: string;
  into: string;
  commit: string;
  fastForward: boolean;
  upToDate: boolean;
}

export interface CloneProjectRequest {
  url: string;
  path: string;
  name?: string;
  claudeAccount?: string;
  githubAccount?: string;
  codexAccount?: string;
  openCodeAccounts?: Record<string, string>;
  cursorAccount?: string;
  geminiAccount?: string;
  copilotAccount?: string;
  accountProfile?: number;
  copyToLinux?: boolean;
  create?: boolean;
  commitFiles?: boolean;
  init?: boolean;
  agentPRs?: boolean;
}

export interface UpdateProjectRequest {
  displayName?: string;
  claudeAccount?: string;
  claudeAccounts?: string[];
  githubAccount?: string;
  codexAccount?: string;
  openCodeAccounts?: Record<string, string>;
  cursorAccount?: string;
  geminiAccount?: string;
  copilotAccount?: string;
  allowedAccounts?: Record<string, string[]>;
  accountProfile?: number;
  accountOverrides?: string[];
  moveClaudeAgents?: boolean;
  moveGitHubAgents?: boolean;
  autonomy?: string;
  agentModel?: string;
  agentTool?: string;
  agentEffort?: string;
  agentContextWindow?: string;
  agentMode?: string;
  branchPrefix?: string;
  commitName?: string;
  commitEmail?: string;
  finishCheck?: string;
  finishCheckDefault?: boolean;
  finishNotices?: string;
  rolloverThreshold?: number;
  contextBudget?: number;
  consolidation?: number;
  consolidationModel?: string;
  nesting?: boolean;
  iosForwardPorts?: number[];
  agentPRs?: boolean;
  prWatch?: string;
  maxRunning?: number;
  syncBase?: boolean;
  settleHours?: number;
  fullTestSuite?: boolean;
  pickUpIssues?: boolean;
  pullRequests?: boolean;
  reviewFinishes?: boolean;
  reviewModel?: string;
  reviewRounds?: number;
  placement?: string;
  places?: UpdateProjectPlaces;
}

export interface Section {
  id: string;
  name: string;
  position: number;
  collapsed: boolean;
  color: string;
  description: string;
  iconKind?: string;
  icon?: string;
  iconVersion?: number;
  createdAt: string;
}

export interface SectionIcon {
  kind: string;
  icon?: string;
  image?: string;
}

export interface SetSectionIconRequest {
  emoji?: string;
  symbol?: string;
  image?: string;
}

export interface AddSectionRequest {
  name: string;
}

export interface UpdateSectionRequest {
  name?: string;
  collapsed?: boolean;
  color?: string;
  description?: string;
}

export interface ProjectLayout {
  sections: SectionProjects[];
  loose: string[];
}

export interface SectionProjects {
  id: string;
  projects: string[];
}

export interface SidebarLayout {
  hidden: string[];
}

export interface Notes {
  text: string;
  updatedAt?: string;
}

export interface NotesRequest {
  text: string;
}

export interface AgentFiles {
  hasFile: boolean;
  files: AgentFile[];
  skipped: SkippedFile[];
  send: boolean;
}

export interface AgentFile {
  path: string;
  size: number;
  listed: boolean;
}

export interface SkippedFile {
  path: string;
  reason: string;
}

export interface AgentFilesRequest {
  send: boolean;
}

export interface Instructions {
  text: string;
  updatedAt?: string;
  limit: number;
}

export interface InstructionsRequest {
  text: string;
}

export interface Settings {
  uncopiedMigration?: UncopiedMigration;
  defaultClaudeModel: string;
  defaultAgentContextWindow: string;
  enforceAgentDefaults: boolean;
  defaultLeadModel: string;
  defaultLeadContextWindow: string;
  cloneFolder: string;
  defaultLeadEffort: string;
  defaultLeadMode: string;
  claudeModelChoices: ChatOptionChoice[];
  claudeModels: ClaudeModel[];
  newClaudeModels: NewClaudeModel[];
  claudeContextWindows: Record<string, number[]>;
  claudeMenuKnown: boolean;
  defaultClaudeEffort: string;
  claudeEffortChoices: ChatOptionChoice[];
  claudeModeChoices: ChatOptionChoice[];
  openCodeModelChoices: ChatOptionChoice[];
  openCodeReady: boolean;
  openCodeVersion: string;
  cursorModelChoices: ChatOptionChoice[];
  cursorReady: boolean;
  defaultCursorModel: string;
  defaultCursorEffort: string;
  geminiModelChoices: ChatOptionChoice[];
  geminiReady: boolean;
  defaultGeminiModel: string;
  copilotModelChoices: ChatOptionChoice[];
  copilotReady: boolean;
  defaultCopilotModel: string;
  codexModelChoices: ChatOptionChoice[];
  codexReady: boolean;
  lastAgentPick: AgentPick;
  firstRun: boolean;
  resumeAfterLimit: boolean;
  continueAfterRestart: boolean;
  compactIdleChats: boolean;
  fewerWorkersForMemory: boolean;
  slowHeavyWriters: boolean;
  creditAITool: boolean;
  builtWithBadge: boolean;
  builtWithBadgeOffer: boolean;
  seenFeatures: string[];
  forgeGitLab: boolean;
  claudeCompactWindow: number;
  updateCheck: boolean;
  usageStats: boolean;
  agentGPU: boolean;
  blockFullSuite: boolean;
  cockpitMode: boolean;
  quietLead: boolean;
  chatReadMarker: boolean;
  adversarialReview: boolean;
  adversarialReviewRoute: string;
  adversarialReviewModel: string;
  autoApproveBypass: boolean;
  autoApproveAgents: boolean;
  autoApproveLeads: boolean;
  autoApproveExcluded: string[];
  vmGPU: VMGPU;
  errorReports: boolean;
  prWatch: boolean;
  mergeWhenGreen: boolean;
  maxRunning: number;
  agentQueue: boolean;
  mediaRetention: string;
  language: string;
  timezone: string;
  defaultClaudeCompactWindow: number;
  diskFloorMin: number;
  diskFloorPercent: number;
  agentMemoryShare: number;
  defaultAgentMemoryShare: number;
  minAgentMemoryShare: number;
  maxAgentMemoryShare: number;
  agentMemoryLimit: number;
  vmMemory: number;
  autoStopIdle: boolean;
  removeStopped: boolean;
  removeStoppedDays: number;
  dockerPruneOnStop: boolean;
  idleTimeSeconds: number;
  idleReclaim: boolean;
  idleFreezeSeconds: number;
  idleStopSeconds: number;
  autoCleanup: boolean;
  autoCleanupIdleSeconds: number;
  restoreSnapshotDays: number;
  leadRecheck: boolean;
  leadRecheckMinutes: number;
  leadSleep: boolean;
  leadSleepMinutes: number;
  imageCache: boolean;
  imageCacheMaxBytes: number;
  defaultImageCacheMaxBytes: number;
  imageCacheBytes: number;
  packageCache: boolean;
  packageCacheMaxBytes: number;
  defaultPackageCacheMaxBytes: number;
  packageCacheBytes: number;
  localNodeModules: boolean;
  claudeCodeUpdate: ToolAutoUpdate;
  codexUpdate: ToolAutoUpdate;
}

export interface UncopiedMigration {
  at: string;
  reason: string;
}

export interface AgentPick {
  ai: string;
  model: string;
  effort: string;
}

export interface ToolAutoUpdate {
  on: boolean;
  installed: string;
  pinned: string;
  latest: string;
  checkedAt?: string;
  error?: string;
  checking: boolean;
  job?: string;
  leads?: string;
  leadsError?: string;
}

export interface ClaudeModel {
  value: string;
  name: string;
  description?: string;
  added?: boolean;
  hidden?: boolean;
}

export interface NewClaudeModel {
  value: string;
  name: string;
  default?: boolean;
}

export interface AddClaudeModel {
  value: string;
  name?: string;
}

export interface UpdateSettingsRequest {
  defaultClaudeModel?: string;
  defaultAgentContextWindow?: string;
  enforceAgentDefaults?: boolean;
  defaultLeadModel?: string;
  defaultLeadContextWindow?: string;
  cloneFolder?: string;
  defaultClaudeEffort?: string;
  defaultLeadEffort?: string;
  defaultLeadMode?: string;
  defaultCursorModel?: string;
  defaultCursorEffort?: string;
  defaultGeminiModel?: string;
  defaultCopilotModel?: string;
  lastAgentPick?: AgentPick;
  firstRunDone?: boolean;
  openCodeVersion?: string;
  resumeAfterLimit?: boolean;
  continueAfterRestart?: boolean;
  compactIdleChats?: boolean;
  fewerWorkersForMemory?: boolean;
  slowHeavyWriters?: boolean;
  creditAITool?: boolean;
  builtWithBadge?: boolean;
  dismissBuiltWithBadgeOffer?: boolean;
  addClaudeModel?: AddClaudeModel;
  removeClaudeModel?: string;
  hideClaudeModel?: string;
  showClaudeModel?: string;
  dismissNewClaudeModel?: string;
  seeFeature?: string;
  forgeGitLab?: boolean;
  claudeCompactWindow?: number;
  updateCheck?: boolean;
  updateChannel?: string;
  usageStats?: boolean;
  agentGPU?: boolean;
  blockFullSuite?: boolean;
  cockpitMode?: boolean;
  quietLead?: boolean;
  chatReadMarker?: boolean;
  adversarialReview?: boolean;
  adversarialReviewRoute?: string;
  adversarialReviewModel?: string;
  autoApproveBypass?: boolean;
  autoApproveAgents?: boolean;
  autoApproveLeads?: boolean;
  autoApproveExcluded?: string[];
  errorReports?: boolean;
  prWatch?: boolean;
  mergeWhenGreen?: boolean;
  maxRunning?: number;
  agentQueue?: boolean;
  mediaRetention?: string;
  language?: string;
  timezone?: string;
  autoStopIdle?: boolean;
  removeStopped?: boolean;
  removeStoppedDays?: number;
  dockerPruneOnStop?: boolean;
  idleTimeSeconds?: number;
  idleReclaim?: boolean;
  idleFreezeSeconds?: number;
  idleStopSeconds?: number;
  autoCleanup?: boolean;
  autoCleanupIdleSeconds?: number;
  restoreSnapshotDays?: number;
  leadRecheck?: boolean;
  leadRecheckMinutes?: number;
  leadSleep?: boolean;
  leadSleepMinutes?: number;
  diskFloorMin?: number;
  diskFloorPercent?: number;
  agentMemoryShare?: number;
  imageCache?: boolean;
  imageCacheMaxBytes?: number;
  clearImageCache?: boolean;
  packageCache?: boolean;
  packageCacheMaxBytes?: number;
  clearPackageCache?: boolean;
  localNodeModules?: boolean;
  claudeCodeAutoUpdate?: boolean;
  checkClaudeCode?: boolean;
  codexAutoUpdate?: boolean;
  checkCodex?: boolean;
}

export interface Agent {
  untrusted?: UntrustedPull;
  ref: string;
  project: string;
  name: string;
  title: string;
  instance: string;
  ai: string;
  autonomous: boolean;
  branch: string;
  baseRef: string;
  baseCommit: string;
  worktree: string;
  source: string;
  placement?: string;
  claudeAccount: string;
  codexAccount?: string;
  openCodeAccounts?: Record<string, string>;
  cursorAccount?: string;
  geminiAccount?: string;
  copilotAccount?: string;
  githubAccount: string;
  interface: string;
  chat?: string;
  leadSession?: string;
  stalledSince?: string;
  context?: AgentContext;
  stuck?: AgentStuck;
  background?: string[];
  outcome?: string;
  outcomeNote?: string;
  outcomeUntil?: string;
  changesRequested?: string;
  state: string;
  queuePosition?: number;
  waiting?: string;
  overlaps?: FileOverlap[];
  waitingForImage?: boolean;
  poolQueue?: PoolQueue;
  poolRunner?: PoolRunner;
  unreachable?: boolean;
  createJob?: string;
  memory?: MemoryHold;
  reclaimed?: string;
  hold?: string;
  goal?: AgentGoal;
  ip: string;
  createdAt: string;
  computer?: OnComputer;
}

export interface WorktreeFiles {
  files: string[];
  truncated: boolean;
}

export interface FileEntry {
  name: string;
  path: string;
  dir: boolean;
  size?: number;
  ignored?: boolean;
  symlink?: boolean;
}

export interface FileList {
  path: string;
  entries: FileEntry[];
  truncated: boolean;
}

export interface FileStatus {
  base: string;
  changes: Record<string, string>;
  truncated: boolean;
}

export interface FileContent {
  path: string;
  size: number;
  binary?: boolean;
  image?: string;
  data?: string;
  text?: string;
  truncated?: boolean;
  pdf?: boolean;
  sqlite?: boolean;
  tooLarge?: boolean;
  status?: string;
  base?: string;
  baseText?: string;
  baseMissing?: boolean;
}

export interface SQLiteTable {
  name: string;
  view?: boolean;
}

export interface SQLiteQuery {
  path: string;
  tables: SQLiteTable[];
  table?: string;
  columns: string[];
  rows: unknown[][];
  offset: number;
  total: number;
}

export interface FilesChange {
  ref: string;
  dirs: string[];
  files: string[];
}

export interface ArchivedAgent {
  ref: string;
  project: string;
  name: string;
  title: string;
  task: string;
  ai: string;
  interface: string;
  branch: string;
  baseRef: string;
  baseCommit: string;
  createdAt: string;
  archivedAt: string;
  pr?: PullRequest;
  tokens: number;
  costUsd: number;
}

export interface DeleteArchivedRequest {
  refs: string[];
}

export interface DeleteArchivedResult {
  deleted: string[];
  failed?: Record<string, string>;
}

export interface ContinueArchivedRequest {
  message?: string;
  ai?: string;
}

export interface CreateAgentRequest {
  task?: string;
  pull?: number;
  issue?: number;
  project: string;
  machine?: string;
  name?: string;
  title?: string;
  branch?: string;
  ai: string;
  interface?: string;
  autonomous?: boolean;
  model?: string;
  effort?: string;
  contextWindow?: string;
  from?: string;
  startAt?: string;
  placement?: string;
  claudeAccount?: string;
  codexAccount?: string;
  openCodeAccounts?: Record<string, string>;
  cursorAccount?: string;
  geminiAccount?: string;
  copilotAccount?: string;
  githubAccount?: string;
  noEnv?: boolean;
  clean?: boolean;
  catchUp?: boolean;
  finishNotice?: string;
  goal?: GoalSpec;
  queue?: boolean;
  size?: string;
  ignoreOverlap?: boolean;
  connectors?: string[];
  hookVars?: Record<string, string>;
}

export interface ForkRequest {
  name?: string;
  title?: string;
  snapshot?: string;
  checkpoint?: string;
}

export interface MoveRequest {
  to: string;
}

export interface MoveResult {
  agent: Agent;
  from: string;
  to: string;
  head: string;
  wip: string;
  sessionCarried: boolean;
  resumed: boolean;
  agentBox?: string;
  ref?: string;
}

export interface SyncedAgent {
  id: string;
  name: string;
  title?: string;
  ai: string;
  branch: string;
  status: string;
  activity?: string;
  computer: string;
  computerName: string;
  updatedAt: string;
  syncedAt: string;
  wip?: string;
}

export interface UpdateAgentRequest {
  title?: string;
  claudeAccount?: string;
  githubAccount?: string;
  interface?: string;
}

export interface Snapshot {
  name: string;
  createdAt: string;
  head: string;
}

export interface SnapshotRequest {
  name?: string;
  consistent?: boolean;
}

export interface RestoreRequest {
  snapshot: string;
}

export interface Checkpoint {
  id: string;
  kind: string;
  turn?: string;
  number: number;
  prompt: string;
  commit: string;
  head: string;
  createdAt: string;
}

export interface RollbackRequest {
  checkpoint: string;
}

export interface RollbackResult {
  saved: Checkpoint;
}

export interface Base {
  snapshot: string;
  savedFrom: string;
  savedAt: string;
  image?: string;
  tools?: string;
  behind?: BaseBehind;
  previous?: Base;
}

export interface BaseBehind {
  imageFrom?: string;
  imageTo?: string;
  changes?: BaseImageChange[];
  components?: string[];
  tools?: BaseToolChange[];
  toolsUnknown?: boolean;
}

export interface BaseImageChange {
  version: string;
  what: string;
}

export interface BaseToolChange {
  name: string;
  from?: string;
  to?: string;
}

export interface SaveBaseRequest {
  agent: string;
}

export interface StopAgentsRequest {
  refs?: string[];
}

export interface StopAgentsResult {
  stopped: StoppedAgent[];
  failed?: StopAgentFailure[];
  freedMemory: number;
  freedCPU: number;
  hostMemoryBefore: number;
  hostMemoryAfter: number;
}

export interface StoppedAgent {
  ref: string;
  title?: string;
  memory: number;
  cpu: number;
  working: boolean;
}

export interface StopAgentFailure {
  ref: string;
  title?: string;
  error: string;
}

export interface MemoryHold {
  paused?: number;
  waiting?: number;
  machine?: string;
  ahead?: number;
  since: string;
  why?: string;
  stalled?: number;
  rate?: number;
  available?: number;
  total?: number;
  swapFull?: boolean;
}

export interface PressureStatus {
  some: number;
  full: number;
  why?: string;
  runs: HeavyRun[];
  host?: HostLoad;
  agents?: AgentsMemory;
}

export interface HeavyRun {
  agent: string;
  key: string;
  command?: string;
  state: string;
  since: string;
  placed?: boolean;
  workers?: HeavyWorkers;
}

export interface HeavyWorkers {
  workers: number;
  cpu: number;
  cores: number;
  running: number;
  memory?: boolean;
  limit: string;
  tool?: string;
  perWorker?: number;
  learned?: boolean;
  free?: number;
  claimed?: number;
}

export interface HeavyEnd {
  command?: string;
  jobs?: number;
  exitCode: number;
  durationMS: number;
}

export interface HostLoad {
  os: string;
  memory: number;
  cpu: number;
  io: number;
  cpuShare: number;
  level?: string;
  memoryTotal?: number;
  available?: number;
  why?: string;
  reclaim?: boolean;
  vmCeiling?: number;
  holdBoots?: boolean;
  at: string;
}

export interface AgentsMemory {
  used: number;
  high?: number;
  max?: number;
  stalled?: number;
}

export interface TimingTotals {
  turns: number;
  answered: number;
  turnMS: number;
  startMS: number;
  modelMS: number;
  modelCalls: number;
  firstTokenMS: number;
  ttftMS: number;
  toolMS: number;
  toolCalls: number;
  commands: number;
  commandMS: number;
  failedCommands: number;
  parts: TimingPart[];
  limitMS: number;
  limitWaits: number;
}

export interface AgentTiming {
  ref: string;
  turns: number;
  answered: number;
  turnMS: number;
  startMS: number;
  modelMS: number;
  modelCalls: number;
  firstTokenMS: number;
  ttftMS: number;
  toolMS: number;
  toolCalls: number;
  commands: number;
  commandMS: number;
  failedCommands: number;
  parts: TimingPart[];
  limitMS: number;
  limitWaits: number;
  lastAt: string;
}

export interface ToolTiming {
  name: string;
  subagent?: string;
  calls: number;
  failed: number;
  totalMS: number;
  maxMS: number;
}

export interface TimedCall {
  agent: string;
  turn: string;
  name: string;
  title?: string;
  subagent?: string;
  status: string;
  at: string;
  ms: number;
}

export interface TimedCommand {
  agent: string;
  command: string;
  jobs: number;
  exitCode: number;
  at: string;
  ms: number;
}

export interface TimingPart {
  part: string;
  ms: number;
}

export interface TimedWait {
  agent: string;
  turn: string;
  part: string;
  for?: string;
  at: string;
  ms: number;
}

export interface TimingReport {
  since?: string;
  until: string;
  turns: number;
  answered: number;
  turnMS: number;
  startMS: number;
  modelMS: number;
  modelCalls: number;
  firstTokenMS: number;
  ttftMS: number;
  toolMS: number;
  toolCalls: number;
  commands: number;
  commandMS: number;
  failedCommands: number;
  parts: TimingPart[];
  limitMS: number;
  limitWaits: number;
  agents: AgentTiming[];
  tools: ToolTiming[];
  slowCalls: TimedCall[];
  slowCommands: TimedCommand[];
  longWaits: TimedWait[];
}

export interface ResourceSplit {
  modelMs: number;
  computeMs: number;
  resourceWaitMs: number;
  waitingMs: number;
  idleMs: number;
  measuredMs: number;
  unmeasuredMs: number;
}

export interface ResourceStall {
  someMs: number;
  fullMs: number;
  measuredMs: number;
}

export interface ResourceStalls {
  cpu?: ResourceStall;
  disk?: ResourceStall;
  memory?: ResourceStall;
}

export interface ResourceCall {
  project: string;
  agent: string;
  tool: string;
  command?: string;
  at: string;
  ms: number;
  waitMs: number;
  cpuMs: number;
  diskMs: number;
  memoryMs: number;
}

export interface AgentResourceTime {
  project: string;
  agent: string;
  removed?: boolean;
  notMeasured?: string;
  split: ResourceSplit;
  stalls: ResourceStalls;
}

export interface AgentResourceReport {
  project: string;
  agent: string;
  removed?: boolean;
  notMeasured?: string;
  split: ResourceSplit;
  stalls: ResourceStalls;
  since?: string;
  until: string;
  commands: ResourceCall[];
}

export interface ProjectResourceReport {
  project: string;
  since?: string;
  until: string;
  split: ResourceSplit;
  stalls: ResourceStalls;
  agents: AgentResourceTime[];
  commands: ResourceCall[];
}

export interface VMResourceReport {
  since?: string;
  until: string;
  stalls: ResourceStalls;
  stealMs?: number;
  stealMeasuredMs?: number;
  agents: ResourceSplit;
  commands: ResourceCall[];
}

export interface Job {
  id: string;
  kind: string;
  target: string;
  status: string;
  error?: string;
  result?: unknown;
  createdAt: string;
  finishedAt?: string;
  ai?: string;
  notice?: string;
  machine?: string;
}

export interface HostUsage {
  cpu: number;
  cores: number;
  memUsed: number;
  memTotal: number;
  poolUsed: number;
  poolTotal: number;
  diskRead: number;
  diskWrite: number;
  pressure?: HostPressure;
}

export interface HostPressure {
  ioSome: number;
  ioFull: number;
  memorySome: number;
  memoryFull: number;
  stalling: boolean;
}

export interface AgentUsage {
  ref: string;
  state: string;
  cpu: number;
  memory: number;
  processes: number;
  diskRead: number;
  diskWrite: number;
  pod?: PodResources;
}

export interface PodResources {
  at: string;
  pod?: string;
  node?: string;
  cpuRequest: number;
  cpuLimit: number;
  cpuLimited: boolean;
  memoryRequest: number;
  memoryLimit: number;
  memoryLimited: boolean;
  cpu: number;
  memory: number;
  processes: number;
  memoryPeak: number;
  workspace: number;
  docker: number;
  top: PodProcess[];
}

export interface PodProcess {
  pid: number;
  name: string;
  command: string;
  cpu: number;
  memory: number;
}

export interface Usage {
  host: HostUsage;
  agents: AgentUsage[];
}

export interface DiskUsageItem {
  label: string;
  bytes: number;
  kind?: string;
  name?: string;
  buildOutput?: number;
}

export interface DiskUsageCategory {
  kind: string;
  label: string;
  bytes: number;
  items?: DiskUsageItem[];
}

export interface DiskTrim {
  at: string;
  bytes: number;
  error?: string;
}

export interface DatabaseSpace {
  bytes: number;
  free: number;
  needed: number;
  available: number;
  givesBack?: boolean;
  compressed: number;
  toCompress: number;
  reclaiming?: boolean;
}

export interface DatabaseReclaimed {
  before: number;
  after: number;
}

export interface DiskUsage {
  total: number;
  categories: DiskUsageCategory[];
  trim?: DiskTrim;
}

export interface ReclaimItem {
  id: string;
  kind: string;
  project: string;
  agent?: string;
  path?: string;
  bytes: number;
  at?: string;
}

export interface ReclaimKept {
  project: string;
  path: string;
  reason: string;
}

export interface ReclaimPlan {
  items: ReclaimItem[];
  bytes: number;
  kept?: ReclaimKept[];
}

export interface ReclaimRequest {
  ids: string[];
}

export interface ReclaimResult {
  removed: number;
  bytes: number;
  failed?: string[];
}

export interface AgentDisk {
  machine?: number;
  worktree?: number;
  measuredAt: string;
}

export interface ProcessTree {
  pid: number;
  label: string;
  command: string;
  kind: string;
  protected: boolean;
  processes: number;
  memory: number;
  rss: number;
  pss: number;
  cpu: number;
  cpuSeconds: number;
  started: string;
  idleSeconds: number;
  heavy: boolean;
  idle: boolean;
  workers?: HeavyWorkers;
  members: ProcessMember[];
}

export interface ProcessMember {
  pid: number;
  ppid: number;
  name: string;
  command: string;
  memory: number;
}

export interface AgentProcesses {
  ref: string;
  project: string;
  name: string;
  title: string;
  running: boolean;
  trees: ProcessTree[];
  memory: number;
  killable: number;
  cpu: number;
  processes: number;
  error?: string;
  pod?: PodResources;
}

export interface ProcessList {
  agents: AgentProcesses[];
  at: string;
}

export interface KillProcessResult {
  ref: string;
  pid: number;
  label: string;
  processes: number;
  memory: number;
  forced: number;
  left: number;
}

export interface StoppedMachine {
  ref: string;
  project: string;
  name: string;
  title?: string;
  branch: string;
  stoppedSince: string;
  machine?: number;
  remove?: string;
  keep?: string;
}

export interface StoppedMachines {
  days: number;
  machines: StoppedMachine[];
}

export interface RemoveStoppedRequest {
  agents: string[];
}

export interface RemoveStoppedResult {
  removed: string[];
  kept: StoppedMachine[];
}

export interface ToolCredential {
  agent: string;
  tool: string;
  running: boolean;
  variable?: string;
  account?: string;
  others?: string[];
  error?: string;
}

export interface DiskGuard {
  level: string;
  disks: DiskGuardDisk[];
  paused: string[];
  since: string;
  message: string;
}

export interface DiskGuardDisk {
  label: string;
  path?: string;
  free: number;
  total: number;
  floor: number;
  level: string;
  advice?: string;
}

export interface RestartHold {
  unexpected?: boolean;
  why?: string;
  since?: string;
  agents: string[];
  chats: string[];
}

export interface ResumeAllResult {
  agents: number;
  chats: number;
}

export interface MemoryUsageAgent {
  ref: string;
  title?: string;
  state: string;
  memory: number;
  swap: number;
  idle?: boolean;
}

export interface ZramUsage {
  swapBytes: number;
  realBytes: number;
}

export interface MemoryUsage {
  hostTotal: number;
  agentsUsed: number;
  otherUsed: number;
  swapTotal: number;
  swapUsed: number;
  agentsSwap: number;
  used: number;
  fileCache: number;
  leads: number;
  agentbox: number;
  kernel: number;
  zram?: ZramUsage;
  agents: MemoryUsageAgent[];
}

export interface HostMemory {
  total: number;
  available: number;
  cpus: number;
}

export interface CPUUsageAgent {
  ref: string;
  title?: string;
  state: string;
  cpu: number;
}

export interface CPUUsage {
  hostCPU: number;
  hostCores: number;
  otherCPU: number;
  agents: CPUUsageAgent[];
}

export interface TerminalTail {
  ref: string;
  window: string;
  command?: string;
  busy: boolean;
  lines: string[];
}

export interface TerminalTails {
  agents: TerminalTail[];
}

export interface ClaudeAccount {
  name: string;
  default: boolean;
  savedAt: string;
  valid?: string;
}

export interface GitHubAccount {
  name: string;
  default: boolean;
  savedAt: string;
  login?: string;
}

export interface AuthStatus {
  claude: boolean;
  codex: boolean;
  opencode: boolean;
  cursor: boolean;
  cursorEmail?: string;
  gemini: boolean;
  geminiEmail?: string;
  copilot: boolean;
  copilotUser?: string;
  claudeAccounts: ClaudeAccount[];
  codexAccounts: ToolAccount[];
  openCodeAccounts: ToolAccount[];
  cursorAccounts: ToolAccount[];
  geminiAccounts: ToolAccount[];
  copilotAccounts: ToolAccount[];
  github: boolean;
  githubAccounts: GitHubAccount[];
  githubUser?: string;
  githubError?: string;
  gitlabHosts: GitLabHost[];
}

export interface Event {
  type: string;
  time: string;
  data: unknown;
}

export interface JobLogLine {
  job: string;
  n: number;
  line: string;
}

export interface AgentChange {
  ref: string;
  state: string;
  ip?: string;
  removed?: boolean;
  memory?: MemoryHold;
  waitingForImage?: boolean;
  poolQueue?: PoolQueue;
  poolRunner?: PoolRunner;
  unreachable?: boolean;
  reclaimed?: string;
  hold?: string;
  queuePosition?: number;
  waiting?: string;
  overlaps?: FileOverlap[];
}

export interface FileOverlap {
  agent: string;
  files: string[];
}

export interface AgentContext {
  percent: number;
  at?: string;
}

export interface AgentStuck {
  git: string;
  since: string;
}

export interface QueuedAgentRequest {
  ignoreOverlap: boolean;
}

export interface Theme {
  appearance: string;
  available: boolean;
  name: string;
  mode: string;
  background: string;
  surface: string;
  foreground: string;
  muted: string;
  accent: string;
}

export interface UpdateThemeRequest {
  appearance?: string;
}

export interface Customization {
  version: number;
  theme: CustomTheme;
  fonts: CustomFonts;
  density?: string;
  sidebar: CustomSidebar;
  css?: string;
}

export interface CustomTheme {
  accent?: string;
  radius?: string;
  dark: CustomColors;
  light: CustomColors;
}

export interface CustomColors {
  background?: string;
  sidebar?: string;
  composer?: string;
  popover?: string;
  text?: string;
  mutedText?: string;
  surface?: string;
  line?: string;
  success?: string;
  warning?: string;
  danger?: string;
  info?: string;
}

export interface CustomFonts {
  ui?: string;
  mono?: string;
  size?: number;
}

export interface CustomSidebar {
  top?: string[];
  foot?: string[];
  hidden?: string[];
}

export interface CustomizationStatus {
  customization: Customization;
  path: string;
  problem?: string;
}

export interface UpdateStatus {
  current: string;
  enabled: boolean;
  channel: string;
  nightly?: boolean;
  blocked?: string;
  available?: UpdateAvailable;
  checkedAt?: string;
}

export interface UpdateAvailable {
  version: string;
  url: string;
}

export interface UpdateRelease {
  version: string;
  url: string;
  assets?: ReleaseAsset[];
}

export interface ReleaseAsset {
  name: string;
  url: string;
  size: number;
}

export interface IncusStatus {
  answering: boolean;
  since?: string;
  detail?: string;
  restarted?: string;
}

export interface ProjectChange {
  name: string;
  removed?: boolean;
}

export interface PullsChange {
  project: string;
  github: string;
  fetchedAt: string;
  unchanged?: boolean;
  number?: number;
}

export interface IssuesChange {
  project: string;
}

export interface Self {
  ref: string;
  project: string;
  agent: string;
  branch: string;
  worktree: string;
  ip: string;
  state: string;
}

export interface Error {
  error: string;
  code?: string;
  feature?: string;
  skipped?: SkippedPath[];
}

export interface TerminalResize {
  cols: number;
  rows: number;
}

export interface BrowserStatus {
  display: boolean;
  running: boolean;
  version?: string;
  pages: BrowserPage[];
}

export interface BrowserPage {
  id: string;
  url: string;
  title: string;
}

export interface BrowserOpenRequest {
  url: string;
}

export interface GPUReport {
  device: string;
  display: boolean;
  renderer: string;
  accelerated: boolean;
  vulkan: VulkanDevice[];
  error?: string;
}

export interface VulkanDevice {
  name: string;
  type: string;
}

export interface VMGPU {
  kind: string;
  node: string;
  reason: string;
  setup: string;
}

export interface ElementPickRequest {
  hint?: string;
}

export interface ElementPickResult {
  element?: ElementPick;
}

export interface ElementPick {
  url: string;
  title?: string;
  selector: string;
  tag: string;
  html: string;
  text?: string;
  styles: ElementStyle[];
  box: ElementBox;
  viewport: ElementSize;
  image?: ChatImageUpload;
}

export interface ElementStyle {
  name: string;
  value: string;
}

export interface ElementBox {
  x: number;
  y: number;
  width: number;
  height: number;
}

export interface ElementSize {
  width: number;
  height: number;
}

export interface PreviewInfo {
  addr: string;
}

export interface DesktopUse {
  ref: string;
  usedAt: string;
}

export interface MediaItem {
  id: string;
  agent: string;
  agentName?: string;
  agentTitle?: string;
  agentGone?: boolean;
  kind: string;
  name: string;
  file?: string;
  path?: string;
  mime?: string;
  size: number;
  sha256?: string;
  source: string;
  text?: string;
  meta: MediaMeta;
  createdAt: string;
  expiresAt?: string;
  removed?: boolean;
  unseen?: boolean;
  favorite?: boolean;
}

export interface MediaMeta {
  width?: number;
  height?: number;
  duration?: number;
  target?: string;
  url?: string;
  entry?: string;
  tests?: TestCounts;
  recorded?: number;
  cuts?: MediaCut[];
  pair?: string;
  side?: string;
  group?: string;
  caption?: string;
  made?: string;
  raw?: string;
  claims?: string[];
  focus?: CaseRect;
}

export interface MediaCut {
  from: number;
  to: number;
}

export interface Notification {
  id: string;
  kind: string;
  project: string;
  agent: string;
  ref: string;
  title?: string;
  text?: string;
  media?: MediaItem;
  question?: string;
  session?: string;
  prUrl?: string;
  at: string;
  seen?: boolean;
}

export interface SeeNotificationsRequest {
  ids?: string[];
  media?: string[];
  all?: boolean;
  kind?: string;
  allMedia?: boolean;
}

export interface SeeNotificationsResult {
  seen: number;
}

export interface TestCounts {
  passed: number;
  failed: number;
  skipped: number;
}

export interface ScreenshotRequest {
  target?: string;
  fullPage?: boolean;
  name?: string;
  pair?: string;
  side?: string;
  claims?: string[];
  focus?: string;
  group?: string;
  caption?: string;
  made?: string;
}

export interface RecordRequest {
  target?: string;
  input?: string;
  name?: string;
  limitSeconds?: number;
  noTrim?: boolean;
  wholeDisplay?: boolean;
  pair?: string;
  side?: string;
  edit?: boolean;
  claims?: string[];
  group?: string;
  caption?: string;
  made?: string;
}

export interface RecordingStatus {
  recording: boolean;
  target?: string;
  input?: string;
  name?: string;
  source?: string;
  startedAt?: string;
  limitSeconds?: number;
}

export interface Timeline {
  steps: TimelineStep[];
  start: string;
  end: string;
  working?: boolean;
}

export interface TimelineStep {
  kind: string;
  title: string;
  start: string;
  end: string;
  status?: string;
  calls?: number;
  lines?: string[];
  paths?: string[];
  added?: number;
  removed?: number;
  media?: MediaItem[];
  pages?: TimelinePage[];
  item: string;
}

export interface TimelinePage {
  id?: string;
  title: string;
  item: string;
}

export interface Replay {
  start: string;
  end: string;
  working?: boolean;
  times: number[];
  kinds: string[];
  pageSize: number;
  pages: string[];
  marks: ReplayMark[];
  files: string[];
  changes: ReplayChange[];
  media: MediaItem[];
}

export interface ReplayMark {
  kind: string;
  at: number;
  title: string;
  text?: string;
  ref?: string;
  url?: string;
}

export interface ReplayChange {
  at: number;
  file: number;
  added?: number;
  removed?: number;
  gone?: boolean;
}

export interface ReplayPage {
  page: number;
  moments: ReplayMoment[];
}

export interface ReplayMoment {
  item: string;
  kind: string;
  text?: string;
  command?: string;
  output?: string;
  paths?: string[];
  lines?: string[];
  status?: string;
  took?: number;
  subagent?: boolean;
}

export interface AddMediaRequest {
  path: string;
  kind?: string;
  name?: string;
  pair?: string;
  side?: string;
  claims?: string[];
  group?: string;
  caption?: string;
  made?: string;
}

export interface NoteRequest {
  text: string;
  name?: string;
  claims?: string[];
}

export interface LogsRequest {
  service?: string;
  since?: string;
  terminal?: boolean;
  window?: string;
  android?: boolean;
  package?: string;
  name?: string;
}

export interface ExportRequest {
  dir?: string;
}

export interface ExportResult {
  dir: string;
  items: number;
}

export interface DeleteMediaRequest {
  ids?: string[];
  all?: boolean;
  agent?: string;
  kind?: string;
  query?: string;
}

export interface DeleteMediaResult {
  deleted: number;
  bytes: number;
}

export interface UpdateMediaRequest {
  favorite?: boolean;
}

export interface MediaPage {
  items: MediaItem[];
  next?: string;
}

export interface NotificationPage {
  items: Notification[];
  next?: string;
  total: number;
}

export interface ReviewPage {
  items: ReviewItem[];
  next?: string;
  total: number;
  order?: string;
}

export interface ReviewRisk {
  score: number;
  reasons: RiskReason[];
}

export interface RiskReason {
  code: string;
  count?: number;
  unknown?: string[];
}

export interface ReviewOrderRequest {
  order: string;
}

export interface WorkPage {
  items: WorkItem[];
  next?: string;
  total: number;
  counts: Record<string, number>;
  order?: string;
}

export interface WorkItem {
  item: ReviewItem;
  task?: string;
  past?: boolean;
  status: string;
  report?: AgentReport;
  screenshots?: number;
  recordings?: number;
  at: string;
}

export interface MediaCounts {
  total: number;
  bytes: number;
  kinds: Record<string, number>;
  favorites: number;
  unseen: number;
  agents: MediaAgentCount[];
  projects: MediaProjectCount[];
  matching: number;
  matchingBytes: number;
}

export interface MediaAgentCount {
  agent: string;
  name: string;
  title?: string;
  gone?: boolean;
  count: number;
  bytes: number;
}

export interface MediaProjectCount {
  project: string;
  count: number;
}

export interface VersionInfo {
  version: string;
  groups?: number[];
  incus?: boolean;
  server?: ServerInfo;
}

export interface ServerInfo {
  pool: string;
  hub: string;
}

export interface SetupCheck {
  id: string;
  title: string;
  status: string;
  required: boolean;
  detail?: string;
  fix?: string;
  job?: string;
}

export interface SetupStatus {
  ready: boolean;
  checks: SetupCheck[];
  image: ImageBuild;
}

export interface ImageComponents {
  android: boolean;
  codex: boolean;
  opencode: boolean;
  devCaches: boolean;
  incus: boolean;
}

export interface ImageBuild {
  version: string;
  components: ImageComponents;
  installed: ImageComponents;
  downloads: ImageDownload[];
  hint: string;
}

export interface ImageDownload {
  name: string;
  purpose: string;
  mb: number;
  option?: string;
}

export interface BuildImageRequest {
  android?: boolean;
  codex?: boolean;
  opencode?: boolean;
  devCaches?: boolean;
  incus?: boolean;
  local?: boolean;
}

export interface ImageStatus {
  ready: boolean;
  snapshot: string;
  build: string;
  job?: string;
  step?: string;
  progress?: string;
  error?: string;
  waiting: number;
}

export interface ClaudeTokenRequest {
  token: string;
  account?: string;
}

export interface ClaudeLoginRequest {
  account?: string;
}

export interface ClaudeLogin {
  job: string;
  account: string;
  status: string;
  error?: string;
  url?: string;
  codeUrl?: string;
}

export interface ClaudeLoginCodeRequest {
  code: string;
}

export interface CodexLoginRequest {
  account?: string;
  deviceAuth?: boolean;
}

export interface CodexLogin {
  job: string;
  account: string;
  status: string;
  error?: string;
  url?: string;
  code?: string;
}

export interface RenameClaudeAccountRequest {
  name: string;
}

export interface RenamedClaudeAccount {
  old: string;
  name: string;
  projects: string[];
  agents: string[];
}

export interface GitHubTokenRequest {
  token: string;
  account?: string;
}

export interface GitHubLoginRequest {
  account?: string;
}

export interface GitHubLogin {
  job: string;
  account: string;
  status: string;
  error?: string;
  userCode?: string;
  verificationUri?: string;
  expiresAt?: string;
  outcome?: string;
  user?: string;
}

export interface GitHubRepo {
  fullName: string;
  description?: string;
  private: boolean;
  pushedAt?: string;
  cloneUrl: string;
  readOnly?: boolean;
  archived?: boolean;
}

export interface GitHubRepoSearch {
  account?: string;
  login?: string;
  repos: GitHubRepo[];
  matches: number;
  read: number;
  reading?: boolean;
  truncated?: boolean;
  ssoOrgs?: string[];
  ssoUnnamed?: number;
  accessUrl?: string;
  fineGrained?: boolean;
  error?: GitHubError;
}

export interface CursorKeyRequest {
  apiKey: string;
  account?: string;
}

export interface CursorKeyResponse {
  email?: string;
}

export interface CursorLogin {
  state: string;
  account?: string;
  url?: string;
  email?: string;
  error?: string;
}

export interface CursorLoginRequest {
  account?: string;
}

export interface ToolAccount {
  tool: string;
  provider?: string;
  name: string;
  default: boolean;
  savedAt: string;
  kind?: string;
  email?: string;
  expired?: boolean;
  expiry?: string;
}

export interface ToolAccountRequest {
  account?: string;
  provider?: string;
  apiKey: string;
}

export interface RenameToolAccountRequest {
  name: string;
}

export interface RenamedToolAccount {
  tool: string;
  provider?: string;
  old: string;
  name: string;
  projects: string[];
  agents: string[];
}

export interface AccountProfile {
  id: number;
  name: string;
  default: boolean;
  claudeAccount: string;
  codexAccount: string;
  cursorAccount: string;
  geminiAccount: string;
  copilotAccount: string;
  openCodeAccounts: Record<string, string>;
  allowedAccounts: Record<string, string[]>;
  places: ProfilePlaces;
  projects: string[];
}

export interface Places {
  places: Place[];
  errors: string[];
}

export interface Place {
  id: string;
  kind: string;
  name: string;
  self?: boolean;
  from?: string;
  hostname?: string;
  version?: string;
  url?: string;
  state: string;
  error?: string;
  approvalCode?: string;
  lastSeenAt?: string;
  load?: PlaceLoad;
  profiles: PlaceProfile[];
  projects: PlaceProject[];
  canOpen: boolean;
  accountHub?: string;
  accountName?: string;
  pools: PlacePool[];
}

export interface PlacePool {
  id: string;
  name: string;
  hubPool?: string;
  state: string;
  error?: string;
  load?: PlaceLoad;
  info?: PoolInfo;
  profiles: PlaceProfile[];
  projects: PlaceProject[];
  fromAccount?: boolean;
}

export interface PlaceLoad {
  running: number;
  queued: number;
  max?: number;
  memoryTotal?: number;
  memoryAvailable?: number;
}

export interface PlaceProfile {
  id: number;
  name: string;
  default: boolean;
}

export interface PlaceProject {
  name: string;
  default: boolean;
}

export interface ProfilePlaces {
  allComputers: boolean;
  allowed: string[];
  default: string;
  accountPools?: string[];
}

export interface ProjectPlaces {
  allComputers: boolean;
  allowed: string[];
  default: string;
  ownAllowed: boolean;
  ownDefault: boolean;
  problem?: string;
  accountPools?: string[];
}

export interface UpdateProfilePlaces {
  allComputers?: boolean;
  allowed?: string[];
  default?: string;
}

export interface UpdateProjectPlaces {
  allComputers?: boolean;
  allowed?: string[];
  default?: string;
  ownAllowed?: boolean;
  ownDefault?: boolean;
}

export interface CreateAccountProfileRequest {
  name: string;
  from?: number;
}

export interface UpdateAccountProfileRequest {
  name?: string;
  claudeAccount?: string;
  codexAccount?: string;
  cursorAccount?: string;
  geminiAccount?: string;
  copilotAccount?: string;
  openCodeAccounts?: Record<string, string>;
  allowedAccounts?: Record<string, string[]>;
  places?: UpdateProfilePlaces;
}

export interface AssignAccountProfileRequest {
  projects: string[];
}

export interface RenameGitHubAccountRequest {
  name: string;
}

export interface RenamedGitHubAccount {
  old: string;
  name: string;
  projects: string[];
  agents: string[];
}

export interface GitLabHost {
  host: string;
  login?: string;
  savedAt: string;
}

export interface GitLabTokenRequest {
  host: string;
  token: string;
}

export interface Secret {
  name: string;
  scope: string;
  project: string;
  agent?: string;
  updatedAt: string;
  agents: string[];
  warning?: string;
  delivery: SecretDelivery;
  leadManaged: boolean;
  overridden?: boolean;
  overriddenBy?: string[];
  sharedWith?: string[];
  sharedFrom?: string;
}

export interface SecretDelivery {
  host: string;
  header: string;
  prefix: string;
  env: boolean;
}

export interface SetSecretRequest {
  value: string;
  leadManaged?: boolean;
}

export interface SecretSettingsRequest {
  leadManaged: boolean;
}

export interface ChatSecretApproval {
  name: string;
  from: string;
  to?: string;
  delivery?: SecretDelivery;
  before?: SecretDelivery;
  leadManagedBefore?: boolean;
  leadManaged?: boolean;
  note?: string;
}

export interface Skill {
  name: string;
  description: string;
  source: string;
  enabled: boolean;
  overrides: Record<string, boolean>;
  userInvocable: boolean;
  fileCount: number;
  size: number;
  createdAt: string;
  updatedAt: string;
  active?: boolean;
}

export interface SkillFile {
  path: string;
  size: number;
  binary?: boolean;
  content?: string;
}

export interface SkillDetail {
  name: string;
  description: string;
  source: string;
  enabled: boolean;
  overrides: Record<string, boolean>;
  userInvocable: boolean;
  fileCount: number;
  size: number;
  createdAt: string;
  updatedAt: string;
  active?: boolean;
  files: SkillFile[];
}

export interface SaveSkillRequest {
  content: string;
  enabled?: boolean;
  project?: string;
}

export interface UpdateSkillRequest {
  enabled?: boolean;
}

export interface SkillOverrideRequest {
  override: string;
}

export interface ScanSkillsRequest {
  source: string;
}

export interface SkillCandidate {
  name: string;
  description: string;
  origin: string;
  plugin?: string;
  source: string;
  files: number;
  size: number;
  content: string;
  exists: boolean;
  problem?: string;
}

export interface ImportSkillsRequest {
  source: string;
  names?: string[];
  project?: string;
}

export interface OrgSkill {
  name: string;
  description: string;
  accounts: string[];
  userInvocable: boolean;
  fileCount: number;
  size: number;
  updatedAt: string;
  content: string;
  fetchedAt?: string;
  stale?: boolean;
}

export interface BrowserCookies {
  imported: boolean;
  domains: string[];
  sites?: CookieDomain[];
  cookies: number;
  format?: string;
  source?: string;
  importedAt?: string;
}

export interface BrowserCookiesPreviewRequest {
  export: string;
}

export interface BrowserCookiesPreview {
  format: string;
  cookies: number;
  domains: CookieDomain[];
}

export interface CookieDomain {
  domain: string;
  cookies: number;
}

export interface ImportBrowserCookiesRequest {
  export: string;
  domains: string[];
}

export interface BrowserProfile {
  id: string;
  browser: string;
  browserName: string;
  engine: string;
  name: string;
  keyring?: string;
  appBound?: boolean;
  profileDir?: string;
}

export interface BrowserProfiles {
  profiles: BrowserProfile[];
}

export interface ImportFromBrowserRequest {
  profileId: string;
  keyringSecret: string;
}

export interface ImportedCookie {
  domain: string;
  name: string;
  value: string;
  path: string;
  expires?: number;
  secure?: boolean;
  httpOnly?: boolean;
  sameSite?: string;
}

export interface ImportDecryptedCookiesRequest {
  source: string;
  cookies: ImportedCookie[];
}

export interface SnapRequest {
  image: ChatImageUpload;
  app?: string;
  title?: string;
  desktop?: string;
  window: boolean;
  accessibility?: string;
  takenAt: string;
  project?: string;
}

export interface Snap {
  id: string;
  app?: string;
  title?: string;
  desktop?: string;
  window: boolean;
  accessibility?: string;
  mimeType: string;
  size: number;
  takenAt: string;
  project?: string;
}

export interface SnapSendRequest {
  project: string;
  agent?: string;
  note?: string;
  accessibility: boolean;
}

export interface TransferCategory {
  kind: string;
  items: number;
  size: number;
}

export interface InstanceExportPreview {
  projects: InstanceExportProjectPreview[];
  logins: InstanceExportLoginPreview[];
}

export interface InstanceExportProjectPreview {
  name: string;
  displayName: string;
  categories: TransferCategory[];
  remote: string;
  branch: string;
  bundleSize: number;
}

export interface InstanceExportLoginPreview {
  kind: string;
  accounts: string[];
}

export interface InstanceExportRequest {
  path: string;
  passphrase?: string;
  noEncrypt?: boolean;
  projects: InstanceExportProjectChoice[];
  logins: string[];
}

export interface InstanceExportProjectChoice {
  name: string;
  categories: string[];
  bundle?: boolean;
}

export interface InstanceExportResult {
  path: string;
  size: number;
  encrypted: boolean;
  entries: number;
}

export interface InstanceImportInspectRequest {
  path: string;
  passphrase?: string;
}

export interface InstanceImportContents {
  path: string;
  encrypted: boolean;
  schema: number;
  app: string;
  id: string;
  createdAt: string;
  projects: InstanceImportProjectContents[];
  logins: TransferCategory[];
}

export interface InstanceImportProjectContents {
  name: string;
  displayName: string;
  exists: boolean;
  categories: TransferCategory[];
  remote: string;
  branch: string;
  bundled: boolean;
  path: string;
  plan: string;
  planError?: string;
}

export interface InstanceImportRequest {
  path: string;
  passphrase?: string;
  projects: InstanceImportProjectChoice[];
  logins: string[];
}

export interface InstanceImportProjectChoice {
  name: string;
  categories: string[];
  path?: string;
}

export interface InstanceImportReport {
  entries: InstanceImportEntryReport[];
  added: number;
  skipped: number;
  conflicted: number;
  updated?: number;
  projectsAdded: string[];
  conflicts?: TransferConflict[];
  reportPath: string;
}

export interface InstanceImportEntryReport {
  id: string;
  kind: string;
  project?: string;
  added: number;
  skipped: number;
  conflicted: number;
  updated?: number;
  notes?: string[];
}

export interface TransferConflict {
  id: string;
  project?: string;
  kind: string;
  label: string;
  fields: TransferConflictField[];
}

export interface TransferConflictField {
  name: string;
  mine: string;
  theirs: string;
}

export interface Connector {
  name: string;
  scope: string;
  project: string;
  agent?: string;
  url: string;
  auth: string;
  secret?: string;
  header?: string;
  scheme?: string;
  enabled: boolean;
  override?: string;
  overrides?: Record<string, boolean>;
  status: string;
  error?: string;
  issuer?: string;
  scopes?: string;
  expiresAt?: string;
  connectedAt?: string;
  updatedAt: string;
  agents: string[];
  command?: ConnectorCommand;
  removed?: boolean;
}

export interface ConnectorCommand {
  id: string;
  command: string;
  args: string[];
  env: string[];
  state: string;
  tools: number;
  error?: string;
}

export interface SetConnectorCommand {
  command: string;
  args?: string[];
  env?: Record<string, string>;
}

export interface HostConnector {
  id: string;
  name: string;
  command: string;
  args: string[];
  env: string[];
  line: string;
  path: string;
  fingerprint: string;
  approved: boolean;
}

export interface ApproveHostConnectorRequest {
  fingerprint: string;
  path: string;
}

export interface SetConnectorRequest {
  url: string;
  auth?: string;
  secret?: string;
  header?: string;
  scheme?: string;
  secretValue?: string;
  command?: SetConnectorCommand;
  enabled?: boolean;
}

export interface ConnectorOverrideRequest {
  override: string;
}

export interface ConnectResult {
  authorizationUrl: string;
  redirectUri: string;
  expiresAt: string;
  connector: Connector;
}

export interface SelfConnector {
  name: string;
  url: string;
  local?: boolean;
  status: string;
  error?: string;
}

export interface ConnectorTool {
  name: string;
  title?: string;
  description?: string;
}

export interface ConnectorRequest {
  name: string;
  url?: string;
  reason: string;
}

export interface ScanConnectorsRequest {
  project?: string;
}

export interface ConnectorScan {
  candidates: ConnectorCandidate[];
  unreadable: ConnectorUnreadable[];
}

export interface ConnectorUnreadable {
  tool: string;
  path: string;
  error: string;
}

export interface ConnectorCandidate {
  name: string;
  url?: string;
  transport: string;
  command?: string;
  args?: string[];
  line?: string;
  variables?: string[];
  needs?: string[];
  key?: string;
  sources: ConnectorSource[];
  header?: string;
  scheme?: string;
  secret?: string;
  needsValue?: boolean;
  variable?: string;
  existing?: string;
  problem?: string;
}

export interface ConnectorSource {
  tool: string;
  name: string;
  path: string;
  project?: string;
}

export interface ImportConnectorsRequest {
  project?: string;
  servers: ImportConnector[];
}

export interface ImportConnector {
  url: string;
  key?: string;
  values?: Record<string, string>;
  name?: string;
  value?: string;
}

export interface ImportConnectorsResult {
  added: Connector[];
  failed: ImportConnectorFailure[];
}

export interface ImportConnectorFailure {
  url: string;
  key?: string;
  name?: string;
  error: string;
}

export interface PullRequest {
  number: number;
  title: string;
  state: string;
  checks: string;
  url: string;
  draft?: boolean;
  additions?: number;
  deletions?: number;
  comments?: number;
  updatedAt?: string;
  baseBranch?: string;
  headBranch?: string;
  fork?: boolean;
  from?: PullFork;
  headSha?: string;
  author?: string;
  authorAvatar?: string;
  agent?: string;
  conflict?: boolean;
  review?: string;
  watched?: boolean;
  labels?: Label[];
  mergeWhenGreen?: MergeWhenGreen;
}

export interface Label {
  name: string;
  color: string;
  description?: string;
}

export interface ProjectLabels {
  labels: Label[];
}

export interface EditLabelsRequest {
  add?: string[];
  remove?: string[];
}

export interface GitHubError {
  kind: string;
  resetAt?: string;
  message?: string;
  account?: string;
  login?: string;
  repo?: string;
}

export interface ProjectPullRequests {
  project: string;
  github?: string;
  githubAccount?: string;
  githubLogin?: string;
  githubError?: GitHubError;
  pullRequests: PullRequest[];
  noOrigin?: boolean;
  nonGitHubRemote?: string;
  canMerge?: boolean;
  canMergeKnown?: boolean;
  mergeMethods?: string[];
  fetchedAt?: string;
  stale?: boolean;
  refreshing?: boolean;
}

export interface Issue {
  number: number;
  title: string;
  url: string;
  author?: string;
  authorAvatar?: string;
  labels?: Label[];
  comments?: number;
  createdAt?: string;
  updatedAt?: string;
  handed?: IssueHandoff;
}

export interface IssueHandoff {
  agent?: string;
  job?: string;
  agentTitle?: string;
  status?: string;
  retired?: boolean;
  auto?: boolean;
  at: string;
  pullRequest?: IssuePullRequest;
}

export interface IssuePullRequest {
  number: number;
  url: string;
  state: string;
}

export interface ProjectIssues {
  project: string;
  github?: string;
  githubAccount?: string;
  githubError?: GitHubError;
  noOrigin?: boolean;
  nonGitHubRemote?: string;
  issues: Issue[];
  pickUpIssues: boolean;
  label: string;
  fetchedAt?: string;
  stale?: boolean;
}

export interface MergePullRequestRequest {
  method: string;
  headSha?: string;
  confirmed?: boolean;
}

export interface MergeWhenGreenRequest {
  method: string;
  agent: string;
  fingerprint: string;
  confirmed?: boolean;
}

export interface MergeWhenGreen {
  number: number;
  method: string;
  at: string;
  error?: string;
  failedAt?: string;
  waiting?: string;
  detail?: string;
  fixRounds?: number;
}

export interface PullRequestDetail {
  number: number;
  title: string;
  state: string;
  checks: string;
  url: string;
  draft?: boolean;
  additions?: number;
  deletions?: number;
  comments?: number;
  updatedAt?: string;
  baseBranch?: string;
  headBranch?: string;
  fork?: boolean;
  from?: PullFork;
  headSha?: string;
  author?: string;
  authorAvatar?: string;
  agent?: string;
  conflict?: boolean;
  review?: string;
  watched?: boolean;
  labels?: Label[];
  mergeWhenGreen?: MergeWhenGreen;
  body: string;
  checkRuns: PullCheck[];
  changedFiles: number;
  fetchedAt?: string;
  stale?: boolean;
}

export interface ForgeLink {
  kind: string;
  repo: string;
  number: number;
  title: string;
  state: string;
  checks?: string;
  draft?: boolean;
  author?: string;
  url: string;
  project?: string;
}

export interface PullCheck {
  name: string;
  status: string;
  conclusion?: string;
  url?: string;
}

export interface PullRequestFiles {
  files: PullFile[];
  truncated?: boolean;
  fetchedAt?: string;
  stale?: boolean;
}

export interface PullFile {
  path: string;
  previousPath?: string;
  status: string;
  additions: number;
  deletions: number;
  hasDiff: boolean;
}

export interface PullFileDiff {
  path: string;
  patch: string;
  fetchedAt?: string;
  stale?: boolean;
}

export interface SelfForge {
  forge: string;
  host: string;
  repo: string;
  noun: string;
  branch: string;
}

export interface SelfPullRequest {
  forge: string;
  host: string;
  repo: string;
  noun: string;
  branch: string;
  pullRequest?: PullRequestDetail;
}

export interface CreatePullRequestRequest {
  title: string;
  body?: string;
  head?: string;
  base?: string;
  draft?: boolean;
  attachments?: PullRequestAttachment[];
}

export interface PullRequestAttachment {
  path: string;
  alt?: string;
  data: string;
}

export interface PullRequestComment {
  id: number;
  author: string;
  body: string;
  createdAt: string;
  url?: string;
  review?: string;
  path?: string;
  line?: number;
}

export interface PullRequestComments {
  forge: string;
  host: string;
  repo: string;
  noun: string;
  branch: string;
  number: number;
  comments: PullRequestComment[];
}

export interface AddPullRequestCommentRequest {
  number?: number;
  body: string;
}

export interface AgentChanges {
  files: number;
  insertions: number;
  deletions: number;
  dirty: boolean;
  unpushed?: boolean;
}

export interface RetireAdvice {
  safe: boolean;
  reason?: string;
  branch?: string;
}

export interface FleetAgent {
  untrusted?: UntrustedPull;
  ref: string;
  project: string;
  name: string;
  title: string;
  instance: string;
  ai: string;
  autonomous: boolean;
  branch: string;
  baseRef: string;
  baseCommit: string;
  worktree: string;
  source: string;
  placement?: string;
  claudeAccount: string;
  codexAccount?: string;
  openCodeAccounts?: Record<string, string>;
  cursorAccount?: string;
  geminiAccount?: string;
  copilotAccount?: string;
  githubAccount: string;
  interface: string;
  chat?: string;
  leadSession?: string;
  stalledSince?: string;
  context?: AgentContext;
  stuck?: AgentStuck;
  background?: string[];
  outcome?: string;
  outcomeNote?: string;
  outcomeUntil?: string;
  changesRequested?: string;
  state: string;
  queuePosition?: number;
  waiting?: string;
  overlaps?: FileOverlap[];
  waitingForImage?: boolean;
  poolQueue?: PoolQueue;
  poolRunner?: PoolRunner;
  unreachable?: boolean;
  createJob?: string;
  memory?: MemoryHold;
  reclaimed?: string;
  hold?: string;
  goal?: AgentGoal;
  ip: string;
  createdAt: string;
  computer?: OnComputer;
  sessionTopic?: string;
  changes: AgentChanges;
  media: number;
  pr?: PullRequest;
  busy?: boolean;
  idle?: boolean;
  lastActive?: string;
  retire: RetireAdvice;
}

export interface Fleet {
  project: string;
  agents: FleetAgent[];
  creating: Job[];
  idle: number;
  github?: string;
  githubAccount?: string;
  githubError?: GitHubError;
  pullsFetchedAt?: string;
  pullsStale?: boolean;
  remote?: RemoteAgent[];
  away?: RemoteAgent[];
  pullsRefreshing?: boolean;
  elsewhere?: SyncedAgent[];
}

export interface RemoteAgent {
  machine: string;
  machineId: string;
  name: string;
  title?: string;
  branch?: string;
  status: string;
  summary?: string;
  prUrl?: string;
  updatedAt: string;
  shared?: boolean;
  here?: boolean;
  synced?: boolean;
  reach: string;
  review?: boolean;
}

export interface Machine {
  id: string;
  name: string;
  online: boolean;
  hostname?: string;
  hasProject: boolean;
  project?: string;
  error?: string;
  shared?: boolean;
  from?: string;
  state: string;
}

export interface RemoteAgentsChange {
  project: string;
}

export interface RetireRequest {
  how: string;
  idleFor?: string;
  agents?: string[];
  force?: boolean;
  dryRun?: boolean;
}

export interface RetiredAgent {
  name: string;
  title?: string;
  branch?: string;
  reason?: string;
  unpushed?: boolean;
  unpushedUnknown?: boolean;
}

export interface RetireResult {
  how: string;
  dryRun?: boolean;
  retired: RetiredAgent[];
  skipped: RetiredAgent[];
}

export interface Question {
  id: string;
  project: string;
  agent: string;
  ref: string;
  kind?: string;
  secretName?: string;
  connector?: string;
  url?: string;
  ports?: number[];
  question: string;
  context?: string;
  status: string;
  answer?: string;
  answeredBy?: string;
  author?: Person;
  escalation?: string;
  createdAt: string;
  answeredAt?: string;
}

export interface AskRequest {
  question: string;
  context?: string;
}

export interface AnswerQuestionRequest {
  answer: string;
}

export interface EscalateQuestionRequest {
  why?: string;
}

export interface CredentialRequest {
  kind: string;
  name?: string;
  reason: string;
}

export interface AnswerCredentialRequest {
  githubAccount?: string;
  value?: string;
  connector?: string;
  refuse?: boolean;
  reason?: string;
  allow?: boolean;
}

export interface AgentEvent {
  id: string;
  project: string;
  agent: string;
  ref: string;
  title?: string;
  kind: string;
  summary?: string;
  cut?: boolean;
  changes?: AgentChanges;
  pr?: PullRequest;
  flagged?: FlaggedFile[];
  untrusted?: UntrustedPull;
  flaggedUnread?: boolean;
  outcome?: string;
  resumeAt?: string;
  question?: string;
  review?: AgentReview;
  adversarial?: AdversarialReview;
  late?: string;
  at: string;
}

export interface FlaggedFile {
  path: string;
  kind: string;
  added?: boolean;
}

export interface AgentReview {
  verdict: string;
  problems?: string[];
  notes?: string[];
  round: number;
  rounds?: number;
  pushback?: ReviewPushback[];
  sentBack?: boolean;
  earlier?: string[];
  finish: string;
  model?: string;
  images?: number;
  note?: string;
}

export interface ReviewPushback {
  problem: string;
  reason: string;
}

export interface AdversarialReview {
  verdict: string;
  findings?: AdversarialFinding[];
  checks?: AdversarialFinding[];
  ran?: string[];
  round: number;
  route: string;
  sentBack?: boolean;
  earlier?: AdversarialFinding[];
  finish: string;
  commits?: number;
  model?: string;
  note?: string;
}

export interface AdversarialFinding {
  severity: string;
  kind?: string;
  file?: string;
  line?: number;
  summary: string;
  fix?: string;
}

export interface ReviewItem {
  project: string;
  agent: string;
  ref: string;
  title?: string;
  branch?: string;
  baseRef?: string;
  ai?: string;
  summary?: string;
  changes?: AgentChanges;
  pr?: PullRequest;
  finishedAt: string;
  fingerprint: string;
  verdict?: string;
  reviewedAt?: string;
  machineKept?: boolean;
  mergeWhenGreen?: MergeWhenGreen;
  case?: CaseGlance;
  risk?: ReviewRisk;
  headline?: ReviewHeadline;
  updated?: boolean;
  computer?: OnComputer;
  returned?: boolean;
}

export interface ReviewHeadline {
  title: string;
  description: string;
  bullets?: string[];
  source: string;
  at: string;
}

export interface SetReviewHeadlineRequest {
  title: string;
  description: string;
  bullets?: string[];
}

export interface ReviewRequest {
  verdict: string;
  fingerprint: string;
  retire?: boolean;
  force?: boolean;
}

export interface ReviewResult {
  unsafe?: string;
  retired?: boolean;
}

export interface RequestChangesRequest {
  text: string;
  fingerprint?: string;
  notes?: number[];
}

export interface DeclineRequest {
  fingerprint?: string;
  confirmed?: boolean;
}

export interface DeclineResult {
  pr?: PullRequest;
}

export interface ReviewNote {
  id: number;
  target?: string;
  path: string;
  side: string;
  start: number;
  end: number;
  code: string;
  media?: string;
  rect?: CaseRect;
  at?: number;
  claim?: string;
  claimText?: string;
  body: string;
  status: string;
  createdAt: string;
  sentAt?: string;
  resolvedAt?: string;
  answer?: string;
  answeredAt?: string;
}

export interface AddReviewNoteRequest {
  target?: string;
  path?: string;
  side?: string;
  start?: number;
  end?: number;
  code?: string;
  media?: string;
  rect?: CaseRect;
  at?: number;
  claim?: string;
  claimText?: string;
  body: string;
}

export interface EditReviewNoteRequest {
  body?: string;
  resolved?: boolean;
}

export interface ReviewCase {
  finish?: string;
  source: string;
  task?: string;
  claims: CaseClaim[];
  gaps?: string[];
  unlinked?: string[];
  left?: string[];
  model?: string;
}

export interface CaseClaim {
  id: string;
  text: string;
  kind: string;
  status: string;
  by: string;
  evidence?: CaseEvidence[];
  files?: string[];
  reviewer?: string;
  mark?: string;
  was?: string;
  carried?: boolean;
}

export interface CaseEvidence {
  media: string;
  at?: number;
  region?: CaseRect;
}

export interface CaseRect {
  x: number;
  y: number;
  w: number;
  h: number;
}

export interface MediaSteps {
  steps: MediaStep[];
  from?: string;
  idle: MediaSpan[];
  duration?: number;
}

export interface MediaStep {
  at: number;
  title: string;
  detail?: string;
}

export interface MediaSpan {
  from: number;
  to: number;
}

export interface CaseMarkRequest {
  finish: string;
  claim: string;
  mark: string;
}

export interface ReviewRound {
  round: number;
  since: string;
  asked?: string;
  tip?: string;
  commits: RoundCommit[];
  rewritten?: boolean;
  files: string[];
  insertions: number;
  deletions: number;
  notes: ReviewNote[];
  evidence: RoundEvidence[];
  same: number;
}

export interface RoundCommit {
  sha: string;
  subject: string;
}

export interface RoundEvidence {
  name: string;
  kind: string;
  before?: MediaItem;
  after?: MediaItem;
}

export interface AnswerNoteRequest {
  answer: string;
}

export interface CaseGlance {
  claims: CaseDot[];
  gaps?: number;
}

export interface CaseDot {
  status: string;
  mark?: string;
}

export interface AndroidStatus {
  available: boolean;
  problem?: string;
  sdk?: string;
  images: string[];
  running: boolean;
  booted: boolean;
  image?: string;
  device?: string;
  gpu: boolean;
  gpuProblem?: string;
}

export interface AndroidStartRequest {
  image?: string;
  memoryMB?: number;
  cores?: number;
}

export interface AndroidInstallRequest {
  path: string;
}

export interface AndroidInstallResult {
  output: string;
}

export interface IOSStatus {
  available: boolean;
  problem?: string;
  xcode?: string;
  devices: IOSDevice[];
  device?: string;
}

export interface IOSDevice {
  udid: string;
  name: string;
  runtime: string;
  state: string;
}

export interface IOSDeviceRequest {
  device?: string;
}

export interface IOSInput {
  device?: string;
  type: string;
  phase?: string;
  x?: number;
  y?: number;
  x2?: number;
  y2?: number;
  pixels?: boolean;
  durationMs?: number;
  key?: string;
  modifiers?: string[];
  text?: string;
  button?: string;
}

export interface IOSInstallRequest {
  device?: string;
  path: string;
}

export interface IOSLaunchRequest {
  device?: string;
  bundleId: string;
  args?: string[];
  terminate?: boolean;
}

export interface IOSOpenURLRequest {
  device?: string;
  url: string;
}

export interface IOSResult {
  output?: string;
}

export interface HubUser {
  id: string;
  email: string;
  name: string;
}

export interface HubInfo {
  version: string;
  claimed: boolean;
  passwords?: boolean;
  accounts?: boolean;
}

export interface HubLoginRequest {
  email: string;
  password: string;
  label?: string;
}

export interface HubSetupRequest {
  secret: string;
  label?: string;
}

export interface HubSession {
  token: string;
  user: HubUser;
  expiresAt: string;
}

export interface HubPairRequest {
  kind: string;
  label: string;
  name?: string;
  hostname?: string;
  version?: string;
}

export interface HubPairing {
  secret: string;
  code: string;
  approveURL: string;
  expiresAt: string;
  interval: number;
  qr?: string[];
}

export interface HubPairTokenRequest {
  secret: string;
}

export interface HubPairResult {
  status: string;
  session?: HubSession;
  environment?: HubEnvironmentToken;
}

export interface HubPairingInfo {
  code: string;
  kind: string;
  label: string;
  name?: string;
  hostname?: string;
  version?: string;
  address: string;
  createdAt: string;
  expiresAt: string;
}

export interface HubDevice {
  id: string;
  label: string;
  createdAt: string;
  lastSeenAt?: string;
  current?: boolean;
}

export interface HubEnvironment {
  id: string;
  name: string;
  online: boolean;
  connectedAt?: string;
  lastSeenAt?: string;
  version?: string;
  hostname?: string;
  createdAt: string;
  transport?: string;
  address?: string;
}

export interface HubCreateEnvironmentRequest {
  name: string;
}

export interface HubEnvironmentToken {
  environment: HubEnvironment;
  token: string;
}

export interface PoolInfo {
  name: string;
  default?: boolean;
  description?: string;
  arch?: string;
  isolation?: string;
  spot: boolean;
  nodeSize?: string;
  maxRunners?: number;
  encrypted?: boolean;
  running: number;
  queued: number;
}

export interface PoolDescriptor {
  description?: string;
  arch?: string;
  isolation?: string;
  spot: boolean;
  nodeSize?: string;
  maxRunners?: number;
  encrypted?: boolean;
}

export interface Pool {
  name: string;
  hub: string;
  projects: string[];
  hubPool?: string;
  info?: PoolInfo;
  infoError?: string;
  encryption?: PoolEncryption;
  fromAccount?: boolean;
  problem?: string;
}

export interface PoolEncryption {
  state: string;
  reason?: string;
  fingerprint?: string;
}

export interface HubPoolsRequest {
  hub: string;
  token: string;
}

export interface HubPools {
  pools: PoolInfo[];
  legacy?: boolean;
}

export interface PoolConnectRequest {
  hub: string;
  token: string;
  hubPool?: string;
  key?: string;
}

export interface PoolQueue {
  position?: number;
  waiting?: boolean;
}

export interface PoolRunner {
  pod: string;
  node?: string;
}

export interface RemoteStatus {
  configured: boolean;
  hub?: string;
  connected: boolean;
  since?: string;
  error?: string;
  pairing?: RemotePairing;
}

export interface RemoteConnectRequest {
  hub: string;
  token: string;
}

export interface RemotePairRequest {
  hub: string;
  name?: string;
}

export interface RemotePairing {
  hub: string;
  code: string;
  approveURL: string;
  expiresAt: string;
  qr?: string[];
  error?: string;
}

export interface MCPPairing {
  id: string;
  label: string;
  route: string;
  client: string;
  access: string;
  projects: string[];
  createdAt: string;
  lastUsedAt?: string;
  apps?: string[];
}

export interface MCPPairings {
  available: boolean;
  reason?: string;
  error?: string;
  hub?: string;
  url?: string;
  local: MCPLocal;
  tunnel: MCPTunnel;
  pairings: MCPPairing[];
}

export interface MCPLocal {
  port: number;
  url: string;
  listening: boolean;
  error?: string;
}

export interface MCPTunnel {
  enabled: boolean;
  mode: string;
  state: string;
  url?: string;
  error?: string;
  transport?: string;
}

export interface UpdateMCPRequest {
  tunnel?: boolean;
  port?: number;
}

export interface MCPLocalHost {
  port: number;
  open: boolean;
}

export interface MCPLocalHostReport {
  port: number;
  listening: boolean;
  error?: string;
}

export interface MCPPairRequest {
  label: string;
  route?: string;
  client?: string;
  access: string;
  projects?: string[];
  token?: boolean;
}

export interface MCPPairingSecret {
  pairing: MCPPairing;
  url: string;
  code?: string;
  codeExpiresAt?: string;
  token?: string;
}

export interface UsageStatsPending {
  on: boolean;
  usageUrl: string;
  usage: string;
  eventsUrl: string;
  events: string;
  eventsWaiting: number;
  health: string;
  setup: string;
}

export interface LANStatus {
  enabled: boolean;
  port: number;
  listening: boolean;
  error?: string;
  warning?: string;
  urls: string[];
  tunnel: LANTunnel;
  webVersion?: string;
  phones: LANPhone[];
}

export interface LANTunnel {
  enabled: boolean;
  mode: string;
  hub?: string;
  hubHasNoAddresses?: boolean;
  named: boolean;
  hostname?: string;
  namedHostname?: string;
  transport?: string;
  tailnet?: string;
  state: string;
  url?: string;
  error?: string;
  origin: string;
}

export interface LANPhone {
  id: string;
  name: string;
  paired: string;
  lastSeen?: string;
  lastAddr?: string;
  scopes: string[];
  connect?: boolean;
}

export interface PhonePush {
  token?: string;
  registered: boolean;
  kinds: string[];
  quietFrom: number;
  quietTo: number;
  timeZone?: string;
  platform?: string;
  labels?: Record<string, string>;
}

export interface PhonePushTest {
  sent: boolean;
  error?: string;
  title: string;
  body: string;
  data: Record<string, string>;
}

export interface PushStatus {
  working?: number;
  needYou?: number;
  failed?: number;
  finished?: number;
  toReview?: number;
  checksRed?: number;
  todosDone?: number;
  todosTotal?: number;
}

export interface UpdateLANRequest {
  enabled?: boolean;
  port?: number;
  tunnel?: boolean;
  tunnelToken?: string;
  tunnelHostname?: string;
  tunnelMode?: string;
}

export interface LANPairing {
  urls: string[];
  qr: string[];
  expires: string;
}

export interface LANHostReport {
  port: number;
  listening: boolean;
  error?: string;
  warning?: string;
  addresses: string[];
}

export interface LANPairRequest {
  secret: string;
  name: string;
  bearer?: boolean;
}

export interface LANSession {
  phone: LANPhone;
  token?: string;
  computer?: LANComputer;
  sendOnce?: boolean;
}

export interface LANComputer {
  id: string;
  name: string;
  routes: ComputerRoute[];
}

export interface ComputerRoute {
  kind: string;
  url: string;
}

export interface ComputerHello {
  id: string;
  name: string;
  proof?: string;
}

export interface UpdateLANPhoneRequest {
  scopes: string[];
}

export interface LANAuditEntry {
  id: number;
  scope?: string;
  route: string;
  status: number;
  result: string;
  addr: string;
  at: string;
}

export interface LANAudit {
  entries: LANAuditEntry[];
  more?: boolean;
}

export interface ConnectStatus {
  linked: boolean;
  service: string;
  services: string[];
  hub?: string;
  account?: ConnectAccount;
  machineId?: string;
  hostname?: string;
  url?: string;
  tunnel: string;
  tunnelError?: string;
  error?: string;
  link?: ConnectLink;
  requireApproval: boolean;
  pending: ConnectPending[];
  approved: ConnectDevice[];
}

export interface ConnectAccount {
  id: string;
  email: string;
  name: string;
}

export interface ConnectLink {
  userCode: string;
  verificationUri: string;
  expires: string;
  error?: string;
}

export interface ConnectPending {
  code: string;
  name: string;
  key: string;
  expires: string;
}

export interface ConnectDevice {
  key: string;
  name: string;
  approved: string;
}

export interface ConnectLinkRequest {
  service?: string;
  name?: string;
}

export interface ConnectDeletion {
  url?: string;
  unsupported?: string;
}

export interface UpdateConnectRequest {
  requireApproval?: boolean;
  services?: string[];
}

export interface ConnectApproveRequest {
  code: string;
}

export interface ConnectRedeemRequest {
  credential: string;
  bearer?: boolean;
}

export interface ConnectRedeemRefusal {
  error: string;
  approvalRequired?: boolean;
  approvalCode?: string;
}

export interface ConnectMachines {
  machines: ConnectMachine[];
  fetchedAt?: string;
  stale?: boolean;
}

export interface ConnectMachine {
  id: string;
  name: string;
  hostname: string;
  url: string;
  version?: string;
  lastSeen: string;
  connected: boolean;
  approvalCode?: string;
}

export interface ConnectOpen {
  url?: string;
  token?: string;
  approvalCode?: string;
}

export interface ConnectHubs {
  hubs: ConnectHub[];
  adding?: ConnectHubAdding;
  unsupported?: string;
  error?: string;
}

export interface ConnectHub {
  id: string;
  name: string;
  url: string;
  online: boolean;
  error?: string;
  pools: string[];
  added: string;
}

export interface ConnectHubAdding {
  url: string;
  name: string;
  approveUrl: string;
  expires: string;
  error?: string;
}

export interface AddConnectHubRequest {
  url: string;
  name?: string;
}

export interface PoolKeyRequest {
  key: string;
}

export interface ProjectSync {
  enabled: boolean;
  linked: boolean;
  owner?: ProjectSyncComputer;
  ownerHere?: boolean;
  computers: ProjectSyncComputer[];
}

export interface ProjectSyncComputer {
  id: string;
  name: string;
  lastSynced?: string;
  lastTry?: string;
  error?: string;
  approvalCode?: string;
}

export interface ProjectSyncRequest {
  enabled: boolean;
}

export interface ShareStatus {
  name: string;
  slots: number;
  ready: boolean;
  error?: string;
  peers: SharePeer[];
  remotes: ShareRemote[];
}

export interface SharePeer {
  id: string;
  name: string;
  paired: string;
  lastSeen: string;
  lastAddr?: string;
  online: boolean;
  allProjects: boolean;
  projects: string[];
  slots: number;
  running: number;
  access: string;
  ownMachine: boolean;
  machine: boolean;
  sync: boolean;
  agents: boolean;
  usage: SharePeerUsage;
}

export interface UpdateShareRequest {
  slots?: number;
  name?: string;
}

export interface UpdateSharePeerRequest {
  allProjects?: boolean;
  projects?: string[];
  slots?: number;
  access?: string;
  ownMachine?: boolean;
  sync?: boolean;
  agents?: boolean;
}

export interface SharePairing {
  link: string;
  links: string[];
  expires: string;
}

export interface ShareRemote {
  id: string;
  name: string;
  url: string;
  paired: string;
  projects: number;
  error?: string;
  machine: boolean;
  machineError?: string;
  leadProjects: string[];
  access?: string;
}

export interface AddShareRemoteRequest {
  link: string;
}

export interface UpdateShareRemoteRequest {
  leadProjects?: string[];
}

export interface ProjectRemote {
  id: string;
  owner: string;
  access?: string;
  fetchedAt?: string;
  stale?: boolean;
}

export interface ShareRunOn {
  owner: string;
  here: boolean;
  why?: string;
}

export interface SharePeerUsage {
  tokens: number;
  costUsd: number;
  agentMinutes: number;
}

export interface Person {
  id: string;
  name: string;
}

export interface Here {
  project: string;
  session?: string;
  agent?: string;
  tab?: string;
  typing?: boolean;
}

export interface HereRequest {
  client: string;
  project: string;
  session?: string;
  agent?: string;
  tab?: string;
  typing?: boolean;
}

export interface PersonHere {
  id: string;
  name: string;
  project: string;
  session?: string;
  agent?: string;
  tab?: string;
  typing?: boolean;
  since: string;
}

export interface ProjectHere {
  project: string;
  people: PersonHere[];
}

export interface ShareActivity {
  id: number;
  at: string;
  kind: string;
  project?: string;
  agent?: string;
  detail?: string;
}

export interface ShareActivityEvent {
  peer: string;
}

export interface ShareQueued {
  id: number;
  remote: string;
  owner: string;
  kind: string;
  project: string;
  chat?: string;
  question?: string;
  to?: string;
  text: string;
  attachments?: number;
  createdAt: string;
  error?: string;
}

export interface SyncPlanRequest {
  remotes?: string[];
}

export interface SyncPlan {
  id: string;
  expires: string;
  remotes: SyncPlanRemote[];
  projects: SyncPlanProject[];
  conflicts: SyncConflict[];
}

export interface SyncPlanRemote {
  id: string;
  name: string;
  error?: string;
  incoming: number;
}

export interface SyncPlanProject {
  name: string;
  displayName: string;
  here: boolean;
  on: string[];
  incoming: number;
  skip?: string;
  secrets?: string[];
}

export interface SyncConflict {
  id: string;
  project?: string;
  kind: string;
  label: string;
  versions: SyncConflictVersion[];
}

export interface SyncConflictVersion {
  remote: string;
  name: string;
  fields: TransferConflictField[];
}

export interface SyncRequest {
  plan: string;
  projects?: string[];
  keep?: Record<string, string>;
}

export interface SyncReport {
  remotes: SyncRemoteReport[];
  projectsAdded: string[];
}

export interface SyncRemoteReport {
  id: string;
  name: string;
  error?: string;
  received: number;
  replaced: number;
  sent: number;
  sentOver: number;
  left: number;
  projectsAdded: string[];
  notes?: string[];
}

export interface ChatThread {
  agent: string;
  seq: number;
  session: ChatSession;
  items: ChatItem[];
  older?: boolean;
  newer?: boolean;
}

export interface ChatSearch {
  query: string;
  hits: ChatSearchHit[];
  more?: boolean;
  authors?: boolean;
}

export interface ChatSearchHit {
  agent: string;
  id: string;
  kind: string;
  at?: string;
  author?: Person;
  snippet: ChatSnippetPart[];
}

export interface ChatSnippetPart {
  text: string;
  match?: boolean;
}

export interface ChatSession {
  state: string;
  tool: string;
  nextTool?: string;
  account?: string;
  detail?: string;
  error?: string;
  adapter?: string;
  turnStartedAt?: string;
  stalledSince?: string;
  quietSince?: string;
  options: ChatOption[];
  commands: ChatCommand[];
  contextUsed?: number;
  contextSize?: number;
  limited?: boolean;
  limitedUntil?: string;
  resumeAt?: string;
  noImages?: boolean;
  background?: string[];
  backgroundTasks?: ChatBackgroundTask[];
  toolsChanged?: boolean;
  quietChanged?: boolean;
  noResume?: boolean;
}

export interface ChatOption {
  id: string;
  name: string;
  description?: string;
  category?: string;
  type: string;
  value: string;
  choices: ChatOptionChoice[];
  default?: string;
}

export interface ChatOptionChoice {
  value: string;
  name: string;
  description?: string;
  group?: string;
  kind?: string;
  efforts?: string[];
}

export interface ChatCommand {
  name: string;
  description: string;
  hint?: string;
}

export interface ChatItem {
  id: string;
  turn: string;
  kind: string;
  text?: string;
  images?: ChatImage[];
  files?: ChatFile[];
  delivery?: string;
  woken?: boolean;
  hidden?: boolean;
  quiet?: boolean;
  work?: boolean;
  toUser?: boolean;
  lifecycle?: string;
  to?: string;
  author?: Person;
  steer?: ChatSteer;
  streaming?: boolean;
  tool?: ChatTool;
  plan?: ChatPlanEntry[];
  permission?: ChatPermission;
  result?: ChatTurnResult;
  subagent?: ChatSubagent;
  compaction?: ChatCompaction;
  goal?: AgentGoal;
  handoff?: string;
  trimmed?: boolean;
  cacheExpired?: ChatCacheExpired;
  projectMessage?: ChatProjectMessage;
  scheduledRun?: ChatScheduledRun;
  held?: boolean;
  agentPermission?: ChatAgentPermission;
  finished?: string[];
  group?: string;
  parent?: string;
  status?: ChatStatus;
  createdAt: string;
  updatedAt: string;
}

export interface ChatTool {
  callId: string;
  name?: string;
  title: string;
  kind: string;
  status: string;
  command?: string;
  paths?: string[];
  line?: number;
  output?: string;
  diffs?: ChatDiff[];
  page?: ChatPage;
  background?: boolean;
}

export interface ChatBackgroundTask {
  id: string;
  kind: string;
  title: string;
  command?: string;
  status: string;
  exitCode?: number;
  startedAt: string;
  endedAt?: string;
  summary?: string;
  item?: string;
  hasOutput?: boolean;
}

export interface ChatBackgroundDetail {
  task: ChatBackgroundTask;
  output: string;
  outputStart: number;
  outputSize: number;
  outputError?: string;
}

export interface ChatPage {
  id?: string;
  title?: string;
  public?: boolean;
  expiresInHours?: number;
}

export interface ChatDiff {
  path: string;
  oldText: string;
  newText: string;
  created?: boolean;
  truncated?: boolean;
}

export interface ChatPlanEntry {
  content: string;
  status: string;
}

export interface ChatPermission {
  callId: string;
  title: string;
  options: ChatPermissionOption[];
  outcome?: string;
  approval?: string;
  detail?: string;
  diffs?: ChatDiff[];
  secret?: ChatSecretApproval;
  planApprove?: string;
  autoApproved?: boolean;
}

export interface ChatSteer {
  login: string;
  userId: number;
  number: number;
  url: string;
  path?: string;
  line?: number;
  text: string;
}

export interface ChatPermissionOption {
  id: string;
  name: string;
  kind: string;
  modeKind?: string;
}

export interface ChatSubagent {
  name: string;
  task: string;
  state: string;
}

export interface ChatCompaction {
  state: string;
  waiting?: number;
  error?: string;
}

export interface ChatCacheExpired {
  ttlSeconds: number;
  contextUsed: number;
  inPlace?: boolean;
}

export interface ChatStatus {
  state: string;
  answer?: string;
  error?: string;
  asOf?: string;
  model?: string;
  asked?: boolean;
  sentItem?: string;
}

export interface ChatRead {
  agent: string;
  on: boolean;
  known: boolean;
  item: string;
  position: number;
  epoch: number;
  marked?: string;
  first?: string;
  unread: number;
  end?: string;
}

export interface ReadChatRequest {
  item: string;
  epoch: number;
}

export interface UnreadChatRequest {
  item: string;
}

export interface ChatsUnread {
  marked: string[];
}

export interface AgentGoal {
  objective: string;
  source: string;
  status: string;
  checks?: GoalCheck[];
  checked: number;
  lastUnmet?: string;
  budget?: number;
  continuations?: number;
  updatedAt: string;
}

export interface GoalSpec {
  objective: string;
  checks?: GoalCheck[];
  budget?: number;
}

export interface GoalCheck {
  kind: string;
  command?: string;
  met?: boolean;
  detail?: string;
}

export interface GoalResult {
  goal: AgentGoal;
  told?: string;
  woke?: string;
}

export interface ChatProjectMessage {
  project: string;
  direction: string;
  thread: string;
  kind: string;
  topic?: string;
  expectsReply?: boolean;
  hop: number;
  machine?: string;
}

export interface ChatScheduledRun {
  schedule: string;
  run: string;
  title: string;
  trigger: string;
  event?: string;
  eventUrl?: string;
  dueAt?: string;
  late?: boolean;
  missed?: number;
  target: string;
  agent?: string;
  nothing?: boolean;
}

export interface Schedule {
  id: string;
  project: string;
  title: string;
  task: string;
  kind: string;
  event?: string;
  eventLabel?: string;
  at?: string;
  everyMinutes?: number;
  cron?: string;
  timezone: string;
  describe: string;
  target: string;
  session?: string;
  model?: string;
  effort?: string;
  precheck?: string;
  graceMinutes?: number;
  quietIfNothing?: boolean;
  paused: boolean;
  nextRun?: string;
  lastRun?: ScheduleRun;
  runs: number;
  createdBy: string;
  leadSession?: string;
  createdAt: string;
  updatedAt: string;
}

export interface ScheduleRun {
  id: string;
  schedule: string;
  title?: string;
  trigger: string;
  event?: string;
  eventUrl?: string;
  dueAt?: string;
  ranAt: string;
  late?: boolean;
  missed?: number;
  outcome: string;
  agent?: string;
  job?: string;
  chatItem?: string;
  error?: string;
}

export interface ScheduleRequest {
  title?: string;
  task?: string;
  at?: string;
  in?: string;
  every?: string;
  cron?: string;
  on?: string;
  label?: string;
  timezone?: string;
  target?: string;
  session?: string;
  model?: string;
  effort?: string;
  precheck?: string;
  graceMinutes?: number;
  quietIfNothing?: boolean;
  paused?: boolean;
}

export interface ScheduleChange {
  project: string;
}

export interface Hook {
  id: string;
  project: string;
  name: string;
  event: string;
  connector: string;
  tool: string;
  arguments: string;
  required?: boolean;
  when?: string;
  timeoutSeconds: number;
  warning?: string;
  lastRun?: HookRun;
  runs: number;
  failed: number;
  createdBy: string;
  createdAt: string;
  updatedAt: string;
}

export interface HookRun {
  hook: string;
  name: string;
  event: string;
  agent?: string;
  test?: boolean;
  dryRun?: boolean;
  skipped?: boolean;
  ok: boolean;
  error?: string;
  arguments?: string;
  result?: string;
  at: string;
  durationMs: number;
  warning?: string;
}

export interface HookRequest {
  name?: string;
  event?: string;
  connector?: string;
  tool?: string;
  arguments?: string;
  required?: boolean;
  when?: string;
  timeoutSeconds?: number;
}

export interface HookTestRequest {
  agent?: string;
  title?: string;
  task?: string;
  branch?: string;
  model?: string;
  how?: string;
  prUrl?: string;
  prNumber?: number;
  before?: Record<string, string>;
  vars?: Record<string, string>;
  call?: boolean;
}

export interface Todo {
  id: string;
  project: string;
  text: string;
  done: boolean;
  position: number;
  job?: string;
  agent?: string;
  spare?: boolean;
  spareAt?: string;
  createdBy: string;
  createdAt: string;
  updatedAt: string;
  doneAt?: string;
}

export interface TodoRequest {
  text?: string;
  done?: boolean;
  spare?: boolean;
}

export interface TodoOrder {
  ids: string[];
}

export interface TodoStartRequest {
  task?: string;
  ai?: string;
  model?: string;
  effort?: string;
}

export interface TodoStart {
  todo: Todo;
  job: Job;
}

export interface TodoCounts {
  open: Record<string, number>;
}

export interface TodoChange {
  project: string;
}

export interface QuotaPlan {
  project: string;
  settings: QuotaPlanSettings;
  account?: string;
  limit?: ClaudeLimit;
  why: string;
  until?: string;
  window?: string;
  detail?: string;
  beginsAt?: string;
  resetsAt?: string;
  running: number;
  maxRunning: number;
  todos: QuotaTodo[];
}

export interface QuotaPlanSettings {
  on: boolean;
  beforeHours: number;
  stopPercent: number;
  quietFrom?: string;
  quietTo?: string;
}

export interface QuotaTodo {
  id: string;
  text: string;
  position: number;
  at?: string;
  waitsForAgent?: boolean;
  behind?: string;
}

export interface QuotaPlanRequest {
  on?: boolean;
  beforeHours?: number;
  stopPercent?: number;
  quietFrom?: string;
  quietTo?: string;
}

export interface ChatAgentPermission {
  agent: string;
  ref: string;
  title?: string;
  ai: string;
  item: string;
  permission: ChatPermission;
  tool?: ChatTool;
  dismissed?: boolean;
}

export interface ChatTurnResult {
  state: string;
  stopReason?: string;
  endedAt: string;
  startedAt?: string;
  waits?: TimingPart[];
  background?: string[];
}

export interface ChatMessageRequest {
  id?: string;
  text: string;
  images?: ChatImageUpload[];
  files?: ChatFileUpload[];
  intent?: string;
  to?: string;
  runOn?: string;
}

export interface ChatMessageEdit {
  text: string;
}

export interface ChatImage {
  id: string;
  mimeType: string;
  name?: string;
  size: number;
}

export interface ChatImageUpload {
  mimeType: string;
  data: string;
  name?: string;
}

export interface ChatFile {
  id: string;
  name: string;
  mimeType?: string;
  size: number;
  path?: string;
}

export interface ChatFileUpload {
  name: string;
  mimeType?: string;
  data: string;
}

export interface ChatAnswerRequest {
  optionId: string;
}

export interface ChatOptionRequest {
  value: string;
}

export interface ChatEvent {
  agent: string;
  seq: number;
  item?: ChatItem;
  append?: ChatAppend;
  session?: ChatSession;
  cleared?: boolean;
  after?: string;
  checkpoint?: string;
}

export interface ChatAppend {
  id: string;
  text: string;
}

export interface ProjectChat {
  project: string;
  session?: string;
  ref: string;
  started: boolean;
  worktree?: string;
  baseRef?: string;
  chat: string;
  last?: ChatLine;
}

export interface LeadSession {
  project: string;
  id: string;
  ref: string;
  topic: string;
  untitled?: boolean;
  color: string;
  chat: string;
  agents: number;
  last?: ChatLine;
  createdAt: string;
  activeAt: string;
  closedAt?: string;
  status?: string;
  needsYou?: number;
  questions?: number;
  agentsWorking?: number;
  seenAt?: string;
  unread?: boolean;
  settled?: boolean;
  snoozedUntil?: string;
  parent?: LeadSessionParent;
  pinned?: boolean;
  group?: string;
  computer?: OnComputer;
}

export interface OnComputer {
  id: string;
  name: string;
  online: boolean;
}

export interface LeadSessionParent {
  session: string;
  item?: string;
  topic?: string;
  closed?: boolean;
}

export interface LeadSessionFork {
  session: string;
  item: string;
}

export interface NewLeadSessionRequest {
  topic?: string;
  from?: string;
  continueFrom?: string;
  forkFrom?: LeadSessionFork;
  group?: string;
}

export interface LeadSessionPatch {
  topic?: string;
  pinned?: boolean;
  group?: string;
}

export interface AgentSessionRequest {
  session: string;
}

export interface LeadSessionsChange {
  project: string;
}

export interface LeadSessionStatusChange {
  project: string;
  sessions: LeadSession[];
}

export interface SeeLeadSessionRequest {
  at?: string;
}

export interface LeadSessionSnooze {
  until?: string;
}

export interface SessionsSettled {
  project: string;
  sessions: LeadSession[];
}

export interface SessionOutput {
  project: string;
  session: string;
  agents: SessionAgent[];
}

export interface SessionAgent {
  ref: string;
  name: string;
  title: string;
  branch: string;
  archived?: boolean;
  working?: boolean;
  pr?: PullRequest;
}

export interface ChatLine {
  kind: string;
  text: string;
  at: string;
}

export interface ChatCache {
  project: string;
  session?: string;
  idleSince?: string;
  ttlSeconds?: number;
  ttlSource?: string;
  dueAt?: string;
  expiresAt?: string;
  contextUsed?: number;
  due: boolean;
}

export interface ChatCacheChoice {
  compact: boolean;
  text?: string;
  images?: ChatImageUpload[];
  files?: ChatFileUpload[];
}

export interface LeadRunners {
  tool: string;
  nextTool?: string;
  account?: string;
  chosen?: string;
  runners: LeadRunner[];
  toolAccounts?: Record<string, string>;
  toolChosen?: Record<string, string>;
}

export interface LeadRunner {
  tool: string;
  name: string;
  ready: boolean;
  reason?: string;
  installed: boolean;
  missing?: boolean;
  accounts?: LeadAccount[];
}

export interface ToolInstall {
  tool: string;
  name: string;
  installed: boolean;
  job?: string;
}

export interface ToolInstalls {
  tools: ToolInstall[];
}

export interface LeadRunnerRequest {
  tool: string;
  account?: string;
}

export interface LeadAccount {
  name: string;
  default: boolean;
  project: boolean;
  agents: number;
  limit?: ClaudeLimit;
}

export interface LeadSessionOrder {
  ids: string[];
}

export interface LeadSessionGroup {
  project: string;
  id: string;
  name: string;
  color: string;
  collapsed: boolean;
  position: number;
}

export interface NewLeadSessionGroup {
  name?: string;
  color?: string;
  sessions: string[];
}

export interface LeadSessionGroupPatch {
  name?: string;
  color?: string;
  collapsed?: boolean;
}

export interface LeadSessionGroupOrder {
  ids: string[];
}

export interface MemoryEvent {
  id: string;
  project: string;
  agent?: string;
  session?: string;
  at: string;
  type: string;
  payload?: unknown;
  artifactId?: string;
}

export interface AddMemoryEventRequest {
  type: string;
  agent?: string;
  session?: string;
  payload?: unknown;
  artifactId?: string;
  at?: string;
}

export interface Memory {
  id: string;
  project: string;
  global?: boolean;
  origin?: string;
  kind: string;
  title: string;
  content: string;
  importance: number;
  createdAt: string;
  updatedAt: string;
  supersedesId?: string;
  sourceEventId?: string;
  loss?: MemoryLoss;
  similar?: SimilarMemory[];
  superseded?: boolean;
  resolvedAt?: string;
  resolvedBy?: string;
  referencedAt?: string;
  decayedAt?: string;
  confirmations?: number;
  promotion?: string;
  promotionAt?: string;
  source?: string;
  sourcePath?: string;
  author?: string;
  heldSupersede?: string;
}

export interface MemoryLoss {
  old: string;
  tokens: string[];
  held: boolean;
}

export interface AddMemoryRequest {
  kind?: string;
  title: string;
  content?: string;
  importance?: number;
  supersedesId?: string;
  sourceEventId?: string;
  scope?: string;
}

export interface MemorySearchRequest {
  query: string;
  limit?: number;
}

export interface MemorySearchResults {
  memories?: Memory[];
  events?: MemoryEvent[];
  reports?: AgentReport[];
}

export interface ShareMemoriesRequest {
  ids?: string[];
  all?: boolean;
}

export interface ShareMemoriesResult {
  branch: string;
  base: string;
  commit: string;
  files: string[];
  removed?: string[];
  unchanged?: boolean;
  push: string;
}

export interface WorkingMemory {
  goal?: string;
  currentTask?: string;
  activeAgents?: string[];
  blockers?: string[];
  notes?: string;
  sessions?: Record<string, string>;
  updatedAt?: string;
}

export interface SimilarMemory {
  id: string;
  title: string;
}

export interface WorkingMemoryPatch {
  goal?: string;
  currentTask?: string;
  activeAgents?: string[];
  blockers?: string[];
  notes?: string;
}

export interface MemoryArtifact {
  id: string;
  project: string;
  agent?: string;
  type: string;
  path: string;
  metadata?: unknown;
  createdAt: string;
}

export interface AddArtifactRequest {
  type: string;
  path: string;
  agent?: string;
  metadata?: unknown;
}

export interface AgentReport {
  id: string;
  project: string;
  agent: string;
  createdAt: string;
  task?: string;
  status: string;
  summary: string;
  discoveries?: string[];
  decisions?: string[];
  remainingIssues?: string[];
  artifacts?: string[];
}

export interface AddReportRequest {
  agent?: string;
  task?: string;
  status?: string;
  summary: string;
  discoveries?: string[];
  decisions?: string[];
  remainingIssues?: string[];
  artifacts?: string[];
}

export interface ContextRequest {
  query?: string;
  budget?: number;
  for?: string;
}

export interface ContextResult {
  text: string;
  sections?: ContextSection[];
  stats: ContextStats;
}

export interface ContextSection {
  kind: string;
  title: string;
  rows: number;
  tokens: number;
}

export interface ContextStats {
  project: string;
  for: string;
  at: string;
  query?: string;
  budget: number;
  tokens: number;
  rows: number;
  consideredRows: number;
  droppedRows: number;
  droppedSections?: string[];
  truncated?: boolean;
  corpusTokens: number;
  ratio: number;
}

export interface ContextAccount {
  builds: number;
  tokens: number;
  droppedRows: number;
  recent?: ContextStats[];
}

export interface ResolveMemoryRequest {
  id: string;
  why?: string;
}

export interface ConsolidateRequest {
  distil?: boolean;
}

export interface TidyMemoryRequest {
  olderThanHours?: number;
  apply?: boolean;
}

export interface TidyMemoryResult {
  applied: boolean;
  resolved: Memory[];
  merged: MemoryMerge[];
  kept: number;
  scrubbed: MemoryScrub;
}

export interface MemoryMerge {
  memory: Memory;
  into: Memory;
  score: number;
  why: string;
}

export interface MemoryScrub {
  events: number;
  memories: number;
  reports: number;
  artifacts: number;
  workingMemory: number;
}

export interface ConsolidationPass {
  id: string;
  project: string;
  kind: string;
  at: string;
  durationMs: number;
  eventsRead: number;
  memoriesWritten: number;
  memoriesSuperseded: number;
  memoriesResolved: number;
  memoriesDecayed: number;
  duplicatesFound: number;
  inputBytes: number;
  outputBytes: number;
  model?: string;
  throughEventId?: string;
  throughAt?: string;
  error?: string;
}

export interface MemoryConsolidation {
  project: string;
  setting: number;
  events: number;
  memories: number;
  superseded: number;
  resolved: number;
  duplicates: number;
  pending: number;
  passes: number;
  eventsRead: number;
  memoriesWritten: number;
  memoriesSuperseded: number;
  memoriesResolved: number;
  memoriesDecayed: number;
  inputBytes: number;
  outputBytes: number;
  lastPass?: string;
  watermark?: string;
  recent?: ConsolidationPass[];
}

export interface MemoryDuplicate {
  memory: Memory;
  of: Memory;
  similarity: number;
  foundAt: string;
}

export interface TokenCounts {
  input: number;
  output: number;
  cacheRead: number;
  cacheWrite: number;
  total: number;
  costUSD: number;
}

export interface ModelTokens {
  model: string;
  input: number;
  output: number;
  cacheRead: number;
  cacheWrite: number;
  total: number;
  costUSD: number;
  avgTPS?: number;
}

export interface AgentTokens {
  project: string;
  agent: string;
  ref: string;
  ai: string;
  title?: string;
  exists: boolean;
  turns: number;
  maxContext: number;
  lastAt: string;
  input: number;
  output: number;
  cacheRead: number;
  cacheWrite: number;
  total: number;
  costUSD: number;
  avgTPS?: number;
  models: ModelTokens[];
}

export interface TokenBucket {
  start: string;
  input: number;
  output: number;
  cacheRead: number;
  cacheWrite: number;
  total: number;
  costUSD: number;
  avgTPS?: number;
}

export interface TokenReport {
  since?: string;
  until: string;
  input: number;
  output: number;
  cacheRead: number;
  cacheWrite: number;
  total: number;
  costUSD: number;
  avgTPS?: number;
  agents: AgentTokens[];
  buckets: TokenBucket[];
  bucketSeconds: number;
}

export interface TokenTurn {
  project: string;
  agent: string;
  ai: string;
  session?: string;
  turn?: string;
  kind: string;
  model?: string;
  at: string;
  context: number;
  generationMS?: number;
  input: number;
  output: number;
  cacheRead: number;
  cacheWrite: number;
  total: number;
  costUSD: number;
}

export interface ClaudeLimit {
  tool?: string;
  account: string;
  default: boolean;
  at: string;
  status: string;
  usingOverage?: boolean;
  windows: ClaudeLimitWindow[];
}

export interface ClaudeLimitWindow {
  name: string;
  label: string;
  utilization: number;
  resetsAt: string;
  old?: boolean;
  leftAtReset?: number;
}

export interface Recap {
  start: string;
  end: string;
  agents: number;
  prsOpened: number;
  prsMerged: number;
  insertions: number;
  deletions: number;
  files: number;
  workSeconds: number;
  awaySeconds: number;
  days: RecapDay[];
  hours: number[];
  projects: number;
  busiest?: RecapProject;
  longest?: RecapAgent;
  models: RecapModel[];
  tokens: number;
  costUsd: number;
  estimatedUsd: number;
  unpricedTokens: number;
  streak: number;
  bestStreak: number;
}

export interface RecapDay {
  date: string;
  workSeconds: number;
  awaySeconds: number;
  agents: number;
}

export interface RecapProject {
  project: string;
  workSeconds: number;
  agents: number;
}

export interface RecapAgent {
  project: string;
  agent: string;
  title?: string;
  ai?: string;
  workSeconds: number;
}

export interface RecapModel {
  model: string;
  tokens: number;
  output: number;
  costUsd: number;
  estimatedUsd: number;
  unpricedTokens: number;
}

export interface VMStatus {
  mode: string;
  driver: string;
  name?: string;
  state: string;
  since: string;
  problem?: string;
  cpus?: number;
  memory: VMMemory;
  disk: VMDisk;
  limits?: VMLimits;
  live?: VMLimits;
  pausedForDisk?: boolean;
  swap?: VMSwap;
}

export interface VMMemory {
  min: number;
  cap: number;
  granted: number;
  hostReserve?: number;
  hostAvailable?: number;
  wanted?: number;
  hostTotal?: number;
  used: number;
  resident: number;
  hostCache: number;
}

export interface VMDisk {
  size: number;
  allocated: number;
  pool: VMDiskImage;
  root: VMDiskImage;
  hostFree?: number;
}

export interface VMDiskImage {
  size: number;
  allocated: number;
}

export interface VMHomeDisk {
  worktrees: number;
  media: number;
}

export interface VMSwap {
  size: number;
  total: number;
  used: number;
  diskUsed?: number;
}

export interface VMLimits {
  minCpus: number;
  maxCpus: number;
  minMemory: number;
  maxMemory: number;
  minDisk?: number;
  maxDisk?: number;
}

export interface VMResizeRequest {
  cpus?: number;
  memoryCap?: number;
  disk?: number;
}

export interface VMStopRequest {
  agents?: boolean;
}

export interface ReportSection {
  id: string;
  title: string;
  content: string;
}

export interface ReportDraftRequest {
  sections: ReportSection[];
}

export interface ReportDraft {
  install: string;
  version: string;
  os: string;
  arch: string;
  sections: ReportSection[];
  endpoint: string;
}

export interface ReportRequest {
  kind: string;
  message: string;
  sections: ReportSection[];
}

export interface ReportSent {
  id: string;
}

export interface SearchResults {
  query: string;
  groups: SearchGroup[];
}

export interface SearchGroup {
  kind: string;
  hits: SearchHit[];
  more?: boolean;
  total: number;
  capped?: boolean;
}

export interface SearchHit {
  id: string;
  title: string;
  detail?: string;
  tag?: string;
  project?: string;
  agent?: string;
  at?: string;
  url?: string;
  archived?: boolean;
  session?: string;
  item?: string;
  memory?: Memory;
  event?: MemoryEvent;
  report?: AgentReport;
  media?: MediaItem;
}

export interface Artifact {
  id: string;
  title: string;
  url: string;
  agent: string;
  item: string;
  agents: string[];
  version: number;
  public?: boolean;
  createdAt: string;
  updatedAt: string;
  expiresAt?: string;
  permanent?: boolean;
  expired?: boolean;
}

export interface Artifacts {
  connector: string;
  artifacts: Artifact[];
}

export interface ArtifactPreview {
  artifact: Artifact;
  status: string;
  page: boolean;
  error?: string;
}

export interface PublishRenderRequest {
  title: string;
  html: string;
}

export interface PublishRenderResult {
  item: ChatItem;
  url: string;
}

export interface FanOutRequest {
  project: string;
  title: string;
  task: string;
  branch?: string;
  from?: string;
  placement?: string;
  variants: FanOutVariant[];
  hookVars?: Record<string, string>;
  judge?: boolean;
}

export interface FanOutVariant {
  ai: string;
  model?: string;
  effort?: string;
  contextWindow?: string;
  claudeAccount?: string;
  codexAccount?: string;
  openCodeAccounts?: Record<string, string>;
  cursorAccount?: string;
  geminiAccount?: string;
  copilotAccount?: string;
}

export interface FanOutResult {
  group: Group;
  jobs: Job[];
  notices?: string[];
}

export interface Group {
  id: string;
  project: string;
  title: string;
  task: string;
  byLead?: boolean;
  kept?: string;
  recommended?: string;
  recommendation?: string;
  judging?: boolean;
  judge?: boolean;
  createdAt: string;
  settledAt?: string;
  finished: number;
  members: GroupMember[];
}

export interface GroupMember {
  label: string;
  ai: string;
  model?: string;
  effort?: string;
  job?: string;
  agent?: string;
  ref?: string;
  error?: string;
  finishedAt?: string;
  startedAt?: string;
  title?: string;
  branch?: string;
  state?: string;
  busy?: boolean;
  changes?: AgentChanges;
  pr?: PullRequest;
  tokens?: number;
  costUsd?: number;
  media?: number;
  reportStatus?: string;
  reportSummary?: string;
}

export interface KeepRequest {
  agent: string;
}

export interface RecommendRequest {
  agent: string;
  why: string;
}

export interface GroupChange {
  id: string;
  project: string;
}

export interface Graph {
  nodes: GraphNode[];
  edges: GraphEdge[];
  since: string;
  days: number;
}

export interface GraphNode {
  id: string;
  kind: string;
  project: string;
  name: string;
  title?: string;
  ref?: string;
  status?: string;
  placement?: string;
  retired?: boolean;
  branch?: string;
}

export interface GraphEdge {
  id: string;
  kind: string;
  source: string;
  target: string;
  weight: number;
}

export interface TraceSpan {
  id?: string;
  parent?: string;
  name: string;
  source?: string;
  start: string;
  durationMs: number;
  attrs?: Record<string, unknown>;
  error?: string;
  level?: string;
}

export interface SpanStats {
  name: string;
  count: number;
  errors: number;
  p50Ms: number;
  p95Ms: number;
  maxMs: number;
  totalMs: number;
}

export interface DiagnosticsSpans {
  since: string;
  stats: SpanStats[];
  slowest: TraceSpan[];
  failures: TraceSpan[];
  dropped: number;
}

export interface DiagnosticsStalls {
  since: string;
  stalls: TraceSpan[];
}

export interface DiagnosticsCreates {
  since: string;
  creates: AgentCreate[];
}

export interface AgentCreate {
  agent?: string;
  project?: string;
  start: string;
  durationMs: number;
  error?: string;
  steps: CreateStep[];
  untracedMs: number;
}

export interface CreateStep {
  name: string;
  startMs: number;
  durationMs: number;
  error?: string;
  after?: boolean;
  calls?: CreateStep[];
}

export interface VMResourceSample {
  at: string;
  cpu: number;
  cores: number;
  memUsed: number;
  memTotal: number;
  diskRead: number;
  diskWrite: number;
  pressure?: HostPressure;
}

export interface AgentResourceSample {
  at: string;
  state: string;
  cpu: number;
  memory: number;
  processes: number;
  diskRead: number;
  diskWrite: number;
}

export interface AgentResources {
  ref: string;
  samples: AgentResourceSample[];
  pod?: PodResources;
}

export interface DiagnosticsResources {
  since: string;
  intervalSeconds: number;
  vm: VMResourceSample[];
  agents: AgentResources[];
}

export interface PresenceRequest {
  client: string;
  kind?: string;
  visible: boolean;
  views: PresenceView[];
  power?: HostPower;
}

export interface PresenceView {
  project: string;
  agent?: string;
  resources?: boolean;
}

export interface HostPower {
  onBattery: boolean;
  thermal?: string;
}

export interface PresenceResponse {
  ttlSeconds: number;
  idle: boolean;
}

export interface PresenceState {
  leases: PresenceLease[];
  idle: boolean;
  power: HostPower;
  sampling: string[];
}

export interface PresenceLease {
  client: string;
  kind?: string;
  visible: boolean;
  views: PresenceView[];
  power?: HostPower;
  expires: string;
}

export interface AgentResourcePoint {
  at: string;
  cpu: number;
  memory: number;
  swap: number;
  diskRead: number;
  diskWrite: number;
}

export interface AgentResourceHistory {
  ref: string;
  intervalSeconds: number;
  windowSeconds: number;
  sampling: boolean;
  points: AgentResourcePoint[];
  pod?: PodResources;
}

export interface AgentResourcesEvent {
  ref: string;
  point: AgentResourcePoint;
  pod?: PodResources;
}

export interface PackageCachePart {
  name: string;
  bytes: number;
}

export interface DiagnosticsPackageCache {
  on: boolean;
  bytes: number;
  maxBytes: number;
  parts: PackageCachePart[];
}

export interface ClientSpansRequest {
  spans: TraceSpan[];
}

export interface ShareReport {
  open: number;
  limit: number;
  trims: number;
  lastTrim?: string;
  pinned: number;
}

export interface FileCount {
  open: number;
  limit: number;
}

export interface DiagnosticsFiles {
  daemon: FileCount;
  system: FileCount;
  share?: ShareReport;
  waiting: boolean;
}

export interface DoctorCheck {
  id: string;
  title: string;
  status: string;
  message: string;
  fix?: string;
  autoFix?: boolean;
  job?: string;
}

export interface DoctorReport {
  version: string;
  checks: DoctorCheck[];
}

export interface DoctorFixRequest {
  checks?: string[];
}

export interface DoctorFix {
  id: string;
  job?: string;
  error?: string;
}

export interface DoctorFixResult {
  fixes: DoctorFix[];
  report: DoctorReport;
}

export interface DoctorHomeRequest {
  check: string;
}

export interface DoctorHomeResult {
  session: string;
}

export const JobRunning = "running";
export const JobSucceeded = "succeeded";
export const JobFailed = "failed";
export const JobCancelled = "cancelled";
export const EventJob = "job";
export const EventJobLog = "job.log";
export const EventAgent = "agent";
export const EventUsage = "usage";
export const EventAgentResources = "agent-resources";
export const EventProject = "project";
export const EventMedia = "media";
export const EventNotification = "notification";
export const EventNotificationsSeen = "notification.seen";
export const NotifyQuestion = "question";
export const NotifyMedia = "media";
export const NotifyFinished = "finished";
export const NotifyFailed = "failed";
export const EventPulls = "pulls";
export const EventIssues = "issues";
export const ForkUntrusted = "untrusted";
export const ForkAllowed = "allowed";
export const ForkAuthor = "author";
export const ForkOwn = "own";
export const EventRemoteAgents = "remote-agents";
export const EventTheme = "theme";
export const EventSettings = "settings";
export const EventUpdate = "update";
export const EventDisk = "disk";
export const EventRestartHold = "restart-hold";
export const DiskOK = "ok";
export const DiskLow = "low";
export const DiskFull = "full";
export const EventLAN = "lan";
export const EventShare = "share";
export const ErrorShareSlotsFull = "share-slots-full";
export const ShareAccessView = "view";
export const ShareAccessChat = "chat";
export const ShareAccessFull = "full";
export const EventHere = "here";
export const EventShareActivity = "share-activity";
export const EventShareOutbox = "share-outbox";
export const ChatAsideAway = "away";
export const ShareQueuedPrefix = "outbox-";
export const ShareDidCreateAgent = "create-agent";
export const ShareDidStartAgent = "start-agent";
export const ShareDidStopAgent = "stop-agent";
export const ShareDidRemoveAgent = "remove-agent";
export const ShareDidMessage = "message";
export const ShareDidPrompt = "prompt";
export const ShareDidAnswer = "answer";
export const ShareDidMerge = "merge";
export const ShareDidReview = "review";
export const ShareDidOpenDesktop = "open-desktop";
export const ShareDidOpenTerminal = "open-terminal";
export const EventSnap = "snap";
export const EventFiles = "files";
export const EventConnect = "connect";
export const PushFinished = "finished";
export const PushNeedsYou = "needs_you";
export const PushPRReady = "pr_ready";
export const PushCIFailed = "ci_failed";
export const FileModified = "modified";
export const FileAdded = "added";
export const FileDeleted = "deleted";
export const FileUntracked = "untracked";
export const DoctorOK = "ok";
export const DoctorWarn = "warn";
export const DoctorFail = "fail";
export const DoctorAILogin = "ai-login";
export const SetupOK = "ok";
export const SetupMissing = "missing";
export const SetupOutdated = "outdated";
export const SetupOptional = "optional";
export const SetupUpdating = "updating";
export const SetupBuilding = "building";
export const ImageBuildIdle = "idle";
export const ImageBuilding = "building";
export const ImageBuildFailed = "failed";
export const InAgentSocket = "/run/agentbox.sock";
export const ErrorFolderNotEmpty = "folder-not-empty";
export const ErrorNotOnServer = "not-on-server";
export const ServerFeatureSnapshots = "snapshots";
export const ServerFeatureFork = "fork";
export const ServerFeatureRecreate = "recreate";
export const ServerFeatureAndroid = "android";
export const ServerFeatureIOS = "ios";
export const ServerFeatureMachineDisk = "machine-disk";
export const ServerFeatureProjectBase = "project-base";
export const ServerFeatureBaseImage = "base-image";
export const ServerFeatureStoppedMachines = "stopped-machines";
export const ServerFeatureTransfer = "transfer";
export const ServerFeaturePastAgentRestore = "past-agent-restore";
export const ServerFeatureDiskTrim = "disk-trim";
export const ReclaimAgentless = "agentless";
export const ReclaimSnapshot = "snapshot";
export const ReclaimBuildOutput = "build-output";
export const ServerFeaturePackageCache = "package-cache";
export const ServerFeatureHostCommands = "host-commands";
export const ServerFeatureVMShare = "vm-share";
export const ServerFeatureAddFolder = "add-folder";
export const ServerFeatureCloneFolder = "clone-folder";
export const ServerFeatureNesting = "nesting";
export const ServerFeaturePlacement = "placement";
export const ErrorNotARepository = "not-a-repository";
export const ErrorMergeConflict = "merge-conflict";
export const ErrorFolderExists = "folder-exists";
export const ErrorBadRepoURL = "bad-repo-url";
export const ErrorProtectedProcess = "protected-process";
export const ProcessTreeAgent = "agent";
export const ProcessTreeTool = "tool";
export const ProcessTreeSystem = "system";
export const ErrorPassphraseNeeded = "passphrase-needed";
export const ErrorWrongPassphrase = "wrong-passphrase";
export const ErrorNewerExport = "newer-export";
export const DefaultLanguage = "en-US";
export const PRStateOpen = "open";
export const PRStateMerged = "merged";
export const PRStateClosed = "closed";
export const PRStateNone = "none";
export const GraphProject = "project";
export const GraphAgent = "agent";
export const GraphSession = "session";
export const GraphGroup = "group";
export const GraphStack = "stack";
export const GraphFanOut = "fanOut";
export const GraphMade = "made";
export const GraphMessages = "messages";
export const GraphLocal = "local";
export const GraphPoolPrefix = "pool:";
export const GraphMachinePrefix = "machine:";
export const LeadName = "lead";
export const HomeProject = "_home";
export const AgentModelAuto = "auto";
export const DefaultFinishCheck = "scripts/check.sh";
export const ConsolidationModelCheap = "cheap";
export const ConsolidationModelChat = "";
export const OverviewLead = "lead";
export const OverviewSessions = "sessions";
export const OverviewQuestions = "questions";
export const OverviewIcon = "icon";
export const OverviewFleet = "fleet";
export const EventGroup = "group";
export const EventChat = "chat";
export const EventChatCache = "chat.cache";
export const EventChatRead = "chat.read";
export const EventLeadSessions = "lead.sessions";
export const EventSessionsSettled = "lead.sessions.settled";
export const EventLeadSessionStatus = "lead.session.status";
export const SessionNeedsYou = "needsYou";
export const SessionFailed = "failed";
export const SessionWorking = "working";
export const SessionIdle = "idle";
export const EventQuestion = "question";
export const EventSchedule = "schedule";
export const EventHooks = "hooks";
export const HookBeforeCreate = "before_create";
export const HookAfterRetire = "after_retire";
export const EventTodo = "todo";
export const EventAgentEvent = "agent.event";
export const ReachOnline = "online";
export const ReachOffline = "offline";
export const ReachUnknown = "unknown";
export const ReviewByRisk = "risk";
export const ReviewNewest = "newest";
export const RiskCIFiles = "ciFiles";
export const RiskHookFiles = "hookFiles";
export const RiskAIToolFiles = "aiToolFiles";
export const RiskEditorFiles = "editorFiles";
export const RiskChecksFailing = "checksFailing";
export const RiskChecksFlaky = "checksFlaky";
export const RiskChecksPending = "checksPending";
export const RiskProblems = "problems";
export const RiskAdversarial = "adversarial";
export const RiskFailedClaims = "failedClaims";
export const RiskLarge = "large";
export const RiskMedium = "medium";
export const RiskNoProof = "noProof";
export const RiskNoTests = "noTests";
export const RiskNoMedia = "noMedia";
export const RiskUnproven = "unproven";
export const RiskUnknown = "unknown";
export const RiskClear = "clear";
export const RiskOfFiles = "files";
export const RiskOfSize = "size";
export const RiskOfChecks = "checks";
export const RiskOfProof = "proof";
export const ReviewReviewed = "reviewed";
export const ReviewDismissed = "dismissed";
export const EventReview = "review";
export const AgentCreated = "created";
export const AgentFinished = "finished";
export const AgentAsked = "asked";
export const AgentAnswered = "answered";
export const AgentReviewed = "reviewed";
export const AgentReviewPass = "pass";
export const AgentReviewProblems = "problems";
export const AgentReviewError = "error";
export const AgentAdversarialReviewed = "adversarial_review";
export const AdversarialOK = "ok";
export const AdversarialConcerns = "concerns";
export const AdversarialFail = "fail";
export const AdversarialError = "error";
export const AdversarialRouteLead = "lead";
export const AdversarialRouteAgent = "agent";
export const CredentialGitHub = "github";
export const CredentialSecret = "secret";
export const CredentialIOSPorts = "ios_ports";
export const ClaudeCredentialVariables = "ANTHROPIC_API_KEY ANTHROPIC_AUTH_TOKEN ANTHROPIC_BASE_URL ANTHROPIC_CUSTOM_HEADERS ANTHROPIC_PROFILE ANTHROPIC_FEDERATION_RULE_ID ANTHROPIC_ORGANIZATION_ID ANTHROPIC_WORKSPACE_ID CLAUDE_CODE_OAUTH_REFRESH_TOKEN CLAUDE_CONFIG_DIR CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST CLAUDE_CODE_USE_BEDROCK AWS_BEARER_TOKEN_BEDROCK ANTHROPIC_BEDROCK_BASE_URL ANTHROPIC_BEDROCK_MANTLE_BASE_URL ANTHROPIC_AWS_API_KEY ANTHROPIC_AWS_BASE_URL CLAUDE_CODE_USE_VERTEX ANTHROPIC_VERTEX_BASE_URL ANTHROPIC_VERTEX_PROJECT_ID CLAUDE_CODE_USE_FOUNDRY ANTHROPIC_FOUNDRY_API_KEY ANTHROPIC_FOUNDRY_AUTH_TOKEN ANTHROPIC_FOUNDRY_BASE_URL ANTHROPIC_FOUNDRY_RESOURCE";
export const CodexCredentialVariables = "OPENAI_API_KEY CODEX_API_KEY OPENAI_BASE_URL CODEX_HOME";
export const OpenCodeCredentialVariables = "ANTHROPIC_API_KEY ANTHROPIC_AUTH_TOKEN ANTHROPIC_BASE_URL OPENAI_API_KEY OPENAI_BASE_URL OPENROUTER_API_KEY GEMINI_API_KEY GOOGLE_GENERATIVE_AI_API_KEY GROQ_API_KEY XAI_API_KEY DEEPSEEK_API_KEY MISTRAL_API_KEY OPENCODE_API_KEY";
export const GeminiCredentialVariables = "GEMINI_API_KEY GOOGLE_API_KEY GOOGLE_GENAI_USE_VERTEXAI GOOGLE_GENAI_USE_GCA GOOGLE_CLOUD_PROJECT GOOGLE_CLOUD_LOCATION GOOGLE_APPLICATION_CREDENTIALS GOOGLE_CLOUD_ACCESS_TOKEN GOOGLE_GEMINI_BASE_URL GEMINI_CLI_HOME";
export const CopilotCredentialVariables = "COPILOT_GITHUB_TOKEN COPILOT_PROVIDER_BASE_URL COPILOT_PROVIDER_TYPE COPILOT_PROVIDER_API_KEY COPILOT_PROVIDER_API_KEY_COMMAND COPILOT_PROVIDER_BEARER_TOKEN COPILOT_PROVIDER_WIRE_API COPILOT_GH_HOST COPILOT_HOME COPILOT_OFFLINE";
export const ConnectorOAuth = "oauth";
export const ConnectorSecret = "secret";
export const ConnectorNone = "none";
export const ConnectorWide = "agentbox";
export const ConnectorConnected = "connected";
export const ConnectorDisconnected = "disconnected";
export const ConnectorConnecting = "connecting";
export const ConnectorError = "error";
export const EventConnector = "connector";
export const QuestionConnector = "connector";
export const TransportHTTP = "http";
export const TransportSSE = "sse";
export const TransportStdio = "stdio";
export const ConnectorProblemStdio = "stdio";
export const ConnectorProblemCommand = "command";
export const ConnectorApproval = "approval";
export const CommandStopped = "stopped";
export const CommandStarting = "starting";
export const CommandRunning = "running";
export const HostConnectorsPath = "/v1/host/connectors";
export const ConnectorProblemSSE = "sse";
export const ConnectorProblemURL = "url";
export const ConnectorProblemVariable = "variable";
export const ArtifactActive = "active";
export const ArtifactExpired = "expired";
export const ArtifactUnavailable = "unavailable";
export const GitHubNoAccount = "noAccount";
export const GitHubNoAccess = "noAccess";
export const GitHubBadToken = "badToken";
export const GitHubRateLimited = "rateLimited";
export const GitHubOtherErr = "other";
export const ChatOff = "off";
export const ChatStarting = "starting";
export const ChatReady = "ready";
export const ChatRunning = "running";
export const ChatWaiting = "waiting";
export const ChatError = "error";
export const ChatOptionPlan = "plan";
export const MemoryKindProject = "project";
export const MemoryKindEpisodic = "episodic";
export const MemoryKindDecision = "decision";
export const MemoryKindDiscovery = "discovery";
export const MemoryKindIssue = "issue";
export const MemoryKindInstruction = "instruction";
export const MemorySourceRepository = "repository";
export const MemoryAuthorUser = "user";
export const MemoryAuthorLead = "lead";
export const MemoryAuthorAgent = "agent";
export const MemoryAuthorDistilled = "distilled";
export const ReportKindProblem = "problem";
export const ReportKindError = "error";
export const ReportSectionSystem = "system";
export const ReportSectionDaemonLog = "daemon-log";
export const ReportSectionVMLog = "vm-log";
export const ReportSectionAppLog = "app-log";
export const ReportSectionAppErrors = "app-errors";
export const ReportSectionError = "error";
export const ReportDone = "done";
export const ReportPartial = "partial";
export const ReportBlocked = "blocked";
export const ReportFailed = "failed";
export const ContextForLead = "lead";
export const ContextForAgent = "agent";
export const ContextForTool = "tool";
export const ConsolidationMechanical = "mechanical";
export const ConsolidationDistill = "distill";
export const SearchProjects = "projects";
export const SearchSessions = "sessions";
export const SearchAgents = "agents";
export const SearchChats = "chats";
export const SearchMemories = "memories";
export const SearchEvents = "events";
export const SearchReports = "reports";
export const SearchMedia = "media";
export const SearchSkills = "skills";
export const SearchConnectors = "connectors";
export const SearchNotes = "notes";
export const SearchPulls = "pulls";
export const TokensTurn = "turn";
export const TokensBackground = "background";
export const TokensCompaction = "compaction";
export const TokensConsolidation = "consolidation";
export const TokensKeepalive = "keepalive";
export const TokensReview = "review";
export const TokensStatus = "status";
export const ChatStatusAnswering = "answering";
export const ChatStatusAnswered = "answered";
export const ChatStatusFailed = "failed";
export const ChatStatusSteered = "steered";
export const ChatIntentTell = "tell";
export const ChatIntentAsk = "ask";
export const ChatIntentAuto = "auto";
export const FeatureDesktopOpen = "desktop.open";
export const FeatureTerminalOpen = "terminal.open";
export const FeatureAndroidOpen = "android.open";
export const FeatureAgentMediaView = "media.view.agent";
export const FeatureProjectMediaView = "media.view.project";
export const FeaturePullList = "pr.list";
export const FeatureMemoryView = "memory.view";
export const FeatureTokensView = "tokens.view";
export const FeatureSettingsEnvironment = "settings.view.environment";
export const FeatureSettingsAccounts = "settings.view.accounts";
export const FeatureSettingsLead = "settings.view.lead";
export const FeatureSettingsAgents = "settings.view.agents";
export const FeatureSettingsGeneral = "settings.view.general";
export const FeatureSettingsModels = "settings.view.models";
export const FeatureSettingsResources = "settings.view.resources";
export const FeatureSettingsProject = "settings.view.project";
export const FeatureSettingsSearch = "settings.search";
export const FeatureChatFind = "chat.find";
export const FeatureSearchOpen = "search.open";
export const FeatureMenuOpenChat = "menu.agent.open_chat";
export const FeatureMenuOpenTerminal = "menu.agent.open_terminal";
export const FeatureMenuInfo = "menu.agent.info";
export const FeatureMenuLifecycle = "menu.agent.lifecycle";
export const FeatureMenuRetire = "menu.agent.retire";
export const FeatureMenuReplay = "menu.agent.replay";
export const FeatureMenuMove = "menu.agent.move";
export const FeatureMenuCopyBranch = "menu.agent.copy_branch";
export const FeatureMenuOpenPullRequest = "menu.agent.open_pr";
export const FeatureMenuDestroy = "menu.agent.destroy";
export const ModeHost = "host";
export const ModeVM = "vm";
export const VMDriverLima = "lima";
export const VMDriverCloudHypervisor = "cloud-hypervisor";
export const VMOff = "off";
export const VMStarting = "starting";
export const VMRunning = "running";
export const VMPaused = "paused";
export const VMStopping = "stopping";
export const VMMissing = "missing";
export const SpanLevelWarn = "warn";
export const SpanSourceApp = "app";
export const EventCustomization = "customization";
export const EventProfiles = "profiles";
export const PlaceLocal = "local";
export const EventSpeech = "speech";
export const SpeechEngineLocal = "local";
export const SpeechEngineOpenAI = "openai";
export const SpeechEngineElevenLabs = "elevenlabs";
export const SpeechVoiceSystem = "system";
export const DensityCompact = "compact";
export const DensityComfortable = "comfortable";
export const DensitySpacious = "spacious";
export const RadiusSharp = "sharp";
export const RadiusSubtle = "subtle";
export const RadiusDefault = "default";
export const RadiusRound = "round";
export const FontSizeDefault = "14";
export const SidebarSettings = "settings";
export const SidebarTopItems = "new-task home office filters";
export const SidebarFootItems = "settings work media jobs running update";
