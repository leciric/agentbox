// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { canShowFiles, onShowFiles } from './files.ts';
import { existingFile, findLinks, isLoopback, lineAt, previewOf, targetOfUrl, webAddress, type LinkContext } from './terminalLinks.ts';

const context: LinkContext = { root: '/w/app', forge: 'github', files: async () => ({ files: [], truncated: false }) };
const found = (text: string, c = context) => findLinks(text, c).map((l) => [l.text, l.target.kind]);

test('findLinks takes addresses without the sentence around them', () => {
  assert.deepEqual(found('See https://example.com/a_(b), then (https://example.com/c?d=1#e).'), [
    ['https://example.com/a_(b)', 'web'],
    ['https://example.com/c?d=1#e', 'web'],
  ]);
  assert.deepEqual(found('│https://example.com/x│ "http://example.com"'), [
    ['https://example.com/x', 'web'],
    ['http://example.com', 'web'],
  ]);
  assert.deepEqual(found('git+https://example.com file:///etc/passwd javascript:alert(1) ssh://example.com vscode://x/y'), []);
});

test('findLinks finds pull requests, issues and the agent’s own ports', () => {
  assert.deepEqual(found('https://github.com/acme/app/pull/12#issuecomment-1 https://gitlab.com/a/b/c/-/issues/3 https://github.com/acme/app'), [
    ['https://github.com/acme/app/pull/12#issuecomment-1', 'forge'],
    ['https://gitlab.com/a/b/c/-/issues/3', 'forge'],
    ['https://github.com/acme/app', 'web'],
  ]);
  assert.deepEqual(found('Merge (#1196), #7: other/repo#12 a#3 #0 #fff #12ab &#39; http://localhost:5173/ !8'), [
    ['#1196', 'forge'],
    ['#7', 'forge'],
    ['http://localhost:5173/', 'preview'],
  ]);
  assert.deepEqual(found('!8 fixes #4', { ...context, forge: 'gitlab' }), [
    ['!8', 'forge'],
    ['#4', 'forge'],
  ]);
  assert.deepEqual(found('#7', { root: '/w/app' }), []);
});

test('findLinks takes a path only with its line, inside the worktree', () => {
  const targets = (text: string) => findLinks(text, context).map((l) => l.target);
  assert.deepEqual(targets('internal/chat/chat.go:572: x'), [{ kind: 'file', path: 'internal/chat/chat.go', line: 572 }]);
  assert.deepEqual(targets('at (/w/app/src/a.ts:3:14)'), [{ kind: 'file', path: 'src/a.ts', line: 3 }]);
  assert.deepEqual(targets('src/a.ts(12,5): error'), [{ kind: 'file', path: 'src/a.ts', line: 12 }]);
  assert.deepEqual(targets('src/a.ts /etc/passwd:1 ../x.go:2 12:30:45 host:8080 v1.2:3 http://example.com/a.js:12').map((l) => l.kind), ['web']);
});

test('a path is a link as soon as a panel can show it, and not after', () => {
  // The terminal's context is made once; the panel registers later, and again
  // each time another agent is opened.
  const c = { ...context, showsFiles: canShowFiles };
  assert.deepEqual(found('src/a.ts:3', c), []);
  for (let i = 0; i < 2; i++) {
    const off = onShowFiles(() => {});
    assert.deepEqual(found('src/a.ts:3', c), [['src/a.ts:3', 'file']]);
    off();
    assert.deepEqual(found('src/a.ts:3', c), []);
  }
});

test('existingFile finds a path, or the one file ending in it', () => {
  const files = ['desktop/src/a.ts', 'src/b.ts', 'x/b.ts', 'main.go'];
  assert.equal(existingFile('src/a.ts', files), 'desktop/src/a.ts');
  assert.equal(existingFile('src/b.ts', files), 'src/b.ts');
  assert.equal(existingFile('b.ts', files), undefined);
  assert.equal(existingFile('n.go', files), undefined);
});

test('only web addresses are links, spelled as the browser opens them', () => {
  for (const bad of ['file:///etc/passwd', 'javascript:alert(1)', 'vscode://file/x', 'mailto:a@b.c', 'https://', 'nonsense']) {
    assert.equal(webAddress(bad), undefined, bad);
    assert.equal(targetOfUrl(bad), undefined, bad);
  }
  assert.match(webAddress('https://gіthub.com/x') ?? '', /^https:\/\/xn--/);
  assert.equal(targetOfUrl('https://github.com@evil.example/acme/app/pull/1')?.kind, 'web');
});

test('every spelling of the machine itself opens the agent’s, never the user’s', () => {
  const agent = { name: 'agent-2', project: 'app' };
  for (const [url, want] of [
    ['http://localhost:5173/a?b=1#c', 'http://5173.agent-2.app.localhost:7777/a?b=1#c'],
    ['http://127.0.0.1:3000', 'http://3000.agent-2.app.localhost:7777/'],
    ['http://127.1:3000', 'http://3000.agent-2.app.localhost:7777/'],
    ['http://2130706433:3000', 'http://3000.agent-2.app.localhost:7777/'],
    ['http://127.8.8.8:3000', 'http://3000.agent-2.app.localhost:7777/'],
    ['http://LOCALHOST.:3000', 'http://3000.agent-2.app.localhost:7777/'],
    ['http://[::1]:3000', 'http://3000.agent-2.app.localhost:7777/'],
    ['http://[::ffff:127.0.0.1]:3000', 'http://3000.agent-2.app.localhost:7777/'],
    ['http://0.0.0.0', 'http://80.agent-2.app.localhost:7777/'],
    ['http://web.localhost:3000', 'http://3000.agent-2.app.localhost:7777/'],
    // Already a preview address.
    ['http://5173.agent-9.app.localhost:7777/x', 'http://5173.agent-9.app.localhost:7777/x'],
  ]) {
    const target = targetOfUrl(url);
    assert.equal(target?.kind, 'preview', url);
    assert.equal(target?.kind === 'preview' && previewOf(target.url, agent, '127.0.0.1:7777'), want, url);
    assert.equal(target?.kind === 'preview' && previewOf(target.url, agent, undefined), '', url);
  }
  assert.equal(isLoopback('localhost.example.com'), false);
  assert.equal(isLoopback('128.0.0.1'), false);
});

// A screen of rows, each its text and whether xterm.js wrapped it.
function screen(cols: number, ...rows: (string | [string])[]) {
  const lines = rows.map((r) => ({ text: (typeof r === 'string' ? r : r[0]).padEnd(cols), wrapped: typeof r !== 'string' }));
  return {
    length: lines.length,
    getLine: (y: number) =>
      lines[y] && {
        isWrapped: lines[y].wrapped,
        length: cols,
        translateToString: (trim?: boolean) => (trim ? lines[y].text.trimEnd() : lines[y].text),
        getCell: (x: number) => ({ getChars: () => lines[y].text[x], getWidth: () => 1 }),
      },
  } as unknown as Parameters<typeof lineAt>[0];
}
const urlAt = (rows: Parameters<typeof lineAt>[0], y: number, cols: number) => findLinks(lineAt(rows, y, cols).text, context)[0]?.text;

test('an address wrapped over rows is one, wherever it is pointed at', () => {
  const wrapped = screen(20, 'go https://example.c', ['om/a/long/path/that/'], ['goes/on and on']);
  // tmux drew the rows one by one: nothing says they are one line.
  const drawn = screen(20, 'go https://example.c', 'om/a/long/path/that/', 'goes/on and on');
  for (const rows of [wrapped, drawn]) for (const y of [0, 1, 2]) assert.equal(urlAt(rows, y, 20), 'https://example.com/a/long/path/that/goes/on');
  const cells = lineAt(drawn, 1, 20).cells;
  assert.deepEqual(cells[20], { x: 0, y: 1, width: 1 });
});

test('rows that only look like one stay apart', () => {
  assert.equal(urlAt(screen(20, 'https://example.com', 'next line'), 0, 20), 'https://example.com');
  assert.equal(urlAt(screen(19, 'https://example.com', 'https://example.org'), 0, 19), 'https://example.com');
  assert.equal(urlAt(screen(19, 'https://example.com', ' indented'), 0, 19), 'https://example.com');
  assert.equal(lineAt(screen(5, 'words', 'words'), 0, 5).text, 'words');
});

test('a hostile line is read in a moment', () => {
  for (const text of ['a/'.repeat(20_000), 'https://'.repeat(5_000), `https://x.y/${')'.repeat(40_000)}`, '#1'.repeat(20_000), 'a.b:'.repeat(10_000), '('.repeat(40_000)]) {
    const start = performance.now();
    findLinks(text, context);
    assert.ok(performance.now() - start < 500, `${text.slice(0, 20)}… took ${performance.now() - start} ms`);
  }
});
