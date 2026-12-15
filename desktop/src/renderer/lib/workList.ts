// The Work page's list query (components/WorkView.tsx), shared with what
// reads its first page before the page opens: the sidebar's Work button, on
// hover, so the click finds the rows already loaded.
import { infiniteQueryOptions, type QueryClient } from '@tanstack/react-query';
import type * as T from '../../shared/api';
import { api } from './api';
import { type WorkFilter, workKey, workQuery } from './work';

// How many rows a page reads.
export const workPageSize = 50;

export const workListQuery = (project: string | undefined, filter: WorkFilter, q: string) =>
  infiniteQueryOptions({
    queryKey: [...workKey, project ?? '', filter, q],
    queryFn: ({ pageParam }) => api.workPage(workQuery(filter, q, workPageSize, pageParam || undefined), project),
    initialPageParam: '',
    getNextPageParam: (last: T.WorkPage) => last.next || undefined,
  });

// prefetchWork reads the first page of a project's Work page, or every
// project's, unless it was read within the query's staleTime.
export function prefetchWork(queryClient: QueryClient, project?: string): void {
  void queryClient.prefetchInfiniteQuery(workListQuery(project, '', ''));
}
