import { useMutation } from '@tanstack/react-query';
import { useState, type KeyboardEvent, type ReactNode } from 'react';
import { toast } from 'sonner';
import type * as T from '../../../shared/api';
import { api, ApiError } from '../../lib/api';
import { useT } from '../../lib/i18n';
import { errorMessage } from '../../lib/utils';

// changeable are the deliveries of a message the AI tool doesn't have yet,
// which the daemon still lets you edit or withdraw (chat.Manager.EditWaiting).
const changeable = new Set(['waiting', 'deferred', 'held', 'waking']);

export const canChangeWaiting = (item: T.ChatItem) => item.kind === 'aside' && changeable.has(item.delivery ?? '');

// AsideMessage is a message sent while the chat was busy: the message, what
// became of it, and while it still waits, Edit and Withdraw. The daemon has
// the last word: should the tool take it first, it answers 409 and the
// message stays as it went.
export function AsideMessage({ item, chatRef, message, delivered }: { item: T.ChatItem; chatRef: string; message: ReactNode; delivered: ReactNode }) {
  const t = useT();
  const [draft, setDraft] = useState<string | null>(null);
  const [late, setLate] = useState(false);
  const open = canChangeWaiting(item);
  const refused = (err: unknown) => {
    if (err instanceof ApiError && err.status === 409) {
      setDraft(null);
      setLate(true);
    } else toast.error(errorMessage(err));
  };
  const edit = useMutation({ mutationFn: (text: string) => api.editChatMessage(chatRef, item.id, text), onSuccess: () => setDraft(null), onError: refused });
  const withdraw = useMutation({ mutationFn: () => api.withdrawChatMessage(chatRef, item.id), onError: refused });

  if (item.delivery === 'withdrawn') {
    return (
      <span className="pr-1 text-[12px] italic text-faint" data-chat-delivery="withdrawn">
        {t('chat.delivery.withdrawn')}
      </span>
    );
  }
  // Delivered while it was being edited: the edit box goes, and says why.
  const editing = draft !== null && open;
  const tooLate = late || (draft !== null && !open);
  const save = () => {
    const text = (draft ?? '').trim();
    if (text === (item.text ?? '').trim()) setDraft(null);
    else edit.mutate(text);
  };
  const keys = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
      e.preventDefault();
      save();
    } else if (e.key === 'Escape') {
      e.preventDefault();
      setDraft(null);
    }
  };
  return (
    <>
      {editing ? (
        <div className="flex w-[85%] flex-col items-end gap-1.5" data-chat-editing>
          <textarea
            autoFocus
            aria-label={t('chat.waiting.editLabel')}
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            onKeyDown={keys}
            rows={Math.min(8, Math.max(2, draft.split('\n').length))}
            className="w-full resize-none rounded-2xl border border-line bg-surface-raised px-3.5 py-2.5 text-sm leading-relaxed text-primary outline-none focus:border-line-strong"
          />
          <div className="flex items-center gap-1">
            <button type="button" className="rounded-md px-2 py-1 text-xs text-muted hover:bg-surface-hover hover:text-primary" onClick={() => setDraft(null)}>
              {t('chat.waiting.cancel')}
            </button>
            <button
              type="button"
              className="rounded-md bg-surface-hover px-2 py-1 text-xs text-primary hover:bg-surface-raised disabled:opacity-50"
              disabled={edit.isPending || (!draft.trim() && !item.images?.length && !item.files?.length)}
              onClick={save}
              data-chat-save
            >
              {t('chat.waiting.save')}
            </button>
          </div>
        </div>
      ) : (
        message
      )}
      <div className="flex items-center gap-2">
        {delivered}
        {open && !editing && (
          <>
            <button type="button" className="text-[11.5px] text-muted underline-offset-2 hover:text-primary hover:underline" onClick={() => setDraft(item.text ?? '')} data-chat-edit>
              {t('chat.waiting.edit')}
            </button>
            <button
              type="button"
              className="pr-1 text-[11.5px] text-muted underline-offset-2 hover:text-rose-300 hover:underline disabled:opacity-50"
              disabled={withdraw.isPending}
              onClick={() => withdraw.mutate()}
              data-chat-withdraw
            >
              {t('chat.waiting.withdraw')}
            </button>
          </>
        )}
      </div>
      {tooLate && <span className="pr-1 text-[11.5px] text-amber-300/70">{t('chat.waiting.tooLate')}</span>}
    </>
  );
}
