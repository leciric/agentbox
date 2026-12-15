// ?chat=stream: a chat streaming a long reply, the way the daemon sends one —
// what arrived in each 50ms flush (internal/chat flushDelay) as one append —
// through applyChatEvent, ChatTab and the Timeline as in the app. "Stream a
// reply" (or window.streamReply(times), the reply that many times over) starts one; window.streamStats has the
// React commits it took and their time, from a Profiler round the chat.
import { Profiler, useEffect } from 'react';
import type { QueryClient } from '@tanstack/react-query';
import type * as T from '../../shared/api';
import { applyChatEvent } from '../lib/chat';
import { ChatTab } from '../components/chat/ChatTab';

const reply = `Here's where the streaming work stands, and what I'd change next.

## What happens today

The daemon batches what the AI tool writes and sends it every 50ms. Each batch is appended to the message, and the whole message is parsed again by the markdown renderer, so a long answer gets slower to update the longer it grows. Inside a paragraph, text arrives a handful of words at a time, which reads as a series of small jumps rather than as writing.

## The plan

1. Reveal the text a few characters every frame, towards what has arrived, at a pace that follows the backlog.
2. Split the message into its finished blocks and the one still growing, and parse only that one again.
3. Keep the chat pinned to its end while the message grows, without jitter.
4. Re-render only the timeline rows whose items changed.

A sketch of the pacing:

\`\`\`ts
export function revealStep(text: string, shown: number, dt: number, streaming: boolean): number {
  const backlog = text.length - shown;
  const step = Math.max(1, (minRate * dt) / 1000, (backlog * dt) / (streaming ? drainMs : finishMs));
  return cutAt(text, Math.min(text.length, Math.ceil(shown + step)), streaming ? shown : undefined);
}
\`\`\`

| Case | Before | After |
|---|---|---|
| Inside a paragraph | word groups every 50ms | a few characters every frame |
| A long message | parsed whole on every batch | only its last block |
| The end of a stream | snapped in | caught up in about 120ms |

Once that's in, the chat should read as if it were being written in front of you, and a long answer should cost no more to update at its end than at its start. I'll record a before and after of this very message so you can compare them side by side.
`;

export const streamRef = 'agentbox/agent-41';

export function seedStreamChat(queryClient: QueryClient) {
  const at = new Date(Date.now() - 60_000).toISOString();
  queryClient.setQueryData<T.ChatThread>(['chat', streamRef], {
    agent: streamRef,
    seq: 1,
    session: { state: 'ready', tool: 'claude', options: [], commands: [] },
    items: [
      { id: 's1', turn: 's1', kind: 'user', text: 'How is the chat streaming work going?', createdAt: at, updatedAt: at, result: { state: 'completed', endedAt: at } },
      { id: 's2', turn: 's1', kind: 'assistant', text: 'I am reading how the daemon flushes streamed text and how the app renders it.', createdAt: at, updatedAt: at },
    ],
  });
}

const stats = { commits: 0, ms: 0, worst: 0, durations: [] as number[] };

function streamReply(queryClient: QueryClient, times = 1) {
  // Longer: the reply that many times over, all but the last already there.
  const text = Array.from({ length: times }, () => reply).join('\n');
  const thread = queryClient.getQueryData<T.ChatThread>(['chat', streamRef]);
  if (!thread) return;
  let seq = thread.seq;
  const now = () => new Date().toISOString();
  const turn = `t${seq}`;
  const id = `a${seq}`;
  const send = (ev: Omit<T.ChatEvent, 'agent' | 'seq'>) => applyChatEvent(queryClient, { agent: streamRef, seq: ++seq, ...ev });
  send({ item: { id: turn, turn, kind: 'user', text: 'Stream me a long answer.', createdAt: now(), updatedAt: now() } });
  send({ item: { id, turn, kind: 'assistant', text: text.slice(0, text.length - reply.length), streaming: true, createdAt: now(), updatedAt: now() } });
  Object.assign(stats, { commits: 0, ms: 0, worst: 0, durations: [] });
  // About 80 tokens a second, in bursts, as a model writes: some flushes
  // carry nothing, some a lot.
  let sent = text.length - reply.length;
  let n = 0;
  const timer = setInterval(() => {
    const size = [16, 22, 0, 31, 12, 40, 18, 6][n++ % 8];
    if (sent >= text.length) {
      clearInterval(timer);
      send({ item: { id, turn, kind: 'assistant', text, createdAt: now(), updatedAt: now() } });
      send({ item: { id: turn, turn, kind: 'user', text: 'Stream me a long answer.', createdAt: now(), updatedAt: now(), result: { state: 'completed', endedAt: now() } } });
      return;
    }
    if (!size) return;
    send({ append: { id, text: text.slice(sent, sent + size) } });
    sent += size;
  }, 50);
}

export function StreamPreview({ queryClient, agent }: { queryClient: QueryClient; agent: T.Agent }) {
  useEffect(() => {
    (window as unknown as { streamReply: (times?: number) => void; streamStats: typeof stats }).streamReply = (times?: number) => streamReply(queryClient, times);
    (window as unknown as { streamStats: typeof stats }).streamStats = stats;
  }, [queryClient]);
  return (
    <div style={{ height: '100%', margin: -24, display: 'flex', flexDirection: 'column' }}>
      <div className="flex h-11 shrink-0 items-center justify-end border-b border-line px-4">
        <button className="rounded-md border border-line px-3 py-1 text-sm text-tertiary hover:text-title" data-stream-reply onClick={() => streamReply(queryClient)}>
          Stream a reply
        </button>
      </div>
      <div className="min-h-0 flex-1">
        <Profiler
          id="chat"
          onRender={(_id, _phase, actual) => {
            stats.commits++;
            stats.ms += actual;
            stats.worst = Math.max(stats.worst, actual);
            stats.durations.push(actual);
          }}
        >
          <ChatTab agent={agent} starting={false} autoStart={false} onStart={() => {}} />
        </Profiler>
      </div>
    </div>
  );
}
