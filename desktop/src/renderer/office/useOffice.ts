// useOffice is the Office's model of every project, its lead and its agents
// (model.ts), read from the same queries the sidebar and the panels read.
// Cockpit mode (components/cockpit) reads it too.
import { useQueries, useQuery } from '@tanstack/react-query';
import { useMemo } from 'react';
import type * as T from '../../shared/api';
import { api } from '../lib/api';
import { projectChatPoll } from '../lib/chat.ts';
import { useReviewQueue } from '../lib/inboxPages';
import { useReviewing } from '../lib/reviewAlert';
import { useAgentCounts } from '../lib/useAgentCounts';
import { officeModel, type OfficeModel } from './model';

const dataOf = <T,>(results: { data: T | undefined }[]) => results.map((r) => r.data);

// useOffice reads what the Office shows: the same queries the sidebar and the
// panels read, so it says what they say and moves when they do.
export function useOffice(): { model: OfficeModel; loaded: boolean; agents: ReadonlyMap<string, T.Agent>; review: readonly T.ReviewItem[]; fleets: ReadonlyMap<string, T.Fleet | undefined> } {
  const counts = useAgentCounts();
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects });
  const names = useMemo(() => (projects.data ?? []).map((p) => p.name), [projects.data]);
  // combine keeps only each query's data, which the query cache shares
  // structurally: the arrays are the same until a query's data changes, so
  // the maps below are made again only then, not on every render.
  const fleetData = useQueries({ queries: names.map((name) => ({ queryKey: ['fleet', name], queryFn: () => api.fleet(name), refetchInterval: 30_000 })), combine: dataOf });
  const questionData = useQueries({ queries: names.map((name) => ({ queryKey: ['questions', name], queryFn: () => api.questions(name) })), combine: dataOf });
  const leadData = useQueries({ queries: names.map((name) => ({ queryKey: ['projectChat', name], queryFn: () => api.projectChat(name), refetchInterval: projectChatPoll })), combine: dataOf });
  const reviewing = useReviewing();
  const queue = useReviewQueue(reviewing);
  const review = useMemo(() => (reviewing ? (queue.data?.items ?? []) : []), [reviewing, queue.data]);
  const fleetMap = useMemo(() => new Map(names.map((n, i) => [n, fleetData[i]])), [names, fleetData]);
  const qMap = useMemo(() => new Map(names.map((n, i) => [n, Array.isArray(questionData[i]) ? questionData[i] : undefined])), [names, questionData]);
  const leadMap = useMemo(() => new Map(names.map((n, i) => [n, leadData[i]])), [names, leadData]);
  const model = useMemo(
    () => officeModel({ projects: projects.data ?? [], rows: counts.rows, fleets: fleetMap, questions: qMap, leads: leadMap, review }),
    [projects.data, counts.rows, fleetMap, qMap, leadMap, review],
  );
  const agents = useMemo(() => new Map(counts.rows.map((r) => [r.agent.ref, r.agent])), [counts.rows]);
  return { model, loaded: counts.loaded && !!projects.data, agents, review, fleets: fleetMap };
}
