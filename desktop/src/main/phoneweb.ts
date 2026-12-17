// Phones on the local network are served the app's web version by the daemon
// (internal/daemon/lan.go), which is built without it: the app is what has
// the build, so it installs it in the daemon whenever the daemon has another
// version, over the same socket everything else goes. That works the same with
// the daemon on this machine or in AgentBox's VM, and through a hub for an
// AgentBox server (agentbox-hub --agentbox), which has no app of its own:
// another environment's daemon gets its page from its own machine's app.
import { createHash } from 'node:crypto';
import { readdirSync, readFileSync } from 'node:fs';
import { join, relative, sep } from 'node:path';
import { currentTarget, isLocal, requestOptions, type Target } from './connection';

const rendererDir = () => join(__dirname, '../renderer');

// left out of what phones are served
const skip = (name: string) => name === 'index.html';

function files(dir: string, root = dir): string[] {
  const out: string[] = [];
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const path = join(dir, entry.name);
    if (entry.isDirectory()) out.push(...files(path, root));
    else if (!skip(entry.name)) out.push(relative(root, path).split(sep).join('/'));
  }
  return out;
}

// webVersion names this build: the app's version, and a hash of web.html,
// which names every asset by its content's hash, so two builds of one version
// in development aren't taken for each other.
export function webVersion(appVersion: string, webHtml: Buffer): string {
  return `${appVersion}-${createHash('sha256').update(webHtml).digest('hex').slice(0, 12)}`;
}

function send(target: Target, method: string, path: string, body?: Buffer): Promise<{ status: number; body: string }> {
  const { module, options } = requestOptions(path, target);
  return new Promise((resolve, reject) => {
    const req = module.request(
      { ...options, method, headers: { ...(options.headers as Record<string, string>), 'Content-Length': body?.length ?? 0 } },
      (res) => {
        const chunks: Buffer[] = [];
        res.on('data', (c: Buffer) => chunks.push(c));
        res.on('error', reject);
        res.on('end', () => resolve({ status: res.statusCode ?? 0, body: Buffer.concat(chunks).toString('utf8') }));
      },
    );
    req.on('error', reject);
    req.end(body);
  });
}

// One install at a time per daemon, whichever environment is current: going
// A → B → A during an upload waits on A's first install rather than starting a
// second one beside it, whose activation could undo the first's.
const installing = new Map<string, Promise<void>>();

// daemonKey names the daemon a target reaches: a hub's environment, or
// another computer of the AgentBox Connect account.
export function daemonKey(t: Target): string {
  if (t.kind === 'local') return 'local';
  if (t.kind === 'connect') return `connect\n${t.machineId}`;
  return `${t.hub.url}\n${t.environmentId}`;
}

// installPhoneWeb puts this build in the current target's daemon, unless it
// has it or isn't one this app installs in.
export function installPhoneWeb(appVersion: string): Promise<void> {
  // One target throughout: switching environments midway doesn't split it.
  const target = currentTarget();
  const key = daemonKey(target);
  const running = installing.get(key);
  if (running) return running;
  const done = install(target, appVersion).finally(() => {
    if (installing.get(key) === done) installing.delete(key);
  });
  installing.set(key, done);
  return done;
}

// isServer says whether the target's daemon is an AgentBox server's.
async function isServer(target: Target): Promise<boolean> {
  const res = await send(target, 'GET', '/v1/version');
  if (res.status !== 200) return false;
  return Boolean((JSON.parse(res.body) as { server?: unknown }).server);
}

async function install(target: Target, appVersion: string): Promise<void> {
  if (!isLocal(target) && !(await isServer(target))) return;
  const root = rendererDir();
  let html: Buffer;
  try {
    html = readFileSync(join(root, 'web.html'));
  } catch {
    return; // a build without the web version
  }
  const version = webVersion(appVersion, html);
  const status = await send(target, 'GET', '/v1/lan');
  if (status.status === 404) return; // a daemon from before phones
  if (status.status !== 200) throw new Error(`GET /v1/lan: ${status.status} ${status.body}`);
  if ((JSON.parse(status.body) as { webVersion?: string }).webVersion === version) return;
  for (const file of files(root)) {
    const path = `/v1/lan/web/${encodeURIComponent(version)}/files/${file.split('/').map(encodeURIComponent).join('/')}`;
    const res = await send(target, 'PUT', path, readFileSync(join(root, file)));
    if (res.status >= 300) throw new Error(`installing ${file} for phones: ${res.status} ${res.body}`);
  }
  const res = await send(target, 'POST', `/v1/lan/web/${encodeURIComponent(version)}`);
  if (res.status >= 300) throw new Error(`installing the web app for phones: ${res.status} ${res.body}`);
}
