// The few pages people see on connect.useagentbox.dev: sign in, approve a
// machine or a device, and the account page. Server-rendered, no scripts.

export function esc(s: string): string {
  return s.replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c]!);
}

const style = `
:root{color-scheme:light dark;--bg:#fafafa;--fg:#18181b;--muted:#71717a;--card:#fff;--border:#e4e4e7;--accent:#2563eb;--danger:#dc2626}
@media (prefers-color-scheme:dark){:root{--bg:#09090b;--fg:#fafafa;--muted:#a1a1aa;--card:#18181b;--border:#27272a;--accent:#60a5fa;--danger:#f87171}}
*{box-sizing:border-box}body{margin:0;background:var(--bg);color:var(--fg);font:15px/1.5 system-ui,-apple-system,"Segoe UI",sans-serif}
main{max-width:34rem;margin:0 auto;padding:3rem 1rem}
h1{font-size:1.35rem;margin:0 0 .25rem}h2{font-size:1rem;margin:2rem 0 .5rem}
p{margin:.5rem 0}.muted{color:var(--muted)}
.card{background:var(--card);border:1px solid var(--border);border-radius:.75rem;padding:1.25rem;margin-top:1.25rem}
.code{font:600 1.6rem/1.2 ui-monospace,SFMono-Regular,Menlo,monospace;letter-spacing:.12em;text-align:center;padding:.75rem;border:1px dashed var(--border);border-radius:.5rem;margin:1rem 0}
button,.btn{display:inline-flex;align-items:center;justify-content:center;gap:.5rem;font:inherit;font-weight:600;padding:.6rem 1rem;border-radius:.5rem;border:1px solid var(--border);background:var(--card);color:var(--fg);cursor:pointer;text-decoration:none}
button.primary,.btn.primary{background:var(--accent);border-color:var(--accent);color:#fff}
button.danger{color:var(--danger)}
.stack{display:grid;gap:.6rem}.row{display:flex;gap:.6rem;flex-wrap:wrap;align-items:center}
ul.list{list-style:none;padding:0;margin:0}ul.list li{display:flex;justify-content:space-between;gap:1rem;align-items:center;padding:.65rem 0;border-top:1px solid var(--border)}
ul.list li:first-child{border-top:0}.grow{min-width:0;flex:1;overflow-wrap:anywhere}
input{font:inherit;padding:.55rem .7rem;border-radius:.5rem;border:1px solid var(--border);background:var(--bg);color:var(--fg);text-transform:uppercase;letter-spacing:.1em}
.warn{border-left:3px solid var(--danger);padding-left:.75rem}
footer{margin-top:3rem;font-size:13px}a{color:var(--accent)}
`;

export function page(title: string, body: string, status = 200, headers: Record<string, string> = {}): Response {
  const html = `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>${esc(title)} · AgentBox Connect</title><style>${style}</style></head>
<body><main>${body}<footer class="muted">AgentBox Connect · <a href="/">Your account</a></footer></main></body></html>`;
  return new Response(html, {
    status,
    headers: {
      'Content-Type': 'text/html; charset=utf-8',
      'Cache-Control': 'no-store',
      'Content-Security-Policy': "default-src 'none'; style-src 'unsafe-inline'; img-src https:; form-action 'self' https: agentbox: http://127.0.0.1:* http://localhost:*; frame-ancestors 'none'; base-uri 'none'",
      'Referrer-Policy': 'same-origin',
      'X-Content-Type-Options': 'nosniff',
      ...headers,
    },
  });
}

export function errorPage(message: string, status = 400): Response {
  return page('Something went wrong', `<h1>That didn't work</h1><p>${esc(message)}</p>`, status);
}

export function signInPage(next: string, providers: { id: string; label: string }[], error = ''): Response {
  const buttons = providers
    .map((p) => `<a class="btn${p.id === 'github' ? ' primary' : ''}" href="/auth/${p.id}?next=${encodeURIComponent(next)}">Continue with ${esc(p.label)}</a>`)
    .join('');
  return page(
    'Sign in',
    `<h1>Sign in to AgentBox Connect</h1>
<p class="muted">Reach the computers running AgentBox from your phone and your other computers. Signing in with GitHub or Google under the same email address is the same account.</p>
${error ? `<p class="warn">${esc(error)}</p>` : ''}
<div class="card stack">${buttons || '<p>No way to sign in is set up on this service yet.</p>'}</div>`,
  );
}

export function form(action: string, fields: Record<string, string>, button: string, cls = ''): string {
  const inputs = Object.entries(fields)
    .map(([k, v]) => `<input type="hidden" name="${esc(k)}" value="${esc(v)}">`)
    .join('');
  return `<form method="post" action="${esc(action)}">${inputs}<button class="${cls}">${esc(button)}</button></form>`;
}

export function when(t: number): string {
  if (!t) return 'never';
  return new Date(t * 1000).toISOString().replace('T', ' ').slice(0, 16) + ' UTC';
}
