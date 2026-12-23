// A project's past agents on the phone: agents whose machine was removed,
// kept with their chats. They are a folded group at the end of the Agents tab
// (PhoneAgents.tsx), and each opens a screen of its own (#/past/<project>/
// <agent>): its chat, read-only, what it kept to show its work, and its pull
// request. A phone with the "chat" scope may restore one; continuing its work
// makes a new agent, which takes "agents". Deleting one is the computer's
// (internal/daemon/lan.go).
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Archive, GitPullRequest, LoaderCircle, Play, RotateCcw } from 'lucide-react';
import { useEffect, useId, useRef, useState, type ReactNode } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { ChatTab } from '../components/chat/ChatTab';
import { useServer } from '../components/ServerOff';
import { AIIcon } from '../components/state';
import { api } from '../lib/api';
import { useT } from '../lib/i18n';
import { asAgent, pastAgentsKey } from '../lib/pastAgents';
import { useChatOpenAt } from '../lib/reveal';
import { useNow } from '../lib/useNow';
import { cn, errorMessage, timeAgo } from '../lib/utils';
import { madeAgent, watchJob } from '../../shared/jobs';
import type { Nav } from './nav';
import { ScopeNote } from './PhoneFields';
import { Fold } from './PhoneFold';
import { Missing, ScreenHeader, type HeaderNav } from './PhoneHeader';
import { MediaBrowser } from './PhoneMedia';
import type { Can } from './PhoneProject';
import { BottomSheet, SheetButton } from './PhoneSheet';
import { PhoneTabs } from './PhoneTabs';
import { archivedTabs, type ArchivedTabId } from './tabs';

// How many past agents show at a time, once the group is open.
const shownAtFirst = 30;

const prTone = (state: string) => (state === 'merged' ? 'text-violet-300' : state === 'open' ? 'text-emerald-300' : 'text-subtle');

// ArchivedGroup is the past agents under a project's live ones, folded with
// their count; nothing while there are none, or none yet read.
export function ArchivedGroup({ project, onOpen }: { project: string; onOpen: Nav['open'] }) {
  const t = useT();
  const now = useNow(60_000);
  const [open, setOpen] = useState(false);
  const [shown, setShown] = useState(shownAtFirst);
  const past = useQuery({ queryKey: [...pastAgentsKey, 'phone', project], queryFn: () => api.archivedAgents({ project }), refetchInterval: 60_000, retry: false }).data;
  if (!past?.length) return null;
  return (
    <section className="grid min-w-0 grid-cols-[minmax(0,1fr)] pt-1" data-phone-agent-group="archived">
      <Fold name={t('web.phone.archived')} icon={<Archive className="size-3.5 shrink-0 text-subtle" />} folded={!open} summary={String(past.length)} onToggle={() => setOpen(!open)} data-phone-fold="archived" />
      {open &&
        past.slice(0, shown).map((a) => (
          <button key={a.ref} type="button" onClick={() => onOpen({ kind: 'archived', ref: a.ref })} className="flex min-h-14 w-full min-w-0 items-center gap-3 rounded-2xl px-2.5 py-2 text-left active:bg-surface-raised" data-phone-archived={a.ref}>
            <span className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-surface-raised">
              <AIIcon ai={a.ai} className="size-4 opacity-60" />
            </span>
            <span className="grid min-w-0 flex-1 grid-cols-[minmax(0,1fr)]">
              <span className="truncate text-heading font-medium text-secondary">{a.title || a.name}</span>
              <span className="flex min-w-0 items-center gap-2 text-caption tabular-nums text-faint">
                {a.title && <span className="truncate">{a.name}</span>}
                {a.pr && a.pr.number > 0 && (
                  <span className="flex shrink-0 items-center gap-1">
                    <GitPullRequest className={cn('size-3', prTone(a.pr.state))} />#{a.pr.number}
                  </span>
                )}
                <span className="shrink-0">{timeAgo(a.archivedAt, now)}</span>
              </span>
            </span>
          </button>
        ))}
      {open && past.length > shown && (
        <div className="flex p-2">
          <SheetButton onClick={() => setShown(shown + shownAtFirst)}>{t('web.phone.showOlder')}</SheetButton>
        </div>
      )}
    </section>
  );
}

export function PhoneArchived({ agentRef, tab, can, header, nav }: { agentRef: string; tab: ArchivedTabId; can: Can; header: HeaderNav; nav: Nav }) {
  const t = useT();
  const [project, name] = agentRef.split('/');
  const past = useQuery({ queryKey: [...pastAgentsKey, 'one', agentRef], queryFn: () => api.archivedAgent(agentRef), retry: false });
  const openAt = useChatOpenAt(project, name);
  // A server can't bring a past agent's machine back: Continue can.
  const server = useServer();
  const [sheet, setSheet] = useState<'restore' | 'continue' | null>(null);
  const a = past.data;
  const title = a?.title || name;
  const shut = (open: boolean) => !open && setSheet(null);
  return (
    <>
      <ScreenHeader title={title} subtitle={a ? [a.title && a.name, t('pastAgents.archived', { when: timeAgo(a.archivedAt) })].filter(Boolean).join(' · ') : undefined} header={header} />
      {!a ? (
        <Missing loading={past.isPending} message={t('pastAgents.gone')} />
      ) : (
        <>
          <PhoneTabs tabs={archivedTabs(agentRef)} current={tab} label={t('web.phone.tabsOf', { name: title })} onTab={nav.swap} />
          <Result agent={a} onOpen={nav.open} />
          <div className="flex min-h-0 flex-1 flex-col" data-phone-archived-tab={tab}>
            {tab === 'evidence' ? (
              <MediaBrowser project={project} agent={name} empty={t('panel.evidence.empty', { name: title })} change={can.control} />
            ) : (
              <ChatTab agent={asAgent(a)} starting={false} onStart={() => {}} autoStart={false} openAt={openAt} readOnly={{ note: server ? t('pastAgents.readOnlyServer') : undefined }} />
            )}
          </div>
          <div className="grid shrink-0 gap-1 border-t border-line-faint px-3 py-2">
            {((can.control && !server) || can.create) && (
              <div className="flex gap-2" data-phone-archived-actions>
                {can.control && !server && (
                  <SheetButton icon={<RotateCcw className="size-4" />} onClick={() => setSheet('restore')} data-phone-restore>
                    {t('pastAgents.restore')}
                  </SheetButton>
                )}
                {can.create && (
                  <SheetButton primary icon={<Play className="size-4" />} onClick={() => setSheet('continue')} data-phone-continue>
                    {t('pastAgents.continue')}
                  </SheetButton>
                )}
              </div>
            )}
            {!can.create && <ScopeNote data-phone-create-off>{t('web.phone.createOff')}</ScopeNote>}
          </div>
          <RestoreSheet agent={a} open={sheet === 'restore'} onOpenChange={shut} nav={nav} />
          <ContinueSheet agent={a} open={sheet === 'continue'} onOpenChange={shut} nav={nav} />
        </>
      )}
    </>
  );
}

// Result is what came of its work: its pull request, whose files are a tap
// away, or that it opened none.
function Result({ agent: { project, pr }, onOpen }: { agent: T.ArchivedAgent; onOpen: Nav['open'] }) {
  const t = useT();
  if (!pr || pr.number <= 0) return <p className="shrink-0 border-b border-line-faint px-4 py-2 text-caption text-subtle">{t('web.phone.noPull')}</p>;
  const state = pr.state === 'merged' ? 'web.phone.archived.merged' : pr.state === 'open' ? 'web.phone.archived.open' : 'web.phone.archived.closed';
  return (
    <button type="button" onClick={() => onOpen({ kind: 'pullFiles', project, pr: pr.number })} className="flex min-h-11 w-full min-w-0 shrink-0 items-center gap-2 border-b border-line-faint px-4 py-1.5 text-left active:bg-surface-raised" data-phone-archived-pr={pr.number}>
      <GitPullRequest className={cn('size-4 shrink-0', prTone(pr.state))} />
      <span className="min-w-0 flex-1 truncate text-ui text-secondary">{pr.title}</span>
      <span className="shrink-0 text-caption tabular-nums text-subtle">
        #{pr.number} · {t(state)}
      </span>
    </button>
  );
}

// useAgentJob runs a job that makes an agent and follows it to its end
// (jobs.ts), with its sheet still open or not: either way the lists are read
// again then. While the sheet is open, the agent's screen takes this one's
// place, or the sheet says why not; once it was closed, a toast says it, with
// the way there.
function useAgentJob({ open, failed, start, said, nav, onDone }: { open: boolean; failed: string; start: () => Promise<T.Job>; said: (name: string) => string; nav: Nav; onDone: () => void }) {
  const t = useT();
  const queryClient = useQueryClient();
  const watching = useRef<symbol>(undefined);
  const [state, setState] = useState<{ busy: boolean; error?: string }>({ busy: false });
  // A sheet opened anew starts afresh; one closed, or gone with its screen,
  // leaves its job to end in the background.
  useEffect(() => {
    if (!open) return;
    setState({ busy: false });
    return () => {
      watching.current = undefined;
    };
  }, [open]);
  const run = async () => {
    const mine = (watching.current = Symbol());
    const here = () => watching.current === mine;
    setState({ busy: true });
    try {
      const job = await start();
      watchJob(queryClient, job, (ended) => {
        const name = madeAgent(ended);
        void queryClient.invalidateQueries({ queryKey: pastAgentsKey });
        // The agent's screen says there is no such agent until the list has it.
        const listed = queryClient.invalidateQueries({ queryKey: ['agents'] });
        if (!name) {
          const error = ended.error || ended.status;
          if (here()) setState({ busy: false, error });
          else toast.error(t('web.phone.couldntStart', { agent: failed }), { description: error });
          return;
        }
        const route = { kind: 'agent', ref: `${job.target.split('/')[0]}/${name}` } as const;
        void listed.then(() => {
          if (!here()) return toast.success(said(name), { action: { label: t('web.phone.newAgent.open'), onClick: () => nav.open(route) } });
          onDone();
          toast(said(name));
          nav.swap(route);
        });
      });
    } catch (err) {
      if (here()) setState({ busy: false, error: errorMessage(err) });
      else toast.error(t('web.phone.couldntStart', { agent: failed }), { description: errorMessage(err) });
    }
  };
  return { ...state, start: () => void run() };
}

type SheetProps = { agent: T.ArchivedAgent; open: boolean; onOpenChange: (open: boolean) => void; nav: Nav };

function RestoreSheet({ agent, open, onOpenChange, nav }: SheetProps) {
  const t = useT();
  const name = agent.title || agent.name;
  const job = useAgentJob({ open, failed: name, nav, start: () => api.restoreArchived(agent.ref), said: () => t('pastAgents.restored', { agent: name }), onDone: () => onOpenChange(false) });
  return (
    <BottomSheet open={open} onOpenChange={onOpenChange} title={t('pastAgents.restoreTitle', { name })} data-phone-restore-sheet>
      <p className="px-1 text-body text-secondary">{t('pastAgents.restoreDescription')}</p>
      <JobSheet job={job} working={t('web.phone.archived.restoring')} onClose={() => onOpenChange(false)}>
        <SheetButton primary icon={<RotateCcw className="size-4" />} onClick={job.start} data-phone-restore-confirm>
          {t('pastAgents.restore')}
        </SheetButton>
      </JobSheet>
    </BottomSheet>
  );
}

function ContinueSheet({ agent, open, onOpenChange, nav }: SheetProps) {
  const t = useT();
  const id = useId();
  const name = agent.title || agent.name;
  const [message, setMessage] = useState('');
  const job = useAgentJob({
    open,
    failed: name,
    nav,
    start: () => api.continueArchived(agent.ref, { message: message.trim() || undefined }),
    said: (made) => t('pastAgents.continued', { agent: made }),
    onDone: () => {
      onOpenChange(false);
      setMessage('');
    },
  });
  return (
    <BottomSheet open={open} onOpenChange={onOpenChange} title={t('pastAgents.continueTitle', { name })} data-phone-continue-sheet>
      <p className="px-1 text-body text-secondary">{t('pastAgents.continueDescription')}</p>
      <label htmlFor={id} className="grid gap-1.5">
        <span className="px-1 text-caption font-medium text-tertiary">{t('pastAgents.continueMessage')}</span>
        <textarea
          id={id}
          rows={3}
          value={message}
          disabled={job.busy}
          placeholder={t('pastAgents.continuePlaceholder')}
          onChange={(e) => setMessage(e.target.value)}
          // 16px: under it, Safari zooms the page in on focusing it.
          style={{ fontSize: 16 }}
          className="min-h-20 w-full resize-none rounded-2xl border border-line bg-surface-faint px-3 py-2.5 text-primary placeholder:text-subtle focus:border-focus focus:outline-none"
          data-phone-continue-message
        />
      </label>
      <JobSheet job={job} working={t('web.phone.archived.continuing')} onClose={() => onOpenChange(false)}>
        <SheetButton primary icon={<Play className="size-4" />} onClick={job.start} data-phone-continue-confirm>
          {t('pastAgents.continue')}
        </SheetButton>
      </JobSheet>
    </BottomSheet>
  );
}

// JobSheet is the end of a sheet that starts a job: Cancel and its action,
// then what it is doing, which goes on with the sheet closed, or why it failed.
function JobSheet({ job, working, onClose, children }: { job: { busy: boolean; error?: string }; working: string; onClose: () => void; children: ReactNode }) {
  const t = useT();
  return (
    <>
      {job.error && (
        <p className="break-words rounded-2xl border border-rose-500/40 bg-rose-500/10 px-3 py-2 text-body text-rose-200" role="alert">
          {job.error}
        </p>
      )}
      {job.busy && (
        <p className="flex items-center gap-2 px-1 text-body text-subtle" role="status">
          <LoaderCircle className="size-4 shrink-0 animate-spin" />
          {working}
        </p>
      )}
      <div className="flex gap-2">
        <SheetButton onClick={onClose}>{t(job.busy ? 'project.newAgent.keepInBackground' : 'common.cancel')}</SheetButton>
        {!job.busy && children}
      </div>
    </>
  );
}
