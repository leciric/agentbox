// UI v2's sidebar, lead-first: most of the time is spent talking to each
// project's lead, so the list is Home and one row per lead, with its icon,
// its last line and its live agents' counts (working, to review, asks,
// failed) and what you haven't seen. Its agents aren't here: they're in the
// right-hand panel, beside its chat (v2/AgentList.tsx), and finished ones
// in Past agents. Under Home, search and a
// filter popover (T3Code's: state, project, removable chips) narrow it. The
// projects the user pinned come first, in the order they dragged them, then
// the ones with something going on, most recent first, and docked at the
// bottom, above the foot, the Idle list of the rest, folded unless nothing is
// going on, and under it the projects the user hid, folded. The
// project on screen never folds into Idle: the chat you're in stays in view.
// The user's sections (shared/sidebar.ts, kept by the daemon) go between
// the pins and the rest, each with its projects in the order the user put
// them: a section is a place the user chose, so neither activity nor Idle
// moves a project out of one. A pin is still with the pins and a hidden
// project with the hidden, and back in its section when unpinned or shown.
// That grouping is a setting, off by default (lib/groupIdle.ts): off, every
// project is listed in a stable order and activity never moves one.
// A project's options are on a right-click of its row, its Settings on a
// gear its row shows on hover. The reading is
// lib/leadFirst.ts's, shared/projectOrder.ts's and shared/sidebarHidden.ts's.
import { useQueries, useQuery, useQueryClient } from '@tanstack/react-query';
import { toast } from 'sonner';
import { AlarmClock, Armchair, Briefcase, Check, ChevronRight, CircleAlert, CircleArrowUp, Eye, EyeOff, Folder, FolderInput, FolderMinus, FolderPlus, FolderTree, House, Images, ListFilter, ListTree, LoaderCircle, MoonStar, Pencil, RefreshCw, Search, Settings, ShieldAlert, Square, SquarePen, X } from 'lucide-react';
import { Fragment, useEffect, useMemo, useRef, useState, type ComponentProps, type DragEvent, type ReactNode } from 'react';
import * as A from '../../../shared/api';
import type * as T from '../../../shared/api';
import type { View } from '../../App';
import { api } from '../../lib/api';
import { projectChatPoll } from '../../lib/chat';
import { usePrefetchMedia } from '../../lib/mediaPages';
import { formatDateTime, useT, type MessageKey } from '../../lib/i18n';
import { useHiddenNav, type NavId } from '../../lib/hiddenNav';
import { HideNavMenu } from '../HideNavMenu';
import { activeProjects, filterCount, foldLeads, leadLine, leadBusy, liveOrder, projectRows, toggle, type AgentSt, type Filters, type ProjectRows, type Row } from '../../lib/leadFirst';
import type { Tally } from '../../lib/agentCounts';
import { useAgentCounts } from '../../lib/useAgentCounts';
import { useDraftProjects } from '../../lib/drafts';
import { useDraftPruning } from '../../lib/useDraftPruning';
import { useGroupIdle } from '../../lib/groupIdle';
import { movePin, orderProjects, togglePin } from '../../../shared/projectOrder.ts';
import { HelpMenu } from './Tour';
import { setFilterChoice, setHiddenOpen, setPins, useV2Projects } from '../../lib/v2Projects';
import { arrange, hide, pinsAfterHide, sections, unhide, type Slot } from '../../../shared/sidebarHidden.ts';
import { drop as dropOn, listEnd, sectionsAside, stepTarget, type DropTarget, type SidebarList } from '../../../shared/sidebar.ts';
import { edge, useSectionDrag, useSections } from '../../lib/useSections';
import { useSidebarLayout } from '../../lib/useSidebarLayout';
import { useUiOffice } from '../../lib/uiOffice';
import { arrangeItems, sidebarFoot, sidebarTop, useCustomizationQuery } from '../../lib/customization';
import { prefetchWork } from '../../lib/workList';
import { useGrace } from '../../lib/grace';
import { askOf, attentionOf, byAttention, markProjectSeen, unseenFinished, useKeepOnScreen, useProjectSeen, useWindowFocused, type Attention } from '../../lib/attention';
import { useReviewHead } from '../../lib/inboxPages';
import { useReviewing } from '../../lib/reviewAlert';
import { projectLabel } from '../../lib/projectName';
import { useNow } from '../../lib/useNow';
import { updateHint } from '../../lib/appUpdate';
import { isNightly, isUpgrade } from '../../lib/nightly';
import { useStaleDaemon } from '../StaleDaemonNotice';
import { useAppUpdate } from '../../lib/useAppUpdate';
import { cn, errorMessage, shortcut, timeAgo } from '../../lib/utils';
import { openNewTask, requestComposerFocus, requestSessionFocus } from '../../lib/newTask';
import { setPanel, settingsOpen, toggleSettings, usePanel } from '../../lib/rightPanel';
import { Logo } from '../Logo';
import { describeDelete, dropLine, EditSection, moveKeys, NameSection, SectionHeader } from './SidebarSections';
import { ConfirmDialog } from '../ConfirmDialog';
import { StMark } from './StMark';
import { StopProjectDialog } from './StopProjectDialog';
import { runningRefs } from '../../lib/projectStop';
import { dotLabel, FeatureDot, useFeatureDot } from '../FeatureDot';
import { ProjectIcon, ProjectIconDialog } from '../ProjectIcon';
import { ReviewCount, useOpenWork } from './ReviewV2';
import { projectActions, type ProjectAction } from './ProjectHeader';
import { TalkToProject } from './TalkToProject';
import { ContextMenu, ContextMenuContent, ContextMenuItem, ContextMenuMore, ContextMenuSeparator, ContextMenuTrigger } from '../ui/context-menu';
import { Popover, PopoverContent, PopoverTrigger } from '../ui/popover';
import { Tip } from '../ui/tooltip';
import { GroupChips } from '../groups/GroupChip';
import { usePeopleIn } from '../../lib/here';
import { Avatars } from '../People';
import { openRunning, useRunningRequest } from '../../lib/running';
import { useRunningCount } from '../RunningProcesses';
import { chooseSession, chosenSession, isUnread, isWorking, openSession, sessionStatus, snoozedOf, useSeenAt, wakeTime } from '../../lib/sessions';
import { useChatsUnread } from '../../lib/useChatsUnread';
import { useServer } from '../ServerOff';
import { PlaceSwitcher, useShowPlaces } from '../Places';

const stLabel: Record<AgentSt, MessageKey> = {
  needs: 'v2.st.needs',
  error: 'v2.st.error',
  review: 'v2.st.review',
  working: 'v2.st.working',
  done: 'v2.st.done',
};

// The counts on a lead's row, in the order they read. To review is its "N to
// review" button (ReviewCount), from the same count, so it isn't here twice.
const countKeys: { st: AgentSt; key: MessageKey }[] = [
  { st: 'needs', key: 'v2.count.needs' },
  { st: 'error', key: 'v2.count.error' },
  { st: 'working', key: 'v2.count.working' },
];

// Keep the skyline below the text baseline and the sun between the title
// and the two actions. The SVG scales with the sidebar, including in a drawer.
function HeaderLandscape({ nightly }: { nightly: boolean }) {
  return (
    <svg aria-hidden className="pointer-events-none absolute inset-0 -z-10 size-full" viewBox="0 0 288 56" preserveAspectRatio="none" fill="currentColor">
      {nightly ? (
        <>
          <path fill="var(--ab-star)" d="M195 12a10 10 0 1 0 11 13 10 10 0 0 1-11-13Z" />
          <path stroke="var(--ab-star)" strokeLinecap="round" d="m126 14 23-10m-21 10 9-4" />
          <path fill="var(--ab-star)" d="m168 7 1 3 3 1-3 1-1 3-1-3-3-1 3-1Zm48 19 1 2 2 1-2 1-1 2-1-2-2-1 2-1Z" />
        </>
      ) : (
        <>
          <circle cx="190" cy="30" r="13" fill="var(--ab-brand-500)" />
          <path fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" opacity=".5" d="M190 8v4m-16 2 3 3m26 0 3-3m-39 16h5m36 0h4" />
        </>
      )}
      <g className={nightly ? 'text-violet-400' : 'text-brand-500'}>
        <path opacity=".22" d="M0 47 28 52 55 44 83 52 131 43 151 46 173 32 192 43 212 35 245 48 265 42 288 49V56H0Z" />
        <path opacity=".42" d="M0 54 42 48 90 54 127 49 145 52 169 41 183 47 205 33 223 44 244 51 270 47 288 52V56H0Z" />
        <path opacity=".75" d="m91 56 49-3 26-5 17 3 25-10 30 12 19 3Z" />
      </g>
    </svg>
  );
}

export function SidebarV2({ view, onSelect, onAddProject, onNewAgent }: { view: View; onSelect: (view: View) => void; onAddProject: () => void; onNewAgent: (project: string) => void }) {
  const t = useT();
  const showPlaces = useShowPlaces();
  const hiddenNav = useHiddenNav();
  const office = useUiOffice();
  const queryClient = useQueryClient();
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  const activity = useQuery({ queryKey: ['projectActivity'], queryFn: api.projectActivity, refetchInterval: 60_000 });
  const setup = useQuery({ queryKey: ['setup'], queryFn: api.setup, refetchInterval: 15_000 });
  // An AgentBox server adds projects from GitHub only (AddProjectDialog).
  const server = useServer();
  const footDots = { settings: useFeatureDot('foot:settings'), work: useFeatureDot('foot:work'), media: useFeatureDot('foot:media') };
  // Running opens what the agents still have running (the Running dialog),
  // on the open project's agents or, on Home, on every project's, and its
  // count is of what it lists: what can be killed.
  const runningProject = view.kind === 'project' ? view.project : view.kind === 'agent' ? view.ref.split('/')[0] : undefined;
  const runningOpen = useRunningRequest().open;
  const running = useRunningCount(runningProject);
  // The same test as Sidebar's: a nightly is one by its version, or by the update check's word.
  const update = useQuery({ queryKey: ['update'], queryFn: api.update, staleTime: Infinity });
  const info = useQuery({ queryKey: ['app-info'], queryFn: () => window.agentbox.info(), staleTime: Infinity });
  const nightly = isNightly(info.data?.version) || !!update.data?.nightly;
  // Every agent's state and every count, the same reading the panel, its
  // Pull requests tab and Home make (lib/useAgentCounts.ts).
  const counts = useAgentCounts();
  // What the Office's "need you" counts: asks, failures and leads waiting on
  // a permission (office/model.ts's board).
  const officeNeeds = counts.all.needs + counts.all.error + [...counts.leads.values()].filter((c) => c === 'waiting').length;
  const kept = useV2Projects();
  const [q, setQ] = useState('');
  const filters: Filters = { st: kept.st, projects: kept.projects, q };
  // Until the agents are in, or while they can't be read, nothing is known of
  // what a project is up to: every project shows, in one list, none under Idle
  // and none left out by a filter on its agents' states.
  const loaded = counts.loaded;
  const showing: Filters = loaded ? filters : { ...filters, st: [] };
  const onFilters = (f: Filters) => {
    if (f.st !== kept.st || f.projects !== kept.projects) setFilterChoice(f.st, f.projects);
    setQ(f.q);
  };
  // Local projects, and those another AgentBox shares with this one
  // (Project.remote, internal/daemon/shareremote.go), each a list of its own,
  // with which to show kept between launches.
  const [where, setWhereState] = useState<Where>(() => keptWhere());
  const setWhere = (w: Where) => {
    setWhereState(w);
    try {
      localStorage.setItem(whereKey, w);
    } catch {
      // Not kept: the choice still holds while the app is open.
    }
  };
  const localProjects = useMemo(() => (projects.data ?? []).filter((p) => !p.remote), [projects.data]);
  const remoteProjects = useMemo(() => (projects.data ?? []).filter((p) => p.remote), [projects.data]);
  // No project opens its agents here any more: they're in the panel.
  const expanded: ReadonlyMap<string, boolean> = useMemo(() => new Map(), []);
  const [dragging, setDragging] = useState<string | null>(null);
  const [drop, setDrop] = useState<{ name: string; edge: 'before' | 'after' } | null>(null);

  // Each agent with its state and its pull request's number, which a search
  // finds it by.
  const rows: Row[] = counts.rows;
  const label = (p: T.Project) => projectLabel(p);
  const currentAgentProject = view.kind === 'agent' ? view.ref.split('/')[0] : undefined;

  // Each lead's chat: a lead mid-turn counts as working, for the filter, the
  // counts and the sort, and with one waiting on the user's permission keeps
  // its project out of the Idle list.
  // Each project's lead sessions are the rows' own queries; one waiting or
  // mid-turn counts as the lead's state, whichever session the chat shows.
  const names = (projects.data ?? []).map((p) => p.name);
  const sessionLists = useQueries({ queries: names.map((name) => ({ queryKey: ['leadSessions', name], queryFn: () => api.leadSessions(name) })) });
  const folded = foldLeads(counts.leads, names, sessionLists.map((q) => q.data));
  const leadsKey = [...folded].map(([name, chat]) => `${name}:${chat ?? ''}`).join('\n');
  // The same map again while no lead's state changed, for the memos below.
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const leads = useMemo(() => folded, [leadsKey]);
  const busyNow = useMemo(() => new Set([...leads].filter(([, chat]) => leadBusy(chat)).map(([name]) => name)), [leads]);
  const activeNow = useMemo(() => activeProjects(rows, leads, counts.asking), [rows, leads, counts.asking]);
  // Both with a grace (lib/grace.ts): a busy project goes through moments
  // with nothing to show for it, between a lead's turns or as an agent
  // finishes, which would drop it to Idle and bring it back.
  const busy = useGrace(busyNow);
  const activeGrace = useGrace(activeNow);
  // The project on screen, its lead's or one of its agents', counts as
  // active: folding it away would lose the chat you're reading.
  const onScreen = view.kind === 'project' ? view.project : currentAgentProject;
  const active = useMemo(() => (onScreen && !activeGrace.has(onScreen) ? new Set([...activeGrace, onScreen]) : activeGrace), [activeGrace, onScreen]);

  // Each project's attention level (lib/attention.ts): what needs you, and
  // what finished since you last had it on screen, the window focused. The
  // project you're looking at has nothing unseen.
  const projectSeen = useProjectSeen();
  const focused = useWindowFocused();
  const looking = focused ? onScreen : undefined;
  const head = useReviewHead(useReviewing()).data;
  const attention = useMemo(() => {
    const finishedAt = new Map((head?.items ?? []).map((i) => [i.ref, i.finishedAt]));
    const out = new Map<string, Attention>();
    for (const p of projects.data ?? []) {
      const finished = p.name === looking ? 0 : unseenFinished(rows, p.name, projectSeen.seen[p.name] ?? projectSeen.since, finishedAt).length;
      out.set(p.name, attentionOf(counts.of(p.name), leads.get(p.name) === 'waiting', finished));
    }
    return out;
  }, [projects.data, rows, head, projectSeen, counts, leads, looking]);
  // Marked again as what it shows changes, so what finishes while you look
  // is seen too.
  useEffect(() => {
    if (looking) markProjectSeen(looking);
  }, [looking, rows, head]);
  // The sort reads the levels with the same grace as active, and the project
  // on screen keeps its place until you leave it.
  const needsNow = useMemo(() => new Set([...attention].filter(([, a]) => a.level === 'needs').map(([n]) => n)), [attention]);
  const finishedNow = useMemo(() => new Set([...attention].filter(([, a]) => a.level === 'finished').map(([n]) => n)), [attention]);
  const needsSort = useKeepOnScreen(useGrace(needsNow), onScreen);
  const finishedSort = useKeepOnScreen(useGrace(finishedNow), onScreen);
  const workingNow = useMemo(
    () => new Set((projects.data ?? []).filter((p) => counts.of(p.name).working > 0 || busyNow.has(p.name)).map((p) => p.name)),
    [projects.data, counts, busyNow],
  );
  const workingSort = useKeepOnScreen(useGrace(workingNow), onScreen);

  const grouping = useGroupIdle();
  const drafts = useDraftProjects();
  useDraftPruning();
  const sec = useSections();
  const custom = useCustomizationQuery();
  // The user's own order of the projects in no section (the daemon's
  // ProjectLayout.Loose, through sec.lists). The rest follow it unless
  // "Group idle projects" sorts them by activity, which dragging doesn't change.
  const manual = !grouping;
  const looseOrder = useMemo(() => sec.lists.find((l) => !l.section)?.projects.map((p) => p.name), [sec.lists]);
  const order = useMemo(() => {
    return orderProjects({
      groupIdle: grouping,
      projects: where === 'remote' ? [] : localProjects,
      pins: kept.pins,
      activity: new Map((activity.data ?? []).map((a) => [a.project, a])),
      active: loaded ? active : new Set(localProjects.map((p) => p.name)),
      drafts,
      manual: looseOrder,
      label,
    });
    // label is projectLabel's, the same each render.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [localProjects, where, activity.data, loaded, active, drafts, kept.pins, grouping, looseOrder]);
  const pinned = new Set(kept.pins);
  const ctx = { busy, keep: pinned };
  const { layout, save } = useSidebarLayout();
  const hiddenSet = new Set(layout.hidden);
  // A hidden project comes back while it has something going on, which the
  // project on screen alone doesn't count as: opened from Hidden, it stays there.
  // What needs you, then what finished, come first among the projects in
  // no list of the user's own order: the pins and the sections keep theirs.
  // With the rest in the user's own order (manual) they keep it too: attention
  // reordering what was just dragged would put the row back where it came from.
  const placed = arrange(order, layout, activeGrace);
  const arranged = { ...placed, rest: manual ? placed.rest : byAttention(placed.rest, needsSort, finishedSort, workingSort) };
  // The user's sections, each with the projects in it that aren't with the
  // pins or the hidden; the rest of the lists are the projects in none.
  const dnd = useSectionDrag(sec.lists, sec.apply);
  const { sections: userSections, shown: inSection } = sectionsAside(sec.lists, new Set([...arranged.pinned, ...arranged.hidden].map((p) => p.name)));
  const loose = (ps: T.Project[]) => ps.filter((p) => !inSection.has(p.name));
  const lists = {
    pinned: projectRows(arranged.pinned, rows, showing, expanded, label, ctx),
    rest: projectRows(loose(arranged.rest), rows, showing, expanded, label, ctx),
    idle: projectRows(loose(arranged.idle), rows, showing, expanded, label, ctx),
    hidden: projectRows(arranged.hidden, rows, showing, expanded, label, ctx),
  };
  const remoteRows = where === 'local' ? [] : projectRows(remoteProjects, rows, showing, expanded, label, ctx);
  const searching = q.trim() !== '';
  // Under a search or a filter, a section shows what matches in it, open,
  // and one with nothing that matches doesn't show; otherwise every section
  // does, an empty one too, to drop projects into.
  const filtering = searching || filterCount(showing) > 0;
  const sectionLists = userSections.flatMap((list) => {
    const shown = projectRows(list.projects, rows, showing, expanded, label, ctx);
    return filtering && shown.length === 0 ? [] : [{ section: list.section!, list, shown }];
  });
  const [naming, setNaming] = useState<{ id: string; move?: string } | null>(null); // a section being named: its id, or '' for a new one
  const [deleting, setDeleting] = useState<T.Section | null>(null);
  // Stop project's dialog lives here, above the lists: a row moving from Projects to Idle as its agents stop is remounted, and must not close it.
  const [stopping, setStopping] = useState<{ project: string; label: string; refs: string[] } | null>(null);
  // With nothing above it, the Idle list is the list: open, and not a fold.
  const idleOnly = lists.pinned.length + lists.rest.length + sectionLists.length === 0;
  // Otherwise it is folded, and a click opens it only until something starts:
  // an agent starting never leaves it open under the project it started in.
  const [idleOpened, setIdleOpened] = useState(false);
  useEffect(() => setIdleOpened(false), [idleOnly]);
  // Docked at the bottom, it opens below the fold: a click scrolls it into view.
  const idleRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (idleOpened) idleRef.current?.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
  }, [idleOpened]);
  // A search looks in it too, and opens it on a match.
  const idleOpen = idleOnly || idleOpened || (searching && lists.idle.length > 0);
  const hiddenOpen = kept.hiddenOpen || (searching && lists.hidden.length > 0) || (!!onScreen && lists.hidden.some((p) => p.project.name === onScreen));
  const nothing =
    projects.data &&
    projects.data.length > 0 &&
    lists.pinned.length + lists.rest.length + lists.idle.length + lists.hidden.length + remoteRows.length + (where === 'remote' ? 0 : sectionLists.reduce((n, s) => n + s.shown.length, 0)) === 0;

  // Review all goes after the first list's label, whichever list is first.
  const openWork = useOpenWork();
  const toReview = counts.all.review;
  let reviewPlaced = false;
  const reviewAll = () => {
    if (reviewPlaced || !openWork || toReview === 0) return null;
    reviewPlaced = true;
    return (
      <Tip label={t('v2.review.allHint')}>
        <button
          type="button"
          onClick={() => openWork({ filter: 'review' })}
          className="ml-1.5 shrink-0 rounded-full bg-surface px-1.5 py-px text-caption font-medium tabular-nums text-secondary transition hover:bg-surface-strong hover:text-title"
          data-v2-review-all={toReview}
        >
          {t('v2.review.all', { count: toReview })}
        </button>
      </Tip>
    );
  };

  // Moving a project with the keyboard (Alt+↑/↓): a pin among the pins, and
  // any other among the sections (stepTarget). The row is
  // drawn again where it lands, often in another list, so it takes the focus
  // back.
  const refocus = (name: string) => requestAnimationFrame(() => document.querySelector<HTMLElement>(`[data-v2-lead="${CSS.escape(name)}"]`)?.focus());
  const stepPin = (name: string) => (delta: -1 | 1) => {
    const i = kept.pins.indexOf(name);
    const next = kept.pins[i + delta];
    if (i < 0 || !next) return;
    setPins(movePin(kept.pins, name, next, delta === -1 ? 'before' : 'after'));
    refocus(name);
  };
  const shownLists: SidebarList[] = [...userSections, { section: null, projects: [...lists.rest, ...lists.idle].map((p) => p.project) }];
  const moveTo = (name: string, at: DropTarget | null) => {
    if (!at) return;
    sec.apply(dropOn(sec.lists, { kind: 'project', name }, at), name);
    refocus(name);
  };
  const stepProject = (name: string) => (delta: -1 | 1) => moveTo(name, stepTarget(shownLists, name, delta, manual));

  // Dragging a project into a section, out of one or within one. Dropped on
  // a project in a section it goes beside it; on one in no section, beside
  // it in the user's order (manual); with the rest sorted by activity they have
  // no order of their own, so it goes out of its section only.
  const rowTarget = (name: string, section: string | null, at: 'before' | 'after'): DropTarget | null => {
    const what = dnd.draggingRef.current;
    if (what?.kind !== 'project') return null;
    if (section !== null || manual) return { kind: 'project', name, edge: at };
    return inSection.has(what.name) ? { kind: 'list', section: null } : null;
  };
  const anySection = userSections.length > 0;
  const sectionDrag = (name: string, section: string | null, ordered = false): Drag | undefined =>
    anySection || (manual && ordered)
      ? {
          over: section === null && !ordered ? undefined : (['before', 'after'] as const).find((at) => dnd.isTarget({ kind: 'project', name, edge: at })),
          dragged: dnd.dragging?.kind === 'project' && dnd.dragging.name === name,
          onStart: dnd.startDrag({ kind: 'project', name }),
          onEnd: dnd.finishDrag,
          onOver: (at) => {
            const where = rowTarget(name, section, at);
            if (where) dnd.aim(where);
            return !!where;
          },
          onDrop: (at) => {
            const where = rowTarget(name, section, at);
            if (where) dnd.commitDrop(where);
            return !!where;
          },
        }
      : undefined;

  const lead = (p: ProjectRows, drag?: Drag, onMove?: (delta: -1 | 1) => void) => (
    <ProjectLead
      key={p.project.name}
      project={p.project}
      counts={counts.of(p.project.name)}
      attention={attention.get(p.project.name) ?? { count: 0 }}
      rows={rows}
      pinned={pinned.has(p.project.name)}
      hidden={hiddenSet.has(p.project.name)}
      view={view}
      onPin={() => {
        const pin = !pinned.has(p.project.name);
        setPins(togglePin(kept.pins, p.project.name));
        // Pinning a hidden project brings it back.
        if (pin && hiddenSet.has(p.project.name)) save(unhide(layout, p.project.name));
      }}
      onHide={() => {
        if (hiddenSet.has(p.project.name)) return save(unhide(layout, p.project.name));
        // A pin is never hidden: hiding one unpins it, so it moves to Hidden now.
        if (pinned.has(p.project.name)) setPins(pinsAfterHide(kept.pins, p.project.name));
        save(hide(layout, p.project.name));
      }}
      onStop={(refs) => refs.length > 0 && setStopping({ project: p.project.name, label: projectLabel(p.project), refs })}
      onSelect={onSelect}
      onNewAgent={() => onNewAgent(p.project.name)}
      drag={drag}
      onMove={onMove}
      // Where a pinned or hidden project shows is the pins' or Hidden's, so
      // only the others move between sections from the menu.
      sectionMenu={
        pinned.has(p.project.name) || hiddenSet.has(p.project.name)
          ? undefined
          : {
              sections: sec.lists.flatMap((l) => (l.section ? [l.section] : [])),
              current: sec.lists.find((l) => l.projects.some((x) => x.name === p.project.name))?.section?.id ?? '',
              onMove: (id) => moveTo(p.project.name, { kind: 'list', section: id }),
              onNew: () => setNaming({ id: '', move: p.project.name }),
            }
      }
    />
  );
  const pinDrag = (name: string): Drag => ({
    over: drop?.name === name ? drop.edge : undefined,
    dragged: dragging === name,
    onStart: () => setDragging(name),
    onEnd: () => {
      setDragging(null);
      setDrop(null);
    },
    onOver: (at) => {
      if (!dragging || dragging === name) return false;
      setDrop({ name, edge: at });
      return true;
    },
    onDrop: () => {
      if (!dragging) return false;
      if (drop) setPins(movePin(kept.pins, dragging, drop.name, drop.edge));
      setDragging(null);
      setDrop(null);
      return true;
    },
  });

  const newSection = (
    <Tip label={t('shell.sidebar.newSection')}>
      <button
        type="button"
        aria-label={t('shell.sidebar.newSection')}
        onClick={() => setNaming({ id: '' })}
        className="ml-auto rounded-md p-1 text-subtle transition hover:bg-surface-strong hover:text-primary"
        data-v2-new-section
      >
        <FolderTree className="size-3.5" />
      </button>
    </Tip>
  );
  // A new section's name is typed in where it will appear: under the
  // sections, or where they will be.
  const nameSection = naming?.id === '' && (
    <div className="px-1 pt-1" data-v2-name-section>
      <NameSection
        onCancel={() => setNaming(null)}
        onSave={(name) => {
          const move = naming.move;
          setNaming(null);
          if (move) void sec.addSectionWith(name, move);
          else sec.addSection.mutate(name);
        }}
      />
    </div>
  );

  const { top, dock } = sections({ ...lists, sections: sectionLists });
  const draggingOut = dnd.dragging?.kind === 'project' && inSection.has(dnd.dragging.name);
  const dropBox = (targeted: boolean) =>
    cn('mx-2 mb-1 rounded-lg border border-dashed border-line-strong px-2.5 py-1.5 text-micro text-faint transition-colors', targeted && 'border-brand-400/60 bg-brand-400/10 text-brand-300');
  const section = (s: Slot) => {
    if (s === 'pinned')
      return (
        <div key={s} data-v2-pinned>
          <ListHead extra={reviewAll()}>{t('v2.sidebar.pinned')}</ListHead>
          {lists.pinned.map((p) => lead(p, pinDrag(p.project.name), stepPin(p.project.name)))}
        </div>
      );
    if (s === 'sections')
      return (
        <div key={s} className="pt-1.5" data-v2-sections>
          {sectionLists.map(({ section: it, list, shown }) => {
            // A search or a filter opens a folded section on what matches.
            const open = !it.collapsed || filtering;
            return (
              // A section dragged over another, its projects included, goes
              // before or after it by which half; a project over its padding
              // goes to its end.
              <div
                key={it.id}
                className="relative pb-1"
                data-v2-section={it.id}
                {...dnd.dropZone((e) => {
                  const what = dnd.draggingRef.current;
                  if (what?.kind === 'section') return { kind: 'sectionOrder', id: it.id, edge: edge(e) };
                  return what ? listEnd(list) : null;
                })}
              >
                {dnd.isTarget({ kind: 'sectionOrder', id: it.id, edge: 'before' }) && dropLine('before', true)}
                <SectionHeader
                  section={open === !it.collapsed ? it : { ...it, collapsed: false }}
                  count={shown.length}
                  dragging={dnd.dragging}
                  targeted={dnd.isTarget({ kind: 'section', id: it.id })}
                  onToggle={() => sec.patchSection.mutate({ id: it.id, req: { collapsed: !it.collapsed } })}
                  onMove={(delta) => sec.moveSectionBy(it, delta)}
                  onRename={() => setNaming({ id: it.id })}
                  onColor={(color) => sec.patchSection.mutate({ id: it.id, req: { color } })}
                  onDelete={() => setDeleting(it)}
                  onDragStart={dnd.startDrag({ kind: 'section', id: it.id })}
                  onDragEnd={dnd.finishDrag}
                  dropZone={dnd.dropZone(() => (dnd.draggingRef.current?.kind === 'project' ? { kind: 'section', id: it.id } : null))}
                  moveKeys={moveKeys}
                />
                {open && shown.map((p) => lead(p, sectionDrag(p.project.name, it.id), stepProject(p.project.name)))}
                {open && shown.length === 0 && (
                  <div className={dropBox(dnd.isTarget({ kind: 'list', section: it.id }))} {...dnd.dropZone(() => (dnd.draggingRef.current?.kind === 'project' ? { kind: 'list', section: it.id } : null))}>
                    {t('shell.sidebar.dropHere')}
                  </div>
                )}
                {dnd.isTarget({ kind: 'sectionOrder', id: it.id, edge: 'after' }) && dropLine('after', true)}
              </div>
            );
          })}
          {/* While a project in a section is dragged, somewhere to drop it
              out of any, whether or not the list of those shows. */}
          {draggingOut && (
            <div
              className={dropBox(dnd.isTarget({ kind: 'list', section: null }))}
              {...dnd.dropZone(() => (dnd.draggingRef.current?.kind === 'project' ? { kind: 'list', section: null } : null))}
              data-v2-drop-no-section
            >
              {t('v2.sidebar.dropNoSection')}
            </div>
          )}
          {nameSection}
        </div>
      );
    if (s === 'rest')
      return (
        <div key={s} data-v2-rest>
          <ListHead
            extra={
              <>
                {reviewAll()}
                {newSection}
              </>
            }
          >
            {t('shell.sidebar.projects')}
          </ListHead>
          {!top.includes('sections') && nameSection}
          {lists.rest.map((p) => lead(p, sectionDrag(p.project.name, null, true), stepProject(p.project.name)))}
        </div>
      );
    if (s === 'idle')
      return (
        <div key={s} ref={idleRef} data-v2-idle={idleOnly ? 'only' : idleOpen ? 'open' : 'closed'}>
          {idleOnly ? (
            <ListHead
              extra={
                <>
                  {reviewAll()}
                  {newSection}
                </>
              }
            >
              {t('v2.sidebar.idle')}
              <span className="ml-1.5 tabular-nums text-subtle">{lists.idle.length}</span>
            </ListHead>
          ) : (
            <button
              type="button"
              aria-expanded={idleOpen}
              onClick={() => setIdleOpened(!idleOpened)}
              className="flex w-full items-center gap-1.5 rounded-md border border-dashed border-line px-2.5 py-1.5 text-left text-caption text-secondary hover:border-line-strong hover:bg-surface hover:text-title"
              data-v2-idle-toggle
            >
              <ChevronRight className={cn('size-3.5 shrink-0 transition-transform', idleOpen && 'rotate-90')} />
              <span className="font-medium">{t('v2.sidebar.idle')}</span>
              <span className="tabular-nums text-subtle">· {lists.idle.length}</span>
              <span className="min-w-0 truncate text-subtle">· {t('v2.sidebar.idleHint')}</span>
            </button>
          )}
          {idleOnly && nameSection}
          {idleOpen && <div className={cn(!idleOnly && 'opacity-80')}>{lists.idle.map((p) => lead(p, sectionDrag(p.project.name, null), stepProject(p.project.name)))}</div>}
        </div>
      );
    return (
      <div key={s} className="mt-2 opacity-70 first:mt-0" data-v2-hidden={hiddenOpen ? 'open' : 'closed'}>
        <button
          type="button"
          aria-expanded={hiddenOpen}
          onClick={() => setHiddenOpen(!kept.hiddenOpen)}
          className="flex w-full items-center gap-1.5 rounded-md px-2.5 py-1 text-left text-micro text-subtle hover:bg-surface hover:text-secondary"
          data-v2-hidden-toggle
        >
          <ChevronRight className={cn('size-3 shrink-0 transition-transform', hiddenOpen && 'rotate-90')} />
          <EyeOff className="size-3 shrink-0" />
          <span>{t('v2.sidebar.hidden')}</span>
          <span className="tabular-nums">· {lists.hidden.length}</span>
        </button>
        {hiddenOpen && lists.hidden.map((p) => lead(p))}
      </div>
    );
  };

  // The places along the foot, each named by its tooltip; arranged, with
  // Running and the update check, in the user's order (lib/customization.ts).
  const prefetchMedia = usePrefetchMedia({});
  const footPlaces = [
    { kind: 'settings', icon: Settings, label: t('common.settings'), alert: setup.data && !setup.data.ready },
    { kind: 'work', icon: Briefcase, label: t('work.title'), alert: false },
    { kind: 'media', icon: Images, label: t('shell.nav.media'), alert: false },
  ] as const;
  const footButton = ({ kind, icon: Icon, label, alert }: (typeof footPlaces)[number]) => {
    const active = view.kind === kind;
    const dot = footDots[kind];
    return (
      <Tip key={kind} label={dot ? dotLabel(label, dot) : label}>
        <button
          type="button"
          aria-label={label}
          aria-current={active ? 'page' : undefined}
          onClick={() => {
            dot?.clear();
            onSelect({ kind });
          }}
          // Work's and Media's first pages are read as the pointer comes to
          // their buttons, so the click finds them loaded (lib/workList.ts,
          // lib/mediaPages.ts). One set of handlers, so neither overrides the other.
          {...(kind === 'media'
            ? prefetchMedia
            : kind === 'work'
              ? { onPointerEnter: () => prefetchWork(queryClient), onFocus: () => prefetchWork(queryClient) }
              : {})}
          className={cn(
            'relative flex size-8 shrink-0 items-center justify-center rounded-lg text-muted transition-colors hover:bg-surface hover:text-primary',
            active && 'bg-composer inset-ring-2 inset-ring-brand-500 text-title',
          )}
          data-v2-foot-item={kind}
        >
          <Icon className={cn('size-4', active ? 'text-brand-300' : 'text-subtle')} />
          {alert && <span className="absolute right-1 top-1 size-1.5 rounded-full bg-amber-400" title={t('shell.sidebar.needsAttention')} aria-label={t('shell.sidebar.needsAttention').toLowerCase()} />}
          {!alert && dot && <FeatureDot dot={dot} />}
        </button>
      </Tip>
    );
  };
  const runningButton = (
    <Tip key="running" label={running > 0 ? `${t('running.title')} · ${t('running.countTip', { count: running })}` : t('running.open')}>
      <button
        type="button"
        aria-label={running > 0 ? `${t('running.title')}, ${t('running.countTip', { count: running })}` : t('running.title')}
        aria-haspopup="dialog"
        aria-expanded={runningOpen}
        onClick={() => openRunning(runningProject)}
        className={cn(
          'relative flex size-8 shrink-0 items-center justify-center rounded-lg text-muted transition-colors hover:bg-surface hover:text-primary',
          runningOpen && 'bg-composer inset-ring-2 inset-ring-brand-500 text-title',
        )}
        data-v2-foot-item="running"
      >
        <ListTree className={cn('size-4', runningOpen ? 'text-brand-300' : 'text-subtle')} />
        {running > 0 && (
          <span
            className="absolute -right-0.5 -top-0.5 flex h-4 min-w-4 items-center justify-center rounded-full bg-brand-500 px-1 text-micro font-medium leading-none tabular-nums text-on-brand"
            data-running-count={running}
          >
            {running > 99 ? '99+' : running}
          </span>
        )}
      </button>
    </Tip>
  );

  return (
    <aside className="flex w-[288px] shrink-0 flex-col border-r border-line-faint bg-rail backdrop-blur-xl" data-sidebar-v2>
      <div className={cn('box-masthead flex h-14 shrink-0 items-center gap-2 px-4', nightly && 'nightly-sky')} data-nightly={nightly || undefined}>
        <HeaderLandscape nightly={nightly} />
        <span className="sidebar-brand flex items-center gap-2">
          <Logo className="size-7" />
          <span className="text-heading font-bold tracking-tight text-title">AgentBox</span>
        </span>
        {nightly && (
          <Tip label={t('shell.sidebar.nightlyTip', { version: info.data?.version ? `, ${info.data.version}` : '' })}>
            <span className="nightly-badge inline-flex shrink-0 items-center rounded-full p-1" aria-label={t('shell.sidebar.nightlyTip', { version: info.data?.version ? `, ${info.data.version}` : '' })}>
              <MoonStar className="size-3" aria-hidden />
            </span>
          </Tip>
        )}
        <span className="ml-auto" />
        <HelpMenu />
        <Tip label={server ? t('shell.home.cloneFromGitHub') : t('shell.home.addProject')}>
          <button type="button" className="flex shrink-0 items-center rounded-md p-1.5 text-subtle transition hover:bg-surface-strong hover:text-primary" onClick={onAddProject} aria-label={server ? t('shell.home.cloneFromGitHub') : t('shell.home.addProject')} data-v2-add-project>
            <FolderPlus className="size-4" />
          </button>
        </Tip>
      </div>

      {/* Never sideways: what's too long in it truncates (each row's flex children are min-w-0). */}
      {/* Over no row or section that takes it, a drag lands nowhere, and the indicator says so. */}
      <nav
        className="flex min-h-0 flex-1 flex-col overflow-y-auto overflow-x-hidden px-2 pb-3 pt-1 [&>*]:shrink-0"
        aria-label={t('v2.sidebar.chats')}
        onDragOver={(e: DragEvent) => !e.isDefaultPrevented() && dnd.draggingRef.current && dnd.aim(null)}
        onDragLeave={(e: DragEvent) => !e.currentTarget.contains(e.relatedTarget as Node | null) && dnd.aim(null)}
      >
        {/* The rows above the projects, in the user's order and without the
            ones they hid (lib/customization.ts). Filters in use stay shown
            when hidden, or there would be no way to see why projects are missing. */}
        {arrangeItems(sidebarTop, custom.data?.customization.sidebar.top, custom.data?.customization.sidebar.hidden?.filter((id) => id !== 'filters' || !filtering)).map((id) => (
          <Fragment key={id}>
            {id === 'new-task' && <NewTaskRow />}
            {id === 'home' && <HomeRow active={view.kind === 'homeChat' || view.kind === 'home'} onClick={() => onSelect({ kind: 'homeChat' })} />}
            {id === 'office' && office && <OfficeRow active={view.kind === 'office'} needs={officeNeeds} onClick={() => onSelect({ kind: 'office' })} />}
            {id === 'filters' && (
              <>
                <FilterBar filters={filters} onFilters={onFilters} projects={projects.data ?? []} counts={counts.all} />
                {(remoteProjects.length > 0 || where !== 'all') && <WhereFilter where={where} onWhere={setWhere} />}
              </>
            )}
          </Fragment>
        ))}
        {projects.data?.length === 0 && (
          <button className="mx-2 mt-1 flex w-[calc(100%-1rem)] items-center gap-2 rounded-lg border border-dashed border-line-strong px-3 py-3 text-left text-ui text-subtle hover:border-line-heavy hover:text-tertiary" onClick={onAddProject}>
            <FolderPlus className="size-4" />
            {server ? t('shell.home.cloneFromGitHub') : t('shell.sidebar.addFirst')}
          </button>
        )}
        {counts.failed && (
          <p className="mx-2 mt-1 flex items-start gap-1.5 rounded-lg bg-surface px-2.5 py-1.5 text-micro text-subtle" role="status" data-v2-agents-unknown>
            <CircleAlert className="mt-px size-3 shrink-0" />
            {t('v2.sidebar.agentsUnknown')}
          </p>
        )}
        {where !== 'remote' && top.map(section)}
        {remoteRows.length > 0 && (
          <div data-v2-remote>
            <ListHead>{t('shell.sidebar.remote')}</ListHead>
            {remoteRows.map((p) => lead(p))}
          </div>
        )}
        {nothing && <div className="px-2.5 py-1.5 text-micro text-subtle">{t('v2.sidebar.nothingMatches')}</div>}
        {/* Idle and Hidden dock at the bottom, just above the foot, the free space above them. */}
        {where !== 'remote' && dock.length > 0 && (
          <div className="mt-auto pt-3" data-v2-dock>
            {dock.map(section)}
          </div>
        )}
        <p className="sr-only" aria-live="polite">
          {sec.announced}
        </p>
      </nav>
      {naming && naming.id !== '' && (
        <EditSection
          section={sec.sections.data?.find((it) => it.id === naming.id)}
          onClose={() => setNaming(null)}
          onSave={(req, icon) => {
            setNaming(null);
            if (Object.keys(req).length) sec.patchSection.mutate({ id: naming.id, req });
            if (icon) sec.setSectionIcon.mutate({ id: naming.id, change: icon });
          }}
        />
      )}
      {stopping && <StopProjectDialog key={stopping.project} label={stopping.label} refs={stopping.refs} onClose={() => setStopping(null)} />}
      <ConfirmDialog
        open={deleting !== null}
        onOpenChange={(open) => !open && setDeleting(null)}
        title={deleting ? t('shell.sidebar.deleteTitle', { name: deleting.name }) : t('shell.sidebar.deleteTitleNone')}
        description={describeDelete(sec.lists, deleting?.id)}
        confirmLabel={t('shell.sidebar.deleteSection')}
        destructive
        onConfirm={() => sec.removeSection(deleting!.id)}
      />

      {/* The foot is one row of icons, each named by its tooltip: Settings,
          which opens straight away, Past agents, and Media, the places
          across every project, the one open highlighted, Running, which opens
          its dialog and carries the count of what can be killed, and the update
          check.
          Home, the chat and its Status tab, heads the list above. Above the
          icons, the computer this window manages, opening to every place agents
          can run (Settings → Places lists the same), while there is another
          to tell this one from (showPlaces). */}
      {showPlaces && (
        <div className="border-t border-line-faint px-2 pt-2" data-v2-computer>
          <PlaceSwitcher compact />
        </div>
      )}
      <div className="flex items-center gap-1 p-2" data-v2-foot>
        {arrangeItems(sidebarFoot, custom.data?.customization.sidebar.foot, custom.data?.customization.sidebar.hidden).map((id) => {
          if (id === 'update') return <UpdateCheck key={id} />;
          if (id === 'running') return runningButton;
          const place = footPlaces.find((p) => p.kind === id);
          if (!place) return null;
          const hideId: NavId | undefined = place.kind === 'settings' ? undefined : `sidebar.${place.kind}`;
          if (hideId && hiddenNav.includes(hideId)) return null;
          return hideId ? <HideNavMenu key={id} id={hideId}>{footButton(place)}</HideNavMenu> : footButton(place);
        })}
      </div>
    </aside>
  );
}

type Where = 'all' | 'local' | 'remote';
const whereKey = 'agentbox.sidebar.where';

function keptWhere(): Where {
  try {
    const v = localStorage.getItem(whereKey);
    return v === 'local' || v === 'remote' ? v : 'all';
  } catch {
    return 'all';
  }
}

// WhereFilter shows every project, only this AgentBox's, or only those other
// AgentBoxes share with it.
function WhereFilter({ where, onWhere }: { where: Where; onWhere: (w: Where) => void }) {
  const t = useT();
  const label: Record<Where, MessageKey> = { all: 'shell.sidebar.all', local: 'shell.sidebar.local', remote: 'shell.sidebar.remote' };
  return (
    <div role="radiogroup" aria-label={t('shell.sidebar.where')} className="mx-1 mt-1.5 flex items-center gap-0.5 rounded-lg bg-surface p-0.5" data-v2-where={where}>
      {(['all', 'local', 'remote'] as const).map((w) => (
        <button
          key={w}
          type="button"
          role="radio"
          aria-checked={where === w}
          onClick={() => onWhere(w)}
          className={cn('flex-1 rounded-md px-2 py-0.5 text-caption transition-colors', where === w ? 'bg-surface-raised font-medium text-title' : 'text-subtle hover:text-secondary')}
          data-v2-where-option={w}
        >
          {t(label[w])}
        </button>
      ))}
    </div>
  );
}

function ListHead({ children, extra }: { children: ReactNode; extra?: ReactNode }) {
  return (
    <div className="flex h-7 items-center px-2.5 pt-2">
      <span data-heading className="text-caption text-muted">{children}</span>
      {extra}
    </div>
  );
}

// FilterBar is the search box and the filter button beside it, and under
// them a chip for each filter that's on, each removable, with Reset.
function FilterBar({ filters, onFilters, projects, counts }: { filters: Filters; onFilters: (f: Filters) => void; projects: T.Project[]; counts: Tally }) {
  const t = useT();
  const on = filterCount(filters);
  const chips: { key: string; label: string; st?: AgentSt; remove: () => void }[] = [
    ...filters.st.map((st) => ({ key: `st:${st}`, label: t(stLabel[st]), st, remove: () => onFilters({ ...filters, st: filters.st.filter((x) => x !== st) }) })),
    ...filters.projects.map((name) => ({
      key: `p:${name}`,
      label: projectLabel(name, projects),
      remove: () => onFilters({ ...filters, projects: filters.projects.filter((x) => x !== name) }),
    })),
  ];
  return (
    <div className="shrink-0 px-1 pb-0.5 pt-2" data-v2-filters>
      <div className="flex items-center gap-1.5">
        <label className="flex h-8 min-w-0 flex-1 items-center gap-1.5 rounded-lg border border-line bg-surface-faint px-2 focus-within:border-line-heavy">
          <Search className="size-3.5 shrink-0 text-faint" />
          <input
            value={filters.q}
            onChange={(e) => onFilters({ ...filters, q: e.target.value })}
            onKeyDown={(e) => e.key === 'Escape' && filters.q && (e.stopPropagation(), onFilters({ ...filters, q: '' }))}
            placeholder={t('v2.filters.search')}
            aria-label={t('v2.filters.search')}
            className="min-w-0 flex-1 bg-transparent text-caption text-primary outline-none placeholder:text-faint"
            data-v2-search
          />
          {filters.q && (
            <button type="button" aria-label={t('v2.filters.clearSearch')} onClick={() => onFilters({ ...filters, q: '' })} className="text-faint hover:text-title">
              <X className="size-3.5" />
            </button>
          )}
        </label>
        <Popover>
          <Tip label={t('v2.filters.button')}>
          <PopoverTrigger asChild>
            <button
              type="button"
              aria-label={t('v2.filters.button')}
              className={cn(
                'relative flex size-8 shrink-0 items-center justify-center rounded-lg border transition',
                on ? 'border-line-heavy bg-surface-strong text-title' : 'border-line bg-surface-faint text-subtle hover:text-title',
              )}
              data-v2-filter-button
            >
              <ListFilter className="size-4" />
              {on > 0 && <span className="absolute -right-1 -top-1 flex h-4 min-w-4 items-center justify-center rounded-full bg-surface-raised px-1 text-[9.5px] font-semibold text-title">{on}</span>}
            </button>
          </PopoverTrigger>
          </Tip>
          <PopoverContent align="start" className="grid w-[300px] gap-3 p-3" data-v2-filter-popover>
            <FilterGroup title={t('v2.filters.state')}>
              {liveOrder.map((st) => (
                <Chip key={st} on={filters.st.includes(st)} onClick={() => onFilters({ ...filters, st: toggle(filters.st, st) })} data={`st:${st}`}>
                  <StMark st={st} />
                  {t(stLabel[st])}
                  <span className="tabular-nums text-faint">{counts[st]}</span>
                </Chip>
              ))}
            </FilterGroup>
            {projects.length > 1 && (
              <FilterGroup title={t('v2.filters.project')}>
                {projects.map((p) => (
                  <Chip key={p.name} on={filters.projects.includes(p.name)} onClick={() => onFilters({ ...filters, projects: toggle(filters.projects, p.name) })} data={`p:${p.name}`}>
                    <span className="max-w-[180px] truncate">{projectLabel(p)}</span>
                  </Chip>
                ))}
              </FilterGroup>
            )}
          </PopoverContent>
        </Popover>
      </div>
      {chips.length > 0 && (
        <div className="mt-1.5 flex flex-wrap items-center gap-1">
          {chips.map((c) => (
            <span key={c.key} className="inline-flex max-w-full items-center gap-1 rounded-full bg-surface px-2 py-0.5 text-micro text-secondary" data-v2-chip={c.key}>
              {c.st && <StMark st={c.st} />}
              <span className="min-w-0 truncate">{c.label}</span>
              <button type="button" aria-label={t('v2.filters.remove', { name: c.label })} onClick={c.remove} className="-mr-0.5 text-faint hover:text-title">
                <X className="size-3" />
              </button>
            </span>
          ))}
          <button type="button" onClick={() => onFilters({ ...filters, st: [], projects: [] })} className="px-1 text-micro text-subtle hover:text-title" data-v2-reset>
            {t('v2.filters.reset')}
          </button>
        </div>
      )}
    </div>
  );
}

function FilterGroup({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div>
      <div className="pb-1.5 text-caption text-muted">{title}</div>
      <div className="flex flex-wrap gap-1">{children}</div>
    </div>
  );
}

function Chip({ on, onClick, data, children }: { on: boolean; onClick: () => void; data: string; children: ReactNode }) {
  return (
    <button
      type="button"
      aria-pressed={on}
      onClick={onClick}
      className={cn('inline-flex min-w-0 items-center gap-1.5 rounded-full px-2 py-0.5 text-micro bg-surface-raised', on ? 'border-line-heavy bg-surface-strong text-title' : 'border-line text-secondary hover:bg-surface')}
      data-v2-chip-option={data}
    >
      {on && <Check className="size-3 text-secondary" />}
      {children}
    </button>
  );
}

// Lead is a chat's row. A click opens it; a right-click (or Ctrl+click on a
// Mac) is for the row's menu only, where it has one, and opens nothing. The
// rest of props is ContextMenuTrigger's, as its asChild child.
// With onMove, Alt+↑/↓ moves it.
function Lead({ active, onClick, onMove, children, data, className, ...props }: { active: boolean; onClick: () => void; onMove?: (delta: -1 | 1) => void; children: ReactNode; data?: Record<string, string> } & Omit<ComponentProps<'div'>, 'onClick'>) {
  return (
    <div
      {...props}
      role="button"
      tabIndex={0}
      aria-current={active ? 'page' : undefined}
      onClick={(e) => {
        if (e.button !== 0 || e.ctrlKey) return;
        onClick();
      }}
      onKeyDown={(e) => {
        if (onMove) moveKeys(onMove)(e);
        if (e.key !== 'Enter' && e.key !== ' ') return;
        e.preventDefault();
        onClick();
      }}
      aria-keyshortcuts={onMove ? 'Alt+ArrowUp Alt+ArrowDown' : undefined}
      className={cn('group relative flex min-w-0 cursor-pointer items-start gap-2 rounded-lg px-2 py-2 outline-none transition-colors', active ? 'bg-composer inset-ring-2 inset-ring-brand-500' : 'hover:bg-surface', className)}
      {...data}
    >
      {children}
    </div>
  );
}

// NewTaskRow opens New task (NewTaskDialog): pick a project, or none for the
// Home chat, and its chat opens to write the task in.
function NewTaskRow() {
  const t = useT();
  return (
    <button
      type="button"
      onClick={openNewTask}
      className="group mb-1 flex w-full items-center gap-2 rounded-lg px-2 py-1.5 text-left text-ui font-medium text-secondary transition-colors hover:bg-surface hover:text-title"
      data-v2-new-task
    >
      <span className="flex size-6 shrink-0 items-center justify-center">
        <SquarePen className="size-4" />
      </span>
      <span className="flex-1">{t('v2.sidebar.newTask')}</span>
      <kbd className="rounded-md bg-surface-raised px-1.5 font-mono text-micro text-subtle">{shortcut('N')}</kbd>
    </button>
  );
}

// CountBadge is how many need you, on a row that points at where they are.
function CountBadge({ count }: { count: number }) {
  return (
    <span className="min-w-4 shrink-0 rounded-full bg-amber-400 px-1 text-center text-micro font-semibold tabular-nums leading-4 text-black" data-count-badge={count}>
      {count > 99 ? '99+' : count}
    </span>
  );
}

// OfficeRow opens the Office (lib/uiOffice.ts), with how many need you.
function OfficeRow({ active, needs, onClick }: { active: boolean; needs: number; onClick: () => void }) {
  const t = useT();
  return (
    <Lead active={active} onClick={onClick} data={{ 'data-v2-office': '' }}>
      <span className="flex size-6 shrink-0 items-center justify-center rounded-md bg-surface-strong text-secondary">
        <Armchair className="size-3.5" />
      </span>
      <span className="min-w-0 flex-1">
        <span className="block truncate text-ui font-medium text-title">{t('office.title')}</span>
        <span className="block truncate text-micro text-subtle">{t('office.hint.nav')}</span>
      </span>
      {needs > 0 && <CountBadge count={needs} />}
    </Lead>
  );
}

// HomeRow is the Home chat, across every project, with its last line.
function HomeRow({ active, onClick }: { active: boolean; onClick: () => void }) {
  const t = useT();
  const chat = useQuery({ queryKey: ['projectChat', A.HomeProject], queryFn: () => api.projectChat(A.HomeProject), refetchInterval: projectChatPoll });
  const line = leadLine(chat.data?.last);
  const now = useNow(60_000);
  return (
    <Lead active={active} onClick={onClick} data={{ 'data-v2-home': '' }}>
      <span className="flex size-6 shrink-0 items-center justify-center rounded-md bg-surface-strong text-secondary">
        <House className="size-3.5" />
      </span>
      <span className="min-w-0 flex-1">
        <span className="flex min-w-0 items-center gap-1.5">
          <span className="truncate text-ui font-medium text-title">{t('shell.nav.home')}</span>
          {chat.data?.chat === 'running' && <LoaderCircle className="size-3 shrink-0 animate-spin text-subtle" />}
          {chat.data?.last && <span className="ml-auto shrink-0 text-micro text-faint">{timeAgo(chat.data.last.at, now)}</span>}
        </span>
        <span className="block truncate text-micro text-subtle">{line ? (line.mine ? t('v2.sidebar.you', { text: line.text }) : line.text) : t('v2.sidebar.homeHint')}</span>
      </span>
    </Lead>
  );
}

// A row that drags: among the pins, or among the sections. onOver and
// onDrop say whether the row takes the drag at that edge; one it doesn't
// goes on to what's around it (a section's, or nowhere).
type Drag = {
  over?: 'before' | 'after';
  dragged?: boolean;
  onStart: (e: DragEvent) => void;
  onEnd: (e: DragEvent) => void;
  onOver: (edge: 'before' | 'after') => boolean;
  onDrop: (edge: 'before' | 'after') => boolean;
};

// ProjectLead is a project's lead, the main chat, with its icon, its last
// line, its live agents' counts and how many things you haven't seen. A
// gear, on hover and on the project open, opens its Settings; a right-click
// opens its menu, the project header's ⋯ (projectActions). It is lit while
// its chat or one of its agents' is on screen.
// A pinned one drags among the pins, any other among the sections.
function ProjectLead({
  project,
  counts,
  attention,
  rows,
  pinned,
  hidden,
  view,
  onPin,
  onHide,
  onStop,
  onSelect,
  onNewAgent,
  drag,
  onMove,
  sectionMenu,
}: {
  project: T.Project;
  // Its agents' counts (lib/agentCounts.ts); its lead mid-turn is the spinner by its name.
  counts: Tally;
  // How loudly it calls for you (lib/attention.ts), and every agent's row,
  // for what the first one that needs you asks.
  attention: Attention;
  rows: readonly Row[];
  pinned: boolean;
  hidden: boolean;
  view: View;
  onPin: () => void;
  onHide: () => void;
  // Stop project: its running agents' refs, as the menu was chosen.
  onStop: (refs: string[]) => void;
  onSelect: (view: View) => void;
  onNewAgent: () => void;
  drag?: Drag;
  onMove?: (delta: -1 | 1) => void;
  // Move to section, in its menu: the sections, the one it's in ('' for
  // none), and what picking one, or New section, does.
  sectionMenu?: { sections: T.Section[]; current: string; onMove: (id: string | null) => void; onNew: () => void };
}) {
  const t = useT();
  const drafted = useDraftProjects().has(project.name);
  const queryClient = useQueryClient();
  const chat = useQuery({ queryKey: ['projectChat', project.name], queryFn: () => api.projectChat(project.name), refetchInterval: projectChatPoll });
  // The chat's sessions are listed above the chat, not here: the row's spinner
  // and dot say that any of them is working or has said something unseen.
  const sessions = useQuery({ queryKey: ['leadSessions', project.name], queryFn: () => api.leadSessions(project.name) }).data ?? [];
  const seen = useSeenAt();
  const marked = useChatsUnread();
  const sessionWorking = sessions.some(isWorking);
  const now = useNow(60_000);
  const [iconOpen, setIconOpen] = useState(false);
  const [talk, setTalk] = useState(false);
  const running = runningRefs(useQuery({ queryKey: ['agents'], queryFn: api.agents }).data ?? [], project.name);
  // Talk to another project, picked: the menu, closing, mustn't take the
  // focus back to the row, outside the picker opening under it, which closed
  // the picker as it opened (ProjectMenu's guard, for its ⋯). New section's
  // name box is the same: the focus going back would blur it closed.
  const talking = useRef(false);
  const leadRef = `${project.name}/${A.LeadName}`;
  // Talk to another project needs another project.
  const others = (useQuery({ queryKey: ['projects'], queryFn: api.projects }).data?.length ?? 0) > 1;
  const line = leadLine(chat.data?.last);
  const questions = useQuery({ queryKey: ['questions', project.name], queryFn: () => api.questions(project.name) }).data;
  // Needing you, the row says what was asked in place of the lead's last line.
  const ask = attention.level === 'needs' ? askOf(rows, project.name, Array.isArray(questions) ? questions : undefined) : undefined;
  const anyCount = counts.working + counts.needs + counts.error > 0;
  const name = projectLabel(project);
  const active = (view.kind === 'project' && view.project === project.name) || (view.kind === 'agent' && view.ref.startsWith(`${project.name}/`));
  const sessionUnread = sessions.some((s) => marked.has(s.ref) || (!active && isUnread(s, seen[s.ref])));
  // A permission request waiting in one of its sessions needs you too.
  const needs = attention.level === 'needs' || sessions.some((s) => sessionStatus(s) === 'needsYou');
  const dot = attention.level === 'finished' || sessionUnread;
  // Working marks the row only when nothing louder does.
  const leadRunning = chat.data?.chat === 'running' || sessionWorking;
  const working = !attention.level && (leadRunning || counts.working > 0);
  const open_ = () => onSelect({ kind: 'project', project: project.name });
  const panel = usePanel();
  const onProject = view.kind === 'project' && view.project === project.name;
  const openSettings = () => {
    // The gear closes Settings while they are open on this project.
    if (onProject && settingsOpen(panel, leadRef)) return void toggleSettings(leadRef, true);
    open_();
    setPanel({ section: 'general' });
    toggleSettings(leadRef, false);
  };
  const { main, more } = projectActions(t, {
    project,
    others,
    pinned,
    onNewTask: () => {
      open_();
      requestComposerFocus(leadRef);
    },
    onTalk: () => {
      talking.current = true;
      setTimeout(() => setTalk(true), 0);
    },
    onWork: () => onSelect({ kind: 'work', project: project.name }),
    onPin,
    onSettings: openSettings,
    onChangeIcon: () => setIconOpen(true),
    onNewAgent,
  });
  // Who else is in it now, from another AgentBox (lib/here.ts).
  const people = usePeopleIn(project.name);
  const item = (a: ProjectAction) => [
    a.separatorBefore && <ContextMenuSeparator key={`${a.key}-sep`} />,
    <ContextMenuItem key={a.key} icon={a.icon} onSelect={a.onSelect} data-v2-project-action={a.key}>
      {a.label}
    </ContextMenuItem>,
  ];
  return (
    <div
      className={cn('group/lead relative mb-0.5 rounded-xl transition-colors', drag?.dragged && 'opacity-40', drag?.over === 'before' && 'before:absolute before:inset-x-2 before:-top-px before:h-0.5 before:rounded-full before:bg-brand-400', drag?.over === 'after' && 'after:absolute after:inset-x-2 after:-bottom-px after:h-0.5 after:rounded-full after:bg-brand-400')}
      data-v2-project={project.name}
      draggable={!!drag}
      onDragStart={
        drag &&
        ((e) => {
          e.dataTransfer.effectAllowed = 'move';
          e.dataTransfer.setData('text/plain', project.name);
          drag.onStart(e);
        })
      }
      onDragEnd={drag?.onEnd}
      onDragOver={drag && ((e) => !e.isDefaultPrevented() && drag.onOver(edge(e)) && e.preventDefault())}
      onDrop={drag && ((e) => !e.isDefaultPrevented() && drag.onDrop(edge(e)) && e.preventDefault())}
    >
      <ContextMenu>
        <ContextMenuTrigger asChild>
          <Lead
            active={active}
            onMove={onMove}
            onClick={() => {
              // The session an agent's question waits in, when one does;
              // otherwise the one shown last.
              const sessions = queryClient.getQueryData<T.LeadSession[]>(['leadSessions', project.name]) ?? [];
              const questions = queryClient.getQueryData<T.Question[]>(['questions', project.name]) ?? [];
              const agents = queryClient.getQueryData<T.Agent[]>(['agents']) ?? [];
              const to = openSession(sessions, chosenSession(project.name), questions, agents);
              if (to) chooseSession(project.name, to.id);
              onSelect({ kind: 'project', project: project.name });
              if (to) requestSessionFocus(to.ref);
              else requestComposerFocus(leadRef);
            }}
            data={{ 'data-v2-lead': project.name }}
            // Needing you, a faint amber wash.
            className={cn(needs && !active && 'bg-amber-400/5 hover:bg-amber-400/10', working && "before:absolute before:inset-y-2 before:left-0 before:w-0.5 before:rounded-full before:bg-sky-400 before:content-['']")}
            data-v2-working={working ? '' : undefined}
            aria-busy={working || undefined}
          >
            {/* The icon's corner says it at any width: amber for what needs
                you, the brand's for what finished or a session's unread line. */}
            <span className="relative mt-px shrink-0">
              <ProjectIcon project={project} />
              {(needs || dot) && (
                <span
                  className={cn('absolute -right-0.5 -top-0.5 size-2 rounded-full ring-2 ring-rail', needs ? 'bg-amber-400' : 'bg-brand-400')}
                  aria-label={needs ? t('shell.sidebar.needsYou') : attention.level === 'finished' ? t('v2.attention.finished', { count: attention.count }) : t('sessions.unread')}
                  data-v2-attention-dot={needs ? 'needs' : attention.level === 'finished' ? 'finished' : 'unread'}
                />
              )}
            </span>
            <span className="min-w-0 flex-1">
              <span className="flex min-w-0 items-center gap-1.5">
                <span className="truncate text-ui font-medium text-title">{name}</span>
                {project.remote && (
                  // The owner is cut before the age of what was last read is.
                  <span className={cn('flex shrink-0 gap-1 text-micro text-subtle', project.remote.stale ? 'max-w-[65%]' : 'max-w-[45%]')} data-v2-remote-owner title={project.remote.stale && project.remote.fetchedAt ? t('lastRead.note', { date: formatDateTime(project.remote.fetchedAt), source: project.remote.owner }) : t('shell.sidebar.remoteOwner', { owner: project.remote.owner })}>
                    <span className="truncate">{t('shell.sidebar.remoteOwner', { owner: project.remote.owner })}</span>
                    {project.remote.stale && project.remote.fetchedAt && <span className="shrink-0 text-faint">· {timeAgo(project.remote.fetchedAt)}</span>}
                  </span>
                )}
                <Avatars people={people} size="xs" max={2} />
                {leadRunning && <LoaderCircle className={cn('size-3 shrink-0 animate-spin', working ? 'text-sky-400' : 'text-subtle')} />}
                {drafted && (
                  <Tip label={t('v2.sidebar.draft')}>
                    <Pencil className="size-3 shrink-0 text-subtle" data-v2-draft aria-label={t('v2.sidebar.draft')} />
                  </Tip>
                )}
                {/* What needs you, or what finished, in place of the time, which
                    makes way for the gear on hover as the time does; on the
                    project open, the two share the line. */}
                {attention.level ? (
                  <span
                    className={cn('ml-auto shrink-0 whitespace-nowrap rounded-full px-1.5 py-px text-micro font-medium tabular-nums', !active && 'group-hover/lead:hidden', needs ? 'bg-amber-400/15 text-amber-300' : 'bg-brand-400/10 text-brand-300')}
                    data-v2-attention={attention.level}
                  >
                    {t(needs ? 'v2.attention.needs' : 'v2.attention.finished', { count: attention.count })}
                  </span>
                ) : (
                  chat.data?.last && <span className={cn('ml-auto shrink-0 text-micro text-faint group-hover/lead:hidden', active && 'hidden')}>{timeAgo(chat.data.last.at, now)}</span>
                )}
                <Tip label={t('v2.sidebar.projectSettings')}>
                  <button
                    type="button"
                    aria-label={t('v2.sidebar.projectSettingsOf', { project: name })}
                    onClick={(e) => {
                      e.stopPropagation();
                      openSettings();
                    }}
                    className={cn('-my-1 hidden size-5 shrink-0 items-center justify-center rounded text-subtle hover:bg-surface-strong hover:text-title focus-visible:flex group-hover/lead:flex', active && 'flex', !(active && attention.level) && 'ml-auto')}
                    data-v2-project-settings={project.name}
                  >
                    <Settings className="size-3.5" />
                  </button>
                </Tip>
              </span>
              {/* "N to review" ends this line, not the name's: there it left the name a few letters. */}
              <span className="flex min-w-0 items-center gap-2">
                {ask ? (
                  <span className="min-w-0 flex-1 truncate text-micro text-secondary" data-v2-lead-line="ask" title={t('v2.attention.ask', ask)}>
                    {t('v2.attention.ask', ask)}
                  </span>
                ) : (
                  <span className="min-w-0 flex-1 truncate text-micro text-subtle" data-v2-lead-line>
                    {line ? (line.mine ? t('v2.sidebar.you', { text: line.text }) : line.text) : t('v2.sidebar.leadHint')}
                  </span>
                )}
                <ReviewCount project={project.name} variant="button" />
              </span>
              {/* Its agents' permission requests wait in this chat too, as
                  cards: they are some of its asks, said in the same count. */}
              {anyCount && (
                <span className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-caption tabular-nums" data-v2-counts>
                  {countKeys.map(({ st, key }) =>
                    counts[st] ? (
                      <span key={st} className={cn('inline-flex items-center gap-1', st === 'needs' ? 'font-medium text-amber-300' : st === 'error' ? 'text-rose-300' : 'text-subtle')} data-v2-count={st} data-v2-approvals={st === 'needs' && counts.approvals ? counts.approvals : undefined}>
                        {st === 'needs' && counts.approvals > 0 ? <ShieldAlert className="size-3 shrink-0" /> : <StMark st={st} />}
                        {st === 'needs' && counts.approvals > 0 ? t('v2.count.needsApprovals', { count: counts.needs, approvals: counts.approvals }) : t(key, { count: counts[st] })}
                      </span>
                    ) : null,
                  )}
                </span>
              )}
            </span>
          </Lead>
        </ContextMenuTrigger>
        <ContextMenuContent
          data-v2-project-menu={project.name}
          onCloseAutoFocus={(e) => {
            if (!talking.current) return;
            talking.current = false;
            e.preventDefault();
          }}
        >
          {[
            ...main.flatMap(item),
            <ContextMenuItem key="stop" icon={Square} disabled={running.length === 0} onSelect={() => onStop(running)} data-v2-project-action="stop">
              {t('v2.sidebar.stopProject')}
            </ContextMenuItem>,
            <ContextMenuItem key="hide" icon={hidden ? Eye : EyeOff} onSelect={onHide} data-v2-project-action={hidden ? 'unhide' : 'hide'}>
              {t(hidden ? 'v2.sidebar.unhide' : 'v2.sidebar.hide')}
            </ContextMenuItem>,
            sectionMenu && (
              <ContextMenuMore key="section" icon={FolderInput} label={t('v2.sidebar.moveToSection')}>
                {sectionMenu.sections
                  .filter((it) => it.id !== sectionMenu.current)
                  .map((it) => (
                    <ContextMenuItem key={it.id} icon={Folder} onSelect={() => sectionMenu.onMove(it.id)} data-v2-move-to={it.id}>
                      <span className="min-w-0 truncate">{it.name}</span>
                    </ContextMenuItem>
                  ))}
                {sectionMenu.current && (
                  <ContextMenuItem icon={FolderMinus} onSelect={() => sectionMenu.onMove(null)} data-v2-move-to="">
                    {t('v2.sidebar.noSection')}
                  </ContextMenuItem>
                )}
                {(sectionMenu.sections.length > 1 || (sectionMenu.sections.length === 1 && !sectionMenu.current)) && <ContextMenuSeparator />}
                <ContextMenuItem
                  icon={FolderPlus}
                  onSelect={() => {
                    talking.current = true;
                    setTimeout(sectionMenu.onNew, 0);
                  }}
                  data-v2-move-to-new
                >
                  {t('v2.sidebar.newSectionFor')}
                </ContextMenuItem>
              </ContextMenuMore>
            ),
            <ContextMenuMore key="more" label={t('common.more')}>{more.flatMap(item)}</ContextMenuMore>,
          ]}
        </ContextMenuContent>
      </ContextMenu>
      {/* Talk to another project's picker hangs under the row, from a point out
          of the flow: TalkToProject wraps its anchor in an inline-flex span,
          which here, in the row's block, would add a line under the preview. */}
      <span aria-hidden className="pointer-events-none absolute right-2 top-11 size-0">
        <TalkToProject project={project.name} leadRef={leadRef} open={talk} onOpenChange={setTalk} onPicked={open_} anchor={<span className="block size-0" />} />
      </span>
      <ProjectIconDialog project={project} open={iconOpen} onOpenChange={setIconOpen} />
      {/* A group of agents given one task shows as a chip under its lead
          until it is decided. */}
      <div className="ml-[15px] mr-1 flex flex-col gap-px pl-[7px] empty:hidden" data-v2-groups={project.name}>
        <GroupChips project={project.name} activeId={view.kind === 'group' ? view.id : undefined} />
      </div>
      <SnoozedRows
        sessions={snoozedOf(sessions)}
        onWake={(s) => {
          void api
            .snoozeLeadSession(project.name, s.id)
            .then(() => {
              chooseSession(project.name, s.id);
              onSelect({ kind: 'project', project: project.name });
              requestSessionFocus(s.ref);
            })
            .catch((err) => toast.error(errorMessage(err)))
            .finally(() => void queryClient.invalidateQueries({ queryKey: ['leadSessions', project.name] }));
        }}
      />
    </div>
  );
}

// SnoozedRows is a project's snoozed chat sessions, under its row: folded to
// a count, and open, each with when it comes back. Clicking one wakes it now
// and shows it.
function SnoozedRows({ sessions, onWake }: { sessions: T.LeadSession[]; onWake: (s: T.LeadSession) => void }) {
  const t = useT();
  const [open, setOpen] = useState(false);
  if (sessions.length === 0) return null;
  return (
    <div className="ml-[15px] mr-1 flex flex-col gap-px pl-[7px]" data-v2-snoozed>
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen((o) => !o)}
        className="flex min-w-0 items-center gap-1.5 rounded-md px-2 py-0.5 text-left text-micro text-subtle hover:bg-surface-raised hover:text-secondary"
        data-v2-snoozed-toggle
      >
        <ChevronRight className={cn('size-3 shrink-0 transition-transform', open && 'rotate-90')} />
        <AlarmClock className="size-3 shrink-0" />
        <span className="truncate">{t('sessions.snoozed.count', { count: sessions.length })}</span>
      </button>
      {open &&
        sessions.map((s) => (
          <Tip key={s.id} label={t('sessions.snoozed.wake')}>
            <button
              type="button"
              onClick={() => onWake(s)}
              className="flex min-w-0 items-center gap-2 rounded-md py-0.5 pl-7 pr-2 text-left text-micro hover:bg-surface-raised"
              data-v2-snoozed-session={s.id}
            >
              <span className="min-w-0 flex-1 truncate text-secondary">{s.topic}</span>
              <span className="shrink-0 tabular-nums text-faint">{wakeTime(s.snoozedUntil!)}</span>
            </button>
          </Tip>
        ))}
    </div>
  );
}

// UpdateCheck is the foot's update button, an icon as T3Code has it: Check
// for updates asks the daemon for the latest release now (GET /v1/update/release,
// which also makes a newer one the offer); once there is one, it updates the
// app in place, or opens the release page where this install can't.
function UpdateCheck() {
  const t = useT();
  const queryClient = useQueryClient();
  const update = useQuery({ queryKey: ['update'], queryFn: api.update, staleTime: Infinity });
  const app = useAppUpdate();
  const [checking, setChecking] = useState(false);
  const current = update.data?.current ?? '';
  // A stale daemon's offer is for its own version, not this app's.
  const stale = useStaleDaemon();
  const offer = !stale && update.data?.available && isUpgrade(update.data.available.version, current) ? update.data.available : undefined;
  const check = async () => {
    setChecking(true);
    try {
      const latest = await api.latestRelease();
      if (isUpgrade(latest.version, current)) await queryClient.invalidateQueries({ queryKey: ['update'] });
      else toast(t('v2.update.latest', { version: current }));
    } catch (err) {
      toast.error(t('v2.update.failed'), { description: errorMessage(err) });
    } finally {
      setChecking(false);
    }
  };
  if (offer) {
    const label = app.label ?? t('v2.update.to', { version: offer.version });
    return (
      <Tip label={app.updating ? label : `${label} · ${updateHint(app.support, offer.version)}`}>
        <button
          type="button"
          aria-label={label}
          disabled={app.updating}
          onClick={() => void app.start(offer.url)}
          className="ml-auto flex size-8 shrink-0 items-center justify-center rounded-lg text-emerald-300 transition hover:bg-emerald-500/15 disabled:cursor-progress"
          data-v2-update={offer.version}
        >
          {app.updating ? <LoaderCircle className="size-4 animate-spin" /> : <CircleArrowUp className="size-4" />}
        </button>
      </Tip>
    );
  }
  const label = checking ? t('v2.update.checking') : t('v2.update.check');
  return (
    <Tip label={label}>
      <button
        type="button"
        aria-label={label}
        disabled={checking}
        onClick={() => void check()}
        className="ml-auto flex size-8 shrink-0 items-center justify-center rounded-lg text-muted transition hover:bg-surface hover:text-primary disabled:cursor-progress"
        data-v2-update-check
      >
        <RefreshCw className={cn('size-4', checking && 'animate-spin')} />
      </button>
    </Tip>
  );
}
