import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  Activity,
  ArrowLeftRight,
  Bell,
  ArrowLeft,
  Languages,
  ArrowRight,
  Bot,
  Brain,
  Check,
  ChevronDown,
  CircleCheck,
  CircleDashed,
  Copy,
  Cpu,
  Droplet,
  Waves,
  ExternalLink,
  FlaskConical,
  KeyRound,
  Lightbulb,
  ListChecks,
  LoaderCircle,
  LogIn,
  Lock,
  Plug,
  Wand2,
  Monitor,
  Moon,
  MoonStar,
  PartyPopper,
  Pencil,
  RefreshCw,
  ScrollText,
  ShieldCheck,
  SlidersHorizontal,
  MonitorSmartphone,
  Network,
  Sparkles,
  SquareTerminal,
  Sun,
  Trash2,
  TriangleAlert,
  Wand,
  Wrench,
  UserRound,
} from "lucide-react";
import { useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { toast } from "sonner";
import * as T from "../../shared/api";
import { api, globalSecrets } from "../lib/api";
import { formatDate, formatList, languages, t, useT, type MessageKey } from "../lib/i18n";
import { isNightly, isUpgrade } from "../lib/nightly";
import { openLatestRelease } from "../lib/releaseLink";
import { updateHint } from "../lib/appUpdate";
import { useAppUpdate } from "../lib/useAppUpdate";
import { useConnection } from "../lib/events";
import { RestartVM } from "./RestartVM";
import { DoctorPanel } from "./DoctorPanel";
import { KrunkitRemake } from "./KrunkitRemake";
import { offersRemake } from "../lib/krunkit";
import type { SettingSection } from "../lib/settingsSearch";
import { appendOutput, cn, errorMessage, timeAgo } from "../lib/utils";
import { ImageDownloads } from "./ImageDownloads";
import { DatabaseSpace } from "./DatabaseSpace";
import { StorageUsage } from "./StorageUsage";
import { JobProgress } from "./JobProgress";
import { ReportDialog } from "./ReportDialog";
import { UsageSentDialog } from "./UsageSentDialog";
import { WhatsNewDialog } from "./WhatsNewDialog";
import { AccountUsageRow } from "./AccountUsage";
import { AddClaudeModel, ClaudeModelList } from "./ClaudeModels";
import { ToolAccountList, ToolKeyForm } from "./ToolAccounts";
import { AccountProfiles, ProjectProfiles } from "./AccountProfiles";
import { JustInstalled, ToolInstall } from "./ToolInstall";
import {
  AutoStopIdle,
  RemoveStopped,
  DockerPruneOnStop,
  CompactWindow,
  DefaultContextWindow,
  CursorDefaults,
  GeminiDefaults,
  CopilotDefaults,
  DefaultModel,
  DefaultTool,
  LeadRecheck,
  MediaRetention,
  AgentMemoryShare,
  FewerWorkersForMemory,
  SlowHeavyWriters,
  DiskFloor,
  DockerImageCache,
  SharedPackageCaches,
  LocalNodeModules,
  DefaultChoice,
  OpenCodeInImage,
  ResumeAfterLimit,
  ContinueAfterRestart,
  CompactIdleChats,
  LeadSleep,
  leadSleepFallback,
} from "./NewAgentDefaults";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { Customizations } from "./Customizations";
import { isCustomized, useCustomizationQuery } from "../lib/customization";
import { Code, Notice, Panel } from "./ui/card";
import { projectSection } from "./ProjectSettings";
import { SkillsPanel } from "./SkillsPanel";
import { ConnectorsTab } from "./ConnectorsTab";
import { SecretsTab } from "./SecretsTab";
import { DiagnosticsPanel } from "./DiagnosticsPanel";
import { IdleReclaim } from "./IdleReclaim";
import { AutoCleanup, RestoreSnapshots } from "./AutoCleanup";
import { AdversarialReviewSetting } from "./AdversarialReview";
import { AutoApproveSetting } from "./AutoApproveSetting";
import { GlobalMemoryPanel } from "./GlobalMemoryPanel";
import { GlobalInstructions } from "./GlobalInstructions";
import { computersGroups } from "./Computers";
import { PlaceSwitcher } from "./Places";
import { JobsView } from "./JobsView";
import { shareGroups } from "./ShareSettings";
import { SettingsPage, openSettingsSection, type SectionIcons } from "./SettingsPage";
import { SettingNote, SettingRow } from "./ui/settings";
import { Input, Label } from "./ui/input";
import { Switch } from "./ui/switch";
import { DoNotDisturbSetting, ChimeVolume, NotificationKinds, NotificationModeChoice } from "./NotificationSettings";
import { CloudKeys, DictationEngine, ReadAloudVoice, SpeechLanguage, SpeechModels } from "./SpeechSettings";
import { defaults as notifyDefaults, usePrefs, useDnd } from "../lib/notifyPrefs";
import { setGroupIdle, useGroupIdle } from "../lib/groupIdle";
import { chosenEditor, setPickedEditor, useEditors, usePickedEditor } from "../lib/editor";
import { setReviewing, useReviewing } from "../lib/reviewAlert";
import { setTopBarDetailed, useTopBarDetailed } from "../lib/topBarLayout";
import { setNavHidden, showAllNav, useHiddenNav, type NavId } from "../lib/hiddenNav";
import { setUiOffice, useUiOffice } from "../lib/uiOffice";
import { pageStackModes, setPageStackMode, usePageStackMode } from "../lib/pageStackMode";
import { useHatchConnected } from "./pages/usePages";
import { VMMigrate } from "./VMMigrate";
import { CHVSize, VMSize } from "./VMSize";
import { hasVMSwap, VMSwap } from "./VMSwap";
import { kvmFixable, MoveToVM, moveToVMKeywords } from "./RunInVM";
import { ExportSettings, ImportSettings } from "./TransferSettings";
import { withoutServerSettings } from "../lib/server";
import { ServerNote, useServer } from "./ServerOff";

export type Status =
  | "ok"
  | "missing"
  | "outdated"
  | "optional"
  | "warn"
  | "updating"
  | "building"
  | "checking";

// usable is done, as far as the wizard goes: a base image whose agent tools
// the daemon is updating in the background, or failed to, is still the one
// agents use, a first image being built is one agents wait for, and a
// warning is a caveat, never a reason to stop.
export const usable = (status: Status) =>
  status === "ok" || status === "updating" || status === "building" || status === "warn";

// background is a step whose work runs on by itself: nothing to do but wait.
const background = (status: Status) =>
  status === "updating" || status === "building";

// A step is one thing to get right, whether the daemon checks it (Incus, the
// base image) or the app does (its own command-line tool, GitHub).
export type Step = {
  id: string;
  title: string;
  description: string;
  status: Status;
  // required: AgentBox can't run agents at all without it, which is what the
  // daemon's SetupStatus.Ready is about, and what the wizard counts.
  required: boolean;
  // optional: the wizard offers to skip it. Not the opposite of required —
  // Ready doesn't need a Claude Code login, since shell-only agents need none,
  // but nothing forces the wizard to stop over it either: it's the daemon's
  // Required flag, not a step-by-step guess, that decides what actually blocks.
  optional: boolean;
  detail?: string;
  body?: ReactNode;
  // settingsBody replaces body on the Settings page, for a step whose body in
  // the wizard carries a setting that has its own place there.
  settingsBody?: ReactNode;
};

// skippable is the wizard's rule for the Next/Skip buttons: everything the
// daemon doesn't require may be skipped. A missing or bad login shows up as a
// warning, same as everywhere else in Settings, rather than stopping the
// wizard — agents that need it fail with a clear error of their own.
const skippable = (check: T.SetupCheck) => !check.required;

// descriptions say what each step is for, in one sentence. The daemon names a
// check and says what's wrong with it; what it is *for* belongs here, with the
// page that shows it.
const descriptions: Record<string, MessageKey> = {
  cli: "settings.setup.desc.cli",
  incus: "settings.setup.desc.incus",
  host: "settings.setup.desc.host",
  image: "settings.setup.desc.image",
  storage: "settings.setup.desc.storage",
  claude: "settings.setup.desc.claude",
  codex: "settings.setup.desc.codex",
  opencode: "settings.setup.desc.opencode",
  cursor: "settings.setup.desc.cursor",
  gemini: "settings.setup.desc.gemini",
  copilot: "settings.setup.desc.copilot",
  github: "settings.setup.desc.github",
  android: "settings.setup.desc.android",
  preview: "settings.setup.desc.preview",
  pool: "settings.setup.desc.pool",
};

// checkTitles name the daemon's checks by id; one the app doesn't know keeps
// the daemon's own title.
const checkTitles: Record<string, MessageKey> = {
  incus: "settings.setup.title.incus",
  host: "settings.setup.title.host",
  image: "settings.setup.title.image",
  storage: "settings.setup.title.storage",
  claude: "settings.setup.title.claude",
  codex: "settings.setup.title.codex",
  opencode: "settings.setup.title.opencode",
  cursor: "settings.setup.title.cursor",
  gemini: "settings.setup.title.gemini",
  copilot: "settings.setup.title.copilot",
  android: "settings.setup.title.android",
  preview: "settings.setup.title.preview",
  pool: "settings.setup.title.pool",
};

// The two groups the tabbed page sorts steps into, once the wizard is behind
// you. Everything else (Agents) is the app's own defaults, not a daemon check.
const environmentIds = new Set([
  "cli",
  // An AgentBox server's one check, in place of Incus and the image.
  "pool",
  "incus",
  "host",
  "image",
  "storage",
  "android",
  "preview",
]);
const accountIds = new Set(["claude", "codex", "opencode", "cursor", "gemini", "copilot", "github"]);

// githubDetail says who the default account's token belongs to, or why it
// can't be used.
function githubDetail(auth?: T.AuthStatus): string | undefined {
  if (!auth?.github) return undefined;
  if (auth.githubError) return auth.githubError;
  return auth.githubUser
    ? t("settings.setup.githubAs", { user: auth.githubUser })
    : t("settings.setup.githubOwn");
}

// useSetupSteps is Setup's steps, each with what it offers to do about
// itself: the wizard's and the Settings page's, and the first run's
// (FirstRun), which shows a few of them in its own order.
export function useSetupSteps() {
  const t = useT();
  const queryClient = useQueryClient();
  const setup = useQuery({
    queryKey: ["setup"],
    queryFn: api.setup,
    refetchInterval: 5_000,
  });
  const cli = useQuery({
    queryKey: ["cli"],
    queryFn: () => window.agentbox.cli.status(),
    refetchInterval: 10_000,
  });
  const info = useQuery({
    queryKey: ["app-info"],
    queryFn: () => window.agentbox.info(),
    staleTime: Infinity,
  });
  const [imageJob, setImageJob] = useState<string | null>(null);
  const [hostSetupRan, setHostSetupRan] = useState(false);
  const auth = useQuery({
    queryKey: ["auth"],
    queryFn: api.auth,
    refetchInterval: 5_000,
  });

  const install = useMutation({
    mutationFn: () => window.agentbox.cli.install(),
    onSuccess: (status) => {
      queryClient.setQueryData(["cli"], status);
      toast(t("settings.setup.cliInstalled"), { description: status.linkPath });
    },
  });
  const build = useMutation({
    mutationFn: api.buildImage,
    onSuccess: (job) => {
      setImageJob(job.id);
      void queryClient.invalidateQueries({ queryKey: ["setup"] });
      void queryClient.invalidateQueries({ queryKey: ["image"] });
      void queryClient.invalidateQueries({ queryKey: ["settings"] });
    },
  });

  const check = (id: string): T.SetupCheck | undefined =>
    setup.data?.checks.find((c) => c.id === id);
  const statusOf = (id: string): Status =>
    (check(id)?.status as Status | undefined) ?? "checking";
  const cliStatus: Status = !cli.data
    ? "checking"
    : cli.data.path
      ? "ok"
      : "missing";
  // sudo doesn't search ~/.local/bin, so the command names the binary by its path.
  const agentbox = cli.data?.path
    ? '"$(command -v agentbox)"'
    : (cli.data?.binary ?? "agentbox");

  // The app's own steps, which the daemon knows nothing about.
  const cliStep: Step = {
    id: "cli",
    title: t("settings.setup.title.cli"),
    status: cliStatus,
    required: true,
    optional: false,
    detail: cli.data?.path
      ? `${cli.data.path} (${cli.data.version ?? t("settings.setup.unknownVersion")})`
      : t("settings.setup.cliNotOnPath"),
    description: t(descriptions.cli),
    body: (
      <div className="grid gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <Button
            variant="primary"
            disabled={install.isPending || cli.data?.bundled === false}
            onClick={() => install.mutate()}
          >
            {install.isPending ? (
              <LoaderCircle className="animate-spin" />
            ) : (
              <SquareTerminal />
            )}
            {t("settings.setup.installCli")}
          </Button>
          <span className="text-xs text-subtle">
            {t("settings.setup.linksAs", {
              path: cli.data?.linkPath ?? "~/.local/bin/agentbox",
            })}
          </span>
        </div>
        {cli.data?.linked && !cli.data.onPath && (
          <Notice tone="warning">
            {t.rich("settings.setup.notOnPathNotice", {
              code: (c) => <Code>{c}</Code>,
            })}
          </Notice>
        )}
        {cli.data?.bundled === false && (
          <Notice tone="info">
            {t.rich("settings.setup.noBinaryNotice", {
              code: (c) => <Code>{c}</Code>,
            })}
          </Notice>
        )}
        {install.error && <Notice>{errorMessage(install.error)}</Notice>}
      </div>
    ),
  };
  const githubStep: Step = {
    id: "github",
    title: t("settings.setup.title.github"),
    status: auth.data?.github ? "ok" : "optional",
    required: false,
    optional: true,
    detail: githubDetail(auth.data),
    description: t(descriptions.github),
    // The watch is asked here, once, on the first run: it is what an agent's
    // GitHub account is for once its pull request is open. On the Settings
    // page it has a place of its own, under Agents.
    body: (
      <div className="grid gap-5">
        <GitHubAccounts accounts={auth.data?.githubAccounts ?? []} />
        <PRWatch />
      </div>
    ),
    settingsBody: <GitHubAccounts accounts={auth.data?.githubAccounts ?? []} />,
  };

  const notificationsStep: Step = {
    id: "notifications",
    title: t("notify.setup.title"),
    status: "optional",
    required: false,
    optional: true,
    description: t("notify.setup.description"),
    body: <NotificationModeChoice />,
  };

  // What each daemon check offers to do about itself.
  const bodies: Record<string, ReactNode> = {
    incus: (
      <HostSetup agentbox={agentbox} onRun={() => setHostSetupRan(true)} />
    ),
    // Incus's own setup sets the mapping up too, whichever form it takes on
    // this machine, so this step only says how to run it again.
    host: (
      <div className="grid gap-2">
        <p className="text-ui text-muted">{t("settings.setup.hostBodyAfterIncus")}</p>
        <CommandBox command={check("host")?.fix ?? `sudo ${agentbox} host setup`} />
      </div>
    ),
    image: (
      <div className="grid gap-3">
        <div>
          <Button
            variant={statusOf("image") === "ok" ? "secondary" : "primary"}
            disabled={
              build.isPending ||
              statusOf("incus") !== "ok" ||
              background(statusOf("image"))
            }
            onClick={() => build.mutate()}
          >
            {build.isPending ? (
              <LoaderCircle className="animate-spin" />
            ) : (
              <RefreshCw />
            )}
            {statusOf("image") === "missing"
              ? t("settings.setup.buildImage")
              : t("settings.setup.rebuildImage")}
          </Button>
        </div>
        {background(statusOf("image")) && (
          <Notice tone="info">
            {statusOf("image") === "building"
              ? t("settings.setup.imageBuildingNote")
              : t("settings.setup.imageRebuildingNote")}
          </Notice>
        )}
        <ImageDownloads image={setup.data?.image} />
        {imageJob && (
          <JobProgress
            jobId={imageJob}
            onDone={() =>
              void queryClient.invalidateQueries({ queryKey: ["setup"] })
            }
          />
        )}
        {/* The work under way on the image: a build, wherever it was started,
            or the daemon updating the agent tools. */}
        {!imageJob && check("image")?.job && (
          <JobProgress
            key={check("image")?.job}
            jobId={check("image")?.job ?? ""}
            onDone={() =>
              void queryClient.invalidateQueries({ queryKey: ["setup"] })
            }
          />
        )}
        {build.error && <Notice>{errorMessage(build.error)}</Notice>}
      </div>
    ),
    claude: (
      <ToolInstall tool="claude">
        <ClaudeAccounts accounts={auth.data?.claudeAccounts ?? []} />
      </ToolInstall>
    ),
    codex: (
      <ToolInstall tool="codex">
      <div className="grid gap-3">
        <ToolAccountList tool="codex" accounts={auth.data?.codexAccounts ?? []} />
        <CodexLogin
          accounts={auth.data?.codexAccounts ?? []}
          onSaved={async () => {
            await Promise.all(
              ["auth", "setup", "settings", "chatRunners"].map((k) =>
                queryClient.invalidateQueries({ queryKey: [k] }),
              ),
            );
          }}
        />
        <ToolKeyForm tool="codex" accounts={auth.data?.codexAccounts ?? []} />
        <p className="text-ui text-muted">
          {t.rich("settings.setup.codexBody", {
            code: (c) => <Code>{c}</Code>,
          })}
        </p>
        <CommandBox command={check("codex")?.fix ?? "agentbox auth codex"} />
      </div>
      </ToolInstall>
    ),
    opencode: (
      <ToolInstall tool="opencode">
      <div className="grid gap-3">
        <ToolAccountList tool="opencode" accounts={auth.data?.openCodeAccounts ?? []} />
        {check("opencode")?.fix !== "agentbox image build --opencode" && (
          <ToolKeyForm tool="opencode" accounts={auth.data?.openCodeAccounts ?? []} />
        )}
        <p className="text-ui text-muted">
          {check("opencode")?.fix === "agentbox image build --opencode" ? (
            t("settings.setup.opencodeNoImage")
          ) : (
            t.rich("settings.setup.opencodeBody", {
              code: (c) => <Code>{c}</Code>,
            })
          )}
        </p>
        <CommandBox
          command={check("opencode")?.fix ?? "agentbox auth opencode"}
        />
      </div>
      </ToolInstall>
    ),
    cursor: (
      <ToolInstall tool="cursor">
        <CursorAccount command={check("cursor")?.fix ?? "agentbox auth cursor"} />
      </ToolInstall>
    ),
    gemini: (
      <ToolInstall tool="gemini">
        <GeminiAccount command={check("gemini")?.fix ?? "agentbox auth gemini"} />
      </ToolInstall>
    ),
    copilot: (
      <ToolInstall tool="copilot">
        <CopilotAccount command={check("copilot")?.fix ?? "agentbox auth copilot --from-gh"} />
      </ToolInstall>
    ),
    android: check("android")?.fix ? (
      <div className="grid gap-2">
        <p className="text-ui text-muted">
          {t.rich("settings.setup.androidBody", {
            code: (c) => <Code>{c}</Code>,
          })}
        </p>
        <CommandBox command={check("android")!.fix!} />
      </div>
    ) : undefined,
  };

  // The steps, in the order the daemon reports its checks, with the app's own
  // two put where they belong: its command-line tool first, because the Incus
  // step is a command you run with it, and GitHub next to the other logins.
  // On an AgentBox server there is no Incus step to run it for, and this
  // computer's command-line tool doesn't reach the server's daemon.
  const server = useServer();
  const steps: Step[] = server ? [] : [cliStep];
  for (const c of setup.data?.checks ?? []) {
    steps.push({
      id: c.id,
      title: checkTitles[c.id] ? t(checkTitles[c.id]) : c.title,
      status: c.status as Status,
      required: c.required,
      optional: skippable(c),
      detail: c.detail,
      description: descriptions[c.id] ? t(descriptions[c.id]) : "",
      body:
        bodies[c.id] ?? (c.fix ? <CommandBox command={c.fix} /> : undefined),
    });
    if (c.id === "opencode") steps.push(githubStep);
  }
  steps.push(notificationsStep);
  return { steps, setup, cli, info, imageJob, hostSetupRan };
}

export function SettingsView({
  onHome,
  linked,
}: {
  onHome?: () => void;
  // linked is the section a link elsewhere in the app opened Settings at
  // (openSettingsSection).
  linked?: string;
}) {
  const { steps, setup, cli, info, imageJob, hostSetupRan } = useSetupSteps();

  // Which page: the wizard while there is setting up left to do, the tabbed
  // page once there isn't. It waits for both answers — the daemon's checks and
  // the app's own command-line tool — and then decides once, so that finishing
  // the last required step doesn't pull the wizard out from under you.
  //
  // A Linux machine that runs agents itself, set up before AgentBox ran in a
  // VM on Linux, gets the tabbed page whatever is left: its way on is Setup's
  // Move to a VM, not the host setup the wizard would walk it through.
  const [page, setPage] = useState<"wizard" | "tabs" | null>(null);
  const hostSetup = useQuery({
    queryKey: ["host-setup"],
    queryFn: () => window.agentbox.hostSetup.status(),
  });
  const loaded =
    setup.data !== undefined &&
    cli.data !== undefined &&
    (hostSetup.data !== undefined || hostSetup.isError);
  const settled =
    loaded &&
    (hostSetup.data?.linux?.mode === "host" ||
      steps.every((s) => s.optional || usable(s.status)));
  // A link from elsewhere in the app to another section (the composer's Log in
  // opens Accounts) opens past the wizard. A link to Setup is the wizard's
  // while there's setting up to do: it opens at the next step either way.
  const asked = linked !== undefined && linked !== "setup";
  useEffect(() => {
    if (page === null && loaded) setPage(settled || asked ? "tabs" : "wizard");
  }, [page, loaded, settled, asked]);

  if (page === null) {
    return (
      <div className="flex h-full items-center justify-center text-sm text-subtle">
        {setup.error ? (
          <Notice>{errorMessage(setup.error)}</Notice>
        ) : (
          <LoaderCircle className="size-5 animate-spin" />
        )}
      </div>
    );
  }
  if (page === "wizard") {
    return (
      <SetupWizard
        steps={steps}
        error={setup.error ? errorMessage(setup.error) : undefined}
        onSettings={() => setPage("tabs")}
        onHome={onHome}
      />
    );
  }
  return (
    <InstalledSettings
      steps={steps}
      error={setup.error ? errorMessage(setup.error) : undefined}
      info={info.data}
      imageJob={imageJob}
      hostSetupRan={hostSetupRan}
      agentbox={cli.data?.path ? "agentbox" : (cli.data?.binary ?? "agentbox")}
      onWizard={() => setPage("wizard")}
    />
  );
}

// SetupWizard walks through the steps one at a time, so a new machine is a
// sequence rather than a wall. A required step that isn't done yet stops it:
// nothing after it would work, and the rail says how much is left.
function SetupWizard({
  steps,
  error,
  onSettings,
  onHome,
}: {
  steps: Step[];
  error?: string;
  onSettings: () => void;
  onHome?: () => void;
}) {
  const t = useT();
  const blocked = steps.findIndex((s) => !s.optional && !usable(s.status));
  const ready = blocked === -1;
  // The last screen is the wizard's own: everything required is done.
  const last = steps.length;
  const limit = ready ? last : blocked;
  const [index, setIndex] = useState(() => limit);
  // Nothing is reachable past the first required step still to do, wherever
  // you were when it stopped being done.
  const at = Math.min(index, limit);
  const step = at === last ? undefined : steps[at];
  const stuck = step !== undefined && !step.optional && !usable(step.status);
  const doneCount = steps.filter((s) => usable(s.status)).length;

  return (
    <div className="h-full overflow-y-auto">
      <div className="mx-auto max-w-4xl px-4 py-6 md:px-8 md:py-9">
        <div className="flex flex-wrap items-end gap-4">
          <div>
            <h1 className="text-display font-semibold tracking-tight text-title">
              {t("settings.setup.heading")}
            </h1>
            <p className="mt-1 text-sm text-muted">
              {t("settings.setup.intro")}
            </p>
          </div>
          <Button
            variant="ghost"
            size="sm"
            className="ml-auto"
            onClick={onSettings}
          >
            <ListChecks />
            {t("settings.setup.showSettings")}
          </Button>
        </div>
        {error && <Notice className="mt-4">{error}</Notice>}
        <div className="mt-6 empty:hidden">
          <DoctorPanel compact />
        </div>

        <div className="mt-6 grid gap-5 md:grid-cols-[13rem_minmax(0,1fr)]">
          <nav
            aria-label={t("settings.setup.steps")}
            className="md:sticky md:top-0 md:self-start"
          >
            <p className="px-2 pb-2 text-caption text-faint">
              {t("settings.setup.progress", { done: doneCount, total: steps.length })}
            </p>
            <ol className="grid gap-0.5">
              {steps.map((s, i) => (
                <RailItem
                  key={s.id}
                  step={s}
                  active={i === at}
                  reachable={i <= limit}
                  onClick={() => setIndex(i)}
                />
              ))}
              <RailItem
                step={{
                  id: "done",
                  title: t("settings.setup.allSet"),
                  description: "",
                  status: ready ? "ok" : "optional",
                  required: false,
                  optional: true,
                }}
                active={at === last}
                reachable={last <= limit}
                onClick={() => setIndex(last)}
              />
            </ol>
          </nav>

          <div className="grid gap-4">
            <Panel
              className="p-5"
              data-wizard-step={step?.id ?? "done"}
              data-status={step?.status ?? (ready ? "ok" : "optional")}
            >
              {step ? (
                <>
                  <div className="flex items-center gap-2">
                    <span className="text-caption tabular-nums text-faint">
                      {t("settings.setup.stepOf", { n: at + 1, total: steps.length })}
                    </span>
                    <StepBadge step={step} />
                    <span className="ml-auto">
                      <StepIcon status={step.status} />
                    </span>
                  </div>
                  <h2 className="mt-2 text-heading font-semibold text-title">
                    {step.title}
                  </h2>
                  <p className="mt-1 text-sm text-muted">{step.description}</p>
                  {step.detail && (
                    <p
                      className={cn(
                        "mt-2 break-words text-xs",
                        step.status === "ok"
                          ? "text-emerald-300/80"
                          : "text-subtle",
                      )}
                    >
                      {step.detail}
                    </p>
                  )}
                  {step.body && <div className="mt-4">{step.body}</div>}
                </>
              ) : (
                <Finished
                  ready={ready}
                  onHome={onHome}
                  onSettings={onSettings}
                />
              )}
            </Panel>

            <div className="flex flex-wrap items-center gap-2">
              <Button
                variant="secondary"
                disabled={at === 0}
                onClick={() => setIndex(at - 1)}
              >
                <ArrowLeft />
                {t("common.back")}
              </Button>
              {step?.optional && (
                <Button variant="ghost" onClick={() => setIndex(at + 1)}>
                  {t("settings.setup.skip")}
                </Button>
              )}
              {at < last && (
                <Button
                  variant="primary"
                  className="ml-auto"
                  disabled={stuck}
                  onClick={() => setIndex(at + 1)}
                >
                  {t("common.next")}
                  <ArrowRight />
                </Button>
              )}
              {stuck && (
                <span className="w-full text-xs text-subtle">
                  {t("settings.setup.stuck")}
                </span>
              )}
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}

function RailItem({
  step,
  active,
  reachable,
  onClick,
}: {
  step: Step;
  active: boolean;
  reachable: boolean;
  onClick: () => void;
}) {
  return (
    <li>
      <button
        type="button"
        disabled={!reachable}
        onClick={onClick}
        data-rail-step={step.id}
        data-status={step.status}
        aria-current={active ? "step" : undefined}
        className={cn(
          "flex w-full items-center gap-2.5 rounded-lg px-2 py-1.5 text-left text-ui transition",
          active
            ? "bg-surface-raised text-primary"
            : "text-muted hover:bg-surface hover:text-secondary",
          !reachable && "opacity-40 hover:bg-transparent hover:text-muted",
        )}
      >
        <StepIcon status={step.status} small />
        <span className="min-w-0 truncate">{step.title}</span>
      </button>
    </li>
  );
}

export function StepIcon({ status, small }: { status: Status; small?: boolean }) {
  const size = small ? "size-4" : "size-5";
  if (status === "checking")
    return <LoaderCircle className={cn(size, "animate-spin text-subtle")} />;
  if (status === "ok")
    return <CircleCheck className={cn(size, "text-emerald-400")} />;
  if (background(status))
    return <LoaderCircle className={cn(size, "animate-spin text-sky-400")} />;
  if (status === "optional")
    return <CircleDashed className={cn(size, "text-subtle")} />;
  return <TriangleAlert className={cn(size, "text-amber-300")} />;
}

function Finished({
  ready,
  onHome,
  onSettings,
}: {
  ready: boolean;
  onHome?: () => void;
  onSettings: () => void;
}) {
  const t = useT();
  return (
    <div className="grid justify-items-center gap-3 py-6 text-center">
      <span className="flex size-12 items-center justify-center rounded-2xl border border-line-strong bg-overlay">
        <PartyPopper
          className={cn("size-5", ready ? "text-emerald-400" : "text-subtle")}
        />
      </span>
      <h2 className="text-heading font-semibold text-title">
        {ready ? t("settings.setup.complete") : t("settings.setup.almost")}
      </h2>
      <p className="max-w-md text-sm leading-relaxed text-muted">
        {ready
          ? t("settings.setup.completeBody")
          : t("settings.setup.almostBody")}
      </p>
      <div className="mt-1 flex flex-wrap justify-center gap-2">
        {onHome && (
          <Button variant="primary" disabled={!ready} onClick={onHome}>
            {t("settings.setup.goHome")}
            <ArrowRight />
          </Button>
        )}
        <Button variant="secondary" onClick={onSettings}>
          <ListChecks />
          {t("settings.setup.showSettings")}
        </Button>
      </div>
    </div>
  );
}

// InstalledSettings is the page once setup is done: every setting, in the
// sections SettingsPage draws with a sidebar and a search. This is where each
// setting's place is decided, and the words a search finds it by.
//
// The installation's sections go from what you change most to what you set
// once, under three headings: the app itself (how it looks, what notifies
// you, the phone), AI and agents (the logins, the models, what agents do and
// what they can use), and this computer (what agents may take of it, what it
// needs). Each project's settings follow them, as
// a section per project. The few settings a new user changes are marked
// essential: Settings opens on them, and keeps the sections under Advanced.
function InstalledSettings({
  steps,
  error,
  info,
  imageJob,
  hostSetupRan,
  agentbox,
  onWizard,
}: {
  steps: Step[];
  error?: string;
  info?: { version: string; electron: string; socket: string };
  imageJob: string | null;
  // hostSetupRan keeps the Incus step open once host setup has gone green, so
  // its log stays readable.
  hostSetupRan: boolean;
  // The agentbox to name in a command run without sudo.
  agentbox: string;
  onWizard: () => void;
}) {
  const t = useT();
  const settings = useQuery({ queryKey: ["settings"], queryFn: api.settings });
  const theme = useQuery({ queryKey: ["theme"], queryFn: api.theme });
  const customization = useCustomizationQuery();
  const update = useQuery({ queryKey: ["update"], queryFn: api.update, staleTime: Infinity });
  const setup = useQuery({ queryKey: ["setup"], queryFn: api.setup });
  const projects = useQuery({ queryKey: ["projects"], queryFn: api.projects });
  const agents = useQuery({ queryKey: ["agents"], queryFn: api.agents });
  const topBarDetailed = useTopBarDetailed();
  const hiddenNav = useHiddenNav();
  const uiOffice = useUiOffice();
  const reviewing = useReviewing();
  const groupIdle = useGroupIdle();
  const pickedEditor = usePickedEditor();
  const pageStack = usePageStackMode();
  const hatchConnected = useHatchConnected();
  const server = useServer();
  // On a Mac, the VM everything runs in, whose size can be changed here.
  const hostSetup = useQuery({
    queryKey: ["host-setup"],
    queryFn: () => window.agentbox.hostSetup.status(),
    refetchInterval: 2_000,
  });
  const vm = hostSetup.data?.vm;
  // On a Linux machine that runs AgentBox itself: what there is to move into
  // AgentBox's VM, and how far a move got.
  const migration = useQuery({
    queryKey: ["vm-migration"],
    queryFn: () => window.agentbox.vmMigrate.status(),
    refetchInterval: 15_000,
  });
  const offered =
    migration.data &&
    (["available", "started"].includes(migration.data.state) ||
      (migration.data.state === "verified" && (migration.data.oldMachines?.length ?? 0) > 0));
  // Once shown, it stays for as long as the page is open, so the end of a
  // move, and of removing the old machines, can be read.
  const [migrationShown, setMigrationShown] = useState(false);
  useEffect(() => {
    if (offered) setMigrationShown(true);
  }, [offered]);
  const moving = offered || (migrationShown && migration.data?.state !== "none") ? (migration.data ?? null) : null;
  // Phones pair with this machine's own daemon, or with an AgentBox server's
  // through its hub (PhoneSettings): not from a browser, nor with another
  // environment on a hub, whose daemon has its own machine's app.
  const target = useQuery({ queryKey: ["target"], queryFn: () => window.agentbox.target.get(), staleTime: Infinity });
  const local = !("web" in window.agentbox) && target.data?.kind === "local";
  const phones = local || (!("web" in window.agentbox) && !!server);
  // The sections about where agents run: this computer, or the server.
  const machineNav = server ? t("settings.nav.server") : t("settings.nav.machine");
  // On Linux in VM mode, AgentBox's Cloud Hypervisor VM, sized here too.
  const chv = hostSetup.data?.chv?.mode === "vm" ? hostSetup.data.chv : null;
  // On Linux, a machine set up to run agents itself before AgentBox ran in a
  // VM on Linux, which Setup moves into AgentBox's VM (the app's MovePrompt
  // opens it here).
  const linux = hostSetup.data?.linux;
  const hostMode = linux?.mode === "host";
  const s = settings.data;
  // changed is undefined until settings arrive, so nothing is marked on a
  // guess.
  const changed = (test: (s: T.Settings) => boolean) => (s ? test(s) : undefined);

  const stepEntry = (step: Step, alwaysShow = false, essential = false) => ({
    id: step.id,
    label: step.title,
    description: step.description,
    keywords: step.detail ?? "",
    essential,
    render: () => (
      <ChecklistStep step={step} alwaysShow={alwaysShow} />
    ),
  });
  const needsLook = (list: Step[]) =>
    list.filter((step) => ["missing", "outdated", "warn"].includes(step.status)).length;
  const machineSteps = steps.filter((step) => environmentIds.has(step.id));
  const accountSteps = steps.filter((step) => accountIds.has(step.id));
  const aiSteps = accountSteps.filter((step) => step.id !== "github");
  // Setup's checklist: what agents can't run without, in the order it has to
  // be done, and the Claude Code login they run on.
  const checklist = [
    ...machineSteps.filter((step) => step.required),
    ...accountSteps
      .filter((step) => step.id === "claude")
      .map((step) => ({
        ...step,
        body: (
          <Button variant="primary" onClick={() => openSettingsSection("accounts")}>
            <LogIn />
            {t("settings.checklist.openAccounts")}
          </Button>
        ),
      })),
  ];
  const githubSteps = accountSteps.filter((step) => step.id === "github");

  const traySettings = useTraySettings();
  const notifyPrefs = usePrefs();
  const dnd = useDnd();
  const notifyChanged =
    JSON.stringify(notifyPrefs.kinds) !== JSON.stringify(notifyDefaults().kinds);

  const sections: SettingSection[] = [
    {
      id: "general",
      title: t("settings.section.general.title"),
      description: t("settings.section.general.description"),
      scope: "installation",
      groups: [
        {
          id: "appearance",
          title: t("settings.group.appearance.title"),
          entries: [
            {
              id: "appearance",
              description: t("settings.appearance.description"),
              essential: true,
              label: t("settings.entry.appearance.label"),
              keywords: t("settings.entry.appearance.keywords"),
              modified: theme.data ? theme.data.appearance !== "follow" : undefined,
              render: () => <Appearance />,
            },
            {
              id: "customization",
              description: t("settings.customization.description"),
              essential: true,
              label: t("settings.entry.customization.label"),
              keywords: t("settings.entry.customization.keywords"),
              modified: customization.data ? isCustomized(customization.data.customization) : undefined,
              render: () => <Customizations />,
            },
            {
              id: "language",
              description: t("common.languageDescription"),
              essential: true,
              label: t("common.language"),
              keywords: t("settings.languageKeywords"),
              modified: changed((s) => s.language !== T.DefaultLanguage),
              render: () => <LanguageSetting />,
            },
            {
              id: "group-idle",
              description: t("settings.groupIdle.description"),
              label: t("settings.entry.group-idle.label"),
              keywords: t("settings.entry.group-idle.keywords"),
              modified: groupIdle,
              render: () => <GroupIdleSetting />,
            },
            {
              id: "office",
              label: t("settings.entry.office.label"),
              keywords: t("settings.entry.office.keywords"),
              modified: uiOffice,
              render: () => <OfficeSetting />,
            },
            // Which computer this window manages: the sidebar's switcher too,
            // and every computer is in Settings → Places.
            {
              id: "environment",
              description: t("settings.environment.description"),
              label: t("settings.entry.environment.label"),
              keywords: t("settings.entry.environment.keywords"),
              render: () => <EnvironmentSetting />,
            },
            // The desktop app's only: a browser has no tray.
            ...(traySettings.data
              ? [
                  {
                    id: "tray",
                    description: t("settings.tray.description"),
                    label: t("settings.entry.tray.label"),
                    keywords: t("settings.entry.tray.keywords"),
                    modified: traySettings.data.keepRunning,
                    render: () => <TraySetting />,
                  },
                ]
              : []),
          ],
        },
        {
          id: "working",
          title: t("settings.group.working.title"),
          entries: [
            {
              id: "editor",
              description: t("settings.editor.description"),
              label: t("settings.entry.editor.label"),
              keywords: t("settings.entry.editor.keywords"),
              modified: pickedEditor !== "",
              render: () => <EditorSetting />,
            },
            {
              id: "reviewing",
              description: t("settings.reviewing.description"),
              label: t("settings.entry.reviewing.label"),
              keywords: t("settings.entry.reviewing.keywords"),
              modified: !reviewing,
              render: () => <ReviewingSetting />,
            },
            {
              id: "hidden-nav",
              label: t("settings.entry.hidden-nav.label"),
              keywords: t("settings.entry.hidden-nav.keywords"),
              modified: hiddenNav.length > 0,
              render: () => <HiddenNavSetting />,
            },
            {
              id: "topbar-detailed",
              description: t("settings.topbarDetailed.description"),
              label: t("settings.entry.topbar-detailed.label"),
              keywords: t("settings.entry.topbar-detailed.keywords"),
              modified: topBarDetailed,
              render: () => <TopBarDetailedSetting />,
            },
            ...(hatchConnected
              ? [
                  {
                    id: "pages-stack",
                    description: t("settings.pagesStack.description"),
                    label: t("settings.entry.pages-stack.label"),
                    keywords: t("settings.entry.pages-stack.keywords"),
                    modified: pageStack !== "new",
                    render: () => <PagesStackSetting />,
                  },
                ]
              : []),
          ],
        },
        {
          id: "commits",
          title: t("settings.group.commits.title"),
          entries: [
            {
              id: "credit-ai-tool",
              description: t("settings.creditAITool.description"),
              label: t("settings.entry.credit-ai-tool.label"),
              keywords: t("settings.entry.credit-ai-tool.keywords"),
              modified: changed((s) => s.creditAITool),
              render: () => <CreditAIToolSetting />,
            },
            {
              id: "built-with-badge",
              description: t("settings.builtWithBadge.description"),
              label: t("settings.entry.built-with-badge.label"),
              keywords: t("settings.entry.built-with-badge.keywords"),
              modified: changed((s) => s.builtWithBadge),
              render: () => <BuiltWithBadgeSetting />,
            },
          ],
        },
        {
          id: "updates",
          title: t("settings.group.updates.title"),
          entries: [
            {
              id: "update-channel",
              description: t("settings.channel.description"),
              label: t("settings.entry.update-channel.label"),
              keywords: t("settings.entry.update-channel.keywords"),
              modified: update.data ? update.data.channel !== (update.data.nightly ? "nightly" : "stable") : undefined,
              render: () => <UpdateChannel />,
            },
            ...(info
              ? [
                  {
                    id: "whats-new",
                    description: t("settings.whatsNew.description"),
                    label: t("settings.entry.whats-new.label"),
                    keywords: t("settings.entry.whats-new.keywords"),
                    render: () => <WhatsNewRow version={info.version} />,
                  },
                ]
              : []),
            {
              id: "report-problem",
              description: t("settings.reportProblem.description"),
              label: t("settings.entry.report-problem.label"),
              keywords: t("settings.entry.report-problem.keywords"),
              render: () => <ReportProblemRow />,
            },
            {
              id: "update-check",
              description: t("settings.updateCheck.description"),
              label: t("settings.entry.update-check.label"),
              keywords: t("settings.entry.update-check.keywords"),
              modified: changed((s) => !s.updateCheck),
              render: () => <UpdateCheck />,
            },
          ],
        },
        {
          id: "privacy",
          title: t("settings.group.privacy.title"),
          entries: [
            {
              id: "usage-stats",
              description: t("settings.usageStats.description"),
              label: t("settings.entry.usage-stats.label"),
              keywords: t("settings.entry.usage-stats.keywords"),
              modified: changed((s) => !s.usageStats),
              render: () => <UsageStats />,
            },
            {
              id: "error-reports",
              description: t("settings.errorReports.description"),
              label: t("settings.entry.error-reports.label"),
              keywords: t("settings.entry.error-reports.keywords"),
              modified: changed((s) => !s.errorReports),
              render: () => <ErrorReportsSetting />,
            },
          ],
        },
      ],
      footer: info && (
        <p className="text-center font-mono text-caption text-faint">
          AgentBox {isNightly(info.version) ? `Nightly ${info.version}` : info.version} · Electron {info.electron} · {info.socket}
        </p>
      ),
    },
    {
      id: "notifications",
      title: t("settings.section.notifications.title"),
      description: t("settings.section.notifications.description"),
      scope: "installation",
      groups: [
        {
          id: "notifications",
          title: t("settings.group.notifications.title"),
          entries: [
            {
              id: "notify-dnd",
              description: t("notify.dnd.description"),
              label: t("notify.dnd.title"),
              keywords: t("notify.dnd.keywords"),
              modified: dnd.on,
              render: () => <DoNotDisturbSetting />,
            },
            {
              id: "notify-kinds",
              essential: true,
              label: t("settings.entry.notify-kinds.label"),
              keywords: t("settings.entry.notify-kinds.keywords"),
              modified: notifyChanged,
              render: () => <NotificationKinds />,
            },
            {
              id: "notify-volume",
              description: t("notify.volume.description"),
              label: t("settings.reviewSound.volume"),
              keywords: t("settings.entry.review-sound.keywords"),
              render: () => <ChimeVolume />,
            },
          ],
        },
      ],
    },
    {
      id: "speech",
      title: t("settings.section.speech.title"),
      description: t("settings.section.speech.description"),
      scope: "installation",
      groups: [
        {
          id: "dictation",
          title: t("settings.group.dictation.title"),
          entries: [
            {
              id: "speech-engine",
              label: t("speech.engine.label"),
              keywords: t("settings.entry.speech.keywords"),
              render: () => <DictationEngine />,
            },
            {
              id: "speech-models",
              label: t("speech.models.transcription"),
              keywords: t("settings.entry.speech.keywords"),
              render: () => <SpeechModels kind="transcription" />,
            },
            {
              id: "speech-language",
              label: t("speech.language.label"),
              keywords: t("settings.entry.speech.keywords"),
              render: () => <SpeechLanguage />,
            },
            {
              id: "speech-keys",
              label: t("speech.keys.title"),
              keywords: t("settings.entry.speech-keys.keywords"),
              render: () => <CloudKeys />,
            },
          ],
        },
        {
          id: "read-aloud",
          title: t("settings.group.readAloud.title"),
          entries: [
            {
              id: "speech-voice",
              label: t("speech.voice.label"),
              keywords: t("settings.entry.read-aloud.keywords"),
              render: () => <ReadAloudVoice />,
            },
            {
              id: "speech-voices",
              label: t("speech.models.voices"),
              keywords: t("settings.entry.read-aloud.keywords"),
              render: () => <SpeechModels kind="voice" />,
            },
          ],
        },
      ],
    },
    {
      id: "computers",
      title: t("settings.section.computers.title"),
      description: t("settings.section.computers.description"),
      scope: "installation" as const,
      groups: computersGroups(local, !local && phones),
    },
    ...(local
      ? [
          {
            id: "agentboxes",
            title: t("settings.section.agentboxes.title"),
            description: t("settings.section.agentboxes.description"),
            scope: "installation" as const,
            groups: shareGroups(),
          },
        ]
      : []),
    {
      id: "experimental",
      title: t("settings.section.experimental.title"),
      description: t("settings.section.experimental.description"),
      scope: "installation",
      groups: [
        {
          id: "experimental-ui",
          title: t("settings.group.experimental-ui.title"),
          entries: [
            {
              id: "cockpit-mode",
              description: t("settings.cockpitMode.description"),
              label: t("settings.entry.cockpit-mode.label"),
              keywords: t("settings.entry.cockpit-mode.keywords"),
              modified: changed((s) => s.cockpitMode),
              render: () => <CockpitModeSetting />,
            },
            {
              id: "quiet-lead",
              description: t("settings.quietLead.description"),
              label: t("settings.entry.quiet-lead.label"),
              keywords: t("settings.entry.quiet-lead.keywords"),
              modified: changed((s) => s.quietLead),
              render: () => <QuietLeadSetting />,
            },
            {
              id: "chat-read-marker",
              description: t("settings.chatReadMarker.description"),
              label: t("settings.entry.chat-read-marker.label"),
              keywords: t("settings.entry.chat-read-marker.keywords"),
              modified: changed((s) => s.chatReadMarker),
              render: () => <ChatReadMarkerSetting />,
            },
          ],
        },
        {
          id: "experimental-permissions",
          title: t("settings.group.experimental-permissions.title"),
          entries: [
            {
              id: "auto-approve-bypass",
              description: t("settings.autoApprove.description"),
              label: t("settings.entry.auto-approve-bypass.label"),
              keywords: t("settings.entry.auto-approve-bypass.keywords"),
              modified: changed((s) => s.autoApproveBypass || !s.autoApproveAgents || s.autoApproveLeads || s.autoApproveExcluded.length > 0),
              render: () => <AutoApproveSetting />,
            },
          ],
        },
        {
          id: "experimental-review",
          title: t("settings.group.experimental-review.title"),
          entries: [
            {
              id: "adversarial-review",
              description: t("settings.adversarialReview.description"),
              label: t("settings.entry.adversarial-review.label"),
              keywords: t("settings.entry.adversarial-review.keywords"),
              modified: changed((s) => s.adversarialReview),
              render: () => <AdversarialReviewSetting />,
            },
          ],
        },
        {
          id: "experimental-tests",
          title: t("settings.group.experimental-tests.title"),
          entries: [
            {
              id: "block-full-suite",
              description: t("settings.blockFullSuite.description"),
              label: t("settings.entry.block-full-suite.label"),
              keywords: t("settings.entry.block-full-suite.keywords"),
              modified: changed((s) => s.blockFullSuite),
              render: () => <BlockFullSuite />,
            },
          ],
        },
        {
          id: "experimental-memory",
          title: t("settings.group.experimental-memory.title"),
          entries: [
            {
              id: "idle-reclaim",
              description: t("settings.idleReclaim.description"),
              label: t("settings.idleReclaim.label"),
              keywords: t("settings.entry.idle-reclaim.keywords"),
              modified: changed((s) => !s.idleReclaim), // on by default
              render: () => <IdleReclaim />,
            },
          ],
        },
      ],
    },
    {
      id: "accounts",
      title: t("settings.section.accounts.title"),
      description: t("settings.section.accounts.description"),
      scope: "installation",
      nav: t("settings.nav.ai"),
      attention: needsLook(accountSteps),
      groups: [
        {
          id: "ai",
          title: t("settings.group.ai.title"),
          cards: true,
          // Every tool's accounts are managed here even once they're done:
          // accounts to add, rename or remove, a key to change.
          // Every AI tool and GitHub are essential: agents run on nothing else.
          entries: aiSteps.map((step) => stepEntry(step, ["claude", "codex", "opencode", "cursor", "gemini", "copilot"].includes(step.id), true)),
        },
        {
          id: "github",
          title: t("settings.group.github.title"),
          cards: true,
          entries: githubSteps.map((step) => stepEntry({ ...step, body: step.settingsBody ?? step.body }, true, true)),
        },
        {
          id: "gitlab",
          title: t("settings.group.gitlab.title"),
          entries: [
            {
              id: "gitlab",
              description: t("settings.gitlab.description"),
              label: t("settings.entry.gitlab.label"),
              keywords: t("settings.entry.gitlab.keywords"),
              modified: changed((s) => s.forgeGitLab),
              render: () => <GitLabSettings />,
            },
          ],
        },
      ],
    },
    {
      // Profiles: named sets of accounts across every tool and of places, and
      // which one each project uses — the one place that sets what a project
      // may use (AccountProfiles).
      id: "profiles",
      title: t("settings.section.profiles.title"),
      description: t("settings.section.profiles.description"),
      scope: "installation",
      nav: t("settings.nav.ai"),
      groups: [
        {
          id: "profiles",
          title: t("accounts.profiles.label"),
          entries: [
            {
              id: "account-profiles",
              essential: true,
              label: t("accounts.profiles.label"),
              description: t("settings.section.profiles.description"),
              keywords: t("accounts.profiles.keywords"),
              render: () => <AccountProfiles />,
            },
          ],
        },
        {
          id: "project-profiles",
          title: t("accounts.profiles.projectsLabel"),
          description: t("accounts.profiles.projectsDescription"),
          entries: [
            {
              id: "project-accounts",
              label: t("accounts.profiles.projectsLabel"),
              description: t("accounts.profiles.projectsDescription"),
              keywords: t("accounts.profiles.projectsKeywords"),
              render: () => <ProjectProfiles />,
            },
          ],
        },
      ],
    },
    {
      id: "models",
      title: t("settings.section.models.title"),
      description: t("settings.section.models.description"),
      scope: "installation",
      nav: t("settings.nav.ai"),
      groups: [
        {
          id: "new-agents",
          title: t("settings.group.new-agents.title"),
          description: t("settings.group.new-agents.description"),
          entries: [
            {
              id: "default-tool",
              description: t("defaults.tool.description"),
              label: t("defaults.tool.label"),
              keywords: t("defaults.tool.keywords"),
              modified: changed((s) => s.lastAgentPick.ai !== "" && s.lastAgentPick.ai !== "claude"),
              render: () => <DefaultTool />,
            },
            {
              id: "agent-model",
              description: t("defaults.newAgent.agents.about"),
              essential: true,
              label: t("settings.entry.agent-model.label"),
              keywords: t("settings.entry.agent-model.keywords"),
              modified: changed((s) => s.defaultClaudeModel !== ""),
              render: () => <DefaultModel role="agents" />,
            },
            {
              id: "agent-window",
              description: t("defaults.newAgent.agents.windowAbout"),
              label: t("settings.entry.agent-window.label"),
              keywords: t("settings.entry.agent-window.keywords"),
              modified: changed((s) => s.defaultAgentContextWindow !== ""),
              render: () => <DefaultContextWindow role="agents" />,
            },
            {
              id: "agent-effort",
              description: t("defaults.newAgent.effortDescription"),
              label: t("settings.entry.agent-effort.label"),
              keywords: t("settings.entry.agent-effort.keywords"),
              modified: changed((s) => s.defaultClaudeEffort !== ""),
              render: () => <DefaultChoice setting="agentEffort" />,
            },
            {
              id: "cursor-model",
              description: t("defaults.cursor.modelDescription"),
              label: t("settings.entry.cursor-model.label"),
              keywords: t("settings.entry.cursor-model.keywords"),
              modified: changed((s) => s.defaultCursorModel !== ""),
              render: () => <CursorDefaults part="model" />,
            },
            {
              id: "cursor-effort",
              description: t("defaults.cursor.effortDescription"),
              label: t("settings.entry.cursor-effort.label"),
              keywords: t("settings.entry.cursor-effort.keywords"),
              modified: changed((s) => s.defaultCursorEffort !== ""),
              render: () => <CursorDefaults part="effort" />,
            },
            {
              id: "gemini-model",
              description: t("defaults.gemini.modelDescription"),
              label: t("settings.entry.gemini-model.label"),
              keywords: t("settings.entry.gemini-model.keywords"),
              modified: changed((s) => s.defaultGeminiModel !== ""),
              render: () => <GeminiDefaults />,
            },
            {
              id: "copilot-model",
              description: t("defaults.copilot.modelDescription"),
              label: t("settings.entry.copilot-model.label"),
              keywords: t("settings.entry.copilot-model.keywords"),
              modified: changed((s) => s.defaultCopilotModel !== ""),
              render: () => <CopilotDefaults />,
            },
            {
              id: "enforce",
              description: `${t("settings.enforce.descriptionOff")} ${t("settings.enforce.descriptionOn")}`,
              label: t("settings.entry.enforce.label"),
              keywords: t("settings.entry.enforce.keywords"),
              modified: changed((s) => s.enforceAgentDefaults),
              render: () => <EnforceAgentDefaults />,
            },
          ],
        },
        {
          id: "lead",
          title: t("settings.group.lead.title"),
          description: t("settings.group.lead.description"),
          entries: [
            {
              id: "lead-model",
              description: t("defaults.newAgent.lead.about"),
              label: t("settings.entry.lead-model.label"),
              keywords: t("settings.entry.lead-model.keywords"),
              modified: changed((s) => s.defaultLeadModel !== ""),
              render: () => <DefaultModel role="lead" />,
            },
            {
              id: "lead-window",
              description: t("defaults.newAgent.lead.windowAbout"),
              label: t("settings.entry.lead-window.label"),
              keywords: t("settings.entry.lead-window.keywords"),
              modified: changed((s) => s.defaultLeadContextWindow !== ""),
              render: () => <DefaultContextWindow role="lead" />,
            },
            {
              id: "lead-effort",
              description: t("defaults.newAgent.lead.effortDescription"),
              label: t("settings.entry.lead-effort.label"),
              keywords: t("settings.entry.lead-effort.keywords"),
              modified: changed((s) => s.defaultLeadEffort !== ""),
              render: () => <DefaultChoice setting="leadEffort" />,
            },
            {
              id: "lead-mode",
              description: t("defaults.newAgent.lead.modeDescription"),
              label: t("settings.entry.lead-mode.label"),
              keywords: t("settings.entry.lead-mode.keywords"),
              modified: changed((s) => s.defaultLeadMode !== ""),
              render: () => <DefaultChoice setting="leadMode" />,
            },
          ],
        },
        {
          id: "claude-models",
          title: t("settings.group.claude-models.title"),
          description: t("settings.group.claude-models.description"),
          entries: [
            {
              id: "claude-model-list",
              description: t("settings.claudeModels.description"),
              label: t("settings.entry.claude-model-list.label"),
              keywords: t("settings.entry.claude-model-list.keywords"),
              modified: changed((s) => s.claudeModels?.some((m) => m.hidden) ?? false),
              render: () => <ClaudeModelList />,
            },
            {
              id: "add-claude-model",
              description: t("settings.claudeModels.addDescription"),
              label: t("settings.entry.add-claude-model.label"),
              keywords: t("settings.entry.add-claude-model.keywords"),
              render: () => <AddClaudeModel />,
            },
          ],
        },
        {
          id: "tool-versions",
          title: t("settings.group.tool-versions.title"),
          entries: [
            {
              id: "claude-code-update",
              description: t("settings.claudeCodeUpdate.description"),
              label: t("settings.entry.claude-code-update.label"),
              keywords: t("settings.entry.claude-code-update.keywords"),
              modified: changed((s) => s.claudeCodeUpdate.on),
              render: () => <ToolAutoUpdate tool="claude" />,
            },
            {
              id: "codex-update",
              description: t("settings.codexUpdate.description"),
              label: t("settings.entry.codex-update.label"),
              keywords: t("settings.entry.codex-update.keywords"),
              modified: changed((s) => s.codexUpdate.on),
              render: () => <ToolAutoUpdate tool="codex" />,
            },
          ],
        },
        {
          id: "chats",
          title: t("settings.group.chats.title"),
          description: t("settings.group.chats.description"),
          entries: [
            {
              id: "compact",
              description: t("defaults.newAgent.compactDescription"),
              label: t("settings.entry.compact.label"),
              keywords: t("settings.entry.compact.keywords"),
              modified: changed((s) => s.claudeCompactWindow !== s.defaultClaudeCompactWindow),
              render: () => <CompactWindow />,
            },
            {
              id: "compact-idle",
              label: t("settings.entry.compactIdle.label"),
              keywords: t("settings.entry.compactIdle.keywords"),
              modified: changed((s) => !s.compactIdleChats),
              render: () => <CompactIdleChats />,
            },
            {
              id: "resume",
              description: t("defaults.newAgent.resumeDescription"),
              label: t("settings.entry.resume.label"),
              keywords: t("settings.entry.resume.keywords"),
              modified: changed((s) => !s.resumeAfterLimit),
              render: () => <ResumeAfterLimit />,
            },
            {
              id: "continue-after-restart",
              description: t("defaults.newAgent.continueDescription"),
              label: t("settings.entry.continueAfterRestart.label"),
              keywords: t("settings.entry.continueAfterRestart.keywords"),
              modified: changed((s) => !s.continueAfterRestart),
              render: () => <ContinueAfterRestart />,
            },
            {
              id: "lead-sleep",
              description: t("defaults.newAgent.sleepDescription"),
              label: t("settings.entry.leadSleep.label"),
              keywords: t("settings.entry.leadSleep.keywords"),
              modified: changed((s) => !s.leadSleep || s.leadSleepMinutes !== leadSleepFallback),
              render: () => <LeadSleep />,
            },
          ],
        },
      ],
      // The lead saves a preference like this with remember, and its brief has
      // it search memory before every create_agent (lead.md.tmpl, "What the
      // user asked of agents").
      footer: (
        <p
          data-lead-preference-tip
          className="flex items-start gap-2 px-1 text-caption leading-relaxed text-subtle"
        >
          <Lightbulb className="mt-0.5 size-3.5 shrink-0 text-brand-300" />
          <span>
            {t("settings.models.tip")}
          </span>
        </p>
      ),
    },
    {
      id: "agents",
      title: t("settings.section.agents.title"),
      description: t("settings.section.agents.description"),
      scope: "installation",
      nav: t("settings.nav.ai"),
      groups: [
        {
          id: "pulls",
          title: t("settings.group.pulls.title"),
          description: t("settings.group.pulls.description"),
          entries: [
            {
              id: "pr-watch",
              description: t("settings.prWatch.description"),
              label: t("settings.entry.pr-watch.label"),
              keywords: t("settings.entry.pr-watch.keywords"),
              modified: changed((s) => !s.prWatch),
              render: () => <PRWatch />,
            },
            {
              id: "merge-when-green",
              description: t("settings.mergeWhenGreen.description"),
              label: t("settings.entry.merge-when-green.label"),
              keywords: t("settings.entry.merge-when-green.keywords"),
              modified: changed((s) => s.mergeWhenGreen),
              render: () => <MergeWhenGreen />,
            },
          ],
        },
        {
          id: "recheck",
          title: t("settings.group.recheck.title"),
          description: t("settings.group.recheck.description"),
          entries: [
            {
              id: "lead-recheck",
              description: t("defaults.newAgent.recheckDescription"),
              label: t("settings.entry.lead-recheck.label"),
              keywords: t("settings.entry.lead-recheck.keywords"),
              modified: changed((s) => s.leadRecheck),
              render: () => <LeadRecheck />,
            },
          ],
        },
        {
          id: "lifecycle",
          title: t("settings.group.lifecycle.title"),
          entries: [
            {
              id: "auto-stop",
              description: t("defaults.newAgent.idleDescription"),
              label: t("settings.entry.auto-stop.label"),
              keywords: t("settings.entry.auto-stop.keywords"),
              modified: changed((s) => s.autoStopIdle),
              render: () => <AutoStopIdle />,
            },
            {
              id: "remove-stopped",
              description: t("defaults.newAgent.removeStoppedDescription", { days: 7 }),
              label: t("settings.entry.remove-stopped.label"),
              keywords: t("settings.entry.remove-stopped.keywords"),
              modified: changed((s) => s.removeStopped || s.removeStoppedDays !== 7),
              render: () => <RemoveStopped />,
            },
            {
              id: "auto-cleanup",
              description: t("settings.autoCleanup.description"),
              label: t("settings.entry.auto-cleanup.label"),
              keywords: t("settings.entry.auto-cleanup.keywords"),
              modified: changed((s) => !s.autoCleanup || s.autoCleanupIdleSeconds !== 3600), // on, an hour, by default
              render: () => <AutoCleanup />,
            },
            {
              id: "restore-snapshots",
              description: t("settings.restoreSnapshots.description"),
              label: t("settings.entry.restore-snapshots.label"),
              keywords: t("settings.entry.restore-snapshots.keywords"),
              modified: changed((s) => s.restoreSnapshotDays !== 30),
              render: () => <RestoreSnapshots />,
            },
          ],
        },
        {
          id: "machines",
          title: t("settings.group.machines.title"),
          entries: [
            {
              id: "agent-gpu",
              description: t("settings.agentGPU.description"),
              label: t("settings.entry.agent-gpu.label"),
              keywords: t("settings.entry.agent-gpu.keywords"),
              modified: changed((s) => s.agentGPU),
              render: () => <AgentGPU />,
            },
          ],
        },
      ],
    },
    {
      id: "skills",
      title: t("settings.section.skills.title"),
      description: t("settings.section.skills.description"),
      scope: "installation",
      nav: t("settings.nav.ai"),
      groups: [
        {
          id: "skills",
          title: t("settings.group.skills.title"),
          cards: true,
          entries: [
            {
              id: "skills",
              description: t("settings.section.skills.description"),
              label: t("settings.section.skills.title"),
              keywords: t("settings.entry.skills.keywords"),
              render: () => <SkillsPanel embedded />,
            },
          ],
        },
      ],
    },
    {
      id: "connectors",
      title: t("settings.section.connectors.title"),
      description: t("settings.section.connectors.description"),
      scope: "installation",
      nav: t("settings.nav.ai"),
      groups: [
        {
          id: "connectors",
          title: t("settings.group.connectors.title"),
          cards: true,
          entries: [
            {
              id: "connectors",
              description: t("settings.section.connectors.description"),
              label: t("settings.section.connectors.title"),
              keywords: t("settings.entry.connectors.keywords"),
              render: () => <ConnectorsTab target="" embedded />,
            },
          ],
        },
      ],
    },
    {
      id: "instructions",
      title: t("settings.section.instructions.title"),
      description: t("settings.section.instructions.description"),
      scope: "installation",
      nav: t("settings.nav.ai"),
      groups: [
        {
          id: "instructions",
          title: t("settings.group.instructions.title"),
          description: t("settings.group.instructions.description"),
          cards: true,
          entries: [
            {
              id: "global-instructions",
              description: t("settings.section.instructions.description"),
              label: t("settings.section.instructions.title"),
              keywords: t("settings.entry.instructions.keywords"),
              render: () => <GlobalInstructions />,
            },
          ],
        },
      ],
    },
    {
      id: "secrets",
      title: t("settings.section.secrets.title"),
      description: t("settings.section.secrets.description"),
      scope: "installation",
      nav: t("settings.nav.ai"),
      groups: [
        {
          id: "secrets",
          title: t("settings.group.secrets.title"),
          cards: true,
          entries: [
            {
              id: "global-secrets",
              description: t("settings.section.secrets.description"),
              label: t("settings.section.secrets.title"),
              keywords: t("settings.entry.secrets.keywords"),
              render: () => <SecretsTab target={globalSecrets} embedded />,
            },
          ],
        },
      ],
    },
    {
      id: "memory",
      title: t("settings.section.memory.title"),
      description: t("settings.section.memory.description"),
      scope: "installation",
      nav: t("settings.nav.ai"),
      groups: [
        {
          id: "memory",
          title: t("settings.group.memory.title"),
          description: t("settings.group.memory.description"),
          cards: true,
          entries: [
            {
              id: "global-memory",
              description: t("settings.section.memory.description"),
              label: t("settings.section.memory.title"),
              keywords: t("settings.entry.memory.keywords"),
              render: () => <GlobalMemoryPanel />,
            },
          ],
        },
      ],
    },
    {
      id: "resources",
      // A server has no VM, and its disks aren't this computer's.
      title: server ? t("settings.section.resources.titleServer") : t("settings.section.resources.title"),
      description: server ? t("settings.section.resources.descriptionServer") : t("settings.section.resources.description"),
      scope: "installation",
      nav: machineNav,
      groups: [
        {
          id: "agent-limits",
          title: t("settings.group.agent-limits.title"),
          entries: [
            {
              id: "agent-queue",
              description: t("settings.agentQueue.description"),
              label: t("settings.entry.agent-queue.label"),
              keywords: t("settings.entry.agent-queue.keywords"),
              modified: changed((s) => s.agentQueue),
              render: () => <AgentQueue />,
            },
            {
              id: "max-running",
              description: t("settings.maxRunning.description"),
              label: t("settings.entry.max-running.label"),
              keywords: t("settings.entry.max-running.keywords"),
              modified: changed((s) => s.maxRunning !== 2),
              render: () => <MaxRunning />,
            },
            {
              id: "agent-memory",
              description: t("defaults.newAgent.agentMemoryDescription"),
              label: t("settings.entry.agent-memory.label"),
              keywords: t("settings.entry.agent-memory.keywords"),
              modified: changed((s) => s.agentMemoryShare !== s.defaultAgentMemoryShare),
              render: () => <AgentMemoryShare />,
            },
            {
              id: "fewer-workers",
              description: t("defaults.newAgent.fewerWorkersDescription"),
              label: t("settings.entry.fewer-workers.label"),
              keywords: t("settings.entry.fewer-workers.keywords"),
              modified: changed((s) => !s.fewerWorkersForMemory),
              render: () => <FewerWorkersForMemory />,
            },
            {
              id: "slow-writers",
              description: t("defaults.newAgent.slowWritersDescription"),
              label: t("settings.entry.slow-writers.label"),
              keywords: t("settings.entry.slow-writers.keywords"),
              modified: changed((s) => !s.slowHeavyWriters),
              render: () => <SlowHeavyWriters />,
            },
          ],
        },
        {
          id: "disk",
          title: t("settings.group.disk.title"),
          entries: [
            {
              id: "disk-usage",
              description: t("storage.description"),
              label: t("settings.entry.disk-usage.label"),
              keywords: t("settings.entry.disk-usage.keywords"),
              render: () => <StorageUsage inVM={!!(vm?.exists || chv)} />,
            },
            {
              id: "database-space",
              description: t("storage.database.description"),
              label: t("settings.entry.database-space.label"),
              keywords: t("settings.entry.database-space.keywords"),
              render: () => <DatabaseSpace />,
            },
            {
              id: "disk-floor",
              description: t("defaults.newAgent.diskDescription"),
              label: t("settings.entry.disk-floor.label"),
              keywords: t("settings.entry.disk-floor.keywords"),
              modified: changed((s) => s.diskFloorMin !== 10 * 1024 ** 3 || s.diskFloorPercent !== 5),
              render: () => <DiskFloor />,
            },
            {
              id: "media-retention",
              description: t("defaults.newAgent.mediaDescription"),
              label: t("settings.entry.media-retention.label"),
              keywords: t("settings.entry.media-retention.keywords"),
              modified: changed((s) => s.mediaRetention !== "1d"),
              render: () => <MediaRetention />,
            },
            {
              id: "docker-prune",
              description: t("defaults.newAgent.pruneDescription"),
              label: t("settings.entry.docker-prune.label"),
              keywords: t("settings.entry.docker-prune.keywords"),
              modified: changed((s) => !s.dockerPruneOnStop),
              render: () => <DockerPruneOnStop />,
            },
            {
              id: "docker-image-cache",
              description: t("defaults.newAgent.imageCacheDescription"),
              label: t("settings.entry.docker-image-cache.label"),
              keywords: t("settings.entry.docker-image-cache.keywords"),
              modified: changed((s) => !s.imageCache || s.imageCacheMaxBytes !== s.defaultImageCacheMaxBytes),
              render: () => <DockerImageCache />,
            },
            {
              id: "package-caches",
              description: t("defaults.newAgent.pkgCacheDescription"),
              label: t("settings.entry.package-caches.label"),
              keywords: t("settings.entry.package-caches.keywords"),
              modified: changed((s) => !s.packageCache || s.packageCacheMaxBytes !== s.defaultPackageCacheMaxBytes),
              render: () => <SharedPackageCaches />,
            },
            {
              id: "local-node-modules",
              description: t("defaults.newAgent.localNodeModulesDescription"),
              label: t("settings.entry.local-node-modules.label"),
              keywords: t("settings.entry.local-node-modules.keywords"),
              modified: changed((s) => !s.localNodeModules),
              render: () => <LocalNodeModules />,
            },
          ],
        },
        ...(vm?.exists || chv
          ? [
              {
                id: "vm",
                title: t("settings.group.vm.title"),
                cards: true,
                entries: [
                  {
                    id: "vm-size",
                    description: chv ? t("vm.size.descriptionCHV") : t("vm.size.descriptionMac"),
                    essential: true,
                    label: t("settings.entry.vm-size.label"),
                    keywords: t("settings.entry.vm-size.keywords"),
                    render: () =>
                      chv ? (
                        <CHVSize vm={chv} busy={hostSetup.data?.resizing === true} />
                      ) : (
                        <VMSize vm={vm!} busy={hostSetup.data?.resizing === true} />
                      ),
                  },
                  ...(hasVMSwap(chv ? chv.swap : vm!.swap)
                    ? [
                        {
                          id: "vm-swap",
                          description: t("vm.swap.description"),
                          label: t("settings.entry.vm-swap.label"),
                          keywords: t("settings.entry.vm-swap.keywords"),
                          render: () =>
                            chv ? (
                              <VMSwap swap={chv.swap} running={chv.state === "running"} />
                            ) : (
                              <VMSwap swap={vm!.swap} running={vm!.status === "Running"} />
                            ),
                        },
                      ]
                    : []),
                ],
              },
            ]
          : []),
      ],
    },
    {
      id: "setup",
      title: t("settings.section.setup.title"),
      description: t("settings.section.setup.description"),
      scope: "installation",
      nav: machineNav,
      attention: needsLook(machineSteps),
      groups: [
        // Moving to a VM is offered where it can happen, or can once this
        // user is given /dev/kvm (MoveToVM offers that first): without
        // virtualization, the Incus step says why not instead.
        ...((hostMode && (linux?.kvm || kvmFixable(linux))) || moving
          ? [
              {
                id: "where",
                title: t("settings.group.where.title"),
                cards: true,
                entries: [
                  {
                    id: "move-to-vm",
                    label: t("settings.entry.move-to-vm.label"),
                    keywords: `${moveToVMKeywords()} ${t("settings.setup.moveKeywords")}`,
                    // Once moved, the machine is in VM mode: what's left is
                    // the move's result, and removing the old machines.
                    render: () =>
                      moving && ["verified", "removed"].includes(moving.state) ? (
                        <VMMigrate migration={moving} kvm />
                      ) : (
                        <MoveToVM
                          kvm={linux?.kvm ?? false}
                          linux={linux}
                          command={<CommandBox command={`${agentbox} vm migrate`} />}
                          action={moving ? <VMMigrate migration={moving} kvm={linux?.kvm ?? false} embedded /> : undefined}
                        />
                      ),
                  },
                ],
              },
            ]
          : []),
        {
          id: "doctor",
          title: t("settings.doctor.title"),
          entries: [
            {
              id: "doctor",
              label: t("settings.doctor.title"),
              keywords: "agentbox doctor",
              render: () => <DoctorPanel />,
            },
          ],
        },
        {
          id: "required",
          title: t("settings.checklist.title"),
          cards: true,
          entries: [
            {
              id: "checklist",
              description: t("settings.section.setup.description"),
              label: t("settings.checklist.title"),
              keywords: checklist.map((step) => `${step.title} ${step.description} ${step.detail ?? ""}`).join(" "),
              render: () => (
                <SetupChecklist
                  steps={checklist}
                  open={[
                    ...(imageJob !== null ? ["image"] : []),
                    ...(hostSetupRan ? ["incus"] : []),
                  ]}
                  onWizard={onWizard}
                />
              ),
            },
          ],
        },
        {
          id: "optional",
          title: t("settings.group.optional.title"),
          cards: true,
          entries: machineSteps.filter((step) => !step.required).map((step) => stepEntry(step)),
        },
        {
          id: "image",
          title: t("settings.group.image.title"),
          entries: [
            {
              id: "opencode-image",
              description: t("defaults.newAgent.openCodeDescription"),
              label: t("settings.entry.opencode-image.label"),
              keywords: t("settings.entry.opencode-image.keywords"),
              modified: setup.data ? setup.data.image.components.opencode : undefined,
              render: () => <OpenCodeInImage />,
            },
            {
              id: "opencode-v2",
              description: t("settings.openCodeV2.description"),
              label: t("settings.entry.opencode-v2.label"),
              keywords: t("settings.entry.opencode-v2.keywords"),
              modified: changed((s) => s.openCodeVersion === "2"),
              render: () => <OpenCodeV2Setting />,
            },
          ],
        },
      ],
    },
    {
      id: "transfer",
      title: t("settings.section.transfer.title"),
      description: t("settings.section.transfer.description"),
      scope: "installation",
      nav: machineNav,
      groups: [
        {
          id: "transfer",
          title: t("settings.section.transfer.title"),
          entries: [
            {
              id: "export",
              label: t("transfer.export.title"),
              keywords: t("settings.entry.transfer.keywords"),
              render: () => <ExportSettings />,
            },
            {
              id: "import",
              description: t("transfer.import.description"),
              label: t("transfer.import.title"),
              keywords: t("settings.entry.transfer.keywords"),
              render: () => <ImportSettings />,
            },
          ],
        },
      ],
    },
    {
      id: "diagnostics",
      title: t("settings.section.diagnostics.title"),
      description: t("settings.section.diagnostics.description"),
      scope: "installation",
      nav: machineNav,
      groups: [
        {
          id: "diagnostics",
          title: t("settings.group.diagnostics.title"),
          cards: true,
          entries: [
            {
              id: "diagnostics",
              description: t("settings.section.diagnostics.description"),
              label: t("settings.section.diagnostics.title"),
              keywords: t("settings.entry.diagnostics.keywords"),
              render: () => <DiagnosticsPanel version={info?.version} />,
            },
          ],
        },
      ],
    },
    {
      id: "jobs",
      title: t("settings.section.jobs.title"),
      description: t("settings.section.jobs.description"),
      scope: "installation",
      nav: machineNav,
      groups: [
        {
          id: "jobs",
          title: t("settings.group.jobs.title"),
          entries: [
            {
              id: "jobs",
              label: t("settings.section.jobs.title"),
              keywords: t("settings.entry.jobs.keywords"),
              render: () => <JobsView />,
            },
          ],
        },
      ],
    },
    ...(projects.data ?? []).map((p) => projectSection(p, agents.data)),
  ];
  // An AgentBox server has no VM, base image or Incus: what needs them is
  // left out, and a section that lost some says why (lib/server.ts).
  const shown = server
    ? withoutServerSettings(sections, (section) => ({
        ...section,
        header: (
          <>
            {section.header}
            <ServerNote server={server} />
          </>
        ),
      }))
    : sections;

  return (
    <SettingsPage
      sections={shown.map((section) => ({
        ...section,
        groups: section.groups.filter((g) => g.entries.length > 0),
      }))}
      icons={sectionIcons}
      error={error}
    />
  );
}

const sectionIcons: SectionIcons = {
  general: SlidersHorizontal,
  models: Sparkles,
  skills: Wand2,
  connectors: Plug,
  instructions: ScrollText,
  secrets: Lock,
  memory: Brain,
  computers: MonitorSmartphone,
  profiles: UserRound,
  agentboxes: Network,
  agents: Bot,
  resources: Cpu,
  accounts: KeyRound,
  setup: Wrench,
  notifications: Bell,
  transfer: ArrowLeftRight,
  diagnostics: Activity,
  experimental: FlaskConical,
  jobs: ListChecks,
};

// EnforceAgentDefaults decides what the model and window above mean to a
// project's lead: the only ones it may give the agents it creates, or the most
// it may. agent.CheckLeadChoice refuses the rest on create_agent, and the
// lead's brief and create_agent's description say which, so keep this text in
// step with lead.md.tmpl and chatSettingParams (internal/cli/mcp.go).
function EnforceAgentDefaults() {
  const t = useT();
  const settings = useQuery({ queryKey: ["settings"], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (enforceAgentDefaults: boolean) =>
      api.updateSettings({ enforceAgentDefaults }),
    onSuccess: (next) => queryClient.setQueryData(["settings"], next),
    onError: (err) => toast.error(errorMessage(err)),
  });
  const enforced = settings.data?.enforceAgentDefaults ?? false;
  return (
    <SettingRow
      label={t("settings.entry.enforce.label")}
      description={
        enforced
          ? t("settings.enforce.descriptionOn")
          : t("settings.enforce.descriptionOff")
      }
      details={
        <>
          {enforced ? t("settings.enforce.detailsOn") : t("settings.enforce.detailsOff")}{" "}
          {t("settings.enforce.detailsNote")}
        </>
      }
      control={
        <Switch
          data-enforce-agent-defaults
          aria-label={t("settings.entry.enforce.label")}
          disabled={settings.data === undefined}
          checked={save.isPending ? save.variables : enforced}
          onCheckedChange={(next) => save.mutate(next)}
        />
      }
    />
  );
}

// UpdateCheck is the daily request that asks whether a newer AgentBox is out,
// which is also how installations are counted. The label says exactly what the
// request carries, as the README's "Update check" does; keep them in step with
// internal/update. When something outside this switch keeps the check off — a
// development build, or AGENTBOX_NO_UPDATE_CHECK / DO_NOT_TRACK in the
// daemon's environment — it says so, rather than a switch that does nothing.
function UpdateCheck() {
  const t = useT();
  const settings = useQuery({ queryKey: ["settings"], queryFn: api.settings });
  const update = useQuery({
    queryKey: ["update"],
    queryFn: api.update,
    staleTime: Infinity,
  });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (updateCheck: boolean) => api.updateSettings({ updateCheck }),
    onSuccess: (next) => queryClient.setQueryData(["settings"], next),
    onError: (err) => toast.error(errorMessage(err)),
  });

  const available = update.data?.available;
  const blocked = update.data?.blocked;
  return (
    <SettingRow
      label={t("settings.entry.update-check.label")}
      description={t("settings.updateCheck.description")}
      details={t("settings.updateCheck.details", {
        version: update.data?.current ? ` (${update.data.current})` : "",
      })}
      control={
        <Switch
          data-update-check
          aria-label={t("settings.entry.update-check.label")}
          disabled={settings.data === undefined || !!blocked}
          checked={save.isPending ? save.variables : (!blocked && (settings.data?.updateCheck ?? true))}
          onCheckedChange={(next) => save.mutate(next)}
        />
      }
    >
      {blocked && <SettingNote>{t("settings.update.offBecause", { reason: blocked })}</SettingNote>}
      {available && isUpgrade(available.version, update.data!.current) && (
        <SettingNote>
          {t("settings.updateCheck.isOut", { version: available.version })}{" "}
          <button
            className="rounded text-brand-300 hover:underline"
            onClick={() => void openLatestRelease(api.latestRelease, window.agentbox.openExternal, available.url)}
          >
            {t("settings.updateCheck.seeWhatsNew")}
          </button>
        </SettingNote>
      )}
    </SettingRow>
  );
}

// ToolAutoUpdate is "Keep Claude Code up to date" or "Keep Codex up to date"
// (internal/daemon/toolupdates.go): the daemon moving agents' tool and
// its adapter, and project chats' adapter (Leads), past the versions this AgentBox pins, to npm's newest, once a
// day. While a check or its update runs, the settings are read again until
// it's done.
function ToolAutoUpdate({ tool }: { tool: "claude" | "codex" }) {
  const t = useT();
  const codex = tool === "codex";
  const slug = codex ? "codex-update" : "claude-code-update";
  const label = codex ? t("settings.entry.codex-update.label") : t("settings.entry.claude-code-update.label");
  const settings = useQuery({
    queryKey: ["settings"],
    queryFn: api.settings,
    refetchInterval: (q) => ((codex ? q.state.data?.codexUpdate : q.state.data?.claudeCodeUpdate)?.checking ? 2000 : false),
  });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (req: T.UpdateSettingsRequest) => api.updateSettings(req),
    onSuccess: (next) => queryClient.setQueryData(["settings"], next),
    onError: (err) => toast.error(errorMessage(err)),
  });
  const u = codex ? settings.data?.codexUpdate : settings.data?.claudeCodeUpdate;
  const installed = u?.installed || u?.pinned || "";
  return (
    <SettingRow
      label={label}
      htmlFor={slug}
      description={codex ? t("settings.codexUpdate.description") : t("settings.claudeCodeUpdate.description")}
      details={(codex ? t("settings.codexUpdate.details", { pinned: u?.pinned ?? "" }) : t("settings.claudeCodeUpdate.details", { pinned: u?.pinned ?? "" }))}
      control={
        <Switch
          id={slug}
          {...{ [`data-${slug}`]: true }}
          aria-label={label}
          disabled={save.isPending || !u}
          checked={u?.on ?? false}
          onCheckedChange={(on) => save.mutate(codex ? { codexAutoUpdate: on } : { claudeCodeAutoUpdate: on })}
        />
      }
    >
      {u && (
        <div data-tool-versions className="flex flex-wrap items-center gap-x-4 gap-y-1.5 text-caption text-muted">
          <span className="font-mono">{t("settings.claudeCodeUpdate.installed", { version: installed })}</span>
          {u.leads && (
            <span className="font-mono" data-lead-versions>
              {codex ? t("settings.codexUpdate.leads", { version: u.leads }) : t("settings.claudeCodeUpdate.leads", { version: u.leads })}
            </span>
          )}
          {u.on && u.latest && <span className="font-mono">{t("settings.claudeCodeUpdate.latest", { version: u.latest })}</span>}
          {u.on && (
            <span>
              {u.checkedAt
                ? t("settings.claudeCodeUpdate.checked", { when: timeAgo(u.checkedAt) })
                : t("settings.claudeCodeUpdate.neverChecked")}
            </span>
          )}
          {u.on && (
            <Button
              size="sm"
              data-tool-check
              disabled={u.checking || save.isPending}
              onClick={() => save.mutate(codex ? { checkCodex: true } : { checkClaudeCode: true })}
            >
              {u.checking ? t("settings.claudeCodeUpdate.checking") : t("settings.claudeCodeUpdate.checkNow")}
            </Button>
          )}
        </div>
      )}
      {u?.on && !u.checking && u.error && (
        <SettingNote tone="error">{(codex ? t("settings.codexUpdate.failed", { reason: u.error, version: installed }) : t("settings.claudeCodeUpdate.failed", { reason: u.error, version: installed }))}</SettingNote>
      )}
      {!u?.checking && u?.leadsError && (
        <SettingNote tone="error">{t("settings.claudeCodeUpdate.leadsFailed", { reason: u.leadsError, version: u.leads ?? "" })}</SettingNote>
      )}
      {u?.on && !u.checking && !u.error && u.latest && u.latest === u.installed && (
        <SettingNote>{codex ? t("settings.codexUpdate.upToDate") : t("settings.claudeCodeUpdate.upToDate")}</SettingNote>
      )}
    </SettingRow>
  );
}

const channels = [
  { value: "stable", label: "settings.channel.stable", icon: CircleCheck },
  { value: "nightly", label: "settings.channel.nightly", icon: MoonStar },
] as const satisfies readonly { value: string; label: MessageKey; icon: unknown }[];

// UpdateChannel picks what the update check offers: stable releases only, or
// the nightly builds as well (internal/update's Offer). A nightly build starts
// out on nightly. Going back to stable offers the latest stable release though
// its version is lower, which the note says rather than calling it an update.
function UpdateChannel() {
  const t = useT();
  const update = useQuery({
    queryKey: ["update"],
    queryFn: api.update,
    staleTime: Infinity,
  });
  const queryClient = useQueryClient();
  const set = useMutation({
    mutationFn: (updateChannel: string) => api.updateSettings({ updateChannel }),
    // The daemon answers with the settings, and pushes the new update status
    // as an event once it has checked again; until then, show the choice, and
    // read the status again in case the check was quicker than this.
    onSuccess: (_, updateChannel) => {
      queryClient.setQueryData<T.UpdateStatus>(["update"], (old) => old && { ...old, channel: updateChannel, available: undefined });
      void queryClient.invalidateQueries({ queryKey: ["update"] });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });

  const current = update.data?.channel;
  const available = update.data?.available;
  const backToStable = !!available && current === "stable" && !!update.data?.nightly && !isUpgrade(available.version, update.data.current);
  const appUpdate = useAppUpdate();
  return (
    <SettingRow
      label={t("settings.entry.update-channel.label")}
      description={t("settings.channel.description")}
      details={t("settings.channel.details")}
    >
      <div
        className="inline-flex w-fit rounded-lg bg-surface p-0.5"
        role="radiogroup"
        aria-label={t("settings.entry.update-channel.label")}
        data-update-channel={current}
      >
        {channels.map(({ value, label, icon: Icon }) => (
          <button
            key={value}
            role="radio"
            aria-checked={current === value}
            data-channel={value}
            disabled={set.isPending || update.data === undefined || !!update.data.blocked}
            onClick={() => set.mutate(value)}
            className={cn(
              "inline-flex h-7 items-center gap-1.5 rounded-md px-3 text-ui font-medium transition disabled:opacity-50",
              current === value
                ? "bg-surface-strong text-title"
                : "text-muted hover:text-primary",
            )}
          >
            <Icon className="size-[15px]" />
            {t(label)}
          </button>
        ))}
      </div>
      {update.data?.blocked && <SettingNote>{t("settings.update.offBecause", { reason: update.data.blocked })}</SettingNote>}
      {backToStable && (
        <SettingNote>
          {t("settings.channel.backToStable", { version: available.version })}{" "}
          <button
            className="rounded text-brand-300 hover:underline"
            title={updateHint(appUpdate.support, available.version)}
            disabled={appUpdate.updating}
            onClick={() => void appUpdate.start(available.url)}
          >
            {appUpdate.label ?? t("settings.channel.getIt")}
          </button>
        </SettingNote>
      )}
    </SettingRow>
  );
}

// PRWatch is the pull request watch (internal/daemon/prwatch.go): every
// agent's open pull request, until it's merged or closed. A project can
// override it from its own settings.
// AgentGPU gives every agent the GPU of AgentBox's VM: WSL's /dev/dxg on
// Windows, a render node elsewhere. Off by default; shown off and unavailable,
// with the daemon's reason, when the VM has none. A Mac's krunkit VM has one
// to ready (vmGPU.setup), which turning it on starts: it says how far that
// has got, asking again every few seconds while it runs. On Linux the VM gets
// the host's GPU only as it starts ("host"): the switch works, and the note
// says the VM gets it at its next start. A Mac's VM made with Apple's
// Virtualization framework has none, and is offered a remake with krunkit
// (KrunkitRemake), installed by Homebrew first when it's missing.
export function AgentGPU() {
  const t = useT();
  const settings = useQuery({
    queryKey: ["settings"],
    queryFn: api.settings,
    refetchInterval: (q) => (q.state.data?.vmGPU.setup === "running" ? 5000 : false),
    // The VM's GPU changes when the VM restarts, with the app open.
    refetchOnWindowFocus: "always",
  });
  // ...and when the daemon comes back from a restart.
  const connected = useConnection().state === "connected";
  const refetchSettings = settings.refetch;
  useEffect(() => {
    if (connected) void refetchSettings();
  }, [connected, refetchSettings]);
  const queryClient = useQueryClient();
  const hostSetup = useQuery({
    queryKey: ["host-setup"],
    queryFn: () => window.agentbox.hostSetup.status(),
  });
  const vm = hostSetup.data?.vm;
  const save = useMutation({
    mutationFn: (agentGPU: boolean) => api.updateSettings({ agentGPU }),
    onSuccess: (next) => queryClient.setQueryData(["settings"], next),
    onError: (err) => toast.error(errorMessage(err)),
  });
  const gpu = settings.data?.vmGPU;
  const unavailable = gpu !== undefined && gpu.kind === "" && !gpu.setup;
  // The VM has to restart for the GPU: an old VM or a new kernel, or the
  // switch on with the GPU still to come.
  const needsRestart = gpu !== undefined && (gpu.setup === "restart" || (gpu.kind === "host" && settings.data?.agentGPU === true));
  return (
    <SettingRow
      label={t("settings.entry.agent-gpu.label")}
      description={t("settings.agentGPU.description")}
      details={t("settings.agentGPU.details")}
      control={
        <Switch
          data-agent-gpu
          aria-label={t("settings.entry.agent-gpu.label")}
          disabled={settings.data === undefined || unavailable}
          checked={save.isPending ? save.variables : (!unavailable && (settings.data?.agentGPU ?? false))}
          onCheckedChange={(next) => save.mutate(next)}
        />
      }
    >
      {gpu && (
        <SettingNote>
          {unavailable ? t("settings.agentGPU.unavailable", { reason: gpu.reason }) : vmGPUNote(t, gpu)}
        </SettingNote>
      )}
      {needsRestart && <RestartVM />}
      {vm && offersRemake(vm) && <KrunkitRemake vm={vm} />}
    </SettingRow>
  );
}

// gpuSetupNotes say how far readying the VM's GPU has got (T.VMGPU's setup).
const gpuSetupNotes: Record<string, MessageKey> = {
  available: "settings.agentGPU.setup.available",
  running: "settings.agentGPU.setup.running",
  restart: "settings.agentGPU.setup.restart",
  failed: "settings.agentGPU.setup.failed",
};

// vmGPUNote says which GPU agents get, or how far readying it has got.
function vmGPUNote(t: ReturnType<typeof useT>, gpu: T.VMGPU): string {
  // With a GPU there, it's a newer driver being built: agents keep theirs.
  if (gpu.kind && gpu.setup === "running") {
    return t("settings.agentGPU.setup.updating");
  }
  if (gpu.kind && gpu.setup === "failed") {
    return t("settings.agentGPU.setup.updateFailed", { reason: gpu.reason });
  }
  const setup = gpuSetupNotes[gpu.setup];
  if (setup) {
    return t(setup, { reason: gpu.reason });
  }
  if (gpu.kind === "host") {
    if (!gpu.node) {
      return t("settings.agentGPU.hostOld");
    }
    return gpu.reason
      ? t("settings.agentGPU.hostPending", { node: gpu.node, reason: gpu.reason })
      : t("settings.agentGPU.host", { node: gpu.node });
  }
  return t(gpu.kind === "dxg" ? "settings.agentGPU.wsl" : "settings.agentGPU.renderNode", { node: gpu.node });
}

export function PRWatch() {
  const t = useT();
  const settings = useQuery({ queryKey: ["settings"], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (prWatch: boolean) => api.updateSettings({ prWatch }),
    onSuccess: (next) => {
      queryClient.setQueryData(["settings"], next);
      void queryClient.invalidateQueries({ queryKey: ["projects"] });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  return (
    <SettingRow
      label={t("settings.entry.pr-watch.label")}
      htmlFor="pr-watch"
      description={t("settings.prWatch.description")}
      details={t("settings.prWatch.details")}
      control={
        <Switch
          id="pr-watch"
          data-pr-watch
          aria-label={t("settings.entry.pr-watch.label")}
          disabled={settings.data === undefined}
          checked={save.isPending ? save.variables : (settings.data?.prWatch ?? true)}
          onCheckedChange={(next) => save.mutate(next)}
        />
      }
    />
  );
}

// AgentQueue turns on the daemon's agent queue and file-overlap check
// (internal/daemon/queue.go). Off by default: it is still being tried out.
export function AgentQueue() {
  const t = useT();
  const settings = useQuery({ queryKey: ["settings"], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (agentQueue: boolean) => api.updateSettings({ agentQueue }),
    onSuccess: (next) => {
      queryClient.setQueryData(["settings"], next);
      void queryClient.invalidateQueries({ queryKey: ["agents"] });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  return (
    <SettingRow
      label={t("settings.entry.agent-queue.label")}
      htmlFor="agent-queue"
      description={t("settings.agentQueue.description")}
      details={t("settings.agentQueue.details")}
      control={
        <Switch
          id="agent-queue"
          data-agent-queue-setting
          aria-label={t("settings.entry.agent-queue.label")}
          disabled={settings.data === undefined}
          checked={save.isPending ? save.variables : (settings.data?.agentQueue ?? false)}
          onCheckedChange={(next) => save.mutate(next)}
        />
      }
    />
  );
}

// MaxRunning is how many agents of a project run at once unless the project
// sets its own (Project settings); the daemon queues the rest, once
// AgentQueue is on.
export function MaxRunning() {
  const t = useT();
  const settings = useQuery({ queryKey: ["settings"], queryFn: api.settings });
  const queryClient = useQueryClient();
  const [draft, setDraft] = useState<string | undefined>();
  const save = useMutation({
    mutationFn: (maxRunning: number) => api.updateSettings({ maxRunning }),
    onSuccess: (next) => {
      queryClient.setQueryData(["settings"], next);
      void queryClient.invalidateQueries({ queryKey: ["projects"] });
    },
    onSettled: () => setDraft(undefined),
    onError: (err) => toast.error(errorMessage(err)),
  });
  const saved = settings.data?.maxRunning ?? 2;
  return (
    <SettingRow
      label={t("settings.entry.max-running.label")}
      description={settings.data?.agentQueue === false ? t("settings.maxRunning.off") : t("settings.maxRunning.description")}
      details={t("settings.maxRunning.details")}
      control={
        <Input
          type="number"
          min={1}
          max={64}
          data-max-running
          aria-label={t("settings.entry.max-running.label")}
          className="w-20 font-mono text-ui"
          disabled={settings.data === undefined || save.isPending}
          value={draft ?? String(saved)}
          onChange={(e) => setDraft(e.target.value)}
          onBlur={() => {
            if (draft === undefined) return;
            const n = Math.min(64, Math.max(1, Math.round(Number(draft)) || saved));
            if (n !== saved) save.mutate(n);
            else setDraft(undefined);
          }}
        />
      }
    />
  );
}

// MergeWhenGreen offers "Resolved — merge when CI is green" in the review,
// whose marks the daemon merges once their checks pass
// (internal/daemon/mergewhengreen.go). Off by default.
export function MergeWhenGreen() {
  const t = useT();
  const settings = useQuery({ queryKey: ["settings"], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (mergeWhenGreen: boolean) => api.updateSettings({ mergeWhenGreen }),
    onSuccess: (next) => queryClient.setQueryData(["settings"], next),
    onError: (err) => toast.error(errorMessage(err)),
  });
  return (
    <SettingRow
      label={t("settings.entry.merge-when-green.label")}
      htmlFor="merge-when-green"
      description={t("settings.mergeWhenGreen.description")}
      details={t("settings.mergeWhenGreen.details")}
      control={
        <Switch
          id="merge-when-green"
          data-merge-when-green-setting
          aria-label={t("settings.entry.merge-when-green.label")}
          disabled={settings.data === undefined}
          checked={save.isPending ? save.variables : (settings.data?.mergeWhenGreen ?? false)}
          onCheckedChange={(next) => save.mutate(next)}
        />
      }
    />
  );
}

// BlockFullSuite refuses a Claude Code agent's whole test suite (`go test
// ./...`, a bare `npm test`) before it runs, and says what to run instead,
// from the files it changed (internal/cli/fullsuite.go). A project can let its
// agents run them anyway (Project.fullTestSuite). Codex and OpenCode have no
// hook to refuse with: only their brief tells them.
export function BlockFullSuite() {
  const t = useT();
  const settings = useQuery({ queryKey: ["settings"], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (blockFullSuite: boolean) => api.updateSettings({ blockFullSuite }),
    onSuccess: (next) => queryClient.setQueryData(["settings"], next),
    onError: (err) => toast.error(errorMessage(err)),
  });
  return (
    <SettingRow
      label={t("settings.entry.block-full-suite.label")}
      htmlFor="block-full-suite"
      description={t("settings.blockFullSuite.description")}
      details={t("settings.blockFullSuite.details")}
      control={
        <Switch
          id="block-full-suite"
          data-block-full-suite
          aria-label={t("settings.entry.block-full-suite.label")}
          disabled={save.isPending || settings.data === undefined}
          checked={settings.data?.blockFullSuite ?? false}
          onCheckedChange={(next) => save.mutate(next)}
        />
      }
    />
  );
}

// CockpitModeSetting offers cockpit mode (components/cockpit) in the top bar:
// every project's lead in one feed beside a live wall of every agent, for
// very wide screens. Experimental, off unless turned on.
export function CockpitModeSetting() {
  const t = useT();
  const settings = useQuery({ queryKey: ["settings"], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (cockpitMode: boolean) => api.updateSettings({ cockpitMode }),
    onSuccess: (next) => queryClient.setQueryData(["settings"], next),
    onError: (err) => toast.error(errorMessage(err)),
  });
  return (
    <SettingRow
      label={t("settings.entry.cockpit-mode.label")}
      htmlFor="cockpit-mode"
      description={t("settings.cockpitMode.description")}
      details={t("settings.cockpitMode.details")}
      control={
        <Switch
          id="cockpit-mode"
          data-cockpit-mode
          aria-label={t("settings.entry.cockpit-mode.label")}
          disabled={save.isPending || settings.data === undefined}
          checked={settings.data?.cockpitMode ?? false}
          onCheckedChange={(next) => save.mutate(next)}
        />
      }
    />
  );
}

// ChatReadMarkerSetting has chats open where you stopped reading
// (components/chat/useReadMarker.ts). Experimental, off unless turned on; the
// daemon keeps it, so the phone follows.
export function ChatReadMarkerSetting() {
  const t = useT();
  const settings = useQuery({ queryKey: ["settings"], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (chatReadMarker: boolean) => api.updateSettings({ chatReadMarker }),
    onSuccess: (next) => queryClient.setQueryData(["settings"], next),
    onError: (err) => toast.error(errorMessage(err)),
  });
  return (
    <SettingRow
      label={t("settings.entry.chat-read-marker.label")}
      htmlFor="chat-read-marker"
      description={t("settings.chatReadMarker.description")}
      details={t("settings.chatReadMarker.details")}
      control={
        <Switch
          id="chat-read-marker"
          data-chat-read-marker
          aria-label={t("settings.entry.chat-read-marker.label")}
          disabled={save.isPending || settings.data === undefined}
          checked={settings.data?.chatReadMarker ?? false}
          onCheckedChange={(next) => save.mutate(next)}
        />
      }
    />
  );
}

// QuietLeadSetting has projects' leads write to you with a tool, the rest of
// their turns behind "Show work" (internal/chat/quiet.go). Experimental, off
// unless turned on; a running lead takes it up before its next turn.
export function QuietLeadSetting() {
  const t = useT();
  const settings = useQuery({ queryKey: ["settings"], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (quietLead: boolean) => api.updateSettings({ quietLead }),
    onSuccess: (next) => queryClient.setQueryData(["settings"], next),
    onError: (err) => toast.error(errorMessage(err)),
  });
  return (
    <SettingRow
      label={t("settings.entry.quiet-lead.label")}
      htmlFor="quiet-lead"
      description={t("settings.quietLead.description")}
      details={t("settings.quietLead.details")}
      control={
        <Switch
          id="quiet-lead"
          data-quiet-lead
          aria-label={t("settings.entry.quiet-lead.label")}
          disabled={save.isPending || settings.data === undefined}
          checked={settings.data?.quietLead ?? false}
          onCheckedChange={(next) => save.mutate(next)}
        />
      }
    />
  );
}

// UsageStats rides on the update check: the same request's day, carrying how
// many times each feature was used (internal/daemon/usagestats.go), and the
// anonymous events (usageevents.go). Its lines say what it sends, and "See
// what's sent" shows it exactly; keep them in step with the README's "Update
// check" section. It can't be on while the check is off or blocked,
// and says which, rather than a switch that does nothing.
function UsageStats() {
  const t = useT();
  const settings = useQuery({ queryKey: ["settings"], queryFn: api.settings });
  const update = useQuery({
    queryKey: ["update"],
    queryFn: api.update,
    staleTime: Infinity,
  });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (usageStats: boolean) => api.updateSettings({ usageStats }),
    onSuccess: (next) => queryClient.setQueryData(["settings"], next),
    onError: (err) => toast.error(errorMessage(err)),
  });

  const [seeing, setSeeing] = useState(false);
  const blocked = update.data?.blocked;
  const checkOff = settings.data?.updateCheck === false;
  return (
    <SettingRow
      label={t("settings.entry.usage-stats.label")}
      description={t("settings.usageStats.description")}
      details={t("settings.usageStats.details")}
      control={
        <Switch
          data-usage-stats
          aria-label={t("settings.entry.usage-stats.label")}
          disabled={
            settings.data === undefined || !!blocked || checkOff
          }
          checked={save.isPending ? save.variables : (!blocked && !checkOff && (settings.data?.usageStats ?? true))}
          onCheckedChange={(next) => save.mutate(next)}
        />
      }
    >
      {(blocked || checkOff) && (
        <SettingNote>
          {t("settings.update.offBecause", { reason: blocked ?? t("settings.usageStats.checkOff") })}
        </SettingNote>
      )}
      <div>
        <Button variant="ghost" size="sm" data-usage-see onClick={() => setSeeing(true)}>
          {t("settings.usageStats.see")}
        </Button>
      </div>
      <UsageSentDialog open={seeing} onOpenChange={setSeeing} />
    </SettingRow>
  );
}

// ErrorReportsSetting is whether the app sends a report of each uncaught
// error by itself (components/ErrorReports.tsx), on unless turned off.
// TopBarDetailedSetting is the top bar's layout on this computer: one status
// bubble for the machine, or its memory, CPU and disk always in view
// (lib/topBarLayout.ts).
function EnvironmentSetting() {
  const t = useT();
  return (
    <SettingRow
      label={t("settings.entry.environment.label")}
      description={t("settings.environment.description")}
      control={
        <div className="w-60">
          <PlaceSwitcher />
        </div>
      }
    />
  );
}

const hiddenNavLabel: Record<NavId, MessageKey> = {
  "sidebar.work": "work.title",
  "sidebar.media": "shell.nav.media",
  "sidebar.jobs": "shell.nav.jobs",
  "panel.desktop": "panel.view.desktop",
  "panel.terminal": "panel.view.terminal",
  "panel.files": "panel.view.files",
  "panel.evidence": "panel.view.evidence",
};

const hiddenNavGroup: Record<string, MessageKey> = {
  sidebar: "nav.group.sidebar",
  panel: "nav.group.panel",
};

// HiddenNavSetting lists what was hidden with right-click → Hide, each with a
// button to bring it back (lib/hiddenNav.ts, per computer).
function HiddenNavSetting() {
  const t = useT();
  const hidden = useHiddenNav();
  return (
    <SettingRow
      label={t("settings.entry.hidden-nav.label")}
      description={t("settings.hiddenNav.description")}
      control={
        hidden.length > 0 ? (
          <Button size="sm" variant="ghost" data-hidden-nav-show-all onClick={showAllNav}>
            {t("settings.hiddenNav.showAll")}
          </Button>
        ) : (
          <span className="text-sm text-subtle" data-hidden-nav-empty>
            {t("settings.hiddenNav.none")}
          </span>
        )
      }
    >
      {hidden.length > 0 && (
        <ul className="mt-2 grid gap-1" data-hidden-nav-list>
          {hidden.map((id) => (
            <li key={id} className="flex items-center gap-2 rounded-lg border border-line px-3 py-1.5 text-[13px]">
              <span className="min-w-0 flex-1 truncate text-title">{t(hiddenNavLabel[id])}</span>
              <span className="text-[11.5px] text-subtle">{t(hiddenNavGroup[id.split(".")[0]])}</span>
              <Button size="sm" variant="ghost" data-hidden-nav-show={id} onClick={() => setNavHidden(id, false)}>
                {t("settings.hiddenNav.show")}
              </Button>
            </li>
          ))}
        </ul>
      )}
    </SettingRow>
  );
}

function TopBarDetailedSetting() {
  const t = useT();
  const on = useTopBarDetailed();
  return (
    <SettingRow
      label={t("settings.entry.topbar-detailed.label")}
      description={t("settings.topbarDetailed.description")}
      control={
        <Switch
          data-topbar-detailed-setting
          aria-label={t("settings.entry.topbar-detailed.label")}
          checked={on}
          onCheckedChange={setTopBarDetailed}
        />
      }
    />
  );
}

// OfficeSetting turns on the Office, a 3D room with a desk for every agent
// (lib/uiOffice.ts).
function OfficeSetting() {
  const t = useT();
  const on = useUiOffice();
  return (
    <SettingRow
      label={t("settings.entry.office.label")}
      description={t("settings.office.description")}
      control={<Switch data-office-setting aria-label={t("settings.entry.office.label")} checked={on} onCheckedChange={setUiOffice} />}
    />
  );
}

// GroupIdleSetting is whether v2's sidebar groups idle projects at the bottom
// and sorts by activity (lib/groupIdle.ts), applied at once.
function GroupIdleSetting() {
  const t = useT();
  const on = useGroupIdle();
  return (
    <SettingRow
      label={t("settings.entry.group-idle.label")}
      description={t("settings.groupIdle.description")}
      control={<Switch data-group-idle-setting aria-label={t("settings.entry.group-idle.label")} checked={on} onCheckedChange={setGroupIdle} />}
    />
  );
}

// The tray's settings are the main process's (main/tray.ts), kept in its
// tray.json: its menu can change them too.
const traySettingsKey = ["traySettings"];
const useTraySettings = () => useQuery({ queryKey: traySettingsKey, queryFn: () => window.agentbox.tray.settings(), refetchOnWindowFocus: "always" });

// TraySetting is whether closing the window keeps AgentBox running in the
// tray, or a Mac's menu bar, instead of quitting.
function TraySetting() {
  const t = useT();
  const queryClient = useQueryClient();
  const settings = useTraySettings();
  const set = useMutation({
    mutationFn: (keepRunning: boolean) => window.agentbox.tray.set({ keepRunning }),
    onSuccess: (next) => queryClient.setQueryData(traySettingsKey, next),
  });
  return (
    <SettingRow
      label={t("settings.entry.tray.label")}
      description={t("settings.tray.description")}
      control={
        <Switch
          data-tray-setting
          aria-label={t("settings.entry.tray.label")}
          checked={settings.data?.keepRunning ?? false}
          disabled={set.isPending}
          onCheckedChange={(on) => set.mutate(on)}
        />
      }
    />
  );
}

// ReviewingSetting is whether this computer reviews finished agents at all
// (lib/reviewAlert.ts): off hides Ready to review, its count, the chime and
// the "new" marks.
function ReviewingSetting() {
  const t = useT();
  const on = useReviewing();
  return (
    <SettingRow
      label={t("settings.entry.reviewing.label")}
      description={t("settings.reviewing.description")}
      control={
        <Switch
          data-reviewing-setting
          aria-label={t("settings.entry.reviewing.label")}
          checked={on}
          onCheckedChange={setReviewing}
        />
      }
    />
  );
}

// PagesStackSetting is when the pages stack by the composer shows
// (lib/pageStackMode.ts); with Hatch connected only.
function PagesStackSetting() {
  const t = useT();
  const mode = usePageStackMode();
  return (
    <SettingRow label={t("settings.entry.pages-stack.label")} description={t("settings.pagesStack.description")}>
      <div
        className="inline-flex w-fit flex-wrap rounded-lg bg-surface p-0.5"
        role="radiogroup"
        aria-label={t("settings.entry.pages-stack.label")}
        data-pages-stack-choice
      >
        {pageStackModes.map((m) => (
          <button
            key={m}
            role="radio"
            aria-checked={mode === m}
            data-pages-stack={m}
            onClick={() => setPageStackMode(m)}
            className={cn(
              "inline-flex h-7 items-center gap-1.5 rounded-md px-3 text-ui font-medium transition",
              mode === m
                ? "bg-surface-strong text-title"
                : "text-muted hover:text-primary",
            )}
          >
            {t(`settings.pagesStack.${m}`)}
          </button>
        ))}
      </div>
    </SettingRow>
  );
}

// EditorSetting is the code editor an agent's Open in … opens its worktree in
// (lib/editor.ts): one of those found on this computer, the first unless
// another is picked. It's this computer's, so it applies at once.
function EditorSetting() {
  const t = useT();
  const editors = useEditors();
  const current = chosenEditor(editors.data, usePickedEditor());
  return (
    <SettingRow label={t("settings.entry.editor.label")} description={t("settings.editor.description")}>
      {editors.data && editors.data.length === 0 ? (
        <p className="text-ui text-muted" data-editor-none>
          {t("settings.editor.none")}
        </p>
      ) : (
        <div
          className="inline-flex w-fit flex-wrap rounded-lg bg-surface p-0.5"
          role="radiogroup"
          aria-label={t("settings.entry.editor.label")}
          data-editor-choice
        >
          {(editors.data ?? []).map((e) => (
            <button
              key={e.id}
              role="radio"
              aria-checked={current?.id === e.id}
              data-editor={e.id}
              onClick={() => setPickedEditor(e.id)}
              className={cn(
                "inline-flex h-7 items-center gap-1.5 rounded-md px-3 text-ui font-medium transition",
                current?.id === e.id ? "bg-surface-strong text-title" : "text-muted hover:text-primary",
              )}
            >
              {e.name}
            </button>
          ))}
        </div>
      )}
    </SettingRow>
  );
}

function ErrorReportsSetting() {
  const t = useT();
  const settings = useQuery({ queryKey: ["settings"], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (errorReports: boolean) => api.updateSettings({ errorReports }),
    onSuccess: (next) => queryClient.setQueryData(["settings"], next),
    onError: (err) => toast.error(errorMessage(err)),
  });
  return (
    <SettingRow
      label={t("settings.entry.error-reports.label")}
      description={t("settings.errorReports.description")}
      details={t("settings.errorReports.details")}
      control={
        <Switch
          data-error-reports
          aria-label={t("settings.entry.error-reports.label")}
          disabled={settings.data === undefined}
          checked={save.isPending ? save.variables : (settings.data?.errorReports ?? true)}
          onCheckedChange={(next) => save.mutate(next)}
        />
      }
    />
  );
}

// BuiltWithBadgeSetting decides whether agents end their pull requests'
// descriptions with a "Built with AgentBox" line and badge. Off until turned
// on (the app offers it once, after the first merged agent pull request:
// BuiltWithBadgeOffer); an agent follows it from its next start.
function BuiltWithBadgeSetting() {
  const t = useT();
  const settings = useQuery({ queryKey: ["settings"], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (builtWithBadge: boolean) => api.updateSettings({ builtWithBadge }),
    onSuccess: (next) => queryClient.setQueryData(["settings"], next),
    onError: (err) => toast.error(errorMessage(err)),
  });
  return (
    <SettingRow
      label={t("settings.entry.built-with-badge.label")}
      description={t("settings.builtWithBadge.description")}
      details={t("settings.builtWithBadge.details")}
      control={
        <Switch
          data-built-with-badge
          aria-label={t("settings.entry.built-with-badge.label")}
          disabled={save.isPending || settings.data === undefined}
          checked={settings.data?.builtWithBadge ?? false}
          onCheckedChange={(next) => save.mutate(next)}
        />
      }
    />
  );
}

// OpenCodeV2Setting decides which OpenCode agents and the project chat run:
// OpenCode 1, what every installation ran before, or OpenCode 2, which each
// agent installs at its first start under it. The two versions don't read
// each other's sessions, so a chat switched between them starts a new one.
function OpenCodeV2Setting() {
  const t = useT();
  const settings = useQuery({ queryKey: ["settings"], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (openCodeV2: boolean) => api.updateSettings({ openCodeVersion: openCodeV2 ? "2" : "1" }),
    onSuccess: (next) => queryClient.setQueryData(["settings"], next),
    onError: (err) => toast.error(errorMessage(err)),
  });
  return (
    <SettingRow
      label={t("settings.entry.opencode-v2.label")}
      description={t("settings.openCodeV2.description")}
      details={t("settings.openCodeV2.details")}
      control={
        <Switch
          data-opencode-v2
          aria-label={t("settings.entry.opencode-v2.label")}
          disabled={save.isPending || settings.data === undefined}
          checked={(settings.data?.openCodeVersion ?? "1") === "2"}
          onCheckedChange={(next) => save.mutate(next)}
        />
      }
    />
  );
}

// CreditAIToolSetting decides whether agents' commits and pull requests
// credit the AI tool that wrote them (internal/agent/attribution.go). Off
// until turned on; an agent follows it from its next start, and a Claude Code
// agent from its next chat.
function CreditAIToolSetting() {
  const t = useT();
  const settings = useQuery({ queryKey: ["settings"], queryFn: api.settings });
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (creditAITool: boolean) => api.updateSettings({ creditAITool }),
    onSuccess: (next) => queryClient.setQueryData(["settings"], next),
    onError: (err) => toast.error(errorMessage(err)),
  });
  return (
    <SettingRow
      label={t("settings.entry.credit-ai-tool.label")}
      description={t("settings.creditAITool.description")}
      details={t("settings.creditAITool.details")}
      control={
        <Switch
          data-credit-ai-tool
          aria-label={t("settings.entry.credit-ai-tool.label")}
          disabled={settings.data === undefined}
          checked={save.isPending ? save.variables : (settings.data?.creditAITool ?? false)}
          onCheckedChange={(next) => save.mutate(next)}
        />
      }
    />
  );
}

// ReportProblemRow opens "Report a problem" (components/ReportDialog.tsx).
function ReportProblemRow() {
  const t = useT();
  const [open, setOpen] = useState(false);
  return (
    <SettingRow
      label={t("settings.entry.report-problem.label")}
      description={t("settings.reportProblem.description")}
      control={
        <Button variant="secondary" data-report-problem onClick={() => setOpen(true)}>
          {t("settings.reportProblem.button")}
        </Button>
      }
    >
      <ReportDialog open={open} onOpenChange={setOpen} />
    </SettingRow>
  );
}

// WhatsNewRow opens the same dialog App shows once after an update, so it can
// be read again any time.
function WhatsNewRow({ version }: { version: string }) {
  const t = useT();
  const [open, setOpen] = useState(false);
  return (
    <SettingRow
      label={t("settings.entry.whats-new.label")}
      description={t("settings.whatsNew.description")}
      control={
        <Button variant="secondary" onClick={() => setOpen(true)}>
          {t("settings.whatsNew.show")}
        </Button>
      }
    >
      <WhatsNewDialog open={open} onOpenChange={setOpen} version={version} />
    </SettingRow>
  );
}

// LanguageSetting is the language the app speaks. Picking one retranslates the
// whole window at once (main.tsx's Root follows the setting); the CLI, the
// brief and the agents' chats stay in English, which the description says.
function LanguageSetting() {
  const t = useT();
  const queryClient = useQueryClient();
  const settings = useQuery({ queryKey: ["settings"], queryFn: api.settings });
  const set = useMutation({
    mutationFn: (language: string) => api.updateSettings({ language }),
    onSuccess: (next) => queryClient.setQueryData(["settings"], next),
    onError: (err) => toast.error(errorMessage(err)),
  });
  const current = settings.data?.language ?? t.lang;
  return (
    <SettingRow label={t("common.language")} description={t("common.languageDescription")}>
      <div
        className="inline-flex w-fit flex-wrap rounded-lg bg-surface p-0.5"
        role="radiogroup"
        aria-label={t("common.language")}
        data-language-choice
      >
        {languages.map(({ tag, name }) => (
          <button
            key={tag}
            role="radio"
            lang={tag}
            aria-checked={current === tag}
            data-language={tag}
            disabled={set.isPending || settings.data === undefined}
            onClick={() => set.mutate(tag)}
            className={cn(
              "inline-flex h-7 items-center gap-1.5 rounded-md px-3 text-ui font-medium transition disabled:opacity-50",
              current === tag
                ? "bg-surface-strong text-title"
                : "text-muted hover:text-primary",
            )}
          >
            <Languages className="size-[15px]" />
            {name}
          </button>
        ))}
      </div>
    </SettingRow>
  );
}

// Appearance is how AgentBox is painted: following the theme of the desktop it
// runs on, or its own colours pinned light or dark. It sits with the
// Environment checks rather than with the agents' defaults because that is what
// it is about: this machine, and what AgentBox looks like on it. Following
// applies to the agents' desktops as well, which the copy says, since nothing
// else on this page reaches into an agent's window.
//
// Wearing the desktop's theme means wearing its mode too, so "follow" already
// covers a light desktop; what light and dark are for is the person who wants
// AgentBox one way round whatever Omarchy is doing. Pinning is AgentBox's own
// palette by definition, so it is also how you keep its own colours on a
// machine that has a theme. Dracula and Deep Ocean are the themes AgentBox
// carries itself, worn like a followed one, on agents' desktops too.
//
// On a machine with no theme to follow, following is still offered and still
// says what it would do — and says there is nothing to follow — rather than
// disappearing and leaving someone wondering where the setting went.
const appearances: {
  value: T.Theme["appearance"];
  label: MessageKey;
  icon: typeof Monitor;
}[] = [
  { value: "follow", label: "settings.appearance.follow", icon: Monitor },
  { value: "light", label: "settings.appearance.light", icon: Sun },
  { value: "dark", label: "settings.appearance.dark", icon: Moon },
  { value: "dracula", label: "settings.appearance.dracula", icon: Droplet },
  { value: "deep-ocean", label: "settings.appearance.deepOcean", icon: Waves },
];

function Appearance() {
  const t = useT();
  const queryClient = useQueryClient();
  const theme = useQuery({ queryKey: ["theme"], queryFn: api.theme });
  const set = useMutation({
    mutationFn: (appearance: string) => api.updateTheme({ appearance }),
    onSuccess: (updated) => queryClient.setQueryData(["theme"], updated),
    onError: (err) => toast.error(errorMessage(err)),
  });

  const current = theme.data?.appearance;
  const found = theme.data?.available === true;
  return (
    <SettingRow
      label={t("settings.entry.appearance.label")}
      description={t("settings.appearance.description")}
      details={t("settings.appearance.details")}
    >
      <div
        className="inline-flex w-fit rounded-lg bg-surface p-0.5"
        role="radiogroup"
        aria-label={t("settings.entry.appearance.label")}
        data-appearance-choice
      >
        {appearances.map(({ value, label, icon: Icon }) => (
          <button
            key={value}
            role="radio"
            aria-checked={current === value}
            data-appearance={value}
            disabled={set.isPending || theme.data === undefined}
            onClick={() => set.mutate(value)}
            className={cn(
              "inline-flex h-7 items-center gap-1.5 rounded-md px-3 text-ui font-medium transition disabled:opacity-50",
              current === value
                ? "bg-surface-strong text-title"
                : "text-muted hover:text-primary",
            )}
          >
            <Icon className="size-[15px]" />
            {t(label)}
          </button>
        ))}
      </div>
      {theme.data !== undefined &&
        (found ? (
          <div className="flex items-center gap-2 text-caption text-subtle">
            <span
              className="size-3 rounded-full border border-line-vivid"
              style={{ background: theme.data.accent }}
              data-theme-accent={theme.data.accent}
              aria-hidden
            />
            <span data-theme-name>
              {t.rich(
                current === "dracula" || current === "deep-ocean"
                  ? "settings.appearance.onCarried"
                  : current === "follow"
                    ? "settings.appearance.onThemeFollowing"
                    : "settings.appearance.onThemeNot",
                {
                  name: (
                    <span className="text-tertiary">
                      {theme.data.name || t("settings.appearance.noName")}
                    </span>
                  ),
                  mode: theme.data.mode === "light" ? "light" : "dark",
                },
              )}
            </span>
          </div>
        ) : (
          <SettingNote>
            {t("settings.appearance.noTheme")}
          </SettingNote>
        ))}
    </SettingRow>
  );
}

// savedAtLabel says when a token was stored. A token stored before AgentBox
// recorded the date arrives as Go's zero time, which is no date to show.
function savedAtLabel(savedAt: string): string {
  const at = new Date(savedAt);
  if (!savedAt || Number.isNaN(at.getTime()) || at.getUTCFullYear() < 2000)
    return t("settings.accounts.savedUnknown");
  return t("settings.accounts.savedOn", { date: formatDate(at, {}) });
}

// ClaudeAccounts lists the stored Claude Code logins and adds more. Agents use
// the account their project picked, and otherwise the default one. A token
// Anthropic no longer accepts is badged rejected, so a dead login shows here
// rather than as a 401 inside an agent.
export function ClaudeAccounts({ accounts }: { accounts: T.ClaudeAccount[] }) {
  const t = useT();
  const queryClient = useQueryClient();
  const projects = useQuery({ queryKey: ["projects"], queryFn: api.projects });
  const notDefault = (projects.data ?? []).filter((p) => p.claudeAccount);
  const [pasting, setPasting] = useState(false);
  const refresh = async () => {
    await queryClient.invalidateQueries({ queryKey: ["setup"] });
    await queryClient.invalidateQueries({ queryKey: ["auth"] });
    await queryClient.invalidateQueries({ queryKey: ["projects"] });
  };
  // The account being renamed, and the name it is getting.
  const [renaming, setRenaming] = useState<string | null>(null);
  const [newName, setNewName] = useState("");
  const startRename = (name: string) => {
    rename.reset();
    setRenaming(name);
    setNewName(name);
  };
  const rename = useMutation({
    mutationFn: ({ from, to }: { from: string; to: string }) =>
      api.renameClaudeAccount(from, to),
    onSuccess: async (got) => {
      setRenaming(null);
      const carried = [
        got.projects.length > 0 &&
          t("settings.accounts.nProjects", { count: got.projects.length }),
        got.agents.length > 0 &&
          t("settings.accounts.nAgents", { count: got.agents.length }),
      ].filter((x): x is string => !!x);
      toast(t("settings.accounts.renamed", { old: got.old, name: got.name }), {
        description:
          (carried.length > 0
            ? `${t("settings.accounts.movedWithIt", { what: formatList(carried) })} `
            : "") + t("settings.accounts.sameToken"),
      });
      await Promise.all([
        refresh(),
        queryClient.invalidateQueries({ queryKey: ["agents"] }),
        queryClient.invalidateQueries({ queryKey: ["claudeLimits"] }),
      ]);
    },
  });
  const makeDefault = useMutation({
    mutationFn: (name: string) => api.setDefaultClaudeAccount(name),
    onSuccess: async (_, name) => {
      toast(t("settings.accounts.newAgentsUse", { name }));
      await refresh();
    },
  });
  const remove = useMutation({
    mutationFn: (name: string) => api.removeClaudeAccount(name),
    onSuccess: async (_, name) => {
      toast(t("settings.accounts.removedClaude", { name }), {
        description: t("settings.accounts.removedNote"),
      });
      await refresh();
    },
  });
  const error = makeDefault.error ?? remove.error ?? rename.error;

  return (
    <div className="grid gap-3">
      {accounts.length > 0 && (
        <p className="text-ui text-subtle">
          {t("settings.accounts.defaultReaches")}
          {notDefault.length > 0 &&
            ` ${t("settings.accounts.theRest", { names: notDefault.map((p) => p.name).join(", ") })}`}
        </p>
      )}
      {accounts.length > 0 && (
        <ul className="grid gap-1.5" aria-label={t("settings.accounts.claudeList")}>
          {accounts.map((acc) => (
            <li
              key={acc.name}
              data-claude-account={acc.name}
              className="flex flex-wrap items-center gap-2 rounded-xl border border-line bg-surface-faint py-1.5 pl-3 pr-1.5"
            >
              <KeyRound className="size-3.5 shrink-0 text-subtle" />
              {renaming === acc.name ? (
                <form
                  className="flex min-w-0 items-center gap-1"
                  onSubmit={(event) => {
                    event.preventDefault();
                    const to = newName.trim();
                    if (to === acc.name) setRenaming(null);
                    else rename.mutate({ from: acc.name, to });
                  }}
                >
                  <Input
                    aria-label={t("settings.accounts.newNameFor", { name: acc.name })}
                    value={newName}
                    onChange={(event) => setNewName(event.target.value)}
                    onKeyDown={(event) => {
                      if (event.key === "Escape") setRenaming(null);
                    }}
                    disabled={rename.isPending}
                    autoFocus
                    className="h-7 w-32 font-mono text-ui"
                  />
                  <Button
                    type="submit"
                    size="sm"
                    disabled={rename.isPending || newName.trim() === ""}
                  >
                    {t("common.rename")}
                  </Button>
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    disabled={rename.isPending}
                    onClick={() => setRenaming(null)}
                  >
                    {t("common.cancel")}
                  </Button>
                </form>
              ) : (
                <span className="truncate font-mono text-ui text-secondary">
                  {acc.name}
                </span>
              )}
              {acc.default && <Badge variant="brand">{t("settings.accounts.badgeDefault")}</Badge>}
              {acc.valid === "rejected" && (
                <Badge variant="danger">{t("settings.accounts.badgeRejected")}</Badge>
              )}
              {acc.valid === "valid" && <Badge variant="success">{t("settings.accounts.badgeValid")}</Badge>}
              <span className="truncate text-caption text-subtle">
                {savedAtLabel(acc.savedAt)}
              </span>
              <div className="ml-auto flex items-center gap-1">
                {!acc.default && (
                  <Button
                    size="sm"
                    variant="ghost"
                    disabled={makeDefault.isPending}
                    onClick={() => makeDefault.mutate(acc.name)}
                  >
                    {t("settings.accounts.makeDefault")}
                  </Button>
                )}
                <Button
                  size="icon-sm"
                  variant="ghost"
                  aria-label={t("settings.accounts.renameAccount", { name: acc.name })}
                  disabled={rename.isPending}
                  onClick={() => startRename(acc.name)}
                >
                  <Pencil />
                </Button>
                <Button
                  size="icon-sm"
                  variant="ghost"
                  aria-label={t("settings.accounts.removeAccount", { name: acc.name })}
                  disabled={remove.isPending}
                  onClick={() => remove.mutate(acc.name)}
                >
                  <Trash2 />
                </Button>
              </div>
              <AccountUsageRow tool="claude" account={acc.name} />
            </li>
          ))}
        </ul>
      )}
      <ClaudeLogin accounts={accounts} onSaved={refresh} />
      <div className="grid gap-2">
        <button
          type="button"
          onClick={() => setPasting((open) => !open)}
          aria-expanded={pasting}
          className="flex w-fit items-center gap-1.5 text-xs text-subtle transition hover:text-tertiary"
        >
          <ChevronDown
            className={cn(
              "size-3.5 transition-transform",
              pasting && "rotate-180",
            )}
          />
          {t("settings.accounts.pasteToken")}
        </button>
        {pasting && <ClaudeTokenForm accounts={accounts} onSaved={refresh} />}
      </div>
      {error && <Notice>{errorMessage(error)}</Notice>}
    </div>
  );
}

// LoginFlow is a sign-in the daemon runs as a job that opens a page and may
// end on a code to paste back: Claude Code's `claude setup-token`, or Gemini
// CLI's Google sign-in. ClaudeLogin shows either, with its own endpoints and
// words; the controls are the same.
interface LoginFlow {
  id: string; // the job's kind, and the prefix of the form's ids
  start: (account?: string) => Promise<T.Job>;
  status: (job: string) => Promise<T.ClaudeLogin>;
  sendCode: (job: string, code: string) => Promise<void>;
  // openCodeUrl opens the code page by itself: for a flow whose only page is
  // the one that ends on a code.
  openCodeUrl: boolean;
  intro: MessageKey;
  logIn: MessageKey;
  addAccount: MessageKey;
  saved: MessageKey;
  starting: MessageKey;
}

const claudeLoginFlow: LoginFlow = {
  id: "claude-login",
  start: api.startClaudeLogin,
  status: api.claudeLogin,
  sendCode: api.claudeLoginCode,
  openCodeUrl: false,
  intro: "settings.claudeLogin.intro",
  logIn: "settings.claudeLogin.logIn",
  addAccount: "settings.claudeLogin.addAccount",
  saved: "settings.claudeLogin.saved",
  starting: "settings.claudeLogin.starting",
};

const geminiLoginFlow: LoginFlow = {
  id: "gemini-login",
  start: api.startGeminiLogin,
  status: api.geminiLogin,
  sendCode: api.geminiLoginCode,
  openCodeUrl: true,
  intro: "settings.geminiLogin.intro",
  logIn: "settings.geminiLogin.logIn",
  addAccount: "settings.geminiLogin.addAccount",
  saved: "settings.geminiLogin.saved",
  starting: "settings.geminiLogin.starting",
};

// ClaudeLogin runs `claude setup-token` on this machine, through the daemon,
// and opens the page it asks for in your browser. Approving it there is the
// whole login: nothing is copied, and no terminal is involved (D59). With
// geminiLoginFlow it runs Gemini CLI's Google sign-in the same way.
function ClaudeLogin({
  accounts,
  onSaved,
  flow = claudeLoginFlow,
}: {
  accounts: readonly unknown[];
  onSaved: () => Promise<void>;
  flow?: LoginFlow;
}) {
  const t = useT();
  const [account, setAccount] = useState("");
  const [job, setJob] = useState<string | null>(null);
  const [code, setCode] = useState("");
  const opened = useRef<string | null>(null);

  const start = useMutation({
    mutationFn: () => flow.start(account.trim() || undefined),
    onSuccess: (started) => {
      opened.current = null;
      setCode("");
      setJob(started.id);
    },
  });
  const login = useQuery({
    queryKey: [flow.id, job],
    queryFn: () => flow.status(job!),
    enabled: job !== null,
    // The page to approve appears a moment after the job starts, and the login
    // ends whenever you get round to approving it.
    refetchInterval: (query) =>
      query.state.data && query.state.data.status !== "running" ? false : 1_000,
  });
  const cancel = useMutation({ mutationFn: () => api.cancelJob(job!) });
  // A login outlives this component: it keeps going in the daemon while you
  // look at another step, or another page. Picking it back up is what keeps
  // "a login is already running" from being a dead end.
  const jobs = useQuery({
    queryKey: ["jobs"],
    queryFn: api.jobs,
    enabled: job === null,
  });
  useEffect(() => {
    if (job !== null) return;
    const running = jobs.data?.find(
      (j) => j.kind === flow.id && j.status === "running",
    );
    if (running) setJob(running.id);
  }, [job, jobs.data, flow.id]);
  const sendCode = useMutation({
    mutationFn: () => flow.sendCode(job!, code.trim()),
    onSuccess: () => setCode(""),
  });
  // Installing the tool from its ToolInstall goes straight on to signing in,
  // once, unless a sign-in is already under way.
  const justInstalled = useContext(JustInstalled);
  const autoStarted = useRef(false);
  useEffect(() => {
    if (!justInstalled || autoStarted.current || job !== null || start.isPending) return;
    autoStarted.current = true;
    start.mutate();
  }, [justInstalled, job, start]);

  // Open the page as soon as the daemon knows it, and only once: reopening it
  // on every poll would pile up browser tabs. The code page is never opened by
  // itself — it is a second, parallel login, and only one is worth finishing.
  const url = login.data?.url;
  const codeUrl = login.data?.codeUrl;
  // A flow whose only page ends on a code opens that one instead.
  const first = url ?? (flow.openCodeUrl ? codeUrl : undefined);
  useEffect(() => {
    if (!first || opened.current === first) return;
    opened.current = first;
    void window.agentbox.openExternal(first);
  }, [first]);

  const running =
    job !== null && (!login.data || login.data.status === "running");
  const error = start.error ?? cancel.error ?? sendCode.error;

  return (
    <div
      className="grid gap-3"
      data-claude-login={login.data?.status ?? (job ? "running" : "idle")}
      data-login-flow={flow.id}
    >
      <p className="text-ui text-muted">
        {t.rich(flow.intro, { code: (c) => <Code>{c}</Code> })}
      </p>
      <div className="flex flex-wrap items-end gap-2">
        <div className="grid gap-1.5">
          <Label htmlFor={`${flow.id}-account`}>{t("settings.accounts.account")}</Label>
          <Input
            id={`${flow.id}-account`}
            placeholder={accounts.length === 0 ? "default" : "work"}
            value={account}
            onChange={(event) => setAccount(event.target.value)}
            disabled={running}
            className="w-32 font-mono"
          />
        </div>
        <Button
          variant="primary"
          disabled={running || start.isPending}
          onClick={() => start.mutate()}
        >
          {running || start.isPending ? (
            <LoaderCircle className="animate-spin" />
          ) : (
            <LogIn />
          )}
          {accounts.length === 0 ? t(flow.logIn) : t(flow.addAccount)}
        </Button>
        {running && (
          <Button
            variant="ghost"
            disabled={cancel.isPending}
            onClick={() => cancel.mutate()}
          >
            {t("common.cancel")}
          </Button>
        )}
      </div>

      {job && (
        <div className="grid gap-3 rounded-xl border border-line bg-surface-faint p-3.5">
          <div className="flex flex-wrap items-center gap-2 text-ui">
            {running ? (
              <LoaderCircle className="size-4 animate-spin text-brand-400" />
            ) : (
              <StepIcon
                status={login.data?.status === "succeeded" ? "ok" : "missing"}
                small
              />
            )}
            <span className="text-secondary">
              {login.data?.status === "succeeded"
                ? t(flow.saved, { account: login.data.account })
                : login.data?.status === "cancelled"
                  ? t("settings.claudeLogin.cancelled")
                  : login.data?.status === "failed"
                    ? t("settings.claudeLogin.failed")
                    : url
                      ? t("settings.claudeLogin.waiting")
                      : codeUrl
                        ? t("settings.claudeLogin.approveThenCode")
                        : t(flow.starting)}
            </span>
            {url && running && (
              <Button
                size="sm"
                variant="secondary"
                className="ml-auto"
                onClick={() => void window.agentbox.openExternal(url)}
              >
                <ExternalLink />
                {t("settings.claudeLogin.openAgain")}
              </Button>
            )}
          </div>
          {running && codeUrl && (
            <form
              className="grid gap-2"
              onSubmit={(event) => {
                event.preventDefault();
                sendCode.mutate();
              }}
            >
              <p className="text-xs text-subtle">
                {t.rich(
                  url ? "settings.claudeLogin.codeHintAlt" : "settings.claudeLogin.codeHint",
                  {
                    link: (c) => (
                      <button
                        type="button"
                        className="text-brand-300 underline-offset-2 hover:underline"
                        onClick={() => void window.agentbox.openExternal(codeUrl)}
                      >
                        {c}
                      </button>
                    ),
                  },
                )}
              </p>
              <div className="flex flex-wrap items-center gap-2">
                <Input
                  aria-label={t("settings.claudeLogin.codePlaceholder")}
                  placeholder={t("settings.claudeLogin.codePlaceholder")}
                  value={code}
                  onChange={(event) => setCode(event.target.value)}
                  className="w-64 font-mono"
                />
                <Button
                  type="submit"
                  variant="secondary"
                  disabled={!code.trim() || sendCode.isPending}
                >
                  {t("settings.claudeLogin.send")}
                </Button>
              </div>
            </form>
          )}
          <JobProgress
            jobId={job}
            header={false}
            logClassName="h-28"
            onDone={(finished) => {
              if (finished.status !== "succeeded") return;
              toast(
                t(flow.saved, {
                  account: login.data?.account ?? "default",
                }),
              );
              setAccount("");
              void onSaved();
            }}
          />
        </div>
      )}
      {error && <Notice>{errorMessage(error)}</Notice>}
    </div>
  );
}

// CodexLogin runs `codex login` on the daemon's machine and keeps the login it
// writes, so signing in with ChatGPT needs no terminal: approving the page is
// the whole login, AgentBox's VM included, whose computer passes Codex's
// callback port on to it. When that can't be (the port taken on the
// computer), a failed login offers a one-time code to enter on OpenAI's page.
function CodexLogin({
  accounts,
  onSaved,
}: {
  accounts: T.ToolAccount[];
  onSaved: () => Promise<void>;
}) {
  const t = useT();
  const [account, setAccount] = useState("");
  const [job, setJob] = useState<string | null>(null);
  const opened = useRef<string | null>(null);

  const start = useMutation({
    mutationFn: (deviceAuth: boolean) =>
      api.startCodexLogin(account.trim() || undefined, deviceAuth),
    onSuccess: (started) => {
      opened.current = null;
      setJob(started.id);
    },
  });
  const login = useQuery({
    queryKey: ["codex-login", job],
    queryFn: () => api.codexLogin(job!),
    enabled: job !== null,
    refetchInterval: (query) =>
      query.state.data && query.state.data.status !== "running" ? false : 1_000,
  });
  const cancel = useMutation({ mutationFn: () => api.cancelJob(job!) });
  // A login outlives this component, as Claude Code's does: pick a running
  // one back up rather than leave "already running" a dead end.
  const jobs = useQuery({
    queryKey: ["jobs"],
    queryFn: api.jobs,
    enabled: job === null,
  });
  useEffect(() => {
    if (job !== null) return;
    const running = jobs.data?.find(
      (j) => j.kind === "codex-login" && j.status === "running",
    );
    if (running) setJob(running.id);
  }, [job, jobs.data]);

  const url = login.data?.url;
  const code = login.data?.code;
  // The browser login's page is opened as soon as it is known, once. A device
  // code's page waits for you: the code has to be seen before it is entered.
  useEffect(() => {
    if (!url || code || opened.current === url) return;
    opened.current = url;
    void window.agentbox.openExternal(url);
  }, [url, code]);

  const running =
    job !== null && (!login.data || login.data.status === "running");
  const error = start.error ?? cancel.error;

  return (
    <div
      className="grid gap-3"
      data-codex-login={login.data?.status ?? (job ? "running" : "idle")}
    >
      <p className="text-[13px] text-muted">
        {t.rich("settings.codexLogin.intro", { code: (c) => <Code>{c}</Code> })}
      </p>
      <div className="flex flex-wrap items-end gap-2">
        <div className="grid gap-1.5">
          <Label htmlFor="codex-login-account">{t("settings.accounts.account")}</Label>
          <Input
            id="codex-login-account"
            placeholder={accounts.length === 0 ? "default" : "work"}
            value={account}
            onChange={(event) => setAccount(event.target.value)}
            disabled={running}
            className="w-32 font-mono"
          />
        </div>
        <Button
          variant="primary"
          disabled={running || start.isPending}
          onClick={() => start.mutate(false)}
        >
          {running || start.isPending ? (
            <LoaderCircle className="animate-spin" />
          ) : (
            <LogIn />
          )}
          {accounts.length === 0
            ? t("settings.codexLogin.logIn")
            : t("settings.codexLogin.addAccount")}
        </Button>
        {running && (
          <Button
            variant="ghost"
            disabled={cancel.isPending}
            onClick={() => cancel.mutate()}
          >
            {t("common.cancel")}
          </Button>
        )}
      </div>

      {job && (
        <div className="grid gap-3 rounded-xl border border-line bg-surface-faint p-3.5">
          <div className="flex flex-wrap items-center gap-2 text-[13px]">
            {running ? (
              <LoaderCircle className="size-4 animate-spin text-brand-400" />
            ) : (
              <StepIcon
                status={login.data?.status === "succeeded" ? "ok" : "missing"}
                small
              />
            )}
            <span className="text-secondary">
              {login.data?.status === "succeeded"
                ? t("settings.codexLogin.saved", { account: login.data.account })
                : login.data?.status === "cancelled"
                  ? t("settings.codexLogin.cancelled")
                  : login.data?.status === "failed"
                    ? t("settings.codexLogin.failed")
                    : code
                      ? t("settings.codexLogin.enterCode")
                      : url
                        ? t("settings.codexLogin.waiting")
                        : t("settings.codexLogin.starting")}
            </span>
            {login.data?.status === "failed" && (
              <Button
                size="sm"
                variant="secondary"
                className="ml-auto"
                disabled={start.isPending}
                onClick={() => start.mutate(true)}
                data-codex-use-code
              >
                <KeyRound />
                {t("settings.codexLogin.useCode")}
              </Button>
            )}
            {url && running && (
              <Button
                size="sm"
                variant="secondary"
                className="ml-auto"
                onClick={() => void window.agentbox.openExternal(url)}
              >
                <ExternalLink />
                {code ? t("settings.codexLogin.openPage") : t("settings.codexLogin.openAgain")}
              </Button>
            )}
          </div>
          {running && code && (
            <div className="flex flex-wrap items-center gap-3">
              <span
                className="select-all rounded-lg border border-line bg-surface px-3 py-1.5 font-mono text-lg tracking-widest text-primary"
                data-codex-code
              >
                {code}
              </span>
              <span className="text-xs text-subtle">{t("settings.codexLogin.codeNote")}</span>
            </div>
          )}
          <JobProgress
            jobId={job}
            header={false}
            logClassName="h-28"
            onDone={(finished) => {
              if (finished.status !== "succeeded") return;
              toast(
                t("settings.codexLogin.saved", {
                  account: login.data?.account ?? "default",
                }),
              );
              setAccount("");
              void onSaved();
            }}
          />
        </div>
      )}
      {error && <Notice>{errorMessage(error)}</Notice>}
    </div>
  );
}

// ClaudeTokenForm is the way in for a token minted somewhere else: another
// machine, or a `claude setup-token` you ran yourself.
function ClaudeTokenForm({
  accounts,
  onSaved,
}: {
  accounts: T.ClaudeAccount[];
  onSaved: () => Promise<void>;
}) {
  const t = useT();
  const [token, setToken] = useState("");
  const [account, setAccount] = useState("");
  const save = useMutation({
    mutationFn: () => api.saveClaudeToken(token, account.trim() || undefined),
    onSuccess: async () => {
      toast(
        t("settings.claudeLogin.saved", {
          account: account.trim() || "default",
        }),
      );
      setToken("");
      setAccount("");
      await onSaved();
    },
  });
  return (
    <form
      className="grid gap-2"
      onSubmit={(event) => {
        event.preventDefault();
        save.mutate();
      }}
    >
      <p className="text-ui text-muted">
        {t.rich("settings.claudeToken.intro", { code: (c) => <Code>{c}</Code> })}
      </p>
      <div className="flex flex-wrap items-end gap-2">
        <div className="grid gap-1.5">
          <Label htmlFor="claude-account-name">{t("settings.accounts.account")}</Label>
          <Input
            id="claude-account-name"
            placeholder={accounts.length === 0 ? "default" : "work"}
            value={account}
            onChange={(event) => setAccount(event.target.value)}
            className="w-32 font-mono"
          />
        </div>
        <div className="grid min-w-48 flex-1 gap-1.5">
          <Label htmlFor="claude-account-token">{t("settings.accounts.token")}</Label>
          <Input
            id="claude-account-token"
            type="password"
            placeholder="sk-ant-oat01-…"
            value={token}
            onChange={(event) => setToken(event.target.value)}
            className="font-mono"
          />
        </div>
        <Button
          type="submit"
          variant="primary"
          disabled={!token.trim() || save.isPending}
        >
          {save.isPending ? (
            <LoaderCircle className="animate-spin" />
          ) : (
            <KeyRound />
          )}
          {t("common.save")}
        </Button>
      </div>
      <p className="text-xs text-subtle">
        {t("settings.claudeToken.note")}
      </p>
      {save.error && <Notice>{errorMessage(save.error)}</Notice>}
    </form>
  );
}

// CursorAccount is Cursor's accounts: each one an API key pasted here, or
// Cursor's own browser flow, which the daemon runs while this polls how far it
// got. The key is never shown again once it is saved.
function CursorAccount({ command }: { command: string }) {
  const t = useT();
  const queryClient = useQueryClient();
  const auth = useQuery({ queryKey: ["auth"], queryFn: api.auth });
  const accounts = auth.data?.cursorAccounts ?? [];
  const [key, setKey] = useState("");
  const [account, setAccount] = useState("");
  const opened = useRef("");
  const refresh = () =>
    Promise.all(
      ["auth", "setup", "settings"].map((k) =>
        queryClient.invalidateQueries({ queryKey: [k] }),
      ),
    );
  // Polled only once this window started a sign-in: a disabled query never
  // runs its refetchInterval.
  const [polling, setPolling] = useState(false);
  const login = useQuery({
    queryKey: ["cursor-login"],
    queryFn: api.cursorLogin,
    enabled: polling,
    refetchInterval: (query) =>
      query.state.data?.state === "starting" || query.state.data?.state === "waiting"
        ? 1000
        : false,
  });
  const start = useMutation({
    mutationFn: () => api.startCursorLogin(account.trim() || undefined),
    onSuccess: (next) => {
      opened.current = "";
      queryClient.setQueryData(["cursor-login"], next);
      setPolling(true);
    },
  });
  const state = login.data?.state;
  const url = login.data?.url;
  const waiting = state === "starting" || state === "waiting";
  const signedIn = auth.data?.cursor === true;
  // Straight on from installing Cursor to its browser sign-in, once.
  const justInstalled = useContext(JustInstalled);
  const autoStarted = useRef(false);
  useEffect(() => {
    if (!justInstalled || autoStarted.current || waiting || start.isPending) return;
    autoStarted.current = true;
    start.mutate();
  }, [justInstalled, waiting, start]);

  // Open Cursor's page once, as the Claude login does; the link below it
  // opens it again.
  useEffect(() => {
    if (state !== "waiting" || !url || opened.current === url) return;
    opened.current = url;
    void window.agentbox.openExternal(url);
  }, [state, url]);
  useEffect(() => {
    if (state !== "done") return;
    toast(t("settings.cursor.signedIn"));
    void refresh();
    queryClient.setQueryData(["cursor-login"], { state: "idle" });
    setPolling(false);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [state]);

  const save = useMutation({
    mutationFn: () => api.saveCursorKey(key.trim(), account.trim() || undefined),
    onSuccess: async () => {
      toast(t("settings.cursor.keySaved"));
      setKey("");
      setAccount("");
      await refresh();
    },
    onError: (err) => toast.error(errorMessage(err)),
  });

  return (
    <div className="grid gap-3">
      <div className="flex flex-wrap items-center gap-2 text-ui">
        <StepIcon status={signedIn ? "ok" : "optional"} small />
        <span className="text-secondary">
          {signedIn
            ? auth.data?.cursorEmail
              ? t("settings.cursor.signedInAs", { email: auth.data.cursorEmail })
              : t("settings.cursor.signedInPlain")
            : t("settings.cursor.notSignedIn")}
        </span>
      </div>
      <ToolAccountList tool="cursor" accounts={accounts} />
      <form
        className="flex flex-wrap items-end gap-2"
        onSubmit={(event) => {
          event.preventDefault();
          if (key.trim()) save.mutate();
        }}
      >
        <div className="grid gap-1.5">
          <Label htmlFor="cursor-account-name">{t("settings.accounts.account")}</Label>
          <Input
            id="cursor-account-name"
            placeholder={accounts.length === 0 ? "default" : "work"}
            value={account}
            onChange={(event) => setAccount(event.target.value)}
            className="w-28 font-mono"
          />
        </div>
        <div className="grid gap-1.5">
          <Label htmlFor="cursor-api-key">{t("settings.cursor.keyLabel")}</Label>
          <Input
            id="cursor-api-key"
            type="password"
            autoComplete="off"
            spellCheck={false}
            placeholder={t("settings.cursor.keyPlaceholder")}
            value={key}
            onChange={(event) => setKey(event.target.value)}
            className="w-72 font-mono"
          />
        </div>
        <Button
          type="submit"
          variant="secondary"
          disabled={!key.trim() || save.isPending}
        >
          {save.isPending && <LoaderCircle className="animate-spin" />}
          {t("settings.cursor.saveKey")}
        </Button>
      </form>
      <div className="flex flex-wrap items-center gap-2">
        <Button
          variant="secondary"
          disabled={waiting || start.isPending}
          onClick={() => start.mutate()}
        >
          {waiting || start.isPending ? (
            <LoaderCircle className="animate-spin" />
          ) : (
            <LogIn />
          )}
          {t("settings.cursor.signIn")}
        </Button>
        {state === "waiting" && url && (
          <button
            type="button"
            className="inline-flex items-center gap-1 text-ui text-brand-300 underline-offset-2 hover:underline"
            onClick={() => void window.agentbox.openExternal(url)}
          >
            <ExternalLink className="size-3.5" />
            {t("settings.cursor.openPage")}
          </button>
        )}
      </div>
      {waiting && (
        <p className="text-xs text-subtle">
          {state === "waiting"
            ? t("settings.cursor.waiting")
            : t("settings.cursor.starting")}
        </p>
      )}
      {state === "failed" && (
        <Notice>{login.data?.error || t("settings.cursor.failed")}</Notice>
      )}
      {save.error && <Notice>{errorMessage(save.error)}</Notice>}
      {start.error && <Notice>{errorMessage(start.error)}</Notice>}
      <p className="text-ui text-muted">
        {t.rich("settings.cursor.cliBody", { code: (c) => <Code>{c}</Code> })}
      </p>
      <CommandBox command={command} />
    </div>
  );
}

// GitHubLogin signs in through the daemon, which runs `gh auth login --web`
// where it runs: it shows gh's code, opens github.com/login/device, and the
// token arrives once the code is entered there. Nothing is pasted, and the
// user's own machine needs no gh.
function GitHubLogin({
  accounts,
  onSaved,
}: {
  accounts: T.GitHubAccount[];
  onSaved: () => Promise<void>;
}) {
  const t = useT();
  const [account, setAccount] = useState("");
  const [job, setJob] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);
  const opened = useRef<string | null>(null);
  const announced = useRef<string | null>(null);

  const start = useMutation({
    mutationFn: () => api.startGitHubLogin(account.trim() || undefined),
    onSuccess: (started) => {
      opened.current = null;
      setCopied(false);
      setJob(started.id);
    },
  });
  const login = useQuery({
    queryKey: ["github-login", job],
    queryFn: () => api.githubLogin(job!),
    enabled: job !== null,
    // The code appears a moment after the job starts, and the sign-in ends
    // whenever you get round to entering it.
    refetchInterval: (query) =>
      query.state.data && query.state.data.status !== "running" ? false : 1_000,
  });
  const cancel = useMutation({ mutationFn: () => api.cancelJob(job!) });
  // A sign-in outlives this component, as ClaudeLogin's does: pick a running
  // one back up rather than leave "already running" a dead end.
  const jobs = useQuery({
    queryKey: ["jobs"],
    queryFn: api.jobs,
    enabled: job === null,
  });
  useEffect(() => {
    if (job !== null) return;
    const running = jobs.data?.find(
      (j) => j.kind === "github-login" && j.status === "running",
    );
    if (running) setJob(running.id);
  }, [job, jobs.data]);

  const data = login.data;
  const code = data?.userCode;
  const verificationUri = data?.verificationUri;
  const copyCode = () => {
    if (!code) return;
    window.agentbox.copyText(code);
    setCopied(true);
  };
  // Copy the code and open GitHub's page as soon as there is a code, once: the
  // page asks for exactly what is on the clipboard.
  useEffect(() => {
    if (!code || !verificationUri || opened.current === code) return;
    opened.current = code;
    window.agentbox.copyText(code);
    setCopied(true);
    void window.agentbox.openExternal(verificationUri);
  }, [code, verificationUri]);
  // Say so once when it is saved, and refresh the accounts above.
  useEffect(() => {
    if (!job || data?.status !== "succeeded" || announced.current === job) return;
    announced.current = job;
    toast(t("settings.github.saved", { account: data.account, user: data.user ?? "" }));
    setAccount("");
    void onSaved();
  }, [job, data, onSaved, t]);

  const running = job !== null && (!data || data.status === "running");
  const error = start.error ?? cancel.error;
  const ended =
    data?.status === "succeeded"
      ? t("settings.github.saved", { account: data.account, user: data.user ?? "" })
      : data?.status === "cancelled"
        ? t("settings.githubLogin.cancelled")
        : data?.outcome === "expired"
          ? t("settings.githubLogin.expired")
          : data?.outcome === "denied"
            ? t("settings.githubLogin.denied")
            : data?.status === "failed"
              ? t("settings.githubLogin.failed")
              : null;

  return (
    <div
      className="grid gap-3"
      data-github-login={data?.outcome ?? data?.status ?? (job ? "running" : "idle")}
    >
      <p className="text-ui text-muted">{t("settings.github.intro")}</p>
      <div className="flex flex-wrap items-end gap-2">
        <div className="grid gap-1.5">
          <Label htmlFor="github-login-account">{t("settings.accounts.account")}</Label>
          <Input
            id="github-login-account"
            placeholder={accounts.length === 0 ? "default" : "work"}
            value={account}
            onChange={(event) => setAccount(event.target.value)}
            disabled={running}
            className="w-32 font-mono"
          />
        </div>
        <Button
          variant="primary"
          disabled={running || start.isPending}
          onClick={() => start.mutate()}
        >
          {running || start.isPending ? (
            <LoaderCircle className="animate-spin" />
          ) : (
            <LogIn />
          )}
          {accounts.length === 0
            ? t("settings.githubLogin.signIn")
            : t("settings.githubLogin.addAccount")}
        </Button>
        {running && (
          <Button
            variant="ghost"
            disabled={cancel.isPending}
            onClick={() => cancel.mutate()}
          >
            {t("common.cancel")}
          </Button>
        )}
      </div>

      {job && (
        <div className="grid gap-3 rounded-xl border border-line bg-surface-faint p-3.5">
          {running && code && (
            <div className="grid gap-2">
              <p className="text-ui text-secondary">
                {t("settings.githubLogin.enterCode")}
              </p>
              <div className="flex flex-wrap items-center gap-2">
                <span
                  className="select-all rounded-lg border border-line-strong bg-well px-3 py-1.5 font-mono text-2xl font-semibold text-primary"
                  data-github-code
                >
                  {code}
                </span>
                <Button
                  size="sm"
                  variant="secondary"
                  onClick={copyCode}
                >
                  {copied ? <Check className="text-emerald-400" /> : <Copy />}
                  {copied ? t("settings.githubLogin.copied") : t("settings.githubLogin.copy")}
                </Button>
                {verificationUri && (
                  <Button
                    size="sm"
                    variant="secondary"
                    onClick={() => void window.agentbox.openExternal(verificationUri)}
                  >
                    <ExternalLink />
                    {t("settings.githubLogin.open")}
                  </Button>
                )}
              </div>
              {verificationUri && (
                <p className="break-all text-xs text-subtle">
                  {t("settings.githubLogin.where", { url: verificationUri })}
                </p>
              )}
            </div>
          )}
          <div className="flex flex-wrap items-center gap-2 text-ui">
            {running ? (
              <LoaderCircle className="size-4 animate-spin text-brand-400" />
            ) : (
              <StepIcon
                status={data?.status === "succeeded" ? "ok" : "missing"}
                small
              />
            )}
            <span className="min-w-0 text-secondary">
              {ended ??
                (code
                  ? t("settings.githubLogin.waiting")
                  : t("settings.githubLogin.starting"))}
            </span>
            {!running && data?.status !== "succeeded" && (
              <Button
                size="sm"
                variant="secondary"
                className="ml-auto"
                disabled={start.isPending}
                onClick={() => start.mutate()}
              >
                <RefreshCw />
                {data?.outcome === "expired"
                  ? t("settings.githubLogin.newCode")
                  : t("settings.githubLogin.tryAgain")}
              </Button>
            )}
          </div>
          {data?.status === "failed" && data.outcome !== "expired" && (
            <p className="text-xs text-subtle">
              {data.outcome === "denied"
                ? t("settings.githubLogin.deniedHint")
                : data.error}
            </p>
          )}
        </div>
      )}
      {error && <Notice>{errorMessage(error)}</Notice>}
    </div>
  );
}

// GeminiAccount is Gemini CLI's accounts: a Google sign-in, run by the daemon
// as Claude Code's login is (ClaudeLogin with geminiLoginFlow), or a Gemini
// API key pasted here, as Codex's is.
function GeminiAccount({ command }: { command: string }) {
  const t = useT();
  const queryClient = useQueryClient();
  const auth = useQuery({ queryKey: ["auth"], queryFn: api.auth });
  const accounts = auth.data?.geminiAccounts ?? [];
  const signedIn = auth.data?.gemini === true;
  const refresh = async () => {
    await Promise.all(
      ["auth", "setup", "settings", "chatRunners"].map((k) =>
        queryClient.invalidateQueries({ queryKey: [k] }),
      ),
    );
  };
  return (
    <div className="grid gap-3">
      <div className="flex flex-wrap items-center gap-2 text-ui">
        <StepIcon status={signedIn ? "ok" : "optional"} small />
        <span className="text-secondary">
          {signedIn
            ? auth.data?.geminiEmail
              ? t("settings.gemini.signedInAs", { email: auth.data.geminiEmail })
              : t("settings.gemini.signedInPlain")
            : t("settings.gemini.notSignedIn")}
        </span>
      </div>
      <ToolAccountList tool="gemini" accounts={accounts} />
      <ClaudeLogin accounts={accounts} onSaved={refresh} flow={geminiLoginFlow} />
      <ToolKeyForm tool="gemini" accounts={accounts} />
      <p className="text-ui text-muted">
        {t.rich("settings.gemini.cliBody", { code: (c) => <Code>{c}</Code> })}
      </p>
      <CommandBox command={command} />
    </div>
  );
}

// CopilotAccount is GitHub Copilot CLI's accounts: a GitHub token with
// Copilot access pasted here, as Codex's key is. Copilot's own `copilot login`
// keeps its token in the OS keychain, out of AgentBox's reach, so there is no
// sign-in to run; the command line can take the GitHub CLI's token.
function CopilotAccount({ command }: { command: string }) {
  const t = useT();
  const auth = useQuery({ queryKey: ["auth"], queryFn: api.auth });
  const accounts = auth.data?.copilotAccounts ?? [];
  const signedIn = auth.data?.copilot === true;
  return (
    <div className="grid gap-3">
      <div className="flex flex-wrap items-center gap-2 text-ui">
        <StepIcon status={signedIn ? "ok" : "optional"} small />
        <span className="text-secondary">
          {signedIn
            ? auth.data?.copilotUser
              ? t("settings.copilot.signedInAs", { user: auth.data.copilotUser })
              : t("settings.copilot.signedInPlain")
            : t("settings.copilot.notSignedIn")}
        </span>
      </div>
      <ToolAccountList tool="copilot" accounts={accounts} />
      <ToolKeyForm tool="copilot" accounts={accounts} />
      <p className="text-ui text-muted">
        {t.rich("settings.copilot.cliBody", { code: (c) => <Code>{c}</Code> })}
      </p>
      <CommandBox command={command} />
    </div>
  );
}

// GitHubAccounts lists the stored GitHub logins and adds more. A project uses
// the account it picked on its own page; agents of the other projects use the
// default one.
export function GitHubAccounts({ accounts }: { accounts: T.GitHubAccount[] }) {
  const t = useT();
  const queryClient = useQueryClient();
  const projects = useQuery({ queryKey: ["projects"], queryFn: api.projects });
  const notDefault = (projects.data ?? []).filter((p) => p.githubAccount);
  const [token, setToken] = useState("");
  const [account, setAccount] = useState("");
  const [pasting, setPasting] = useState(false);
  const refresh = async () => {
    await queryClient.invalidateQueries({ queryKey: ["setup"] });
    await queryClient.invalidateQueries({ queryKey: ["auth"] });
    await queryClient.invalidateQueries({ queryKey: ["projects"] });
  };
  const save = useMutation({
    mutationFn: () => api.saveGitHubToken(token, account.trim() || undefined),
    onSuccess: async (result) => {
      toast(
        t("settings.github.saved", {
          account: account.trim() || "default",
          user: result.user,
        }),
      );
      setToken("");
      setAccount("");
      await refresh();
    },
  });
  const makeDefault = useMutation({
    mutationFn: (name: string) => api.setDefaultGitHubAccount(name),
    onSuccess: async (_, name) => {
      toast(t("settings.accounts.newAgentsUse", { name }));
      await refresh();
    },
  });
  // The account being renamed, and the name it is getting.
  const [renaming, setRenaming] = useState<string | null>(null);
  const [newName, setNewName] = useState("");
  const startRename = (name: string) => {
    rename.reset();
    setRenaming(name);
    setNewName(name);
  };
  const rename = useMutation({
    mutationFn: ({ from, to }: { from: string; to: string }) =>
      api.renameGitHubAccount(from, to),
    onSuccess: async (got) => {
      setRenaming(null);
      const carried = [
        got.projects.length > 0 &&
          t("settings.accounts.nProjects", { count: got.projects.length }),
        got.agents.length > 0 &&
          t("settings.accounts.nAgents", { count: got.agents.length }),
      ].filter((x): x is string => !!x);
      toast(t("settings.accounts.renamed", { old: got.old, name: got.name }), {
        description:
          (carried.length > 0
            ? `${t("settings.accounts.movedWithIt", { what: formatList(carried) })} `
            : "") + t("settings.github.keepToken"),
      });
      // The Pull requests tab and the fleet name the account they read with.
      await Promise.all([
        refresh(),
        queryClient.invalidateQueries({ queryKey: ["agents"] }),
        queryClient.invalidateQueries({ queryKey: ["pulls"] }),
        queryClient.invalidateQueries({ queryKey: ["fleet"] }),
      ]);
    },
  });
  const remove = useMutation({
    mutationFn: (name: string) => api.removeGitHubAccount(name),
    onSuccess: async (_, name) => {
      toast(t("settings.github.removed", { name }), {
        description: t("settings.accounts.removedNote"),
      });
      await refresh();
    },
  });
  const error = save.error ?? makeDefault.error ?? remove.error ?? rename.error;

  return (
    <div className="grid gap-3">
      {accounts.length > 0 && (
        <p className="text-ui text-subtle">
          {t("settings.accounts.defaultReaches")}
          {notDefault.length > 0 &&
            ` ${t("settings.accounts.theRest", { names: notDefault.map((p) => p.name).join(", ") })}`}
        </p>
      )}
      {accounts.length > 0 && (
        <ul className="grid gap-1.5" aria-label={t("settings.github.list")}>
          {accounts.map((acc) => (
            <li
              key={acc.name}
              data-github-account={acc.name}
              className="flex flex-wrap items-center gap-2 rounded-xl border border-line bg-surface-faint py-1.5 pl-3 pr-1.5"
            >
              <KeyRound className="size-3.5 shrink-0 text-subtle" />
              {renaming === acc.name ? (
                <form
                  className="flex min-w-0 items-center gap-1"
                  onSubmit={(event) => {
                    event.preventDefault();
                    const to = newName.trim();
                    if (to === acc.name) setRenaming(null);
                    else rename.mutate({ from: acc.name, to });
                  }}
                >
                  <Input
                    aria-label={t("settings.accounts.newNameFor", { name: acc.name })}
                    value={newName}
                    onChange={(event) => setNewName(event.target.value)}
                    onKeyDown={(event) => {
                      if (event.key === "Escape") setRenaming(null);
                    }}
                    disabled={rename.isPending}
                    autoFocus
                    className="h-7 w-32 font-mono text-ui"
                  />
                  <Button
                    type="submit"
                    size="sm"
                    disabled={rename.isPending || newName.trim() === ""}
                  >
                    {t("common.rename")}
                  </Button>
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    disabled={rename.isPending}
                    onClick={() => setRenaming(null)}
                  >
                    {t("common.cancel")}
                  </Button>
                </form>
              ) : (
                <span className="truncate font-mono text-ui text-secondary">
                  {acc.name}
                </span>
              )}
              {acc.login && (
                <span className="truncate text-caption text-subtle">
                  {acc.login}
                </span>
              )}
              {acc.default && <Badge variant="brand">{t("settings.accounts.badgeDefault")}</Badge>}
              <div className="ml-auto flex items-center gap-1">
                {!acc.default && (
                  <Button
                    size="sm"
                    variant="ghost"
                    disabled={makeDefault.isPending}
                    onClick={() => makeDefault.mutate(acc.name)}
                  >
                    {t("settings.accounts.makeDefault")}
                  </Button>
                )}
                <Button
                  size="icon-sm"
                  variant="ghost"
                  aria-label={t("settings.accounts.renameAccount", { name: acc.name })}
                  disabled={rename.isPending}
                  onClick={() => startRename(acc.name)}
                >
                  <Pencil />
                </Button>
                <Button
                  size="icon-sm"
                  variant="ghost"
                  aria-label={t("settings.accounts.removeAccount", { name: acc.name })}
                  disabled={remove.isPending}
                  onClick={() => remove.mutate(acc.name)}
                >
                  <Trash2 />
                </Button>
              </div>
            </li>
          ))}
        </ul>
      )}
      <GitHubLogin accounts={accounts} onSaved={refresh} />
      <div className="grid gap-2">
        <button
          type="button"
          onClick={() => setPasting((open) => !open)}
          aria-expanded={pasting}
          className="flex w-fit items-center gap-1.5 text-xs text-subtle transition hover:text-tertiary"
        >
          <ChevronDown
            className={cn(
              "size-3.5 transition-transform",
              pasting && "rotate-180",
            )}
          />
          {t("settings.github.useToken")}
        </button>
        {pasting && (
          <form
            className="grid gap-2"
            onSubmit={(event) => {
              event.preventDefault();
              save.mutate();
            }}
          >
            <p className="text-ui text-muted">
              {t.rich("settings.github.tokenIntro", { code: (c) => <Code>{c}</Code> })}
            </p>
            <div className="flex flex-wrap items-end gap-2">
              <div className="grid gap-1.5">
                <Label htmlFor="github-account-name">{t("settings.accounts.account")}</Label>
                <Input
                  id="github-account-name"
                  placeholder={accounts.length === 0 ? "default" : "work"}
                  value={account}
                  onChange={(event) => setAccount(event.target.value)}
                  className="w-32 font-mono"
                />
              </div>
              <div className="grid min-w-48 flex-1 gap-1.5">
                <Label htmlFor="github-account-token">{t("settings.accounts.token")}</Label>
                <Input
                  id="github-account-token"
                  type="password"
                  placeholder={t("settings.github.tokenPlaceholder")}
                  value={token}
                  onChange={(event) => setToken(event.target.value)}
                  className="font-mono"
                />
              </div>
              <Button
                type="submit"
                variant="primary"
                disabled={!token.trim() || save.isPending}
              >
                {save.isPending ? (
                  <LoaderCircle className="animate-spin" />
                ) : (
                  <KeyRound />
                )}
                {t("common.save")}
              </Button>
            </div>
          </form>
        )}
      </div>
      <p className="text-xs text-subtle">
        {t("settings.github.note")}
      </p>
      {error && <Notice>{errorMessage(error)}</Notice>}
    </div>
  );
}

// GitLabSettings turns GitLab on as a forge (off until it has run against a
// real gitlab.com repository) and keeps a token per GitLab host: gitlab.com
// or a self-hosted GitLab. A project's remote picks the host, so there is no
// account for a project to choose (internal/forges).
function GitLabSettings() {
  const t = useT();
  const queryClient = useQueryClient();
  const settings = useQuery({ queryKey: ["settings"], queryFn: api.settings });
  const auth = useQuery({ queryKey: ["auth"], queryFn: api.auth });
  const hosts = auth.data?.gitlabHosts ?? [];
  const [host, setHost] = useState("");
  const [token, setToken] = useState("");
  const refresh = async () => {
    await queryClient.invalidateQueries({ queryKey: ["auth"] });
    await queryClient.invalidateQueries({ queryKey: ["pulls"] });
  };
  const toggle = useMutation({
    mutationFn: (forgeGitLab: boolean) => api.updateSettings({ forgeGitLab }),
    onSuccess: async (next) => {
      queryClient.setQueryData(["settings"], next);
      await refresh();
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
  const save = useMutation({
    mutationFn: () => api.saveGitLabToken(host.trim() || "gitlab.com", token),
    onSuccess: async (result) => {
      toast(t("settings.gitlab.saved", { host: host.trim() || "gitlab.com", user: result.user }));
      setHost("");
      setToken("");
      await refresh();
    },
  });
  const remove = useMutation({
    mutationFn: (name: string) => api.removeGitLabToken(name),
    onSuccess: async (_, name) => {
      toast(t("settings.gitlab.removed", { host: name }));
      await refresh();
    },
  });
  const on = toggle.isPending ? toggle.variables : (settings.data?.forgeGitLab ?? false);
  const error = save.error ?? remove.error;
  return (
    <SettingRow
        label={t("settings.entry.gitlab.label")}
        description={t("settings.gitlab.description")}
        details={t("settings.gitlab.details")}
        control={
          <Switch
            data-forge-gitlab
            aria-label={t("settings.entry.gitlab.label")}
            disabled={settings.data === undefined}
            checked={on}
            onCheckedChange={(next) => toggle.mutate(next)}
          />
        }
      >
      {hosts.length > 0 && (
        <ul className="grid gap-1.5" aria-label={t("settings.gitlab.list")}>
          {hosts.map((h) => (
            <li
              key={h.host}
              data-gitlab-host={h.host}
              className="flex flex-wrap items-center gap-2 rounded-xl border border-line bg-surface-faint py-1.5 pl-3 pr-1.5"
            >
              <KeyRound className="size-3.5 shrink-0 text-subtle" />
              <span className="min-w-0 truncate font-mono text-ui text-secondary">{h.host}</span>
              {h.login && <span className="truncate text-caption text-subtle">{h.login}</span>}
              <div className="ml-auto flex items-center gap-1">
                <Button
                  size="icon-sm"
                  variant="ghost"
                  aria-label={t("settings.gitlab.removeHost", { host: h.host })}
                  disabled={remove.isPending}
                  onClick={() => remove.mutate(h.host)}
                >
                  <Trash2 />
                </Button>
              </div>
            </li>
          ))}
        </ul>
      )}
      <form
        className="grid gap-2"
        onSubmit={(event) => {
          event.preventDefault();
          save.mutate();
        }}
      >
        <p className="text-ui text-muted">
          {t.rich("settings.gitlab.tokenIntro", { code: (c) => <Code>{c}</Code> })}
        </p>
        <div className="flex flex-wrap items-end gap-2">
          <div className="grid gap-1.5">
            <Label htmlFor="gitlab-host">{t("settings.gitlab.host")}</Label>
            <Input
              id="gitlab-host"
              placeholder="gitlab.com"
              value={host}
              onChange={(event) => setHost(event.target.value)}
              className="w-48 font-mono"
            />
          </div>
          <div className="grid min-w-48 flex-1 gap-1.5">
            <Label htmlFor="gitlab-token">{t("settings.accounts.token")}</Label>
            <Input
              id="gitlab-token"
              type="password"
              placeholder="glpat-…"
              value={token}
              onChange={(event) => setToken(event.target.value)}
              className="font-mono"
            />
          </div>
          <Button type="submit" variant="primary" disabled={!token.trim() || save.isPending}>
            {save.isPending ? <LoaderCircle className="animate-spin" /> : <KeyRound />}
            {t("common.save")}
          </Button>
        </div>
      </form>
      <p className="text-xs text-subtle">{t("settings.gitlab.note")}</p>
      {error && <Notice>{errorMessage(error)}</Notice>}
    </SettingRow>
  );
}

export { appendOutput };

// HostSetup runs `agentbox host setup` as root, from the app: pkexec asks for
// the password in the desktop's own dialog, and the output arrives here as it
// is printed. The command for a terminal stays, for a machine with no password
// dialog to show — a server, or a desktop without a polkit agent — and for a
// run that failed.
//
// One run fixes Incus and the user mapping both, so there is one of these, on
// the Incus step; the user mapping points at it.
//
// On a Mac, and on Linux, where AgentBox runs in a VM of its own, this sets
// that VM up instead (`agentbox vm init`, no password). A Linux machine set
// up to run agents itself, before AgentBox ran in a VM on Linux, isn't
// offered host setup again: Setup's Move to a VM is its way on, and the
// command stays, for a terminal, only so nothing breaks before it moves.
function HostSetup({
  agentbox,
  onRun,
}: {
  agentbox: string;
  onRun: () => void;
}) {
  const t = useT();
  const queryClient = useQueryClient();
  const status = useQuery({
    queryKey: ["host-setup"],
    queryFn: () => window.agentbox.hostSetup.status(),
    refetchInterval: 2_000,
  });
  const [lines, setLines] = useState<string[]>([]);

  useEffect(
    () =>
      window.agentbox.hostSetup.onOutput((text) =>
        setLines((prev) => appendOutput(prev, text)),
      ),
    [],
  );

  const run = useMutation({
    mutationFn: () => window.agentbox.hostSetup.run(),
    onMutate: () => {
      setLines([]);
      // Keeps this step open once it has gone green, so the log stays readable.
      onRun();
    },
    onSuccess: async (result) => {
      toast(
        mac ? t("settings.hostSetup.doneVM") : t("settings.hostSetup.doneHost"),
        {
          description: mac
            ? t("settings.hostSetup.doneVMNote")
            : result.restarted
              ? t("settings.hostSetup.doneHostRestarted")
              : t("settings.hostSetup.doneHostLater"),
        },
      );
      await queryClient.invalidateQueries({ queryKey: ["setup"] });
    },
  });

  // On a Mac, AgentBox runs in a Linux VM, and this sets the VM up instead:
  // `agentbox vm init`, with no password to ask for. So on Linux.
  const linux = status.data?.linux ?? null;
  const mac = status.data?.vm != null || linux?.mode === "vm";
  const busy = run.isPending || status.data?.running === true;
  // On Windows, host setup is `agentbox wsl init`, in AgentBox's WSL distro,
  // which needs no password either (D94).
  const wsl = status.data?.wsl != null;
  // A machine that can't run a VM has no move to make: Incus here is the way.
  if (linux?.mode === "host" && !linux.kvm && !kvmFixable(linux)) {
    return (
      <div className="grid gap-2" data-host-setup="no-kvm">
        <p className="text-ui text-muted">{t("settings.hostSetup.noKVMHere")}</p>
        <CommandBox command={`sudo ${agentbox} host setup`} />
        <details className="text-xs text-subtle">
          <summary className="w-fit cursor-pointer hover:text-secondary">{t("settings.hostSetup.whyNotVM")}</summary>
          <p className="mt-1.5 leading-relaxed">{t("vm.run.noKVM")}</p>
        </details>
      </div>
    );
  }
  if (linux?.mode === "host") {
    return (
      <div className="grid gap-2" data-host-setup="moving">
        <p className="text-ui text-muted">
          {t("settings.hostSetup.moving")}
        </p>
        <CommandBox command={`sudo ${agentbox} host setup`} />
      </div>
    );
  }
  const noDialog =
    status.data !== undefined && !mac && !wsl && status.data.pkexec === null;
  return (
    <div
      className="grid gap-2"
      data-host-setup={noDialog ? "terminal" : "button"}
    >
      <p className="text-ui text-muted">
        {mac
          ? t("settings.hostSetup.introVM")
          : wsl
            ? t("settings.hostSetup.introWSL")
            : t("settings.hostSetup.introHost")}
      </p>
      {!noDialog && (
        <div className="flex flex-wrap items-center gap-2">
          <Button
            variant="primary"
            disabled={busy}
            onClick={() => run.mutate()}
          >
            {busy ? <LoaderCircle className="animate-spin" /> : <ShieldCheck />}
            {mac ? t("settings.hostSetup.setUpVM") : t("settings.hostSetup.setUpHost")}
          </Button>
          <span className="text-xs text-subtle">
            {busy
              ? mac
                ? t("settings.hostSetup.busyVM")
                : t("settings.hostSetup.busyHost")
              : mac || wsl
                ? t("settings.hostSetup.noPassword")
                : t("settings.hostSetup.asksPassword")}
          </span>
        </div>
      )}
      {(lines.length > 0 || busy) && (
        <SetupLog lines={lines} label={t("settings.hostSetup.log")} />
      )}
      {run.error && <Notice>{errorMessage(run.error)}</Notice>}
      {(noDialog || run.error) && (
        <div className="grid gap-2">
          <p className="text-ui text-muted">
            {noDialog
              ? t("settings.hostSetup.noPkexec")
              : mac || wsl
                ? t("settings.hostSetup.terminal")
                : t("settings.hostSetup.terminalSudo")}
          </p>
          <CommandBox
            command={
              mac
                ? `${agentbox} vm init`
                : wsl
                  ? "agentbox wsl init"
                  : `sudo ${agentbox} host setup`
            }
          />
        </div>
      )}
    </div>
  );
}

// SetupLog is a setup command's output as it arrives, kept scrolled to its end,
// with its "==>" steps picked out.
export function SetupLog({ lines, label }: { lines: string[]; label: string }) {
  const log = useRef<HTMLDivElement>(null);
  useEffect(() => {
    log.current?.scrollTo({ top: log.current.scrollHeight });
  }, [lines]);
  return (
    <div
      ref={log}
      data-host-setup-log
      aria-label={label}
      className="h-64 overflow-auto rounded-xl border border-line bg-well p-3.5 font-mono text-caption leading-relaxed text-subtle"
    >
      {lines.map((line = "", i) => (
        <div
          key={i}
          className={cn(
            "whitespace-pre-wrap break-all",
            line.startsWith("==>") && "text-secondary",
          )}
        >
          {line.startsWith("==>") ? (
            <>
              <span className="text-brand-400">==&gt;</span>
              {line.slice(3)}
            </>
          ) : (
            line || " "
          )}
        </div>
      ))}
    </div>
  );
}

export function CommandBox({ command }: { command: string }) {
  const t = useT();
  const [copied, setCopied] = useState(false);
  return (
    <div className="flex items-center gap-2 rounded-xl border border-line-strong bg-well py-1.5 pl-3.5 pr-1.5 font-mono text-ui text-secondary">
      <span className="select-none text-faint">$</span>
      <span className="min-w-0 flex-1 truncate" title={command}>
        {command}
      </span>
      <Button
        size="icon-sm"
        variant="ghost"
        aria-label={t("settings.commandBox.copy")}
        onClick={() => {
          window.agentbox.copyText(command);
          setCopied(true);
          setTimeout(() => setCopied(false), 1500);
        }}
      >
        {copied ? <Check className="text-emerald-400" /> : <Copy />}
      </Button>
    </div>
  );
}

// dependsOn is the step each one can't start before: the daemon checks the
// user mapping and the base image only once Incus answers.
const dependsOn: Record<string, string> = { host: "incus", image: "incus" };

// SetupChecklist is Setup's one list of what's left, in order: the steps done
// fold to a line, the first one still to do is the next step, open with what
// to do about it, and one waiting on another says which. The checks run again
// every few seconds (SettingsView's queries), so it moves on by itself.
function SetupChecklist({
  steps,
  open,
  onWizard,
}: {
  steps: Step[];
  // open names steps to keep open, done or not: a build or a host setup
  // started here, whose log should stay readable.
  open: string[];
  onWizard: () => void;
}) {
  const t = useT();
  const [unfolded, setUnfolded] = useState<string[]>([]);
  const byId = new Map(steps.map((step) => [step.id, step]));
  const waitsFor = (step: Step) => {
    const dep = byId.get(dependsOn[step.id] ?? "");
    return dep && !usable(dep.status) ? dep : undefined;
  };
  const next = steps.find(
    (step) => step.status !== "checking" && !usable(step.status) && !waitsFor(step),
  );
  const done = steps.filter((step) => usable(step.status)).length;
  return (
    <div className="grid gap-3" data-setup-checklist>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 px-1">
        <span
          className="text-ui tabular-nums text-muted"
          data-setup-progress={`${done}/${steps.length}`}
        >
          {t("settings.checklist.progress", { done, total: steps.length })}
        </span>
        <Button variant="ghost" size="sm" className="ml-auto" onClick={onWizard}>
          <Wand />
          {t("settings.setup.runAgain")}
        </Button>
      </div>
      <ol className="overflow-hidden rounded-xl border border-line bg-surface/40">
        {steps.map((step) => {
          const isNext = step === next;
          const after = waitsFor(step);
          const expanded =
            isNext ||
            background(step.status) ||
            open.includes(step.id) ||
            unfolded.includes(step.id);
          const toggle = () =>
            setUnfolded((was) =>
              was.includes(step.id) ? was.filter((id) => id !== step.id) : [...was, step.id],
            );
          return (
            <li
              key={step.id}
              data-setup-step={step.id}
              data-status={step.status}
              data-next-step={isNext || undefined}
              className={cn(
                "border-b border-line-faint last:border-b-0",
                isNext && "border-l-[3px] border-l-amber-400 bg-surface-raised",
              )}
            >
              <button
                type="button"
                disabled={isNext || !step.body}
                onClick={toggle}
                aria-expanded={step.body ? expanded : undefined}
                className={cn(
                  "flex w-full min-w-0 items-center gap-3 px-4 py-3 text-left text-ui transition enabled:hover:bg-surface",
                  after && "opacity-60",
                )}
              >
                {after ? (
                  <CircleDashed className="size-4 shrink-0 text-subtle" />
                ) : (
                  <StepIcon status={step.status} small />
                )}
                <span
                  className={cn(
                    "min-w-0 flex-1 truncate",
                    isNext ? "font-semibold text-title" : "text-secondary",
                  )}
                >
                  {isNext ? t("settings.checklist.next", { step: step.title }) : step.title}
                </span>
                {isNext ? (
                  <span className="shrink-0 text-caption font-medium text-amber-300">
                    {t("settings.checklist.nextBadge")}
                  </span>
                ) : after ? (
                  <span className="shrink-0 text-xs text-subtle">
                    {t("settings.checklist.after", { step: after.title })}
                  </span>
                ) : (
                  step.detail && (
                    <span
                      className={cn(
                        "min-w-0 max-w-[50%] truncate text-xs",
                        usable(step.status) ? "text-emerald-300/80" : "text-subtle",
                      )}
                      title={step.detail}
                    >
                      {step.detail}
                    </span>
                  )
                )}
              </button>
              {expanded && !after && (
                <div className="grid gap-3 px-4 pb-4 pl-11">
                  <p className="text-ui text-muted">{step.description}</p>
                  {isNext && step.detail && (
                    <p className="break-words text-xs text-subtle">{step.detail}</p>
                  )}
                  {step.body}
                </div>
              )}
            </li>
          );
        })}
      </ol>
      <p className="px-1 text-ui text-muted">
        {next || done < steps.length
          ? t("settings.checklist.leadMeanwhile")
          : t("settings.checklist.allDone")}
      </p>
    </div>
  );
}

// StepBadge says where a step stands, beside its title. "optional" is only
// for a step that is: a skippable one that's missing, such as the Claude Code
// login agents can't run without, says it isn't set up.
function StepBadge({ step }: { step: Step }) {
  const t = useT();
  if (step.status === "warn")
    return <Badge variant="warning">{t("settings.setup.badgeCheck")}</Badge>;
  if (step.status === "optional")
    return <Badge>{t("settings.setup.badgeOptional")}</Badge>;
  if (background(step.status))
    return <Badge>{step.status === "building" ? t("settings.setup.badgeBuilding") : t("settings.setup.badgeUpdating")}</Badge>;
  if (step.status === "ok" || step.status === "checking") return null;
  if (step.optional)
    return <Badge variant="warning">{t("settings.setup.badgeNotSetUp")}</Badge>;
  return (
    <Badge variant="warning">
      {step.status === "outdated" ? t("settings.setup.badgeOutdated") : t("settings.setup.badgeNeeded")}
    </Badge>
  );
}

function ChecklistStep({
  step,
  alwaysShow,
}: {
  step: Step;
  alwaysShow?: boolean;
}) {
  const ok = step.status === "ok";
  return (
    <div className="min-w-0" data-setup-step={step.id} data-status={step.status}>
      <Panel
        className={cn(
          "p-4 transition",
          !ok &&
            !step.optional &&
            step.status !== "checking" &&
            !background(step.status) &&
            "border-amber-400/15",
        )}
      >
        <div className="flex items-start gap-3.5">
          <span className="mt-0.5 flex size-7 shrink-0 items-center justify-center rounded-full bg-surface ring-1 ring-inset ring-line">
            <StepIcon status={step.status} />
          </span>
          <div className="min-w-0 flex-1">
            <div className="flex items-center gap-2">
              <h3 className="text-body font-semibold text-primary">
                {step.title}
              </h3>
              <StepBadge step={step} />
            </div>
            <p className="mt-0.5 text-ui text-muted">{step.description}</p>
            {step.detail && (
              <p
                className={cn(
                  "mt-1.5 break-words text-xs",
                  ok ? "text-emerald-300/80" : "text-subtle",
                )}
              >
                {step.detail}
              </p>
            )}
            {step.body && (!ok || alwaysShow) && (
              <div className="mt-3">{step.body}</div>
            )}
          </div>
        </div>
      </Panel>
    </div>
  );
}
