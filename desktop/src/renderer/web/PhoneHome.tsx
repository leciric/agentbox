// Home on the phone: the desktop's sidebar (components/v2/SidebarV2.tsx) as a
// screen. The Home chat, then a row a project in the sidebar's lists
// (homeGroups.ts): its icon, its name, what it asks you or its lead does or
// last said, and how many of its agents ask, failed, wait for review and
// work. A tap opens the project's chat, and its ⋯ what else it has. The bell
// counts the questions not yet seen, here or on the computer, and the
// magnifier searches (PhoneSearch.tsx). After a crash, what waits for Resume
// all comes first (PhoneRestartHold.tsx).
import { useMutation, useQuery } from '@tanstack/react-query';
import { Bell, Gauge, House, Search, WifiOff } from 'lucide-react';
import { useState, type ReactNode } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { Logo } from '../components/Logo';
import { ProjectIcon } from '../components/ProjectIcon';
import { SectionIcon } from '../components/v2/SectionIcon';
import { StMark } from '../components/v2/StMark';
import { api } from '../lib/api';
import { askOf } from '../lib/attention';
import { useConnection } from '../lib/events';
import { useT, type MessageKey } from '../lib/i18n';
import { leadLine, type AgentSt } from '../lib/leadFirst';
import { projectLabel } from '../lib/projectName';
import { useNow } from '../lib/useNow';
import { cn, errorMessage, timeAgo } from '../lib/utils';
import { lanRoot } from './bridge';
import type { HomeGroup } from './homeGroups';
import { InstallNote } from './Install';
import type { Nav } from './nav';
import { NewPill, StatusLine, type ChatEntry, type Chats } from './PhoneChats';
import { Fold } from './PhoneFold';
import { foldOf, useCollapsed } from './phoneFolders';
import { useBell } from './PhoneNotifications';
import { PlainHTTPNote } from './PhonePair';
import { PhoneRestartHold } from './PhoneRestartHold';
import { freshSearch } from './PhoneSearch';
import { MoreButton, SheetMenu } from './PhoneSheet';
import { projectActions } from './projectPlaces';
import { groupName, type HomeData } from './useHomeGroups';

export function PhoneHome({ phone, chats, home, onOpen }: { phone: T.LANPhone; chats: Chats; home: HomeData; onOpen: Nav['open'] }) {
  const t = useT();
  const { projects } = chats;
  const offline = useConnection().state !== 'connected';
  const bell = useBell();
  const collapsed = useCollapsed();
  const row = (p: T.Project) => <ProjectRow key={p.name} project={p} chats={chats} home={home} onOpen={onOpen} />;
  const list = (g: HomeGroup) => {
    // The projects in no list of the user's need no heading alone.
    if (g.kind === 'rest' && home.groups.every((x) => x === g || x.kind === 'hidden')) return <Rows key={g.id}>{g.projects.map(row)}</Rows>;
    const { folded, key } = foldOf(collapsed, g);
    return (
      <section key={g.id} className="grid min-w-0 grid-cols-[minmax(0,1fr)]" data-phone-list={g.section?.id ?? g.id} data-phone-folded={folded ? '' : undefined}>
        <Fold
          name={groupName(t, g)}
          icon={g.section && <SectionIcon section={g.section} />}
          folded={folded}
          summary={t('web.phone.summaryProjects', { count: g.projects.length })}
          onToggle={() => collapsed.toggle(key)}
          data-phone-fold={g.kind}
        />
        {!folded && <Rows>{g.projects.map(row)}</Rows>}
      </section>
    );
  };
  return (
    <div className="min-h-0 flex-1 overflow-y-auto" data-phone-home>
      <header className="sticky top-0 z-10 flex items-center gap-2 border-b border-line bg-overlay/90 py-1 pl-4 pr-1.5 backdrop-blur">
        <Logo className="size-6" />
        <h1 className="min-w-0 flex-1 truncate text-heading font-semibold tracking-tight text-title">{t('shell.nav.home')}</h1>
        <button
          type="button"
          aria-label={t('search.label')}
          onClick={() => {
            freshSearch();
            onOpen({ kind: 'search' });
          }}
          className="flex size-11 shrink-0 items-center justify-center rounded-full text-secondary active:bg-surface-raised"
          data-phone-search-open
        >
          <Search className="size-5" />
        </button>
        <button type="button" aria-label={t('web.phone.usageTitle')} onClick={() => onOpen({ kind: 'usage' })} className="flex size-11 shrink-0 items-center justify-center rounded-full text-secondary active:bg-surface-raised" data-phone-usage-open>
          <Gauge className="size-5" />
        </button>
        <button
          type="button"
          aria-label={bell > 0 ? t('web.phone.notificationsNew', { count: bell }) : t('web.phone.notifications')}
          onClick={() => onOpen({ kind: 'notifications' })}
          className="relative flex size-11 shrink-0 items-center justify-center rounded-full text-secondary active:bg-surface-raised"
          data-phone-bell={bell}
        >
          <Bell className="size-5" />
          {bell > 0 && <span className="absolute right-1 top-1 flex h-4 min-w-4 items-center justify-center rounded-full bg-amber-400 px-1 text-micro font-semibold leading-none tabular-nums text-black">{bell > 99 ? '99+' : bell}</span>}
        </button>
      </header>
      <div className="grid grid-cols-[minmax(0,1fr)] gap-3 px-2 py-3">
        <PhoneRestartHold control={(phone.scopes ?? []).includes('chat')} />
        <HomeChatRow entry={chats.home} onClick={() => onOpen(chats.home.route)} />
        {projects.isPending && <p className="px-2 text-sm text-subtle">{t('common.loading')}</p>}
        {projects.error &&
          (offline ? (
            // The bar above says it is reconnecting: what's missing is why
            // the list is empty, not the request's own error.
            <div className="grid justify-items-center gap-3 px-6 py-16 text-center" data-phone-unreachable>
              <WifiOff className="size-8 text-faint" />
              <p className="text-sm text-subtle">{t('web.phone.unreachable')}</p>
            </div>
          ) : (
            <p className="px-2 text-sm text-rose-300">{errorMessage(projects.error)}</p>
          ))}
        {projects.data?.length === 0 && <p className="px-2 text-sm text-subtle">{t('web.phone.noProjects')}</p>}
        {home.groups.map(list)}
        <PairedFooter phone={phone} />
      </div>
    </div>
  );
}

const Rows = ({ children }: { children: ReactNode }) => <div className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-0.5">{children}</div>;

// Line is what a lead's chat last said, or what it is doing while it does it.
function Line({ entry, hint }: { entry: ChatEntry | undefined; hint: MessageKey }) {
  const t = useT();
  if (entry && (entry.status.live || entry.status.tone === 'error')) return <StatusLine status={entry.status} className="text-caption" />;
  const line = leadLine(entry?.last);
  return <p className="truncate text-caption text-subtle">{line ? (line.mine ? t('v2.sidebar.you', { text: line.text }) : line.text) : t(hint)}</p>;
}

function Name({ children, entry, fresh }: { children: string; entry: ChatEntry | undefined; fresh?: boolean }) {
  const now = useNow(60_000);
  return (
    <span className="flex min-w-0 items-center gap-2">
      <span className={cn('min-w-0 flex-1 truncate text-heading text-primary', fresh ? 'font-semibold text-title' : 'font-medium')}>{children}</span>
      {fresh ? <NewPill /> : entry?.last && <span className="shrink-0 text-caption tabular-nums text-faint">{timeAgo(entry.last.at, now)}</span>}
    </span>
  );
}

const rowLook = 'flex min-h-14 w-full min-w-0 items-center gap-3 rounded-2xl px-2.5 py-2 text-left active:bg-surface-raised';

function HomeChatRow({ entry, onClick }: { entry: ChatEntry; onClick: () => void }) {
  return (
    <button type="button" onClick={onClick} className={cn(rowLook, entry.status.tone === 'urgent' && 'bg-amber-500/10')} data-phone-row data-phone-home-chat data-phone-unread={entry.unread || undefined}>
      <span className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-surface-strong text-secondary">
        <House className="size-4.5" />
      </span>
      <span className="grid min-w-0 flex-1 grid-cols-[minmax(0,1fr)]">
        <Name entry={entry} fresh={entry.unread}>
          {entry.title}
        </Name>
        <Line entry={entry} hint="v2.sidebar.homeHint" />
      </span>
    </button>
  );
}

// A project's counts, in the order the sidebar reads them.
const countKeys: { st: Exclude<AgentSt, 'done'>; key: MessageKey; tone: string }[] = [
  { st: 'needs', key: 'v2.count.needs', tone: 'font-medium text-amber-300' },
  { st: 'error', key: 'v2.count.error', tone: 'text-rose-300' },
  { st: 'review', key: 'v2.count.review', tone: 'text-secondary' },
  { st: 'working', key: 'v2.count.working', tone: 'text-subtle' },
];

function ProjectRow({ project: p, chats, home, onOpen }: { project: T.Project; chats: Chats; home: HomeData; onOpen: Nav['open'] }) {
  const t = useT();
  const [more, setMore] = useState(false);
  const questions = useQuery({ queryKey: ['questions', p.name], queryFn: () => api.questions(p.name) }).data;
  const name = projectLabel(p);
  const lead = chats.of(p.name);
  const tally = home.counts.of(p.name);
  // The lead's own chat waiting on you is one more ask.
  const waiting = home.leads.get(p.name) === 'waiting';
  const counts = { ...tally, needs: tally.needs + (waiting ? 1 : 0) };
  const ask = askOf(home.counts.rows, p.name, Array.isArray(questions) ? questions : undefined);
  const shown = countKeys.filter(({ st }) => counts[st] > 0);
  // Its chat's news, or any of its agents'.
  const fresh = chats.groups.find((g) => g.project.name === p.name)?.rows.some((r) => r.unread);
  return (
    <div className={cn('flex min-w-0 items-center rounded-2xl', counts.needs + counts.error > 0 && 'bg-amber-500/10')} data-phone-project={p.name} data-phone-unread={fresh || undefined}>
      <button type="button" onClick={() => onOpen({ kind: 'project', project: p.name })} className={cn(rowLook, 'flex-1')} data-phone-row>
        <ProjectIcon project={p} className="size-9 rounded-lg text-body" />
        <span className="grid min-w-0 flex-1 grid-cols-[minmax(0,1fr)]">
          <Name entry={lead} fresh={fresh}>
            {name}
          </Name>
          {ask ? <p className="truncate text-caption text-secondary">{t('v2.attention.ask', ask)}</p> : <Line entry={lead} hint="v2.sidebar.leadHint" />}
          {shown.length > 0 && (
            <span className="mt-0.5 flex flex-wrap items-center gap-x-2.5 text-caption tabular-nums" data-phone-counts>
              {shown.map(({ st, key, tone }) => (
                <span key={st} className={cn('inline-flex items-center gap-1', tone)} data-phone-count={st}>
                  <StMark st={st} />
                  {t(key, { count: counts[st] })}
                </span>
              ))}
            </span>
          )}
        </span>
      </button>
      <MoreButton label={t('web.phone.agent.actions', { name })} onClick={() => setMore(true)} data-phone-project-actions={p.name} />
      <SheetMenu open={more} onOpenChange={setMore} title={name} items={projectActions(t, p, onOpen)} data-phone-project-sheet={p.name} />
    </div>
  );
}

// PairedFooter is this phone's pairing: its name, installing the page as an
// app, and unpairing.
function PairedFooter({ phone }: { phone: T.LANPhone }) {
  const t = useT();
  const unpair = useMutation({
    mutationFn: async () => {
      const res = await fetch(`${lanRoot}lan/unpair`, { method: 'POST', credentials: 'same-origin' });
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
    },
    onSuccess: () => location.replace(lanRoot),
    onError: (err) => toast.error(errorMessage(err)),
  });
  return (
    <footer className="mt-3 grid gap-2 border-t border-line px-3 pt-4">
      <p className="text-caption text-subtle">{t.rich('web.phone.pairedAs', { name: <span className="text-secondary">{phone.name}</span> })}</p>
      <InstallNote />
      <PlainHTTPNote />
      <div>
        <button type="button" className="-mx-2 min-h-11 rounded-full px-2 text-ui text-rose-300 active:bg-rose-500/10" disabled={unpair.isPending} onClick={() => unpair.mutate()}>
          {t('web.phone.unpair')}
        </button>
      </div>
    </footer>
  );
}
