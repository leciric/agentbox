// The switcher: every chat in a sheet from the bottom, those that need you
// first, then the one on screen's project: from any chat to any other in two
// taps, the header's title and the row, without going Home.
import { MessagesSquare } from 'lucide-react';
import type * as T from '../../shared/api';
import { SectionIcon } from '../components/v2/SectionIcon';
import { useT } from '../lib/i18n';
import { projectLabel } from '../lib/projectName';
import type { HomeGroup } from './homeGroups';
import { ChatRow, needsYou, type ChatEntry, type Chats } from './PhoneChats';
import { Fold } from './PhoneFold';
import { foldOf, useCollapsed } from './phoneFolders';
import { BottomSheet } from './PhoneSheet';
import { routeHash, type Route } from './route';
import { groupName } from './useHomeGroups';

export function Switcher({ open, onOpenChange, onPick, ...rest }: { open: boolean; onOpenChange: (open: boolean) => void; chats: Chats; groups: HomeGroup[]; here: string; project?: string; onPick: (route: Route) => void }) {
  const t = useT();
  return (
    <BottomSheet
      open={open}
      onOpenChange={onOpenChange}
      title={t('web.phone.switch')}
      action={
        <button type="button" onClick={() => onPick({ kind: 'list' })} className="flex min-h-11 items-center gap-1.5 rounded-full px-3 text-body font-medium text-brand-300 active:bg-surface-raised" data-phone-all>
          <MessagesSquare className="size-4" />
          {t('web.phone.allChats')}
        </button>
      }
      data-phone-switcher
    >
      <ChatSections {...rest} onPick={onPick} />
    </BottomSheet>
  );
}

// ChatSections is the chats under Home's lists of projects (homeGroups.ts),
// what needs you on top. A project and a list fold with a tap on their header.
function ChatSections({ chats, groups, project: first, here, onPick }: { chats: Chats; groups: HomeGroup[]; project?: string; here: string; onPick: (route: Route) => void }) {
  const t = useT();
  const collapsed = useCollapsed();
  const urgent = needsYou(chats.rows);
  const rowsOf = new Map(chats.groups.map((g) => [g.project.name, g.rows]));
  const row = (r: ChatEntry, where?: string) => (
    <ChatRow
      key={routeHash(r.route)}
      icon={r.icon}
      title={r.title}
      subtitle={where ? [r.subtitle, where].filter(Boolean).join(' · ') : r.subtitle}
      status={r.status}
      unread={r.unread}
      plain={r.plain}
      current={here === routeHash(r.route)}
      onClick={() => onPick(r.route)}
      data-phone-chat={r.chat}
    />
  );
  const need = (ps: T.Project[]) => ps.reduce((n, p) => n + urgent.filter((r) => r.project?.name === p.name).length, 0);
  const chatCount = (ps: T.Project[]) => ps.reduce((n, p) => n + (rowsOf.get(p.name)?.filter((r) => !r.plain).length ?? 0), 0);
  const summary = (ps: T.Project[], projects?: boolean) =>
    [projects && t('web.phone.summaryProjects', { count: ps.length }), t('web.phone.summaryChats', { count: chatCount(ps) }), need(ps) > 0 && t('web.phone.summaryNeed', { count: need(ps) })].filter(Boolean).join(' · ');
  const project = (p: T.Project) => {
    const key = `p:${p.name}`;
    const folded = collapsed.has(key);
    return (
      <section key={p.name} className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-1" data-phone-project={p.name} data-phone-folded={folded ? '' : undefined}>
        <Fold name={projectLabel(p)} folded={folded} summary={summary([p])} onToggle={() => collapsed.toggle(key)} data-phone-fold="project" />
        {!folded && (rowsOf.get(p.name) ?? []).filter((r) => !urgent.includes(r)).map((r) => row(r))}
      </section>
    );
  };
  // The project the switcher opened from goes first, out of its list.
  const lead = chats.groups.find((g) => g.project.name === first)?.project;
  return (
    <>
      {urgent.length > 0 && (
        <section className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-1" data-phone-needs-you>
          <h2 className="px-2 pb-1 text-caption font-medium text-amber-300">{t('web.phone.needsYou')}</h2>
          {urgent.map((r) => row(r, r.project ? projectLabel(r.project) : t('shell.nav.home')))}
        </section>
      )}
      <section className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-1" data-phone-home>
        {!urgent.includes(chats.home) && row(chats.home)}
        {row(chats.usage)}
      </section>
      {lead && project(lead)}
      {groups.map((g) => {
        const projects = g.projects.filter((p) => p.name !== first);
        if (projects.length === 0) return null;
        // The rest have no header here: each project has its own.
        if (g.kind === 'rest') return projects.map(project);
        const { folded, key } = foldOf(collapsed, g);
        return (
          <div key={g.id} className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-1" data-phone-folded={folded ? '' : undefined} data-phone-folder={g.section?.id ?? g.id}>
            <Fold name={groupName(t, g)} icon={g.section && <SectionIcon section={g.section} />} folded={folded} summary={summary(projects, true)} onToggle={() => collapsed.toggle(key)} data-phone-fold="folder" />
            {!folded && <div className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-2 pl-2">{projects.map(project)}</div>}
          </div>
        );
      })}
    </>
  );
}
