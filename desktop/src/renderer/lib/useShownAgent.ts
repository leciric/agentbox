import { useQuery } from '@tanstack/react-query';
import type * as T from '../../shared/api';
import { api } from './api';

// useShownAgent is the agent a view is open on: from the list everyone reads,
// or, for one of another computer that is off, which the list leaves out until
// it is back, asked for by itself: the daemon has it as last synced. gone says
// neither has it, once both were read.
export function useShownAgent(ref: string | undefined): { agent?: T.Agent; gone: boolean } {
  const agents = useQuery({ queryKey: ['agents'], queryFn: api.agents });
  const listed = ref ? agents.data?.find((a) => a.ref === ref) : undefined;
  const elsewhere = !!ref && ref.includes('@');
  const away = useQuery({ queryKey: ['awayAgent', ref], queryFn: () => api.oneAgent(ref!), enabled: elsewhere && !!agents.data && !listed, retry: false });
  const agent = listed ?? (elsewhere && !away.isError ? away.data : undefined);
  return { agent, gone: !!ref && !!agents.data && !agent && (!elsewhere || away.isError) };
}
