import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useMemo } from 'react';
import { api } from './api';
import { chatsUnreadKey, readChatsUnread } from './chatRead';

// useChatsUnread is the chats marked unread from a message and not read since
// (Settings.chatReadMarker), by ref: their unread dot is lit whatever was seen
// of them, the chat on screen's too. Empty with the setting off.
export function useChatsUnread(): ReadonlySet<string> {
  const queryClient = useQueryClient();
  const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
  const on = !!settings.data?.chatReadMarker;
  const query = useQuery({ queryKey: chatsUnreadKey, queryFn: () => readChatsUnread(queryClient, api.chatsUnread), enabled: on, staleTime: Infinity });
  const marked = on ? query.data?.marked : undefined;
  return useMemo(() => new Set(marked), [marked]);
}
