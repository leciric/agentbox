import assert from 'node:assert/strict';
import { test } from 'node:test';
import type { ApiResponse } from '../../preload';
import type * as T from '../../shared/api.ts';
import { Overview } from './overview.ts';

const ok = { status: 200, body: '', contentType: 'application/x-ndjson' };
type Answer = (asked: URLSearchParams, say: (...items: Partial<T.OverviewItem>[]) => void) => ApiResponse | Promise<ApiResponse>;

function setup(answer?: Answer) {
  const sent: string[] = [];
  const alone: string[] = [];
  const overview = new Overview({
    lines: () =>
      answer &&
      (async (path, onLines) => {
        sent.push(path);
        return answer(new URLSearchParams(path.split('?')[1]), (...items) => onLines(items.map((i) => JSON.stringify({ status: 200, ...i }))));
      }),
    failure: async (res) => new Error(`${res.status} ${(JSON.parse(res.body || '{}') as T.Error).error}`),
  });
  const read = (part: string, project: string) =>
    overview.read(part, project, async () => {
      alone.push(`${part} ${project}`);
      return `alone ${part} ${project}`;
    });
  const all = (projects: string[]) => ['lead', 'sessions', 'questions', 'fleet'].flatMap((part) => projects.map((p) => read(part, p)));
  return { overview, sent, alone, read, all };
}

test('what is asked for together is one request, each answered as its line comes', async () => {
  let finish!: () => void;
  const { sent, alone, all } = setup(async (asked, say) => {
    assert.deepEqual(asked.getAll('fleet'), ['a', 'b/c&d']);
    for (const part of ['lead', 'sessions', 'questions']) for (const project of asked.getAll(part)) say({ part, project, body: `${part} ${project}` });
    say({ part: 'fleet', project: 'a', status: 502, body: { error: 'away' } });
    await new Promise<void>((resolve) => (finish = resolve));
    say({ part: 'fleet', project: 'b/c&d', body: null });
    return ok;
  });
  const reads = all(['a', 'b/c&d']);
  // The last is still on its way: none of the others waits for it.
  assert.deepEqual(await Promise.all(reads.slice(0, 6)), ['lead a', 'lead b/c&d', 'sessions a', 'sessions b/c&d', 'questions a', 'questions b/c&d']);
  await assert.rejects(reads[6], /502 away/);
  finish();
  assert.equal(await reads[7], null);
  assert.equal(sent.length, 1);
  assert.deepEqual(alone, []);
});

test('one that is late is asked for on its own, and so are a few', async () => {
  const { sent, alone, read, all } = setup((asked, say) => {
    for (const part of asked.keys()) say({ part, project: 'a', ...(part === 'fleet' ? { late: true, status: 0 } : { body: part }) });
    return ok;
  });
  assert.deepEqual(await Promise.all(all(['a'])), ['lead', 'sessions', 'questions', 'alone fleet a']);
  assert.deepEqual(await Promise.all([read('lead', 'b'), read('lead', 'b'), read('fleet', 'b')]), ['alone lead b', 'alone lead b', 'alone fleet b']);
  assert.deepEqual(alone, ['fleet a', 'lead b', 'fleet b'], 'the same thing asked for twice is asked once');
  assert.equal(sent.length, 1);
});

test('a daemon without it is asked once, and each project on its own from then on', async () => {
  for (const status of [404, 403, 400, 414]) {
    const { overview, sent, alone, all } = setup(() => ({ status, body: '404 page not found', contentType: 'text/plain' }));
    assert.equal((await Promise.all(all(['a', 'b'])))[7], 'alone fleet b');
    await Promise.all(all(['a', 'b']));
    assert.deepEqual([sent.length, alone.length], [1, 16]);
    // Another daemon may have it.
    overview.forget();
    await Promise.all(all(['a', 'b']));
    assert.equal(sent.length, 2);
  }
  const browser = setup();
  await Promise.all(browser.all(['a']));
  assert.equal(browser.alone.length, 4);
});

test('one that breaks off fails what it had not answered, and one that skips something is made good', async () => {
  const broken = setup((_, say) => {
    say({ part: 'lead', project: 'a', body: 1 });
    return { status: 503, body: '{"error":"away"}', contentType: 'application/json' };
  });
  const results = await Promise.allSettled(broken.all(['a']));
  assert.deepEqual(results.map((r) => r.status), ['fulfilled', 'rejected', 'rejected', 'rejected']);
  assert.deepEqual(broken.alone, []);
  const skips = setup((_, say) => (say({ part: 'lead', project: 'a', body: 1 }), ok));
  assert.deepEqual(await Promise.all(skips.all(['a'])), [1, 'alone sessions a', 'alone questions a', 'alone fleet a']);
});
