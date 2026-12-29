import { goBack, goForward, sameStructure, startHistory, visit } from "./lib/navHistory";
import { keyDirection, mouseDirection, type NavDirection, type NavKey } from "./lib/navInput";
import { startPresence, usePresence } from "./lib/presence";
import { loadHere, setHere, startHere } from "./lib/here";
import { useChosenSession } from "./lib/sessions";
import { isLeadRef } from "./lib/pages";
import { useQuery, useQueryClient, type InfiniteData } from "@tanstack/react-query";
import { useCallback, useEffect, useRef, useState } from "react";
import { toast } from "sonner";
import { AddProjectDialog } from "./components/AddProjectDialog";
import { AgentView } from "./components/AgentView";
import { closeSettingsEvent, openSettingsEvent, openSettingsSection, rememberSection } from "./components/SettingsPage";
import { openProjectEvent } from "./components/chat/ProjectMessageCard";
import { openAgentEvent } from "./components/chat/AgentPermissionCard";
import { isSearchShortcut, SearchModal } from "./components/SearchModal";
import { openSearch, searchState, toggleSearch } from "./lib/searchOpen";
import { ErrorReports } from "./components/ErrorReports";
import { SnapComposer } from "./components/SnapComposer";
import { DashboardPanel } from "./components/dashboard/DashboardPanel";
import { HomeChatPanel } from "./components/HomeChatPanel";
import { openHomeChatEvent } from "./lib/doctor";
import { MediaView } from "./components/media/MediaView";
import { ConfirmDialog } from "./components/ConfirmDialog";
import { MediaPlace } from "./components/MediaPlace";
import { MediaViewer } from "./components/media/MediaParts";
import { NoticeToast } from "./components/Notifications";
import { PageArrivals } from "./components/pages/PageArrivals";
import { PagePreviewHost } from "./components/pages/PagePreview";
import { markSeen as markNoticesSeen, noticeKind, noticeText, noticeView } from "./lib/notifications";
import { projectLabel } from "./lib/projectName";
import type * as T from "../shared/api";
import { NewAgentDialog } from "./components/NewAgentDialog";
import { ProjectView } from "./components/ProjectView";
import { usePrefetchProjectIcons } from "./components/ProjectIcon";
import { PastAgentView } from "./components/PastAgents";
import { SettingsView } from "./components/SettingsView";
import { useKeepAwake } from "./lib/keepAwake";
import { SidebarV2 } from "./components/v2/SidebarV2";
import { NewTaskDialog } from "./components/v2/NewTaskDialog";
import { CompareView } from "./components/groups/CompareView";
import { FanOutDialog } from "./components/groups/FanOutDialog";
import { onOpenCompare } from "./lib/groups";
import { ShortcutSheet } from "./components/v2/ShortcutSheet";
import { TourHost } from "./components/v2/Tour";
import { isNewTaskShortcut, toggleNewTask } from "./lib/newTask";
import { HomeStatusV2 } from "./components/v2/PagesV2";
import { cycleRegion, isBackToLeadShortcut, isSettingsShortcut, isSheetShortcut, toggleSheet } from "./lib/shortcuts";
import { cn, onMac } from "./lib/utils";
import { AgentReviewCard, ReviewV2 } from "./components/v2/ReviewV2";
import { RightPanelHost } from "./components/v2/RightPanel";
import { aiLabel } from "./components/state";
import { TopBar } from "./components/TopBar";
import { VMSetup } from "./components/VMSetup";
import { LinuxVMSetup, MovePrompt } from "./components/RunInVM";
import { WhatsNewDialog } from "./components/WhatsNewDialog";
import { settleDots } from "./components/FeatureDot";
import { WSLSetup } from "./components/WSLSetup";
import { Notice } from "./components/ui/card";
import { BuiltWithBadgeOffer } from "./components/BuiltWithBadgeOffer";
import { NewModelNotice } from "./components/NewModelNotice";
import { StartingNotice } from "./components/StartingNotice";
import { RestartHoldNotice } from "./components/RestartHoldNotice";
import { StaleDaemonNotice, useStaleDaemon } from "./components/StaleDaemonNotice";
import { UncopiedMigrationNotice } from "./components/UncopiedMigrationNotice";
import { api, isProjectChat, overview } from "./lib/api";
import { t as tNow, useT } from "./lib/i18n";
import { useReadyAlerts } from "./lib/useReadyAlerts";
import { useSessionAlerts } from "./lib/useSessionAlerts";
import { chooseSession } from "./lib/sessions";
import { HomeProject } from "../shared/api";
import { launchArrival, tourFirst, tourState } from "./lib/tours";
import { agentPanelKind } from "./lib/tabs";
import { onList, openAgentChat, openPanelOn, panelTarget, usePanel, type PanelState } from "./lib/rightPanel";
import { usingDesktop } from "./lib/pip";
import { chatOf } from "./components/v2/PanelButton";
import { resetChatEvents } from "./lib/chat";
import { onNotification, useConnection } from "./lib/events";
import { chatLabel } from "./lib/agentStatus";
import { reviewHeadKey, questionsKey } from "./lib/inboxPages";
import { mayNotify, type Kind } from "./lib/notifyPrefs";
import { playReadySound, useReviewing } from "./lib/reviewAlert";
import { useShownAgent } from "./lib/useShownAgent";
import type { AgentPlaceName, ProjectPlaceName } from "./lib/tabs";
import { requestReveal } from "./lib/reveal";
import type { SearchTarget } from "./lib/search";
import { setupCard } from "./lib/setup";
import { useMachineRun } from "./lib/machineRun";
import { machineState, showFirstRun } from "./lib/firstRun";
import { useWSLAutoSetup } from "./lib/wslSetup";
import { FirstRun, firstRunMark, setFirstRunMark } from "./components/FirstRun";
import { useHostTheme } from "./lib/theme";
import { useCustomization } from "./lib/customization";
import { lastSeenVersion, markSeen, shouldShowAutomatically } from "./lib/whatsnew";
import { leadsAlerts, reportRoute } from "./lib/windows";
import { WorkPage } from "./components/WorkView";
import { markOpen } from "./lib/appTiming";
import { RecapView } from "./components/RecapView";
import { ReplayHost } from "./components/replay/Replay";
import type { WorkFilter } from "./lib/work";
import { OfficeView } from "./components/office/OfficeView";
import { CockpitView, isCockpitEscape } from "./components/cockpit/CockpitView";

export type View =
  | { kind: "home" }
  | { kind: "homeChat" }
  | { kind: "media" }
  | { kind: "settings" }
  // from: "office" when opened from the Office, whose way back is to it.
  | { kind: "project"; project: string; tab?: ProjectPlaceName; from?: "office" }
  | { kind: "agent"; ref: string; tab?: AgentPlaceName; from?: "office" }
  // Everything agents did, live and past, of every project or project's,
  // opened on filter (components/WorkView).
  | { kind: "work"; project?: string; filter?: WorkFilter }
  // The user's week with AgentBox, opened from Work (components/RecapView).
  | { kind: "recap" }
  // A past agent (ref), read in its chat.
  | { kind: "pastAgents"; ref: string }
  // A group of agents given one task, side by side (components/groups).
  | { kind: "group"; id: string }
  // The Office (lib/uiOffice.ts): a 3D room with a desk for every agent.
  | { kind: "office" }
  // Cockpit mode (components/cockpit), experimental behind
  // Settings.cockpitMode: every project's lead and agent at once.
  | { kind: "cockpit" };

// initial is the view the window opens on: Home, or where this window was when
// the app last closed, or what was opened in a new window (lib/windows.ts); in
// the dev preview (dev/preview.tsx's ?app=), where a scenario points.
// Two views are the same page unless more than an inner tab differs.
const sameView = (a: View, b: View) => sameStructure(a, b, ["tab"]);

export function App({ initial }: { initial?: View } = {}) {
  const t = useT();
  const [view, setView] = useState<View>(initial ?? { kind: "home" });
  // This window's back and forward (lib/navHistory.ts): every page change goes
  // in it, however it was made; going back or forward only moves between stacks.
  const history = useRef(startHistory(view));
  useEffect(() => {
    history.current = visit(history.current, view, sameView);
  }, [view]);
  const go = useCallback((d: NavDirection) => {
    const next = d === 'back' ? goBack(history.current) : goForward(history.current);
    if (next === history.current) return;
    history.current = next;
    setView(next.present);
  }, []);
  useEffect(() => window.agentbox.nav.onGo(go), [go]);
  useEffect(() => {
    const platform = window.agentbox.platform;
    const onUp = (e: MouseEvent) => {
      const d = mouseDirection(e.button);
      if (!d) return;
      e.preventDefault();
      go(d);
    };
    // Stop the side buttons' own default (Chromium's history) on press and click.
    const swallow = (e: MouseEvent) => {
      if (mouseDirection(e.button)) e.preventDefault();
    };
    const onKey = (e: KeyboardEvent) => {
      const d = keyDirection(e as NavKey, platform);
      if (!d) return;
      e.preventDefault();
      go(d);
    };
    window.addEventListener('mouseup', onUp);
    window.addEventListener('mousedown', swallow);
    window.addEventListener('auxclick', swallow);
    window.addEventListener('keydown', onKey);
    return () => {
      window.removeEventListener('mouseup', onUp);
      window.removeEventListener('mousedown', swallow);
      window.removeEventListener('auxclick', swallow);
      window.removeEventListener('keydown', onKey);
    };
  }, [go]);
  // Each window remembers its page for the next launch (main/windows.ts).
  useEffect(() => reportRoute(view), [view]);
  // This window's presence lease (lib/presence.ts): the project or agent on
  // screen, so the daemon's housekeeping backs off for the rest.
  useEffect(() => startPresence(), []);
  usePresence(presenceOf(view));
  // What this window has open, for the people of a shared project
  // (lib/here.ts): who else is in it shows from the daemon's events.
  useEffect(() => {
    loadHere();
    return startHere();
  }, []);
  const beforeOffice = useRef<View>({ kind: "home" });
  // Where cockpit mode was entered from, which leaving it returns to.
  const beforeCockpit = useRef<View>({ kind: "home" });
  const [tabs, setTabs] = useState<Record<string, AgentPlaceName>>({});
  // "clone" opens the dialog on its Clone a repository tab.
  const [addingProject, setAddingProject] = useState<boolean | "clone">(false);
  const [newAgentProject, setNewAgentProject] = useState<string | null>(null);
  const [whatsNew, setWhatsNew] = useState(false);
  // The version What's new was last seen at, when this launch is an update
  // from it: What's new then opens on everything since, however it's opened.
  const [whatsNewSince, setWhatsNewSince] = useState<string>();
  // In a narrow window (below lg, 1024px: a small screen, or a phone in the
  // web app), the sidebar slides in over the page from the left, a drawer the
  // top bar opens, so the page keeps the width. A portrait monitor (1080px)
  // fits the chat beside the right-hand panel but not beside both, so while
  // the panel is beside the chat the sidebar is the one that gives way, up to
  // xl (1280px); folding the panel to its strip brings the sidebar back.
  const [navOpen, setNavOpen] = useState(false);
  const panel = usePanel();
  const hereProject = view.kind === "project" ? view.project : view.kind === "agent" ? view.ref.split("/")[0] : "";
  const hereSession = useChosenSession(hereProject);
  const { project: hp, session: hs, agent: ha, tab: ht } = hereOf(view, panel, tabs, hereSession);
  useEffect(() => setHere({ project: hp, ...(hs ? { session: hs } : {}), ...(ha ? { agent: ha } : {}), ...(ht ? { tab: ht } : {}) }), [hp, hs, ha, ht]);
  useEffect(() => {
    if (!navOpen) return;
    const close = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      setNavOpen(false);
    };
    window.addEventListener("keydown", close);
    return () => window.removeEventListener("keydown", close);
  }, [navOpen]);
  const agents = useQuery({ queryKey: ["agents"], queryFn: api.agents });
  usePrefetchProjectIcons(useQuery({ queryKey: ["projects"], queryFn: api.projects }).data);
  useKeepAwake();
  const connection = useConnection();
  const stale = useStaleDaemon();
  // On a Mac, the daemon lives in AgentBox's Linux VM, and on Windows in its
  // WSL distro: while it can't be reached, ask whether that's because the VM
  // or the distro isn't set up.
  const info = useQuery({
    queryKey: ["app-info"],
    queryFn: () => window.agentbox.info(),
    staleTime: Infinity,
  });
  // Show What's new once after an update: never on the first run, since
  // there's nothing "new" to someone who just installed AgentBox.
  useEffect(() => {
    const version = info.data?.version;
    if (!version) return;
    // A What's new tour for this version plays first, and its last step
    // links to the release notes: they never open over it.
    if (shouldShowAutomatically(version)) {
      setWhatsNewSince(lastSeenVersion());
      if (!tourFirst(tourState(), launchArrival())) setWhatsNew(true);
    }
    // Before markSeen: the version What's new saw last is the one dots count from.
    settleDots(version);
    markSeen(version);
  }, [info.data?.version]);
  const hostSetup = useQuery({
    queryKey: ["host-setup"],
    queryFn: () => window.agentbox.hostSetup.status(),
    enabled:
      (info.data?.platform === "darwin" ||
        info.data?.platform === "win32" ||
        info.data?.platform === "linux") &&
      connection.state !== "connected",
    refetchInterval: 3_000,
  });
  useWSLAutoSetup(connection, hostSetup.data);
  // The machine being made in the background (lib/machineRun) isn't a
  // machine to set up: its indicator shows it, and the card comes back only
  // if it fails. Windows' card stays while it runs: it may have started by
  // itself, and the card says what it's doing.
  const machineRun = useMachineRun();
  const machine = machineState({ run: machineRun, host: hostSetup.data, connection });
  const card = setupCard(connection, hostSetup.data);
  const setup = machine.kind === "running" && card?.kind !== "wsl" ? null : card;
  // A new installation's first run is the page until it's finished
  // (components/FirstRun). One set up before it existed says so in its
  // settings, and this app remembers that, so a VM removed later never
  // brings it back.
  const appSettings = useQuery({
    queryKey: ["settings"],
    queryFn: api.settings,
    enabled: connection.state === "connected",
  });
  const [firstRunEnded, setFirstRunEnded] = useState(false);
  useEffect(() => {
    if (appSettings.data?.firstRun === false && firstRunMark() !== "done") setFirstRunMark("done");
  }, [appSettings.data?.firstRun]);
  const firstRun =
    !firstRunEnded &&
    showFirstRun({
      connected: connection.state === "connected",
      settings: appSettings.data,
      host: hostSetup.data,
      mark: firstRunMark(),
    });
  // fullPage: the first run or the setup is the page, with nothing of the
  // app's own beside it.
  const fullPage = firstRun || !!setup;
  // An agent this window shows that is gone goes back to its project; a
  // window reopened on an agent that went meanwhile too.
  const seen = useRef<string | null>(initial?.kind === "agent" ? initial.ref : null);
  const queryClient = useQueryClient();
  // AgentBox wears the theme of the desktop it runs on, unless that is turned
  // off in Settings. Here, at the root, because it styles the whole window.
  useHostTheme();
  // And the user's own changes to its look, over that: what they asked a
  // chat for, or wrote by hand (lib/customization.ts).
  useCustomization();

  // Another environment: nothing on screen belongs to it, so start over from its overview.
  useEffect(
    () =>
      window.agentbox.target.onChange(() => {
        seen.current = null;
        setTabs({});
        setView({ kind: "home" });
        queryClient.clear();
        resetChatEvents();
        overview.forget();
      }),
    [queryClient],
  );

  // back: going back to a view (Settings' Back, leaving the cockpit) rather
  // than into it, which keeps where the Office's and the cockpit's own ways
  // back go.
  const select = (next: View, { back = false }: { back?: boolean } = {}) => {
    markOpen(next.kind);
    setSettingsLink(undefined);
    // The Office covers the window; its Back returns to where you were.
    // (Coming back to it from a page it opened keeps where you were before.)
    if (!back && next.kind === "office" && view.kind !== "office" && !("from" in view && view.from === "office")) beforeOffice.current = view;
    if (!back && next.kind === "cockpit" && view.kind !== "cockpit") beforeCockpit.current = view;
    // An agent's page has no tabs: the ones that were become the right
    // panel's, targeted at the agent, and the page stays on its chat.
    const kind = next.kind === "agent" && next.tab ? agentPanelKind[next.tab as string] : undefined;
    if (next.kind === "agent" && kind) {
      openPanelOn(next.ref, kind, next.ref);
      next = { kind: "agent", ref: next.ref, tab: "chat" };
    } else if (next.kind === "agent" && (!next.tab || next.tab === "chat")) {
      // Opening an agent's chat opens the panel on its Desktop if it's using it.
      const project = next.ref.split("/")[0];
      const uses = queryClient.getQueryData<T.DesktopUse[]>(["desktops", project]) ?? [];
      openAgentChat(next.ref, usingDesktop(next.ref, agents.data ?? [], uses, Date.now()));
    }
    if (next.kind === "agent" && next.tab)
      setTabs((t) => ({ ...t, [next.ref]: next.tab! }));
    setView(next);
    setNavOpen(false);
  };

  // Cockpit mode: the top bar's button goes in and out of it, and Escape
  // leaves it, back to where it was entered from. Turned off in Settings
  // meanwhile, it leaves too.
  const cockpitOn = appSettings.data?.cockpitMode === true;
  const leaveCockpit = () => select(beforeCockpit.current.kind === "cockpit" ? { kind: "home" } : beforeCockpit.current, { back: true });
  const leaveCockpitRef = useRef(leaveCockpit);
  leaveCockpitRef.current = leaveCockpit;
  const inCockpit = view.kind === "cockpit";
  useEffect(() => {
    if (!inCockpit) return;
    const onKey = (e: KeyboardEvent) => {
      if (isCockpitEscape(e)) leaveCockpitRef.current();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [inCockpit]);
  useEffect(() => {
    if (inCockpit && appSettings.data && !appSettings.data.cockpitMode) leaveCockpitRef.current();
  }, [inCockpit, appSettings.data]);

  // A group's card in a lead chat, or its chip, opens the Compare view.
  const selectRef = useRef(select);
  selectRef.current = select;
  useEffect(() => onOpenCompare((id) => selectRef.current({ kind: "group", id })), []);

  // A link from inside a page to a section of Settings (openSettingsSection):
  // remember the section and remount Settings so it opens there.
  const [settingsVisit, setSettingsVisit] = useState(0);
  const [settingsLink, setSettingsLink] = useState<string>();
  useEffect(() => {
    const open = (e: Event) => {
      rememberSection((e as CustomEvent<string>).detail);
      setSettingsLink((e as CustomEvent<string>).detail);
      setSettingsVisit((n) => n + 1);
      setView({ kind: "settings" });
      setNavOpen(false);
    };
    window.addEventListener(openSettingsEvent, open);
    return () => window.removeEventListener(openSettingsEvent, open);
  }, []);

  // Back out of Settings (its button, or Escape) to the page it was opened
  // from.
  const beforeSettings = useRef<View>({ kind: "home" });
  if (view.kind !== "settings") beforeSettings.current = view;
  useEffect(() => {
    const close = () => select(beforeSettings.current, { back: true });
    window.addEventListener(closeSettingsEvent, close);
    return () => window.removeEventListener(closeSettingsEvent, close);
  });

  // A link from a chat to another project's, on a message between their leads.
  useEffect(() => {
    const open = (e: Event) => {
      const project = (e as CustomEvent<string>).detail;
      setView(project === HomeProject ? { kind: "homeChat" } : { kind: "project", project });
      setNavOpen(false);
    };
    window.addEventListener(openProjectEvent, open);
    return () => window.removeEventListener(openProjectEvent, open);
  }, []);

  // Setup handing a failing check to the Home chat (DoctorPanel), whose
  // session it chose already.
  useEffect(() => {
    const open = () => {
      setView({ kind: "homeChat" });
      setNavOpen(false);
    };
    window.addEventListener(openHomeChatEvent, open);
    return () => window.removeEventListener(openHomeChatEvent, open);
  }, []);

  // A link from a project's chat to one of its agents, on its permission request.
  useEffect(() => {
    const open = (e: Event) => {
      setView({ kind: "agent", ref: (e as CustomEvent<string>).detail, tab: "chat" });
      setNavOpen(false);
    };
    window.addEventListener(openAgentEvent, open);
    return () => window.removeEventListener(openAgentEvent, open);
  }, []);

  // Any view, by its description: native/scripts/parity.sh opens each of its
  // scenarios with it, as the native app opens them with AGENTBOX_NATIVE_VIEW.
  useEffect(() => {
    const open = (e: Event) => selectRef.current((e as CustomEvent<View>).detail);
    window.addEventListener("agentbox:select-view", open);
    return () => window.removeEventListener("agentbox:select-view", open);
  }, []);

  // Leave an agent's view once the agent is gone, destroyed here or from the CLI.
  // One whose computer went off stays open, as last synced.
  const shownAgent = useShownAgent(view.kind === "agent" ? view.ref : undefined);
  const agentShown = !!shownAgent.agent;
  const agentGone = shownAgent.gone;
  useEffect(() => {
    if (view.kind !== "agent") return;
    if (agentShown) {
      seen.current = view.ref;
    } else if (agentGone && seen.current === view.ref) {
      seen.current = null;
      setView({ kind: "project", project: view.ref.split("/")[0] });
    }
  }, [agentShown, agentGone, view]);

  // A media item opened from a notification, in a viewer over its agent's
  // Media tab, with where it came from; or from a search, over its agent's
  // items in the project's Media, where an agent that's gone still has them.
  const [viewing, setViewing] = useState<{ ref: string; id: string; from: string; at: string; inProject?: boolean } | null>(null);
  const viewingMedia = useQuery({
    queryKey: viewing?.inProject ? ["projectMedia", ...viewing.ref.split("/")] : ["media", viewing?.ref],
    queryFn: () => {
      if (!viewing!.inProject) return api.media(viewing!.ref);
      const [project, agent] = viewing!.ref.split("/");
      return api.projectMedia(project, agent);
    },
    enabled: viewing !== null,
  });
  const viewingItems = viewingMedia.data ?? [];
  const [deleting, setDeleting] = useState<T.MediaItem | null>(null);
  const viewingIndex = viewing ? viewingItems.findIndex((m) => m.id === viewing.id) : -1;

  // openNotice goes where a notification points, from its toast, its OS
  // notification or the inbox, and marks it seen.
  const openNotice = (n: T.Notification) => {
    void markNoticesSeen(queryClient, { ids: [n.id] });
    // One about an agent asked for in a shared project opens the session
    // whose lead made it, which was told the same.
    if (n.session) chooseSession(n.project, n.session);
    select(noticeView(n));
  };
  const openNoticeRef = useRef(openNotice);
  openNoticeRef.current = openNotice;

  const viewRef = useRef(view);
  useEffect(() => {
    viewRef.current = view;
  });
  // The search modal: Ctrl+K or Ctrl+Shift+F (⌘ on a Mac) anywhere but a
  // terminal, the top bar's button, or openSearch from any component. What it
  // opens is brought forward on the page it opens. On a project's page it
  // opens on that project, its chat's sessions first, open and closed: the
  // project's menu in it widens it to every project.
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (!isSearchShortcut(event)) return;
      event.preventDefault();
      const here = viewRef.current;
      if (here.kind === "project" && here.project && !searchState().open) openSearch({ project: here.project });
      else toggleSearch();
    };
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, []);
  // New task: Ctrl+N (⌘N on a Mac), or the sidebar's first row.
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (!isNewTaskShortcut(event)) return;
      event.preventDefault();
      toggleNewTask();
    };
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, []);
  // The other keys (lib/shortcuts.ts): Ctrl+/ for the shortcut sheet, Ctrl+,
  // for Settings, F6 (Shift+F6 back) to move between the sidebar, the
  // chat and the panel, and Alt+← from an agent's chat to its lead's.
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (isSheetShortcut(event)) {
        event.preventDefault();
        toggleSheet();
      } else if (isSettingsShortcut(event)) {
        event.preventDefault();
        setView({ kind: "settings" });
        setNavOpen(false);
      } else if (event.key === "F6" && !event.ctrlKey && !event.metaKey && !event.altKey) {
        if (cycleRegion(event.shiftKey)) event.preventDefault();
      } else if (viewRef.current.kind === "agent" && isBackToLeadShortcut(event, onMac)) {
        event.preventDefault();
        const v = viewRef.current;
        selectRef.current(v.from === "office" ? { kind: "office" } : { kind: "project", project: v.ref.split("/")[0] });
      } else if (viewRef.current.kind === "project" && viewRef.current.from === "office" && isBackToLeadShortcut(event, onMac)) {
        // A lead's chat opened from the Office goes back to it, too.
        event.preventDefault();
        selectRef.current({ kind: "office" });
      }
    };
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, []);
  const openFound = (target: SearchTarget) => {
    switch (target.open) {
      case "media":
        select({ kind: "project", project: target.project, tab: "media" });
        setViewing({ ref: target.item.agent, id: target.item.id, from: "", at: "", inProject: true });
        return;
      case "settings":
        if (target.reveal) requestReveal(target.reveal);
        openSettingsSection(target.section);
        return;
      case "view":
        if (target.reveal) requestReveal(target.reveal);
        select(target.view);
    }
  };

  // toastNotice shows one in the app, the whole toast a link, and in the OS
  // while the window isn't in front (the bridge decides).
  const toastNotice = (n: T.Notification, onOpen: () => void, kind: Kind = "question") => {
    const projects = queryClient.getQueryData<T.Project[]>(["projects"]);
    const projectName = projectLabel(n.project, projects);
    toast.custom(
      (id) => (
        <NoticeToast
          notice={n}
          projectName={projectName}
          onOpen={() => {
            toast.dismiss(id);
            onOpen();
          }}
        />
      ),
      // Long enough to reach with the pointer: the toast is the way in.
      { id: n.id, duration: 10_000 },
    );
    // A finish's chime is the ready alert's (useReadyAlerts): only a question
    // or an error sounds here.
    // With several windows on this computer, only the one last in front
    // sounds, and the main process shows its OS notification only.
    if (mayNotify(kind, "sound") && leadsAlerts()) playReadySound();
    if (mayNotify(kind, "system"))
      void window.agentbox.notify({ id: n.id, ...noticeText(n, projectName) });
  };
  const waiting = useRef(new Map<string, () => void>());

  // Tell you when something asks you a question, in any project, or an agent
  // you asked for in a shared project finishes or fails. Only questions are
  // in the inbox, where a click on their OS notification finds them.
  useEffect(
    () =>
      onNotification((n) => {
        const open = () => {
          waiting.current.delete(n.id);
          openNoticeRef.current(n);
        };
        if (n.kind !== "question") waiting.current.set(n.id, open);
        toastNotice(n, open, noticeKind(n));
      }),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [],
  );
  // An OS notification clicked: the window is in front again, go there.
  useEffect(
    () =>
      window.agentbox.onNotificationClick((id) => {
        toast.dismiss(id);
        const local = waiting.current.get(id);
        if (local) return local();
        const n = queryClient
          .getQueryData<InfiniteData<T.NotificationPage, string>>(questionsKey)
          ?.pages.flatMap((p) => p.items)
          .find((x) => x.id === id);
        if (n) openNoticeRef.current(n);
      }),
    [queryClient],
  );

  // A tray menu entry clicked (main/tray.ts): the window is in front again, go there.
  useEffect(
    () =>
      window.agentbox.tray.onOpen((target) => {
        if (target.kind === "question") openNoticeRef.current(target.notice);
        else if (target.kind === "agent") selectRef.current({ kind: "agent", ref: target.ref });
        else selectRef.current({ kind: "project", project: target.project });
      }),
    [],
  );
  // The tray counts Ready to review only while this computer reviews.
  const reviewing = useReviewing();
  useEffect(() => window.agentbox.tray.reviewing(reviewing), [reviewing]);

  // Tell you when an agent's AI tool waits for your answer while you look elsewhere.
  const chatStates = useRef<Map<string, string | undefined> | null>(null);
  useEffect(() => {
    if (!agents.data) return;
    const before = chatStates.current;
    chatStates.current = new Map(agents.data.map((a) => [a.ref, a.chat]));
    if (!before) return;
    for (const a of agents.data) {
      if (
        a.chat !== "waiting" ||
        before.get(a.ref) === "waiting" ||
        (view.kind === "agent" && view.ref === a.ref)
      )
        continue;
      // Not one the daemon keeps: the agent's own chat says it's waiting
      // until it isn't, so it needs no history.
      const id = `waiting:${a.ref}:${Date.now()}`;
      // It's answered from the project's chat, where its card is (#323) and
      // the lead knows about it.
      const open = () => {
        waiting.current.delete(id);
        select(!isProjectChat(a.ref) ? { kind: "project", project: a.project, tab: "chat" } : { kind: "agent", ref: a.ref, tab: "chat" });
      };
      waiting.current.set(id, open);
      toastNotice(
        {
          id,
          kind: "question",
          project: a.project,
          agent: a.name,
          ref: a.ref,
          title: a.title,
          text: tNow("shell.app.asksPermission", { ai: aiLabel(a.ai) }),
          at: new Date().toISOString(),
        },
        open,
      );
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [agents.data]);

  // Tell you when an agent stops on an error while you look elsewhere: one
  // that failed and finished is in Ready to review, which tells you itself.
  const errored = useRef<Set<string> | null>(null);
  useEffect(() => {
    if (!agents.data) return;
    const before = errored.current;
    const inReview = new Set(queryClient.getQueryData<T.ReviewPage>(reviewHeadKey)?.items?.map((i) => i.ref));
    errored.current = new Set(agents.data.filter((a) => chatLabel(a).tone === "error" && !inReview.has(a.ref)).map((a) => a.ref));
    if (!before) return;
    for (const a of agents.data) {
      if (!errored.current.has(a.ref) || before.has(a.ref) || (view.kind === "agent" && view.ref === a.ref)) continue;
      const open = () => select({ kind: "agent", ref: a.ref, tab: "chat" });
      toastNotice(
        {
          id: `error:${a.ref}:${Date.now()}`,
          kind: "error",
          project: a.project,
          agent: a.name,
          ref: a.ref,
          title: a.title,
          text: chatLabel(a).text,
          at: new Date().toISOString(),
        },
        open,
        "error",
      );
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [agents.data]);

  // Tell you about a chat session you aren't looking at, and count what
  // waits on you on the dock icon (lib/useSessionAlerts.ts).
  useSessionAlerts((project, session) => {
    chooseSession(project, session);
    select(project === HomeProject ? { kind: "homeChat" } : { kind: "project", project, tab: "chat" });
  });

  // Tell you when an agent newly lands in Ready to review: the chime and the
  // "new" marks are the hook's (lib/useReadyAlerts.ts); the OS notification,
  // shown only while the window isn't in front, is here.
  useReadyAlerts((items) => {
    const first = items[0];
    const id = `ready:${first.ref}:${Date.now()}`;
    waiting.current.set(id, () => {
      waiting.current.delete(id);
      select({ kind: "agent", ref: first.ref, tab: "chat" });
    });
    const projects = queryClient.getQueryData<T.Project[]>(["projects"]);
    if (!mayNotify("review", "system")) {
      waiting.current.delete(id);
      return;
    }
    void window.agentbox
      .notify({
        id,
        title: tNow("review.notice.title"),
        body:
          items.length === 1
            ? tNow("review.notice.one", {
                agent: first.title || first.agent,
                project: projectLabel(first.project, projects),
              })
            : tNow("review.notice.many", { count: items.length }),
      })
      .then((shown) => {
        if (!shown) waiting.current.delete(id);
      });
  });

  const viewKey = view.kind === "agent"
      ? view.ref
      : view.kind === "project"
        ? `project:${view.project}:${view.tab ?? ""}`
        : view.kind === "settings"
          ? `settings:${settingsVisit}`
          : view.kind === "pastAgents"
            ? `pastAgents:${view.ref}`
            : view.kind === "work"
              ? `work:${view.project ?? ""}:${view.filter ?? ""}`
            : view.kind === "group"
              ? `group:${view.id}`
            // Home keeps its chat mounted as its tabs switch.
            : view.kind === "homeChat"
              ? "home"
              : view.kind;

  // The panel, beside the chat unless folded to its strip of agents.
  const panelChat = !fullPage ? chatOf(view)?.chat : undefined;
  const panelBeside = !!panelChat && !(onList(panel, panelChat) && panel.listFolded);
  const navDocksAtXl = panelBeside;
  const shell = (
    <div className="flex h-full">
      <div className={cn("hidden", !inCockpit && (navDocksAtXl ? "xl:flex" : "lg:flex"))}>
        <SidebarV2
          view={view}
          onSelect={select}
          onAddProject={() => setAddingProject(true)}
          onNewAgent={setNewAgentProject}
        />
      </div>
      {navOpen && (
        <div className={cn("fixed inset-0 z-40 flex", navDocksAtXl ? "xl:hidden" : "lg:hidden")} data-nav-drawer>
          <div
            className="absolute inset-0 animate-fade-in bg-scrim backdrop-blur-sm"
            onClick={() => setNavOpen(false)}
          />
          <div className="relative flex h-full max-w-[85vw] animate-fade-in bg-modal shadow-[20px_0_60px_-20px_var(--ab-shadow-deep)]">
            <SidebarV2
              view={view}
              onSelect={select}
              onAddProject={() => {
                setNavOpen(false);
                setAddingProject(true);
              }}
              onNewAgent={(project) => {
                setNavOpen(false);
                setNewAgentProject(project);
              }}
            />
          </div>
        </div>
      )}
      <div className="flex min-w-0 flex-1 flex-col">
        <TopBar
          machine={firstRun || machineRun.state === "idle" ? undefined : machine}
          view={view}
          onSelect={select}
          onOpenNav={inCockpit ? undefined : () => setNavOpen(true)}
          navDocksAtXl={navDocksAtXl}
          onSearch={() => openSearch()}
          cockpit={cockpitOn || inCockpit ? { on: inCockpit, toggle: () => (inCockpit ? leaveCockpit() : select({ kind: "cockpit" })) } : undefined}
        />
        <div className="flex min-h-0 min-w-0 flex-1">
          <main className="flex min-h-0 min-w-0 flex-1 flex-col">
            {/* Until the VM or the distro exists there's no daemon behind
                any page, so the setup is the page, not a card over an empty
                dashboard whose buttons can't do anything yet. */}
            {firstRun ? (
              <FirstRun
                connection={connection}
                // The card even while it runs: the machine step, opened
                // again from the rail, shows its log.
                setup={card}
                host={hostSetup.data}
                windows={info.data?.platform === "win32"}
                onFinish={(project) => {
                  setFirstRunMark("done");
                  setFirstRunEnded(true);
                  select(project ? { kind: "project", project } : { kind: "home" });
                }}
              />
            ) : setup ? (
              <div className="flex min-h-0 flex-1 justify-center overflow-y-auto px-4 py-10 md:px-6">
                <div className="w-full max-w-2xl">
                  {setup.kind === "vm" ? (
                    <VMSetup vm={setup.vm} />
                  ) : setup.kind === "linux" ? (
                    <LinuxVMSetup linux={setup.linux} />
                  ) : (
                    <WSLSetup wsl={setup.wsl} launch={hostSetup.data?.wslLaunch} running={hostSetup.data?.running} />
                  )}
                </div>
              </div>
            ) : connection.starting ? (
              <div className="px-4 pt-4 md:px-6">
                <StartingNotice
                  starting={connection.starting}
                  windows={info.data?.platform === "win32"}
                />
              </div>
            ) : machine.kind === "running" ? (
              <div className="px-4 pt-4 md:px-6">
                <Notice tone="info">{t("shell.machineChip.runningBody")}</Notice>
              </div>
            ) : (
              connection.state === "disconnected" && (
                <div className="px-4 pt-4 md:px-6">
                  <Notice>
                    {t("shell.app.daemonUnreachable", {
                      error: connection.error ?? "",
                    })}
                  </Notice>
                </div>
              )
            )}
            {!fullPage && connection.state === "connected" && stale && (
              <div className="px-4 pt-4 md:px-6">
                <StaleDaemonNotice stale={stale} />
              </div>
            )}
            {!fullPage && connection.state === "connected" && <RestartHoldNotice />}
            {!fullPage && connection.state !== "disconnected" && <BuiltWithBadgeOffer />}
            {!fullPage && connection.state !== "disconnected" && <NewModelNotice />}
            {!fullPage && connection.state !== "disconnected" && <UncopiedMigrationNotice />}
            {!fullPage && (
              <div key={viewKey} className="min-h-0 flex-1 animate-fade-in">
                {/* Home is one page: the chat (homeChat) and its Dashboard
                    tab (home): Overview, which was Status and before it
                    the Overview page, and the Graph. */}
                {(view.kind === "homeChat" || view.kind === "home") && (
                  <HomeChatPanel
                    home={{
                      onDashboard: view.kind === "home",
                      onTab: (dashboard) => select({ kind: dashboard ? "home" : "homeChat" }),
                      dashboard: (
                        <DashboardPanel
                          onSelect={select}
                          overview={
                            <HomeStatusV2
                              onSelect={select}
                              onAddProject={() => setAddingProject(true)}
                              onCloneProject={() => setAddingProject("clone")}
                              onNewAgent={() => setNewAgentProject("")}
                            />
                          }
                        />
                      ),
                    }}
                  />
                )}
                {view.kind === "cockpit" && <CockpitView onSelect={select} />}
                {view.kind === "office" && <OfficeView onSelect={select} onBack={() => select(beforeOffice.current.kind === "office" ? { kind: "home" } : beforeOffice.current)} />}
                {view.kind === "group" && <CompareView id={view.id} onSelect={select} />}
                {view.kind === "media" && <MediaView heading onSelect={select} />}
                {view.kind === "work" && <WorkPage project={view.project} filter={view.filter} onSelect={select} />}
                {view.kind === "recap" && <RecapView onSelect={select} />}
                {view.kind === "pastAgents" && <PastAgentView agentRef={view.ref} onBack={() => select({ kind: "work" })} onSelect={select} />}
                {view.kind === "settings" && (
                  <SettingsView onHome={() => select({ kind: "home" })} linked={settingsLink} />
                )}
                {view.kind === "project" && (
                  <ProjectView
                    name={view.project}
                    tab={view.tab}
                    onNewAgent={() => setNewAgentProject(view.project)}
                  />
                )}
                {view.kind === "agent" && (
                  <AgentView
                    agentRef={view.ref}
                    tab={tabs[view.ref]}
                    onTab={(tab) => setTabs((t) => ({ ...t, [view.ref]: tab }))}
                    onSelect={select}
                    chatCard={(agent, wake) => <AgentReviewCard agent={agent} wake={wake} />}
                  />
                )}
              </div>
            )}
          </main>
          {/* The right-hand panel: files, desktop, terminal, browser,
              pages and media, beside the chat or over it. */}
          {!fullPage && !inCockpit && <RightPanelHost view={view} onSelect={select} onNewAgent={setNewAgentProject} />}
        </div>
      </div>
      <AddProjectDialog
        open={!!addingProject}
        initialMode={addingProject === "clone" ? "clone" : "existing"}
        onOpenChange={setAddingProject}
        onAdded={(project) =>
          select({ kind: "project", project: project.name })
        }
        onOpenSetup={() => {
          setAddingProject(false);
          select({ kind: "settings" });
        }}
      />
      <NewAgentDialog
        project={newAgentProject}
        onClose={() => setNewAgentProject(null)}
        onCreated={(ref) => select({ kind: "agent", ref })}
      />
      <MediaViewer
        items={viewingItems}
        index={viewingIndex}
        onIndex={(i) =>
          viewingItems[i] &&
          setViewing((v) => v && { ...v, id: viewingItems[i].id })
        }
        onClose={() => setViewing(null)}
        onDelete={setDeleting}
        context={(item) => (
          <MediaPlace
            item={item}
            fromNotice={item.id === viewing?.from ? viewing.at : undefined}
            onSelect={(next) => {
              setViewing(null);
              select(next);
            }}
          />
        )}
      />
      <ConfirmDialog
        open={deleting !== null}
        onOpenChange={(open) => !open && setDeleting(null)}
        title={t("agent.mediaTab.deleteTitle", { name: deleting?.name ?? "" })}
        description={t("agent.mediaTab.deleteDescription")}
        confirmLabel={t("common.delete")}
        destructive
        onConfirm={async () => {
          await api.deleteMedia(deleting!.id);
          setViewing(null);
        }}
      />
      <PagePreviewHost onSelect={select} />
      <ReplayHost onSelect={select} />
      <PageArrivals
        onNotified={(id, open) =>
          waiting.current.set(id, () => {
            waiting.current.delete(id);
            open();
          })
        }
      />
      <SearchModal
        onOpen={openFound}
        palette={{
          view,
          select,
          addProject: () => setAddingProject(true),
          newAgent: setNewAgentProject,
          whatsNew: () => setWhatsNew(true),
        }}
      />
      <NewTaskDialog onSelect={select} />
      <FanOutDialog onSelect={select} />
      <ShortcutSheet />
      {/* The first-run tour, and What's new after an update (lib/tours.ts). */}
      {!fullPage && connection.state === "connected" && <TourHost view={view} onSelect={select} onReleaseNotes={() => setWhatsNew(true)} />}
      <ErrorReports />
      <SnapComposer
        project={view.kind === "project" ? view.project : view.kind === "agent" ? view.ref.split("/")[0] : undefined}
        onSent={(project, agent) =>
          select(agent ? { kind: "agent", ref: `${project}/${agent}` } : { kind: "project", project })
        }
      />
      {info.data && (
        <WhatsNewDialog
          open={whatsNew}
          onOpenChange={setWhatsNew}
          version={info.data.version}
          since={whatsNewSince}
        />
      )}
      {/* A Linux machine still running agents itself is told once after each
          update that AgentBox runs in a VM now, after What's new. */}
      {info.data?.platform === "linux" &&
        connection.state === "connected" &&
        !whatsNew && (
          <MovePrompt
            version={info.data.version}
            onOpen={() => select({ kind: "settings" })}
          />
        )}
    </div>
  );
  return <ReviewV2 onSelect={select}>{shell}</ReviewV2>;
}

// hereOf is what a view shows, for the people of a shared project: the
// project, the session of its chat, and the agent with what of it is on screen
// (its desktop or terminal, in its page's tab or the right-hand panel).
function hereOf(view: View, panel: PanelState, tabs: Record<string, AgentPlaceName>, session: string | undefined): T.Here {
  const machine = (chat: string): Pick<T.Here, "agent" | "tab"> | undefined => {
    const target = panelTarget(panel, chat);
    const shown = target && !isLeadRef(target) ? panel.views[target] : undefined;
    return target && (shown === "desktop" || shown === "terminal") ? { agent: target.split("/")[1], tab: shown } : undefined;
  };
  switch (view.kind) {
    case "project":
      return { project: view.project, ...(session ? { session } : {}), ...machine(`${view.project}/lead`) };
    case "agent": {
      const [project, agent] = view.ref.split("/");
      const tab = view.tab ?? tabs[view.ref] ?? "chat";
      const own = { agent, tab: String(tab) };
      return { project, ...own, ...machine(view.ref) };
    }
  }
  return { project: "" };
}

// presenceOf is what a view shows, for the presence lease.
function presenceOf(view: View): { project: string; agent?: string } | undefined {
  switch (view.kind) {
    case "project":
      return { project: view.project };
    case "agent":
      return { project: view.ref.split("/")[0], agent: view.ref };
    case "work":
      return view.project ? { project: view.project } : undefined;
  }
  return undefined;
}
