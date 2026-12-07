import { useQuery } from '@tanstack/react-query';
import { Activity, Network } from 'lucide-react';
import { lazy, Suspense, useState, type ReactNode } from 'react';
import type { View } from '../../App';
import { api } from '../../lib/api';
import { counts, visible } from '../../lib/graph';
import { useT } from '../../lib/i18n';
import { ErrorBoundary } from '../ErrorBoundary';
import { Select, SelectOption } from '../ui/select';
import { Switch } from '../ui/switch';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '../ui/tabs';

// React Flow and ELK load with the Graph, not with the app.
const GraphCanvas = lazy(() => import('./GraphCanvas').then((m) => ({ default: m.GraphCanvas })));

// windows are the time windows the Graph offers, in days.
const windows = [1, 7, 30, 90];

// DashboardPanel is Home's Dashboard tab: views across every project, each a
// sub-tab. Overview (overview: every project's agents, their recent work and
// the machine's load, which was Home's Status tab and before it the Overview
// page) comes first, as the app opens on it; the Graph second.
// The sub-tab last open is kept for the session, as Home's tabs unmount it.
let lastTab = 'overview';

export function DashboardPanel({ overview, onSelect }: { overview: ReactNode; onSelect: (view: View) => void }) {
  const t = useT();
  const [tab, setTab] = useState(lastTab);
  return (
    <Tabs
      value={tab}
      onValueChange={(v) => {
        lastTab = v;
        setTab(v);
      }}
      className="flex h-full min-h-0 flex-col"
    >
      <div className="flex shrink-0 px-4 pb-2 md:px-8">
        <TabsList>
          {/* data-home-tab="status": what pointed at Home's Status tab finds
              its content here. */}
          <TabsTrigger value="overview" data-dashboard-tab="overview" data-home-tab="status">
            <Activity />
            {t('dashboard.tab.overview')}
          </TabsTrigger>
          <TabsTrigger value="graph" data-dashboard-tab="graph">
            <Network />
            {t('dashboard.tab.graph')}
          </TabsTrigger>
        </TabsList>
      </div>
      <TabsContent value="overview" className="overflow-hidden">
        {overview}
      </TabsContent>
      <TabsContent value="graph" className="flex flex-col overflow-hidden">
        <GraphPanel onSelect={onSelect} />
      </TabsContent>
    </Tabs>
  );
}

// The Graph's filters, kept for the session as its tab comes and goes.
const homeKey = 'agentbox.graph.showHome';
function readHome(): boolean {
  try {
    return localStorage.getItem(homeKey) !== 'false';
  } catch {
    return true;
  }
}
function writeHome(v: boolean) {
  try {
    localStorage.setItem(homeKey, String(v));
  } catch {
    // Private mode or no storage: the choice lasts the session.
  }
}
const lastFilters = { retired: false, days: 7, emptyProjects: true, home: readHome() };

function GraphPanel({ onSelect }: { onSelect: (view: View) => void }) {
  const t = useT();
  const [retired, setRetiredState] = useState(lastFilters.retired);
  const [days, setDaysState] = useState(lastFilters.days);
  const [emptyProjects, setEmptyState] = useState(lastFilters.emptyProjects);
  const [home, setHomeState] = useState(lastFilters.home);
  const setHome = (v: boolean) => {
    writeHome(v);
    setHomeState((lastFilters.home = v));
  };
  const setRetired = (v: boolean) => setRetiredState((lastFilters.retired = v));
  const setDays = (v: number) => setDaysState((lastFilters.days = v));
  const setEmptyProjects = (v: boolean) => setEmptyState((lastFilters.emptyProjects = v));
  // Live: events.ts invalidates ['graph'] as agents, sessions, groups and
  // projects change; messages between projects have no event, so a minute.
  const graph = useQuery({
    queryKey: ['graph', retired, days],
    queryFn: () => api.graph(retired, days),
    refetchInterval: 60_000,
    placeholderData: (previous) => previous,
  });
  const shown = graph.data ? visible(graph.data, { emptyProjects, home }) : undefined;
  const c = shown ? counts(shown) : undefined;
  return (
    <div className="flex min-h-0 flex-1 flex-col gap-3 px-4 pb-4 md:px-8 md:pb-6">
      <div className="flex flex-wrap items-center gap-x-5 gap-y-2">
        <p className="min-w-0 flex-1 basis-80 text-ui text-muted">{t('dashboard.graph.intro')}</p>
        <label className="flex items-center gap-2 text-ui text-secondary">
          <Switch checked={retired} onCheckedChange={setRetired} data-graph-filter="retired" />
          {t('dashboard.graph.retired')}
        </label>
        <label className="flex items-center gap-2 text-ui text-secondary">
          <Switch checked={emptyProjects} onCheckedChange={setEmptyProjects} data-graph-filter="empty" />
          {t('dashboard.graph.emptyProjects')}
        </label>
        <label className="flex items-center gap-2 text-ui text-secondary">
          <Switch checked={home} onCheckedChange={setHome} data-graph-filter="home" />
          {t('dashboard.graph.homeProject')}
        </label>
        <div className="w-40" title={t('dashboard.graph.windowHint')}>
          <Select value={String(days)} onChange={(v) => setDays(Number(v))} aria-label={t('dashboard.graph.window')} data-graph-filter="days">
            {windows.map((d) => (
              <SelectOption key={d} value={String(d)}>
                {t('dashboard.graph.days', { count: d })}
              </SelectOption>
            ))}
          </Select>
        </div>
      </div>
      {c && <p className="text-caption text-subtle">{t('dashboard.graph.summary', c)}</p>}
      <div className="relative min-h-[360px] flex-1 overflow-hidden rounded-xl border border-line-faint bg-sunken">
        {graph.error ? (
          <Centered>{t('dashboard.graph.error', { error: String((graph.error as Error).message ?? graph.error) })}</Centered>
        ) : !shown ? (
          <Centered>{t('dashboard.graph.loading')}</Centered>
        ) : shown.nodes.length === 0 ? (
          <Centered>{t('dashboard.graph.empty')}</Centered>
        ) : (
          // A canvas that fails (its chunk didn't load, a layout threw) says
          // so here rather than taking Home down with it.
          <ErrorBoundary fallback={(error) => <Centered>{t('dashboard.graph.error', { error: error instanceof Error ? error.message : String(error) })}</Centered>}>
            <Suspense fallback={<Centered>{t('dashboard.graph.loading')}</Centered>}>
              <GraphCanvas graph={shown} onSelect={onSelect} />
            </Suspense>
          </ErrorBoundary>
        )}
      </div>
    </div>
  );
}

function Centered({ children }: { children: React.ReactNode }) {
  return <div className="absolute inset-0 flex items-center justify-center p-6 text-center text-ui text-muted">{children}</div>;
}
