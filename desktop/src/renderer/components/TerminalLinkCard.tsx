import { useQuery, useQueryClient } from '@tanstack/react-query';
import { CircleDot, FileText, Globe, LoaderCircle, MonitorSmartphone } from 'lucide-react';
import { useEffect, useMemo, useState, useSyncExternalStore, type ReactNode } from 'react';
import { toast } from 'sonner';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { canShowFiles, openFile } from '../lib/files';
import { useT } from '../lib/i18n';
import { requestReveal } from '../lib/reveal';
import { showProjectView } from '../lib/rightPanel';
import { previewOf, webAddress, type HoveredLink, type LinkTarget } from '../lib/terminalLinks';
import type { AgentTerminal } from '../lib/terminals';
import { errorMessage, onMac } from '../lib/utils';
import { prChecksText, prState } from '../lib/agentStatus';
import { PrChip } from './PrChip';
import { PullRequestModal } from './PullRequestModal';
import { usePullLabels } from './PullRequestsPanel';
import { Badge } from './ui/badge';
import { Popover, PopoverAnchor, PopoverContent } from './ui/popover';

// How long the pointer rests on a link before its card: sweeping over a
// terminal shows nothing and reads nothing. A marked link's address (OSC 8)
// shows at once, since its text may say another.
const restMs = 250;

// A link's pull request or issue: kept as long as the daemon keeps it, and
// not asked for again when it fails.
const forgeLinkQuery = (project: string, ref: string) => ({
  queryKey: ['forgeLink', project, ref],
  queryFn: () => api.forgeLink(project, ref),
  staleTime: 60_000,
  retry: false,
});

// TerminalLinkCard is what the links of an agent's terminal do: a card for
// the one under the pointer, which says where it goes, and opening it.
export function TerminalLinkCard({ agent, terminal }: { agent: T.Agent; terminal: AgentTerminal }) {
  const queryClient = useQueryClient();
  const links = terminal.links;
  const hovered = useSyncExternalStore(links.subscribe, links.getHovered);
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  const preview = useQuery({ queryKey: ['preview'], queryFn: api.preview, staleTime: Infinity });
  const project = projects.data?.find((p) => p.name === agent.project);
  const forge = !project || project.noRemote ? undefined : project.githubRepo ? 'github' : 'gitlab';
  const addr = preview.data?.addr;
  const [viewing, setViewing] = useState<T.ForgeLink | null>(null);
  const [rested, setRested] = useState<HoveredLink | null>(null);

  useEffect(() => {
    const web = (url: string) => {
      const address = webAddress(url);
      if (address) void window.agentbox.openExternal(address).catch((err) => toast.error(errorMessage(err)));
    };
    const forgeLink = async (target: LinkTarget & { kind: 'forge' }) => {
      let link: T.ForgeLink;
      try {
        link = await queryClient.fetchQuery(forgeLinkQuery(agent.project, target.ref));
      } catch (err) {
        // An address opens in the browser whoever can read it; a number is
        // nothing without its repository.
        if (target.url) web(target.url);
        else toast.error(errorMessage(err));
        return;
      }
      if (link.kind === 'pull' && link.project) return setViewing(link);
      // The app lists a project's open issues.
      if (link.kind === 'issue' && link.project === agent.project && link.state === 'open' && showProjectView('issues')) {
        return requestReveal({ selector: `[data-issue="${link.number}"]`, issue: { project: link.project, number: link.number } });
      }
      web(target.url ?? link.url);
    };
    const open = (target: LinkTarget) => {
      if (target.kind === 'web') web(target.url);
      else if (target.kind === 'preview') web(previewOf(target.url, agent, addr));
      else if (target.kind === 'file') openFile(agent.ref, target.path, target.line);
      else void forgeLink(target);
    };
    const files = () => queryClient.fetchQuery({ queryKey: ['files', agent.ref], queryFn: () => api.files(agent.ref), staleTime: 4000 });
    return links.serve({ root: agent.worktree, forge, files: canShowFiles() ? files : undefined }, open);
  }, [links, agent, forge, addr, queryClient]);

  useEffect(() => {
    if (!hovered) return setRested(null);
    if (hovered.marked) return setRested(hovered);
    const timer = setTimeout(() => setRested(hovered), restMs);
    return () => clearTimeout(timer);
  }, [hovered]);

  // The card is for what is under the pointer now, not what it rested on before.
  const shown = hovered && rested === hovered ? hovered : null;
  const anchor = useMemo(() => ({ current: { getBoundingClientRect: () => boxOf(shown, terminal) } }), [shown, terminal]);
  return (
    <>
      <Popover open={!!shown}>
        <PopoverAnchor virtualRef={anchor} />
        {shown && (
          <PopoverContent
            side="top"
            align="start"
            collisionPadding={8}
            // It is only read: the pointer goes through it, and the keyboard
            // stays in the terminal.
            className="pointer-events-none grid w-max max-w-[min(26rem,calc(100vw-1rem))] gap-1.5 px-3 py-2.5 text-caption"
            onOpenAutoFocus={(event) => event.preventDefault()}
            onCloseAutoFocus={(event) => event.preventDefault()}
            role="tooltip"
            data-terminal-link={shown.target.kind}
          >
            <Card link={shown} agent={agent} addr={addr} />
          </PopoverContent>
        )}
      </Popover>
      {viewing?.project && <Pull link={viewing} project={viewing.project} onClose={() => setViewing(null)} />}
    </>
  );
}

// boxOf is where the first row of a link is on the page.
function boxOf(link: HoveredLink | null, terminal: AgentTerminal): DOMRect {
  const screen = terminal.element.querySelector('.xterm-screen')?.getBoundingClientRect();
  if (!link || !screen) return new DOMRect();
  const { cols, rows, buffer } = terminal.term;
  const width = screen.width / cols;
  const height = screen.height / rows;
  const { start, end } = link.range;
  const row = Math.max(0, start.y - 1 - buffer.active.viewportY);
  const last = end.y === start.y ? end.x : cols;
  return new DOMRect(screen.left + (start.x - 1) * width, screen.top + row * height, (last - start.x + 1) * width, height * (end.y - start.y + 1));
}

function Card({ link, agent, addr }: { link: HoveredLink; agent: T.Agent; addr?: string }) {
  const t = useT();
  const { target } = link;
  const marked = link.marked && <span className="text-subtle">{t('agent.terminal.link.marked')}</span>;
  switch (target.kind) {
    case 'web':
      return (
        <>
          {marked}
          <Line icon={<Globe />}>
            <Address url={target.url} />
          </Line>
          <Hint to="browser" />
        </>
      );
    case 'preview': {
      const url = previewOf(target.url, agent, addr);
      return (
        <>
          {marked}
          <Line icon={<MonitorSmartphone />}>
            <Address url={url || target.url} />
          </Line>
          <span className="text-subtle">{t(url ? 'agent.terminal.link.preview' : 'agent.terminal.link.previewOff')}</span>
          {url && <Hint to="browser" />}
        </>
      );
    }
    case 'file':
      return (
        <>
          <Line icon={<FileText />}>
            <span className="break-all font-mono text-secondary">
              {target.path}
              {target.line && <span className="text-subtle">:{target.line}</span>}
            </span>
          </Line>
          <Hint to="file" />
        </>
      );
    case 'forge':
      return (
        <>
          <ForgeCard target={target} project={agent.project} />
          {link.marked && target.url && (
            <>
              {marked}
              <Address url={target.url} />
            </>
          )}
        </>
      );
  }
}

function ForgeCard({ target, project }: { target: LinkTarget & { kind: 'forge' }; project: string }) {
  const t = useT();
  const read = useQuery(forgeLinkQuery(project, target.ref));
  const link = read.data;
  if (!link) {
    return (
      <>
        {target.url && (
          <Line icon={<Globe />}>
            <Address url={target.url} />
          </Line>
        )}
        {read.error ? (
          <span className="break-words text-subtle">{t('agent.terminal.link.missing', { ref: target.url ? new URL(target.url).pathname.slice(1) : target.ref, error: errorMessage(read.error) })}</span>
        ) : (
          <span className="flex items-center gap-1.5 text-subtle">
            <LoaderCircle className="size-3.5 animate-spin" />
            {t('common.loading')}
          </span>
        )}
        {read.error && target.url && <Hint to="browser" />}
      </>
    );
  }
  const here = !!link.project && (link.kind === 'pull' || (link.project === project && link.state === 'open' && canShowFiles()));
  return (
    <>
      <span className="break-words text-ui font-medium text-title">{link.title}</span>
      <span className="flex flex-wrap items-center gap-x-1.5 gap-y-1 text-subtle">
        {link.kind === 'pull' ? (
          <>
            <PrChip pr={{ ...pullOf(link), url: '' }} />
            <span>{[prState(pullOf(link)), link.checks && t('agent.pr.checks', { checks: prChecksText(link.checks) })].filter(Boolean).join(' · ')}</span>
          </>
        ) : (
          <Badge variant={link.state === 'open' ? 'info' : 'default'}>
            <CircleDot className="size-3" />#{link.number} {t(link.state === 'open' ? 'memory.pulls.state.open' : 'memory.pulls.state.closed')}
          </Badge>
        )}
        <span className="font-mono">{link.repo}</span>
        {link.author && <span>{t('agent.terminal.link.by', { author: link.author })}</span>}
      </span>
      <Hint to={here ? 'app' : 'browser'} />
    </>
  );
}

const pullOf = (link: T.ForgeLink): T.PullRequest => ({ number: link.number, title: link.title, state: link.state, checks: link.checks ?? '', url: link.url, draft: link.draft, author: link.author });

// Pull is the pull request a link opened, in the app's own view of one, over
// the terminal it was read in.
function Pull({ link, project, onClose }: { link: T.ForgeLink; project: string; onClose: () => void }) {
  const { edits, toggleLabel } = usePullLabels(project);
  const pr = pullOf(link);
  return <PullRequestModal project={project} pr={pr} onClose={onClose} canMerge={false} mergeRunning={false} onMerge={() => {}} edits={edits} onToggleLabel={(label, on) => toggleLabel(pr, label, on)} />;
}

function Line({ icon, children }: { icon: ReactNode; children: ReactNode }) {
  return (
    <span className="flex min-w-0 items-start gap-1.5 [&>svg]:mt-0.5 [&>svg]:size-3.5 [&>svg]:shrink-0 [&>svg]:text-subtle">
      {icon}
      <span className="min-w-0">{children}</span>
    </span>
  );
}

// Address is a whole address with the part that says whose it is standing out,
// cut when it is very long.
function Address({ url }: { url: string }) {
  const { protocol, host } = new URL(url);
  const from = protocol.length + 2;
  const authority = url.slice(from).split(/[/?#]/, 1)[0];
  const rest = url.slice(from + authority.length);
  return (
    <span className="break-all font-mono text-subtle" data-terminal-link-address={url}>
      {protocol}//{authority.slice(0, authority.length - host.length)}
      <span className="font-medium text-title">{host}</span>
      {rest.length > 300 ? `${rest.slice(0, 300)}…` : rest}
    </span>
  );
}

function Hint({ to }: { to: 'browser' | 'app' | 'file' }) {
  const t = useT();
  return <span className="text-faint">{t(`agent.terminal.link.${to}`, { keys: t('agent.terminal.link.click', { key: onMac ? '⌘' : 'Ctrl +' }) })}</span>;
}
