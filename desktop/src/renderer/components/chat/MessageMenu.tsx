import { useMutation, useQueryClient } from '@tanstack/react-query';
import { Copy, GitFork, MailOpen } from 'lucide-react';
import { use, type ReactNode } from 'react';
import { toast } from 'sonner';
import { ownWords } from '../../../shared/chatWords.ts';
import type * as T from '../../../shared/api';
import { api, sessionOfRef } from '../../lib/api';
import { forgetThread } from '../../lib/chat';
import { applyChatRead } from '../../lib/chatRead';
import { useT } from '../../lib/i18n';
import { requestSessionFocus } from '../../lib/newTask';
import { chooseSession, withSession } from '../../lib/sessions';
import { errorMessage } from '../../lib/utils';
import { ContextMenu, ContextMenuContent, ContextMenuItem, ContextMenuSeparator, ContextMenuTrigger } from '../ui/context-menu';
import { ReadOnlyChatContext } from './chatRef';
import { useChatReadMarker } from './useReadMarker';

// useForkSession forks the session chatRef is into a new one at a message
// of its conversation (NewLeadSessionRequest.forkFrom), and shows the new
// one, its composer focused: it starts on this session's topic and settings,
// its chat a copy up to that message, and its lead is told that conversation
// with its first message. The agents stay with this session.
export function useForkSession(chatRef: string) {
  const queryClient = useQueryClient();
  const project = chatRef.split('/')[0];
  return useMutation({
    mutationFn: (item: string) => api.newLeadSession(project, { forkFrom: { session: sessionOfRef(chatRef) ?? '', item } }),
    onSuccess: (s: T.LeadSession) => {
      forgetThread(queryClient, s.ref);
      queryClient.setQueryData<T.LeadSession[]>(['leadSessions', project], (list) => withSession(list ?? [], s));
      chooseSession(project, s.id);
      requestSessionFocus(s.ref);
      void queryClient.invalidateQueries({ queryKey: ['leadSessions', project] });
    },
    onError: (err) => toast.error(errorMessage(err)),
  });
}

// MessageMenu is a message's right-click menu, a long press on a phone: copy
// it, fork a new session from it in a chat with sessions (a project's or the
// Home chat's), and mark the chat unread from it while the app keeps where you
// stopped reading (useReadMarker). With neither of these, and for a message
// not saved yet, it is the message alone.
export function MessageMenu({ chatRef, item, children }: { chatRef: string; item: T.ChatItem; children: ReactNode }) {
  // A chat only looked back at keeps no position to move.
  const readOnly = use(ReadOnlyChatContext);
  const canMark = useChatReadMarker(chatRef) && !readOnly;
  const canFork = sessionOfRef(chatRef) !== undefined;
  if ((!canFork && !canMark) || item.streaming) return children;
  return (
    <ItemMessageMenu chatRef={chatRef} item={item} canFork={canFork} canMark={canMark}>
      {children}
    </ItemMessageMenu>
  );
}

function ItemMessageMenu({ chatRef, item, canFork, canMark, children }: { chatRef: string; item: T.ChatItem; canFork: boolean; canMark: boolean; children: ReactNode }) {
  const t = useT();
  const queryClient = useQueryClient();
  const fork = useForkSession(chatRef);
  const unread = useMutation({
    mutationFn: () => api.unreadChat(chatRef, item.id),
    onSuccess: (read) => read.on && applyChatRead(queryClient, read),
    onError: (err) => toast.error(errorMessage(err)),
  });
  const copy = () => {
    // What is selected in it, or the whole message.
    const picked = window.getSelection()?.toString();
    void navigator.clipboard.writeText(picked || ownWords(item));
  };
  return (
    <ContextMenu>
      <ContextMenuTrigger asChild>{children}</ContextMenuTrigger>
      <ContextMenuContent data-message-menu>
        <ContextMenuItem icon={Copy} onSelect={copy}>
          {t('chat.message.copy')}
        </ContextMenuItem>
        {canMark && (
          <ContextMenuItem icon={MailOpen} disabled={unread.isPending} onSelect={() => unread.mutate()} data-message-unread>
            {t('chat.message.markUnread')}
          </ContextMenuItem>
        )}
        {canFork && (
          <>
            <ContextMenuSeparator />
            <ContextMenuItem icon={GitFork} disabled={fork.isPending} onSelect={() => fork.mutate(item.id)} data-message-fork>
              {t('chat.message.fork')}
            </ContextMenuItem>
          </>
        )}
      </ContextMenuContent>
    </ContextMenu>
  );
}
