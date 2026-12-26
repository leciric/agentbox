import { useMutation } from '@tanstack/react-query';
import { Check, CircleAlert, LoaderCircle, Radar, Send } from 'lucide-react';
import type * as T from '../../../shared/api';
import { api } from '../../lib/api';
import { formatDateTime, formatTime, useT } from '../../lib/i18n';
import { useNow } from '../../lib/useNow';
import { errorMessage } from '../../lib/utils';
import { Tip } from '../ui/tooltip';
import { formatDuration } from '../../lib/chat';
import { Markdown } from './Markdown';
import { Shine } from '../Shine';

// StatusAnswer is a status question and AgentBox's answer to it (the side
// responder, internal/chat/status.go): the question as you sent it, and under
// it an answer that is plainly AgentBox's, not the agent's — read from what
// the chat and the daemon already held, as of a time it says. The agent never
// saw either; "Send to agent" makes the question a message it does see.
export function StatusAnswer({ item, chatRef }: { item: T.ChatItem; chatRef: string }) {
  const t = useT();
  const status = item.status!;
  const send = useMutation({ mutationFn: () => api.sendStatusToAgent(chatRef, item.id) });
  const sent = !!status.sentItem || send.isSuccess;
  return (
    <div className="group flex flex-col gap-1.5 pb-4 pt-1" data-chat-item="status" data-chat-id={item.id} data-chat-status={status.state}>
      <div className="flex flex-col items-end gap-1">
        <div className="max-w-[85%] whitespace-pre-wrap break-words rounded-2xl border border-dashed border-line bg-surface-raised/60 px-3.5 py-2.5 text-sm leading-relaxed text-primary" data-chat-text>
          {item.text}
        </div>
        <span className="pr-1 text-[11.5px] text-subtle">{t(status.asked ? 'chat.status.asked' : 'chat.status.picked')}</span>
      </div>
      <div className="min-w-0 max-w-[92%] rounded-xl border border-sky-500/20 bg-sky-500/[0.05] px-3.5 py-2.5" role="note">
        <div className="mb-1 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-xs text-subtle">
          <span className="flex items-center gap-1.5 font-medium text-sky-300">
            <Radar className="size-3.5" />
            {t('chat.status.from')}
          </span>
          {status.asOf && <AsOf at={status.asOf} />}
        </div>
        {status.state === 'answering' ? (
          <div className="flex items-center gap-2 text-sm text-subtle">
            <LoaderCircle className="size-3.5 animate-spin" />
            <Shine>{t('chat.status.answering')}</Shine>
          </div>
        ) : status.state === 'failed' ? (
          <div className="flex items-start gap-2 text-sm text-rose-200">
            <CircleAlert className="mt-0.5 size-4 shrink-0 text-rose-300" />
            <span className="min-w-0 break-words">{t('chat.status.failed', { error: status.error ?? '' })}</span>
          </div>
        ) : (
          <Markdown text={status.answer ?? ''} className="text-sm leading-relaxed text-tertiary" />
        )}
        <div className="mt-2 flex flex-wrap items-center gap-2 text-xs text-subtle">
          <span>{t('chat.status.notSeen')}</span>
          {sent ? (
            <span className="ml-auto flex items-center gap-1 text-emerald-300" data-chat-status-sent>
              <Check className="size-3.5" />
              {t('chat.status.sent')}
            </span>
          ) : (
            <Tip label={t('chat.status.sendTip')}>
              <button
                type="button"
                disabled={send.isPending || status.state === 'answering'}
                onClick={() => send.mutate()}
                className="ml-auto flex items-center gap-1.5 rounded-full border border-line px-2.5 py-1 text-tertiary transition hover:bg-surface-raised hover:text-primary disabled:opacity-50"
                data-chat-status-send
              >
                {send.isPending ? <LoaderCircle className="size-3.5 animate-spin" /> : <Send className="size-3.5" />}
                {t('chat.status.send')}
              </button>
            </Tip>
          )}
        </div>
        {send.isError && <div className="mt-1 text-xs text-rose-300">{errorMessage(send.error)}</div>}
      </div>
    </div>
  );
}

// AsOf says when the newest thing the answer read happened, and how long ago.
function AsOf({ at }: { at: string }) {
  const t = useT();
  const now = useNow(15_000);
  const age = Math.max(0, (now - Date.parse(at)) / 1000);
  return (
    <Tip label={formatDateTime(at, { dateStyle: 'short', timeStyle: 'medium' })}>
      <span className="tabular-nums" data-chat-status-asof>
        {t('chat.status.asOf', { time: formatTime(at, { hour: '2-digit', minute: '2-digit' }), age: formatDuration(age) })}
      </span>
    </Tip>
  );
}
