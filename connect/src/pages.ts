// The few pages people see on connect.useagentbox.dev: sign in, approve a
// machine or a device, and the account page. Server-rendered, only the theme toggle needs JavaScript.

export function esc(s: string): string {
  return s.replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c]!);
}

// Inline the landing site’s favicon so the Worker needs no asset routes.
const logo = `<svg xmlns="http://www.w3.org/2000/svg" width="28" height="28" aria-hidden="true" viewBox="0 0 512 512">
  <defs>
    <linearGradient id="bg" x1="0" y1="0" x2="1" y2="1">
      <stop offset="0" stop-color="#a78bfa"/>
      <stop offset="0.55" stop-color="#7c3aed"/>
      <stop offset="1" stop-color="#4f46e5"/>
    </linearGradient>
    <linearGradient id="shine" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0" stop-color="#ffffff" stop-opacity="0.28"/>
      <stop offset="0.5" stop-color="#ffffff" stop-opacity="0"/>
    </linearGradient>
  </defs>
  <rect x="24" y="24" width="464" height="464" rx="112" fill="url(#bg)"/>
  <rect x="28" y="28" width="456" height="456" rx="108" fill="url(#shine)"/>
  <g transform="translate(106 106) scale(12.5)" fill="none" stroke="#ffffff" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round">
    <path d="M21 8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73l7 4a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16Z"/>
    <path d="m3.3 7 8.7 5 8.7-5"/>
    <path d="M12 22V12"/>
  </g>
</svg>`;

// Only this script receives a CSP nonce. Apply the saved preference before paint.
const theme = `
const root = document.documentElement;
const system = matchMedia('(prefers-color-scheme: dark)');
let preference;
try { preference = localStorage.getItem('theme'); } catch {}
root.classList.toggle('dark', preference ? preference === 'dark' : system.matches);
document.addEventListener('DOMContentLoaded', () => {
  const toggle = document.getElementById('theme');
  function label() {
    toggle.setAttribute('aria-label', root.classList.contains('dark') ? 'Switch to light theme' : 'Switch to dark theme');
  }
  label();
  toggle.onclick = () => {
    const dark = root.classList.toggle('dark');
    label();
    try { localStorage.setItem('theme', dark ? 'dark' : 'light'); } catch {}
  };
});`;

const style = `
:root {
  color-scheme: light;
  --bg:#fff; --card:#fff; --text:#3f3f46; --title:#18181b; --muted:#52525b;
  --line:#e4e4e7; --hover:#f4f4f5; --accent:#7c3aed; --danger:#be123c;
  --glow:#a78bfa40; --wash:#818cf82b;
  --mono:ui-monospace,"SF Mono","JetBrains Mono",Menlo,Consolas,monospace;
}
:root.dark {
  color-scheme: dark;
  --bg:#09090b; --card:#18181b; --text:#d4d4d8; --title:#fff; --muted:#a1a1aa;
  --line:#27272a; --hover:#27272a; --accent:#a78bfa; --danger:#fda4af;
  --glow:#7c3aed38; --wash:#4f46e524;
}
* { box-sizing:border-box }
body {
  margin:0; color:var(--text); background:var(--bg);
  font:1rem/1.6 ui-sans-serif,system-ui,-apple-system,"Segoe UI",Roboto,"Helvetica Neue",Arial,sans-serif;
  -webkit-font-smoothing:antialiased;
}
::selection { background:#8b5cf64d }
:focus-visible { outline:2px solid #8b5cf6; outline-offset:2px }
header { border-bottom:1px solid var(--line) }
nav,.row,.brand { display:flex; align-items:center; gap:.625rem }
nav { height:4rem; max-width:72rem; margin:auto; padding:0 1.5rem; justify-content:space-between }
.brand { color:var(--title); font-weight:600; text-decoration:none }
.brand span { color:var(--accent) }
#theme { padding:0; width:2.25rem; min-height:2.25rem; border:none; background:transparent; color:var(--muted) }
#theme svg { width:1.25rem }
.dark .moon,:root:not(.dark) .sun { display:none }
main {
  background:radial-gradient(ellipse 34rem 21rem at 40% 0,var(--glow),transparent),
             radial-gradient(ellipse 32rem 22rem at 60% 0,var(--wash),transparent);
  padding:clamp(3rem,10vh,7rem) 1rem;
  overflow-wrap:anywhere;
}
section { max-width:34rem; margin:auto }
h1,h2,strong { color:var(--title) }
h1 { text-wrap:balance; font-size:clamp(1.875rem,5vw,2.25rem); letter-spacing:-.04em; line-height:1.15; margin:0 }
h2 { font-size:1.125rem; letter-spacing:-.02em; margin:2rem 0 .625rem }
p { margin:0 }
p + p,h1 + p { margin-top:.875rem }
.muted { color:var(--muted) }
.card {
  background:var(--card); border:1px solid var(--line); border-radius:1rem;
  padding:clamp(1rem,4vw,1.5rem); box-shadow:0 12px 32px -14px #4c1d9526,0 1px 3px #0000000a;
}
section > :not(h2) + .card { margin-top:1.75rem }
code,.code { font-family:var(--mono); color:var(--accent) }
.code {
  font-size:clamp(1.25rem,6vw,1.75rem); font-weight:600; letter-spacing:.12em;
  text-align:center; padding:.75rem; background:#8b5cf612; border:1px solid #8b5cf644;
  border-radius:.5rem; margin:1rem 0;
}
button,.btn,input {
  font:inherit; min-height:2.75rem; padding:.5rem 1.25rem; border-radius:.5rem;
  border:1px solid var(--line); background:var(--card); color:var(--title);
}
button,.btn {
  display:inline-flex; align-items:center; justify-content:center; gap:.625rem;
  font-weight:500; cursor:pointer; text-decoration:none; box-shadow:0 1px 2px #0000000d;
}
button:hover,.btn:hover,#theme:hover { background:var(--hover) }
.primary { background:#7c3aed; border-color:transparent; color:#fff }
.primary:hover { background:#8b5cf6 }
.danger { color:var(--danger) }
.stack { display:grid; gap:.75rem }
.row { flex-wrap:wrap }
.card .row { margin-top:1.5rem }
.list { list-style:none; padding:0; margin:0 }
.list li:not(.muted) { display:flex; gap:1rem; align-items:center }
.list li + li { margin-top:1rem; padding-top:1rem; border-top:1px solid var(--line) }
.hint { margin-top:1.25rem; text-align:center; text-wrap:balance }
.hint,.list .muted,footer { font-size:.875rem }
.grow { min-width:0; flex:1 }
.grow p { margin-top:.25rem }
.grow + form button { font-size:.875rem; padding:.5rem .875rem }
input { flex:1 1 12rem; min-width:0; font-family:var(--mono); text-transform:uppercase; letter-spacing:.1em }
.warn { border-left:3px solid var(--danger); padding-left:.875rem }
footer { margin-top:2.5rem; text-align:center }
footer a { color:var(--accent); text-decoration:none; font-weight:500 }
footer a:hover { text-decoration:underline }
@media (max-width:36rem) {
  nav { padding:0 1rem }
  main { padding-top:2.5rem }
  .card.row button,.card .row form,.card .row button { flex:auto; width:100% }
}
`;

export function page(title: string, body: string, status = 200, headers: Record<string, string> = {}): Response {
  const nonce = crypto.randomUUID();
  const html = `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>${esc(title)} · AgentBox Connect</title><script nonce="${nonce}">${theme}</script><style>${style}</style></head>
<body><header><nav><a class="brand" href="/">${logo} AgentBox <span>Connect</span></a>
<button id="theme" type="button" aria-label="Toggle theme">
          <svg class="moon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="M21 12.8A9 9 0 1 1 11.2 3a7 7 0 0 0 9.8 9.8Z"></path>
          </svg>
          <svg class="sun" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true">
            <circle cx="12" cy="12" r="4"></circle>
            <path d="M12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4"></path>
          </svg>
</button></nav></header>
<main><section>${body}<footer class="muted">AgentBox Connect · <a href="/">Your account</a></footer></section></main></body></html>`;
  return new Response(html, {
    status,
    headers: {
      'Content-Type': 'text/html; charset=utf-8',
      'Cache-Control': 'no-store',
      'Content-Security-Policy': `default-src 'none'; script-src 'nonce-${nonce}'; style-src 'unsafe-inline'; img-src https:; form-action 'self' https: agentbox: http://127.0.0.1:* http://localhost:*; frame-ancestors 'none'; base-uri 'none'`,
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
<p class="muted">Reach the computers running AgentBox from your phone and your other computers.</p>
${error ? `<p class="warn">${esc(error)}</p>` : ''}
<div class="card stack">${buttons || '<p>No way to sign in is set up on this service yet.</p>'}</div>
${providers.length > 1 ? '<p class="hint muted">Signing in with GitHub or Google under the same email address is the same account.</p>' : ''}`,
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
