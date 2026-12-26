import { useMutation } from '@tanstack/react-query';
import { useState, type KeyboardEvent, type ReactNode } from 'react';
import { toast } from 'sonner';
import type * as T from '../../../shared/api';
import { api, ApiError } from '../../lib/api';
import { useT } from '../../lib/i18n';
import { errorMessage } from '../../lib/utils';

// changeable are the deliveries of a message the AI tool doesn't have yet,
// which the daemon still lets you edit or withdraw (chat.Manager.EditWaiting):
// sent mid-turn, held through a compaction, or waiting for its machine. A
// queued command (/compact, a skill) can only be withdrawn: editing it could
// make it something that isn't a command.
const changeable = new Set(['waiting', 'deferred', 'held', 'waking', 'starting', 'queued']);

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
  const editable = open && item.delivery !== 'queued' && !item.steer; // somebody else's words can only be withdrawn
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
      <span className="pr-1 text-caption italic text-faint" data-chat-delivery="withdrawn">
        {t('chat.delivery.withdrawn')}
      </span>
    );
  }
  // Delivered while it was being edited: the edit box goes, and says why.
  const editing = draft !== null && editable;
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
            className="w-full resize-none rounded-2xl border border-line-strong bg-surface-raised px-3.5 py-2.5 text-body leading-relaxed text-primary outline-none focus:border-line-vivid"
          />
          <div className="flex items-center gap-1">
            <button type="button" className="rounded-md px-1.5 py-0.5 text-caption text-tertiary transition hover:bg-surface-raised" onClick={() => setDraft(null)}>
              {t('chat.waiting.cancel')}
            </button>
            <button
              type="button"
              className="rounded-md bg-surface-strong px-1.5 py-0.5 text-caption text-primary transition hover:bg-surface-vivid disabled:opacity-50"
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
      <div className="flex flex-wrap items-center justify-end gap-x-1 gap-y-1 pr-1">
        {delivered}
        {open && !editing && (
          <>
            {editable && (
              <button type="button" className="rounded-md px-1.5 py-0.5 text-caption text-tertiary transition hover:bg-surface-raised" onClick={() => setDraft(item.text ?? '')} data-chat-edit>
                {t('chat.waiting.edit')}
              </button>
            )}
            <button
              type="button"
              className="rounded-md px-1.5 py-0.5 text-caption text-tertiary transition hover:bg-surface-raised hover:text-rose-300 disabled:opacity-50"
              disabled={withdraw.isPending}
              onClick={() => withdraw.mutate()}
              data-chat-withdraw
            >
              {t('chat.waiting.withdraw')}
            </button>
          </>
        )}
      </div>
      {tooLate && <span className="pr-1 text-caption text-amber-300/70">{t('chat.waiting.tooLate')}</span>}
    </>
  );
}
