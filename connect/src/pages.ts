// The few pages people see on connect.useagentbox.dev: sign in, approve a
// machine or a device, and the account page. Server-rendered, only the theme toggle needs JavaScript.

export function esc(s: string): string {
  return s.replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c]!);
}

// Inline the landing site’s favicon so the Worker needs no asset routes.
const logo = `<svg width="38" height="38" aria-hidden="true" xmlns="http://www.w3.org/2000/svg" viewBox="-1 0 38 38" fill="#ff6936" stroke="#191915" stroke-width="2.5" stroke-linejoin="round">
  <path stroke="#faf8ef" stroke-width="4" d="M2 10 18 2 34 10V28L18 36 2 28Z"/>
  <path d="M2 10 18 2 34 10V28L18 36 2 28Z M2 10 18 18 34 10 M18 18V36"/>
  <g class="brand-eyes" stroke-width="3">
    <path d="M7 17v5"/>
    <path d="M13 20v5"/>
  </g>
</svg>`;

// Only this script receives a CSP nonce. Apply the saved preference before paint.
const theme = `
const root = document.documentElement;
const system = matchMedia('(prefers-color-scheme: dark)');
let preference;
try { preference = localStorage.getItem('theme'); } catch {}
function applyTheme() {
  const dark = preference ? preference === 'dark' : system.matches;
  root.classList.toggle('dark', dark);
  root.classList.toggle('light', !dark);
  document.querySelector('meta[name="theme-color"]').content = dark ? '#121110' : '#faf8ef';
  document.getElementById('theme')?.setAttribute('aria-label', dark ? 'Switch to light theme' : 'Switch to dark theme');
}
applyTheme();
system.addEventListener('change', applyTheme);
document.addEventListener('DOMContentLoaded', () => {
  applyTheme();
  document.getElementById('theme').onclick = () => {
    preference = root.classList.contains('dark') ? 'light' : 'dark';
    applyTheme();
    try { localStorage.setItem('theme', preference); } catch {}
  };
});`;

const style = `
/* Same Latin variable fonts as useagentbox.dev. */
@font-face {
  font-family:"Bricolage Grotesque"; font-weight:200 800; font-display:swap;
  src:url(https://useagentbox.dev/_astro/bricolage-grotesque-latin-wght-normal.DLoelf7F.woff2) format("woff2");
}
@font-face {
  font-family:"JetBrains Mono"; font-weight:100 800; font-display:swap;
  src:url(https://useagentbox.dev/_astro/jetbrains-mono-latin-wght-normal.B9CIFXIH.woff2) format("woff2");
}
:root { color-scheme:light dark }
:root.light { color-scheme:light }
:root.dark { color-scheme:dark }
* { box-sizing:border-box }
body {
  --paper:light-dark(#faf8ef,#121110); --ink:light-dark(#191915,#fff4df);
  --panel:light-dark(#fffdf6,#1d1a18); --edge:light-dark(#191915,#403a35);
  --rule:light-dark(#d6d3c6,#322e2a); --offset:light-dark(#191915,#050403);
  --secondary:light-dark(#393832,#ded0bd); --link:light-dark(#99300b,#ffb18a);
  --highlight:light-dark(#ffeb99,#38271b);
  --mono:"JetBrains Mono",ui-monospace,"SF Mono",Menlo,Consolas,monospace;
  margin:0; background:var(--paper); color:var(--ink);
  font:1.0625rem/1.55 "Bricolage Grotesque",sans-serif;
  -webkit-font-smoothing:antialiased;
}
::selection { background:#ff693649 }
:focus-visible { outline:3px solid var(--link); outline-offset:3px }
header { border-bottom:2px solid var(--edge) }
nav,.row,.brand,small { display:flex; align-items:center; gap:10px }
nav { height:88px; width:min(89%,1280px); margin:auto; justify-content:space-between }
.brand { color:inherit; font-size:29px; letter-spacing:-1.5px; font-weight:800; text-decoration:none }
.brand:hover,footer a:hover { color:var(--link) }
#theme { padding:0; width:40px; min-height:40px; border:none; background:transparent }
#theme svg { width:20px }
.dark .moon,:root:not(.dark) .sun { display:none }
main { width:min(89%,38rem); margin:auto; padding:clamp(32px,6vw,80px) 0; overflow-wrap:anywhere }
small { font:650 13px var(--mono); letter-spacing:.065em; text-transform:uppercase }
small::before { content:""; border:2px solid var(--edge); background:#f63; border-radius:50%; width:10px; height:10px }
h1,h2 { font-weight:800; line-height:.97; letter-spacing:-.075em }
h1 { text-wrap:balance; font-size:clamp(2.5rem,11vw,4rem); margin:24px 0 18px }
h2 { font-size:1.875rem; margin:36px 0 16px; letter-spacing:-.05em }
p,.muted { color:var(--secondary); font:17px/1.55 system-ui,sans-serif }
p { margin:0 }
p + p { margin-top:1rem }
.card {
  background:var(--panel); border:2px solid var(--edge); border-radius:10px;
  padding:clamp(16px,4vw,26px); box-shadow:6px 6px var(--offset);
}
section > :not(h2) + .card { margin-top:30px }
code,.code { font-family:var(--mono) }
code { font-size:.92em; color:var(--link) }
.code {
  font-size:clamp(1.125rem,5vw,1.75rem); font-weight:650; letter-spacing:.1em;
  text-align:center; padding:12px; background:var(--highlight); border:2px solid var(--edge);
  border-radius:8px; margin:20px 0;
}
button,.btn,input {
  font:inherit; min-height:44px; padding:9px 17px; border-radius:8px;
  border:2px solid var(--edge); background:var(--panel); color:var(--ink);
}
button,.btn {
  display:inline-flex; align-items:center; justify-content:center; gap:10px;
  font-weight:650; cursor:pointer; text-decoration:none;
}
button:hover,.btn:hover,#theme:hover { background:var(--highlight) }
.primary {
  color:light-dark(#fff,#191915); box-shadow:4px 4px light-dark(#ff6936,var(--offset));
  background:light-dark(#191915,#ff6936); border-color:#191915;
}
.primary:hover { color:#191915; box-shadow:4px 4px var(--offset); background:light-dark(#ff6936,#ff9866) }
.danger { color:var(--link) }
.points { padding-left:1.2em; color:var(--secondary); font:17px/1.55 system-ui,sans-serif; margin:0 }
.points li + li { margin-top:8px }
.check { display:flex; gap:12px; align-items:flex-start; margin-top:20px; cursor:pointer }
.check input { flex:none; width:22px; min-height:22px; margin:2px 0 0; accent-color:#ff6936 }
.card a:not(.btn) { color:var(--link) }
.stack { display:grid; gap:18px; margin-top:34px }
.stack .btn { font-size:18px; padding:14px 22px }
.row { flex-wrap:wrap; gap:16px }
.card .row { margin-top:24px }
.list { list-style:none; padding:0; margin:0 }
.list li:not(.muted) { display:flex; gap:16px; align-items:center }
.list li + li { margin-top:16px; padding-top:16px; border-top:1px solid var(--rule) }
.hint { margin-top:24px; text-wrap:balance }
.hint,.list .muted { font-size:15px }
.grow { min-width:0; flex:1 }
.grow h1 { font-size:clamp(2rem,8vw,3.5rem); margin-bottom:8px }
.grow + form button { font-size:16px; padding:8px 12px }
input { flex:1 1 12rem; min-width:0; font-family:var(--mono); text-transform:uppercase; letter-spacing:.1em }
.warn { border-left:4px solid #ff6936; padding-left:14px }
footer { margin-top:48px; border-top:1px solid var(--rule); padding-top:20px }
footer a { color:inherit; text-underline-offset:5px; font-weight:650 }
@media (max-width:36rem) {
  nav { height:72px }
  .brand { gap:6px; font-size:24px }
  .card.row button,.card .row form,.card .row button { width:100% }
  .stack .btn { padding:13px 11px }
}
`;

export function page(title: string, body: string, status = 200, headers: Record<string, string> = {}): Response {
  const nonce = crypto.randomUUID();
  const html = `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="theme-color" content="#faf8ef">
<title>${esc(title)} · AgentBox Connect</title><script nonce="${nonce}">${theme}</script><style>${style}</style></head>
<body><header><nav><a class="brand" href="/">${logo} AgentBox</a>
<button id="theme" type="button" aria-label="Toggle theme">
          <svg class="moon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            <path d="M21 12.8A9 9 0 1 1 11.2 3a7 7 0 0 0 9.8 9.8Z"></path>
          </svg>
          <svg class="sun" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true">
            <circle cx="12" cy="12" r="4"></circle>
            <path d="M12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4"></path>
          </svg>
</button></nav></header>
<main><section><small>AgentBox Connect</small>${body}<footer class="row"><a href="/">Your account</a><a href="/delete-account">Delete your account</a></footer></section></main></body></html>`;
  return new Response(html, {
    status,
    headers: {
      'Content-Type': 'text/html; charset=utf-8',
      'Cache-Control': 'no-store',
      'Content-Security-Policy': `default-src 'none'; script-src 'nonce-${nonce}'; style-src 'unsafe-inline'; font-src https://useagentbox.dev/_astro/; img-src https:; form-action 'self' https: agentbox: http://127.0.0.1:* http://localhost:*; frame-ancestors 'none'; base-uri 'none'`,
      'Referrer-Policy': 'same-origin',
      'X-Content-Type-Options': 'nosniff',
      ...headers,
    },
  });
}

export function errorPage(message: string, status = 400): Response {
  return page('Something went wrong', `<h1>That didn't work</h1><p>${esc(message)}</p>`, status);
}

function providerButtons(next: string, providers: { id: string; label: string }[]): string {
  const buttons = providers
    .map((p) => `<a class="btn${p.id === 'github' ? ' primary' : ''}" href="/auth/${p.id}?next=${encodeURIComponent(next)}">Continue with ${esc(p.label)}</a>`)
    .join('');
  return `<div class="stack">${buttons || '<p>No way to sign in is set up on this service yet.</p>'}</div>`;
}

export function signInPage(next: string, providers: { id: string; label: string }[], error = ''): Response {
  return page(
    'Sign in',
    `<h1>Sign in to AgentBox Connect</h1>
<p class="muted">Reach the computers running AgentBox from your phone and your other computers.</p>
${error ? `<p class="warn">${esc(error)}</p>` : ''}
${providerButtons(next, providers)}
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

// Deleting an account. This page is public, and at an address the app stores
// have: signed out, it says what deleting does and offers to sign in for it.
export interface DeletePage {
  step: 'signin' | 'other' | 'again' | 'confirm';
  next: string;
  providers: { id: string; label: string }[];
  email?: string;
  // For the confirmation.
  fields?: Record<string, string>;
  computers?: string[];
  hubs?: string[];
}

const deletionExplained = `<h2>What is deleted</h2><div class="card"><ul class="points">
<li>Your account: your name, email address and picture, and its link to your GitHub or Google sign-in.</li>
<li>Every phone, browser and computer signed in to it. Phones and other computers that came through Connect lose their sessions.</li>
<li>Each linked computer's address on useagentbox.dev, with its Cloudflare Tunnel.</li>
<li>The hubs on the account. <strong>Agents running on a hub's pool through this account end, and work they haven't pushed is lost.</strong></li>
</ul></div>
<h2>What stays</h2><div class="card"><ul class="points">
<li>AgentBox on your computers, with your projects, agents, chats and files there. The computers are only signed out of Connect.</li>
<li>Phones paired with a QR code.</li>
<li>Your hubs themselves, and your GitHub or Google account. AgentBox Connect keeps no key to those; to also take it off their list of apps, use <a href="https://github.com/settings/applications">GitHub's</a> or <a href="https://myaccount.google.com/connections">Google's</a> settings.</li>
</ul></div>
<p class="hint muted">It happens at once and can't be undone. Cloudflare, which runs this service, keeps request logs and database backups for a limited time, and they expire by themselves.</p>`;

export function deletePage(v: DeletePage, status = 200): Response {
  const intro = '<h1>Delete your AgentBox Connect account</h1>';
  if (v.step === 'confirm') {
    const list = (label: string, names: string[] = []) => (names.length ? `<li>${label}: ${names.map((n) => `<strong>${esc(n)}</strong>`).join(', ')}</li>` : '');
    const affected = list('Computers signed out', v.computers) + list('Hubs taken off', v.hubs);
    const inputs = Object.entries(v.fields ?? {})
      .map(([k, x]) => `<input type="hidden" name="${esc(k)}" value="${esc(x)}">`)
      .join('');
    return page(
      'Delete your account',
      `${intro}<p>Signed in as <strong>${esc(v.email ?? '')}</strong>.</p>
${deletionExplained}
<h2>Delete it</h2><div class="card">${affected && `<ul class="points">${affected}</ul>`}
<form method="post" action="/delete-account">${inputs}<label class="check"><input type="checkbox" name="confirm" value="yes" required><span>I understand that my account and its data are deleted now, for good.</span></label>
<div class="row"><button class="primary">Delete my account</button></div></form></div>`,
      status,
    );
  }
  const ask = {
    signin: "Sign in to the account you want to delete. If you can't sign in to it any more, write to <a href=\"mailto:leandro@linting.dev\">leandro@linting.dev</a>.",
    other: `You're signed in as <strong>${esc(v.email ?? '')}</strong>, which isn't the account the app is signed in to. Sign in to that one.`,
    again: `You're signed in as <strong>${esc(v.email ?? '')}</strong>. To make sure it's you, sign in again.`,
  }[v.step];
  return page('Delete your account', `${intro}<p>${ask}</p>${providerButtons(v.next, v.providers)}${deletionExplained}`, status);
}

// deletedPage says the account is gone, and leads back to the app that asked.
export function deletedPage(back = '', headers: Record<string, string> = {}): Response {
  return page(
    'Account deleted',
    `<h1>Your account is deleted</h1><p>AgentBox Connect no longer has your account or its data. Your computers sign themselves out: one that is off does as soon as AgentBox runs there again.</p>
<p>Your projects, agents and files are still on them.</p>${back && `<div class="stack"><a class="btn primary" href="${esc(back)}">Back to the app</a></div>`}`,
    200,
    headers,
  );
}

export function noAccountPage(email: string): Response {
  return page(
    'No account',
    `<h1>There's nothing to delete</h1><p>AgentBox Connect has no account for <strong>${esc(email)}</strong>. If you used another address or sign-in, <a href="/delete-account">try that one</a>.</p>`,
    200,
  );
}
