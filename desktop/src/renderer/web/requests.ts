import type { ApiResponse } from '../../preload';

// quietFor is how long a read may go with nothing arriving before it is given
// up. A big answer over a slow link takes as long as it needs.
export const quietFor = 30_000;

// webRequests is the bridge's request over fetch, which has no timeout of its
// own: a read sent down a connection that died without a word (a phone that
// slept, or changed networks) waits forever, holding one of the browser's few
// connections to the daemon. Only reads are given up: they can be asked again,
// while a change may have been made, and one with pictures takes its time.
export function webRequests(unreachable: () => string) {
  const reads = new Set<AbortController>();

  const send = async (method: string, url: string, body?: unknown): Promise<ApiResponse> => {
    const init: RequestInit = {
      method,
      credentials: 'same-origin',
      headers: body === undefined ? {} : { 'Content-Type': 'application/json' },
      body: body === undefined ? undefined : JSON.stringify(body),
    };
    if (method !== 'GET') {
      const res = await fetch(url, init);
      return answer(res, await res.text());
    }
    const abort = new AbortController();
    let timer: ReturnType<typeof setTimeout> | undefined;
    const heard = () => {
      clearTimeout(timer);
      timer = setTimeout(() => abort.abort(), quietFor);
    };
    reads.add(abort);
    heard();
    try {
      const res = await fetch(url, { ...init, signal: abort.signal });
      return answer(res, await textOf(res, heard));
    } catch (err) {
      throw abort.signal.aborted ? new Error(unreachable()) : err;
    } finally {
      clearTimeout(timer);
      reads.delete(abort);
    }
  };

  // abandon gives up the reads under way: the connection they went over is gone.
  const abandon = () => {
    for (const abort of reads) abort.abort();
  };
  return { send, abandon };
}

const answer = (res: Response, body: string): ApiResponse => ({ status: res.status, body, contentType: res.headers.get('content-type') ?? '' });

// textOf is an answer's body as text, saying each time some of it arrives.
async function textOf(res: Response, heard: () => void): Promise<string> {
  heard();
  if (!res.body) return res.text();
  const reader = res.body.getReader();
  const decoder = new TextDecoder();
  let text = '';
  for (;;) {
    const { done, value } = await reader.read();
    if (done) return text + decoder.decode();
    heard();
    text += decoder.decode(value, { stream: true });
  }
}
