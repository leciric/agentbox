// Run with `npm test`. mermaid draws without a DOM, so these are its real drawings.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { drawMermaid } from './mermaid.ts';

const diagrams: Record<string, string> = {
  flowchart: 'flowchart TD\n  A["<b>Start</b><br/>here"] --> B{Ready?}',
  sequence: 'sequenceDiagram\n  User->>Daemon: create agent',
  class: 'classDiagram\n  Agent <|-- PoolAgent',
  state: 'stateDiagram-v2\n  [*] --> Idle',
  pie: 'pie title Tokens\n  "a" : 2\n  "b" : 1',
  xychart: 'xychart-beta\n  x-axis [jan, feb]\n  bar [20, 45]',
};

for (const mode of ['light', 'dark'] as const) {
  for (const [name, source] of Object.entries(diagrams)) {
    test(`draws a ${mode} ${name} with SVG labels and plain colours`, async () => {
      const svg = await drawMermaid(source, mode);
      assert.match(svg, /^<svg\b/);
      assert.match(svg, /<text\b/);
      assert.doesNotMatch(svg, /<foreignObject/i);
      assert.doesNotMatch(svg, /var\(--|\(from /);
    });
  }
}

test('an invalid diagram is an error, and the next one still draws', async () => {
  await assert.rejects(drawMermaid('flowchart TD\n  A[Start --> B{oops', 'light'), /line 2/);
  assert.match(await drawMermaid('flowchart TD\n  A --> C', 'light'), /^<svg\b/);
});

// What a diagram's text asks for that would run script or load something.
const hostile: Record<string, string> = {
  'HTML in a label': 'flowchart TD\n  A["<img src=http://evil.test/i.png onerror=alert(1)>"] --> B["<script>alert(1)</script>"]',
  'a script link': 'flowchart TD\n  A["<a href=\'javascript:alert(1)\'>x</a>"] --> B\n  click B "javascript:alert(1)"\n  click A call alert(1)',
  'config turning HTML labels on':
    '%%{init: {"securityLevel":"loose","htmlLabels":true,"imageLabels":true,"flowchart":{"htmlLabels":true},"themeCSS":"@import url(http://evil.test/t.css);"}}%%\nflowchart TD\n  A["<img src=http://evil.test/i.png onerror=alert(1)>"] --> B\n  click B call alert(1)',
  'front matter with a url() colour':
    '---\nconfig:\n  securityLevel: loose\n  themeVariables:\n    primaryColor: "red;} *{background:url(http://evil.test/v.png)} a{"\n    lineColor: "url(http://evil.test/l.svg#a)"\n---\nflowchart TD\n  A --> B',
};

for (const [name, source] of Object.entries(hostile)) {
  test(`strict holds against ${name}`, async () => {
    const svg = await drawMermaid(source, 'dark');
    // Text may show the attempt, escaped; no element or attribute may carry it.
    const tags = (svg.match(/<[^>]*>/g) ?? []).join('\n');
    assert.doesNotMatch(tags, /^<(script|img|image|iframe|foreignObject)\b/im);
    assert.doesNotMatch(tags, /\son\w+\s*=/i);
    assert.doesNotMatch(tags, /(href|src)\s*=\s*["']?\s*(javascript|http)/i);
    assert.doesNotMatch(svg, /@import|url\(\s*["']?http/i);
  });
}
