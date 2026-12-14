import { ArrowLeft, ChevronRight, FolderGit2, Search, SearchX, Star, X, type LucideIcon } from 'lucide-react';
import { Fragment, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import * as T from '../../shared/api';
import { countFeature, settingsSectionFeatures } from '../lib/usageStats';
import { countEntries, essentialsId, essentialsSection, search, splitEssentials, type SettingEntry, type SettingGroup, type SettingSection } from '../lib/settingsSearch';
import { cn } from '../lib/utils';
import { Logo } from './Logo';
import { Kbd, Notice, Panel } from './ui/card';
import { ScrollRow } from './ui/scroll-row';
import { SettingsGroup } from './ui/settings';
import { useT } from '../lib/i18n';
import type { Anchor } from '../lib/featureDots';
import { dotLabel, dotOf, FeatureDot, usePendingFeatures, useSeeFeature } from './FeatureDot';
import { Tip } from './ui/tooltip';
import { pendingReveal, useReveal } from '../lib/reveal';

// The Settings page once setup is done: a sidebar of sections, one open at a
// time, with a search across all of them above it. It opens on Essentials, the
// few settings a new user changes (each marked essential where it lives), and
// keeps every section under Advanced, folded until asked for or until a link
// or a search goes into one. The installation's own
// sections come first — what applies to every project on this machine, under
// a few plain headings — then each project's, the way Linear puts a
// workspace's settings above its teams' and Zed keeps user settings apart from
// a project's. Only settings live here: places such as Overview, Media and
// Past agents have their own entries in the app's sidebar. Which section holds what
// is SettingsView's to say (InstalledSettings); this is how it's drawn and
// searched.
//
// The sidebar is a column beside the section while the page is wide enough,
// and a row of chips above it when it isn't: a container query, since the page
// sits beside the app's own sidebar and a wide window can still leave it
// narrow.

export type SectionIcons = Record<string, LucideIcon>;

// The section open last, so coming back to Settings lands where you were.
const sectionKey = 'agentbox.settings.section';

// rememberSection makes id the section Settings opens at next, for a link
// from elsewhere in the app to a section of it.
export function rememberSection(id: string): void {
  localStorage.setItem(sectionKey, id);
}

// openSettingsSection takes the app to a section of Settings from anywhere in
// it, and to one of its settings when entry names it (a SettingEntry's id);
// App listens for the event, and the Settings it mounts brings the setting
// into view.
export const openSettingsEvent = 'agentbox:open-settings';
let linkedEntry: { section: string; entry: string } | undefined;
export function openSettingsSection(id: string, entry?: string): void {
  linkedEntry = entry ? { section: id, entry } : undefined;
  window.dispatchEvent(new CustomEvent(openSettingsEvent, { detail: id }));
}

// closeSettings takes the app back from Settings to the page it was opened
// from; App listens for the event.
export const closeSettingsEvent = 'agentbox:close-settings';
export function closeSettings(): void {
  window.dispatchEvent(new CustomEvent(closeSettingsEvent));
}

export function SettingsPage({ sections, icons, error }: { sections: SettingSection[]; icons: SectionIcons; error?: string }) {
  const t = useT();
  const [stored, setStored] = useState(() => localStorage.getItem(sectionKey) ?? '');
  const [query, setQuery] = useState('');
  const main = useRef<HTMLDivElement>(null);
  const searchBox = useRef<HTMLInputElement>(null);
  const installation = sections.filter((s) => s.scope === 'installation');
  const projects = sections.filter((s) => s.scope === 'project');
  const essentials = essentialsSection(installation, t('settings.page.essentials'), t('settings.page.essentialsDescription'));
  // A section that's gone (a removed project, a section an older version
  // had) opens Essentials instead.
  const open = sections.find((s) => s.id === stored) ?? essentials;
  // Advanced starts unfolded when Settings opens in one of its sections, such
  // as from a link elsewhere in the app.
  const [advancedOpen, setAdvancedOpen] = useState(() => open.id !== essentialsId);
  // A setting to bring into view once its section is open: the first a
  // search found, when Enter opens it.
  const [reveal, setReveal] = useState<string | undefined>(() => (linkedEntry?.section === open.id ? linkedEntry.entry : undefined));
  const select = (id: string, entry?: string) => {
    localStorage.setItem(sectionKey, id);
    setStored(id);
    setQuery('');
    if (id !== essentialsId) setAdvancedOpen(true);
    setReveal(entry);
    if (!entry) main.current?.scrollTo({ top: 0 });
  };
  const found = useMemo(() => search(sections, query), [sections, query]);
  const searching = query.trim() !== '';
  const showAdvanced = advancedOpen || searching;
  // firstFound is the first section a search found and its first setting,
  // which Enter opens.
  const firstFound = searching && found[0] ? { section: found[0].id, entry: found[0].groups[0]?.entries[0]?.id } : undefined;

  useEffect(() => {
    if (!reveal) return;
    const row = main.current?.querySelector<HTMLElement>(`[data-setting-id="${CSS.escape(reveal)}"]`);
    row?.scrollIntoView({ block: 'center' });
    row?.setAttribute('data-revealed', '');
    if (row) linkedEntry = undefined;
    const done = setTimeout(() => row?.removeAttribute('data-revealed'), 1600);
    return () => clearTimeout(done);
  }, [reveal, open.id]);

  const openId = open?.id;
  useEffect(() => {
    if (openId) countFeature(settingsSectionFeatures[openId.startsWith('project:') ? 'project' : openId]);
  }, [openId]);
  // A section marked new (lib/featureDots.ts) is used once it's open.
  const marked = usePendingFeatures();
  const see = useSeeFeature();
  const dotFor = (id: string) => dotOf(`settings:${id}` as Anchor, marked, see);
  const openDot = openId && !searching ? dotFor(openId) : undefined;
  useEffect(() => {
    if (openDot?.on) openDot.clear();
  }, [openId, openDot?.on]); // eslint-disable-line react-hooks/exhaustive-deps
  // A search is counted once per visit, when it's first typed.
  const counted = useRef(false);
  useEffect(() => {
    if (!searching || counted.current) return;
    counted.current = true;
    countFeature(T.FeatureSettingsSearch);
  }, [searching]);

  // "/" or Ctrl+F (⌘F) goes to the search from anywhere on the page, as they
  // do in a browser's and in Linear's settings.
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      const target = event.target as HTMLElement | null;
      const typing = target?.closest('input, textarea, select, [contenteditable="true"]');
      if ((event.key === 'f' && (event.ctrlKey || event.metaKey)) || (event.key === '/' && !typing)) {
        event.preventDefault();
        searchBox.current?.focus();
        searchBox.current?.select();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);

  // Escape goes back, unless something on top of the page (a dialog, a menu)
  // or the field being edited has it for itself.
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== 'Escape' || event.defaultPrevented) return;
      const target = event.target as HTMLElement | null;
      if (target?.closest('input, textarea, select, [contenteditable="true"]')) return;
      if (document.querySelector('[role="dialog"], [role="alertdialog"], [role="menu"], [role="listbox"]')) return;
      closeSettings();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);

  const changed = sections.reduce((n, s) => n + s.groups.reduce((m, g) => m + g.entries.filter((e) => e.modified).length, 0), 0);
  const foundIn = new Map(found.map((s) => [s.id, countEntries(s)]));
  foundIn.set(essentialsId, search([essentials], query).reduce((n, s) => n + countEntries(s), 0));

  const navItem = (section: SettingSection) => {
    const Icon = section.id === essentialsId ? Star : (icons[section.id] ?? FolderGit2);
    const hits = foundIn.get(section.id) ?? 0;
    const active = !searching && section.id === open?.id;
    const dot = dotFor(section.id);
    const button = (
      <button
        key={section.id}
        type="button"
        data-settings-nav={section.id}
        aria-current={active ? 'page' : undefined}
        disabled={searching && hits === 0}
        onClick={() => {
          if (!searching || section.id === essentialsId) return select(section.id);
          document.getElementById(`settings-found-${section.id}`)?.scrollIntoView({ block: 'start', behavior: 'smooth' });
        }}
        className={cn(
          'flex min-w-0 shrink-0 items-center gap-2 whitespace-nowrap rounded-lg px-2.5 py-1.5 text-left text-ui transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand-400/50 @3xl:max-w-none @3xl:py-[7px]',
          active ? 'bg-inverted text-on-inverted' : 'text-muted hover:bg-surface hover:text-primary',
          searching && hits === 0 && 'opacity-40 hover:bg-transparent hover:text-muted',
        )}
      >
        <Icon className={cn('size-4 shrink-0', active ? 'text-on-inverted' : 'text-subtle')} />
        <span className="min-w-0 truncate">{section.title}</span>
        <FeatureDot dot={dot} className="static size-1.5 shrink-0" />
        {searching ? (
          hits > 0 && <span className="ml-auto rounded-full bg-current/10 px-1.5 text-caption tabular-nums">{hits}</span>
        ) : (
          (section.attention ?? 0) > 0 && (
            <span
              className={cn('ml-auto flex items-center gap-1 rounded-full px-1.5 text-caption font-medium tabular-nums', active ? 'bg-current/10' : 'bg-amber-400/15 text-amber-300')}
              title={t('settings.page.toLookAt', { n: section.attention ?? 0 })}
            >
              {section.attention}
            </span>
          )
        )}
      </button>
    );
    return dot.on ? (
      <Tip key={section.id} label={dotLabel(section.title, dot)} side="right">
        {button}
      </Tip>
    ) : (
      button
    );
  };

  return (
    <div className="@container h-full">
      <div className="flex h-full min-h-0 flex-col @3xl:flex-row">
        <aside className="flex shrink-0 flex-col gap-3 border-b border-line-heavy px-3 pb-3 pt-4 @3xl:w-60 @3xl:overflow-y-auto @3xl:border-b-0 @3xl:border-r @3xl:pb-6 @3xl:pt-7">
          <button
            type="button"
            data-settings-back
            onClick={closeSettings}
            className="flex w-fit items-center gap-1.5 rounded-lg px-2 py-1 text-ui text-muted transition-colors hover:bg-surface hover:text-primary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand-400/50"
          >
            <ArrowLeft className="size-4" />
            {t('common.back')}
            <Kbd>Esc</Kbd>
          </button>
          <h1 className="flex items-center gap-2 px-2 text-display font-extrabold tracking-tight text-title"><Logo />{t('common.settings')}</h1>
          <div className="grid gap-1.5">
            <div className="relative">
              <Search className="pointer-events-none absolute left-2.5 top-1/2 size-4 -translate-y-1/2 text-subtle" />
              <input
                ref={searchBox}
                type="search"
                data-settings-search
                aria-label={t('settings.page.search')}
                placeholder={t('settings.page.search')}
                value={query}
                onChange={(event) => setQuery(event.target.value)}
                onKeyDown={(event) => {
                  if (event.key === 'Enter' && firstFound) {
                    event.preventDefault();
                    select(firstFound.section, firstFound.entry);
                  }
                  if (event.key === 'Escape' && query) {
                    event.stopPropagation();
                    setQuery('');
                  }
                }}
                className="h-8 w-full rounded-lg border border-line-strong bg-sunken pl-8 pr-8 text-ui text-primary transition-colors placeholder:text-faint hover:border-line-vivid focus-visible:border-brand-400/60 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand-400/25 [&::-webkit-search-cancel-button]:hidden"
              />
              {query ? (
                <button
                  type="button"
                  aria-label={t('settings.page.clearSearch')}
                  onClick={() => {
                    setQuery('');
                    searchBox.current?.focus();
                  }}
                  className="absolute right-1.5 top-1/2 flex size-5 -translate-y-1/2 items-center justify-center rounded text-subtle hover:text-primary"
                >
                  <X className="size-3.5" />
                </button>
              ) : (
                <span className="pointer-events-none absolute right-2 top-1/2 hidden -translate-y-1/2 @3xl:block">
                  <Kbd>/</Kbd>
                </span>
              )}
            </div>
            {changed > 0 && (
              <button
                type="button"
                data-settings-changed
                onClick={() => setQuery((q) => (/@changed/i.test(q) ? q.replace(/@changed/gi, '').trim() : `@changed ${q}`.trim()))}
                className={cn(
                  'flex w-fit items-center gap-1.5 rounded-md px-2 text-caption transition hover:text-primary',
                  /@changed/i.test(query) ? 'text-brand-300' : 'text-subtle',
                )}
              >
                <span className="h-2.5 w-0.5 rounded-full bg-brand-400" aria-hidden />
                {t('settings.page.changedFromDefault', { n: changed })}
              </button>
            )}
          </div>
          {/* Narrow, the sections are a row that scrolls sideways, faded and
              with a chevron at each end that has more past it. */}
          <div className="-mx-3 @3xl:mx-0">
          <ScrollRow
            aria-label={t('settings.page.sections')}
            active={open?.id}
            className="flex gap-1 px-3 pb-0.5 @3xl:grid @3xl:gap-0.5 @3xl:overflow-visible @3xl:px-0"
          >
            {navItem(essentials)}
            <button
              type="button"
              data-settings-advanced-nav
              aria-expanded={showAdvanced}
              disabled={searching}
              onClick={() => setAdvancedOpen((o) => !o)}
              className="flex shrink-0 items-center gap-1.5 whitespace-nowrap rounded-lg px-2.5 py-1.5 text-left text-ui text-muted transition-colors hover:bg-surface hover:text-primary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand-400/50 disabled:hover:bg-transparent @3xl:mt-3 @3xl:py-[7px]"
            >
              <ChevronRight className={cn('size-4 shrink-0 text-subtle transition-transform', showAdvanced && 'rotate-90')} />
              {t('settings.page.advanced')}
            </button>
            {showAdvanced && installation.map((section, i) => {
              const heading = section.nav !== installation[i - 1]?.nav && section.nav;
              return (
                <Fragment key={section.id}>
                  {heading && (
                    <>
                      <span className="mx-1 w-px shrink-0 self-stretch bg-line @3xl:hidden" aria-hidden />
                      <NavLabel className="@3xl:mt-4">{heading}</NavLabel>
                    </>
                  )}
                  {navItem(section)}
                </Fragment>
              );
            })}
            {showAdvanced && projects.length > 0 && (
              <>
                <span className="mx-1 w-px shrink-0 self-stretch bg-line @3xl:hidden" aria-hidden />
                <NavLabel className="@3xl:mt-4">{t('settings.page.projects')}</NavLabel>
                {projects.map(navItem)}
              </>
            )}
          </ScrollRow>
          </div>
        </aside>

        <main ref={main} className="min-h-0 min-w-0 flex-1 overflow-y-auto" data-settings-main>
          <div className="mx-auto max-w-3xl px-4 py-6 @3xl:px-8 @3xl:py-8">
            {error && <Notice className="mb-5">{error}</Notice>}
            {searching ? (
              <SearchResults found={found} query={query} icons={icons} onOpen={select} />
            ) : open.id === essentialsId ? (
              <SectionView key={open.id} section={open} icon={Star}>
                <AdvancedSections
                  sections={sections}
                  icons={icons}
                  open={advancedOpen}
                  onToggle={() => setAdvancedOpen((o) => !o)}
                  onOpen={select}
                />
              </SectionView>
            ) : (
              <SectionView key={open.id} section={open} icon={icons[open.id] ?? FolderGit2} />
            )}
          </div>
        </main>
      </div>
    </div>
  );
}

function NavLabel({ className, children }: { className?: string; children: ReactNode }) {
  return <span data-heading className={cn('hidden px-2.5 pb-1 text-caption font-medium text-subtle @3xl:block', className)}>{children}</span>;
}

// SectionView draws one section, every setting in it: under Advanced, a
// section is already what was asked for.
function SectionView({ section, icon: Icon, children }: { section: SettingSection; icon: LucideIcon; children?: ReactNode }) {
  return (
    <div className="grid grid-cols-1 gap-8" data-settings-section={section.id}>
      <header className="grid gap-3">
        <div className="flex items-start gap-3">
          <span className="mt-0.5 flex size-9 shrink-0 items-center justify-center rounded-lg bg-brand-500 inset-ring-2 inset-ring-on-brand">
            <Icon className="size-[18px] text-on-brand" />
          </span>
          <div className="min-w-0">
            <h2 className="break-words text-heading font-bold tracking-tight text-title">{section.title}</h2>
            <p className="mt-0.5 text-ui leading-relaxed text-muted">{section.description}</p>
          </div>
        </div>
        {section.header}
      </header>
      {section.groups.map((group) => (
        <Group key={group.id} group={group} />
      ))}
      {children}
      {section.footer}
    </div>
  );
}

// AdvancedSections is Essentials' end: every section of Settings, folded
// under Advanced with how many settings each holds, a click from opening it.
function AdvancedSections({
  sections,
  icons,
  open,
  onToggle,
  onOpen,
}: {
  sections: SettingSection[];
  icons: SectionIcons;
  open: boolean;
  onToggle: () => void;
  onOpen: (id: string) => void;
}) {
  const t = useT();
  const total = sections.reduce((n, s) => n + countEntries(s), 0);
  return (
    <section className="grid grid-cols-1 gap-2.5" data-settings-advanced>
      <AdvancedToggle open={open} onToggle={onToggle}>
        {t('settings.page.advancedSections', { count: total, sections: sections.length })}
      </AdvancedToggle>
      {open && (
        <Panel className="divide-y divide-line-faint">
          {sections.map((section) => {
            const Icon = icons[section.id] ?? FolderGit2;
            const changed = section.groups.reduce((n, g) => n + g.entries.filter((e) => e.modified).length, 0);
            return (
              <button
                key={section.id}
                type="button"
                data-settings-advanced-section={section.id}
                onClick={() => onOpen(section.id)}
                className="group flex w-full min-w-0 items-center gap-3 px-5 py-3 text-left transition-colors hover:bg-surface focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-brand-400/50"
              >
                <Icon className="size-4 shrink-0 text-subtle" />
                <span className="min-w-0 flex-1">
                  <span className="flex min-w-0 items-baseline gap-2">
                    {section.scope === 'project' && <span className="shrink-0 text-caption text-subtle">{t('settings.page.project')}</span>}
                    <span className="min-w-0 truncate text-ui font-medium text-primary">{section.title}</span>
                  </span>
                  <span className="block truncate text-caption text-subtle">{section.description}</span>
                </span>
                <span className="shrink-0 text-micro tabular-nums text-subtle">
                  {t(changed > 0 ? 'settings.page.advancedCountChanged' : 'settings.page.advancedCount', { count: countEntries(section), changed })}
                </span>
                <ChevronRight className="size-4 shrink-0 text-subtle transition group-hover:translate-x-0.5" />
              </button>
            );
          })}
        </Panel>
      )}
    </section>
  );
}

function AdvancedToggle({ open, onToggle, children }: { open: boolean; onToggle: () => void; children: ReactNode }) {
  const t = useT();
  return (
    <button
      type="button"
      aria-expanded={open}
      onClick={onToggle}
      className="flex w-fit items-center gap-1.5 rounded-md px-1 text-ui font-semibold text-primary transition hover:text-title focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand-400/50"
    >
      <ChevronRight className={cn('size-4 text-subtle transition-transform', open && 'rotate-90')} />
      {t('settings.page.advanced')}
      <span className="font-normal text-subtle">· {children}</span>
    </button>
  );
}

// SettingGroups draws a page of settings as Settings opens: the essential
// ones under their groups, then the rest folded under Advanced, still under
// theirs. A project's Settings tab draws its settings with this, so a setting
// looks the same on either page.
export function SettingGroups({ groups }: { groups: SettingGroup[] }) {
  const { essentials, advanced } = splitEssentials(groups);
  return (
    <>
      {essentials.map((group) => (
        <Group key={group.id} group={group} />
      ))}
      {advanced.length > 0 && <Advanced groups={advanced} />}
    </>
  );
}

function Group({ group, unfold }: { group: SettingGroup; unfold?: boolean }) {
  if (group.cards) {
    return (
      <section className="grid gap-2.5" data-settings-group={group.id}>
        <GroupHeader title={group.title} description={group.description} />
        <div className="grid grid-cols-1 gap-3">
          {group.entries.map((entry) => (
            <div key={entry.id} className="min-w-0 rounded-2xl" data-setting-id={entry.id}>
              {entry.render()}
            </div>
          ))}
        </div>
      </section>
    );
  }
  return (
    <SettingsGroup title={group.title} description={group.description}>
      {foldRuns(group.entries).map((run) =>
        run.fold ? <Fold key={`fold:${run.entries[0].id}`} label={run.fold} entries={run.entries} open={unfold} /> : <Entry key={run.entries[0].id} entry={run.entries[0]} />,
      )}
    </SettingsGroup>
  );
}

function GroupHeader({ title, description }: { title: ReactNode; description?: ReactNode }) {
  return (
    <header className="px-1">
      <h2 className="text-ui font-semibold text-primary">{title}</h2>
      {description && <p className="mt-0.5 text-caption leading-relaxed text-subtle">{description}</p>}
    </header>
  );
}

// foldRuns parts a group's entries into the ones drawn as rows and the runs
// that share a fold, in their order.
function foldRuns(entries: SettingEntry[]): { fold?: string; entries: SettingEntry[] }[] {
  const runs: { fold?: string; entries: SettingEntry[] }[] = [];
  for (const entry of entries) {
    const last = runs[runs.length - 1];
    if (entry.fold && last?.fold === entry.fold) last.entries.push(entry);
    else runs.push({ fold: entry.fold, entries: [entry] });
  }
  return runs;
}

// Fold is a few rows of a group kept closed under one line that says what
// they are, how many, and how many are changed, so a change never hides
// behind it. Search results open it, and so does the command palette asking
// for a row inside.
function Fold({ label, entries, open: unfold }: { label: string; entries: SettingEntry[]; open?: boolean }) {
  const t = useT();
  const asked = (id?: string) => !!id && entries.some((e) => e.id === id);
  const [open, setOpen] = useState(() => !!unfold || asked(pendingReveal()?.setting));
  const reveal = useReveal();
  useEffect(() => {
    if (asked(pendingReveal()?.setting)) setOpen(true);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [reveal]);
  const changed = entries.filter((e) => e.modified).length;
  return (
    <div className="min-w-0" data-settings-fold={label}>
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen((o) => !o)}
        className="flex w-full min-w-0 items-center gap-2 px-5 py-3.5 text-left text-ui text-secondary transition hover:text-primary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-brand-400/50"
      >
        <ChevronRight className={cn('size-4 shrink-0 text-subtle transition-transform', open && 'rotate-90')} />
        <span className="min-w-0 truncate font-medium">{label}</span>
        {entries.length > 1 && (
          <span className="shrink-0 text-caption text-subtle">
            {t(changed > 0 ? 'settings.page.advancedCountChanged' : 'settings.page.advancedCount', { count: entries.length, changed })}
          </span>
        )}
        {entries.length === 1 && changed > 0 && <span className="size-1.5 shrink-0 rounded-full bg-brand-400" title={t('settings.page.changed')} />}
      </button>
      {open && (
        <div className="divide-y divide-line-faint border-t border-line-faint">
          {entries.map((entry) => (
            <Entry key={entry.id} entry={entry} />
          ))}
        </div>
      )}
    </div>
  );
}

// Entry is one setting's row, marked at its edge when it's been changed from
// its default, the way VS Code marks a modified setting.
function Entry({ entry }: { entry: SettingEntry }) {
  const t = useT();
  return (
    <div className="relative" data-setting-id={entry.id} data-modified={entry.modified ? '' : undefined}>
      {entry.modified && (
        <span className="absolute inset-y-4 left-0 w-0.5 rounded-r-full bg-brand-400" title={t('settings.page.changed')}>
          <span className="sr-only">{t('settings.page.changed')}</span>
        </span>
      )}
      {entry.render()}
    </div>
  );
}

// Advanced is the settings most people never change, folded until asked for,
// as Raycast and VS Code keep theirs, each still under its group. It says how
// many it holds and how many of them are changed, so a change never hides
// behind the fold.
function Advanced({ groups }: { groups: SettingGroup[] }) {
  const t = useT();
  const entries = groups.flatMap((g) => g.entries);
  // Opened from the command palette at a setting folded here, it unfolds.
  const asked = (id?: string) => !!id && entries.some((e) => e.id === id);
  const [open, setOpen] = useState(() => asked(pendingReveal()?.setting));
  const reveal = useReveal();
  useEffect(() => {
    if (asked(pendingReveal()?.setting)) setOpen(true);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [reveal]);
  const changed = entries.filter((e) => e.modified).length;
  return (
    <section className="grid grid-cols-1 gap-8" data-settings-advanced>
      <AdvancedToggle open={open} onToggle={() => setOpen((o) => !o)}>
        {t(changed > 0 ? 'settings.page.advancedCountChanged' : 'settings.page.advancedCount', { count: entries.length, changed })}
      </AdvancedToggle>
      {open && groups.map((group) => <Group key={group.id} group={group} />)}
    </section>
  );
}

function SearchResults({ found, query, icons, onOpen }: { found: SettingSection[]; query: string; icons: SectionIcons; onOpen: (id: string, entry?: string) => void }) {
  const t = useT();
  const total = found.reduce((n, s) => n + countEntries(s), 0);
  if (total === 0) {
    return (
      <div className="grid justify-items-center gap-2 py-16 text-center" data-settings-results="0">
        <SearchX className="size-6 text-subtle" />
        <p className="text-sm text-secondary">{t('settings.page.noMatch', { query: query.trim() })}</p>
        <p className="max-w-sm text-ui leading-relaxed text-subtle">
          {t.rich('settings.page.noMatchHint', { code: (c) => <span className="font-mono text-tertiary">{c}</span> })}
        </p>
      </div>
    );
  }
  return (
    <div className="grid gap-10" data-settings-results={total}>
      <p className="px-1 text-ui text-subtle">
        {t('settings.page.found', { count: total })}
      </p>
      {found.map((section) => {
        const Icon = icons[section.id] ?? FolderGit2;
        return (
          <div key={section.id} id={`settings-found-${section.id}`} className="grid scroll-mt-6 gap-5">
            <button
              type="button"
              onClick={() => onOpen(section.id, section.groups[0]?.entries[0]?.id)}
              className="group flex min-w-0 max-w-full items-center gap-2 rounded-md text-left text-heading font-semibold text-title focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-brand-400/50"
            >
              <Icon className="size-4 shrink-0 text-brand-300" />
              {section.scope === 'project' && <span className="shrink-0 font-normal text-subtle">{t('settings.page.project')}</span>}
              <span className="min-w-0 truncate">{section.title}</span>
              <ChevronRight className="size-4 shrink-0 text-subtle transition group-hover:translate-x-0.5" />
            </button>
            {section.groups.map((group) => (
              <Group key={group.id} group={group} unfold />
            ))}
          </div>
        );
      })}
    </div>
  );
}
