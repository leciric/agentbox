// Serves media to the renderer as agentbox-media://media/<id>[/<path in a directory>],
// streamed from the daemon with range requests, so videos can seek and HTML
// reports can load their own files; and the pictures sent in a chat, as
// agentbox-media://api/v1/.../chat/images/<id>; and the pictures in a pull
// request's description, as agentbox-media://api/v1/projects/<name>/pulls/image?src=<url>.
// Each window may manage another environment (windows.ts): a window's own
// URLs say which it is, as w<id>.media and w<id>.api (preload's mediaUrl).
import { Readable } from 'node:stream';
import { protocol } from 'electron';
import { requestOptions, type Target } from './connection';
import { thumbScheme } from './pagethumbs';
import { renderResponse } from './renders';

export const mediaScheme = 'agentbox-media';

// registerMediaScheme must run before the app is ready.
export function registerMediaScheme(): void {
  protocol.registerSchemesAsPrivileged([
    { scheme: mediaScheme, privileges: { standard: true, secure: true, supportFetchAPI: true, corsEnabled: true, stream: true } },
    // A Hatch page drawn for its thumbnail, in its own session (main/pagethumbs.ts).
    { scheme: thumbScheme, privileges: { standard: true, secure: true } },
  ]);
}

// The page comes from file://, so reading a file's text with fetch() is a
// cross-origin request: without these headers it fails, while images and
// videos, which don't need them, still load.
const cors = {
  'Access-Control-Allow-Origin': '*',
  'Access-Control-Allow-Headers': 'Range',
  'Access-Control-Expose-Headers': 'Content-Length, Content-Range, Content-Type',
};

// chatImage and artifactPage are the daemon paths agentbox-media://api/...
// reaches: a picture sent in an agent's chat, or in a project's, or a SnapShot
// waiting to be; and the HTML of a page a project's chats published on Hatch,
// which the daemon sends with a sandboxing Content-Security-Policy, framed by
// the page's preview.
const chatImage = /^\/v1\/((projects\/[^/]+|agents\/[^/]+\/[^/]+)\/chat\/images\/[0-9a-f]{16}|snaps\/[0-9a-f]{16}\/image)$/;
const artifactPage = /^\/v1\/projects\/[^/]+\/artifacts\/[A-Za-z0-9_-]+\/page$/;
// pullImage is a picture in a pull request's description, which the daemon
// reads from GitHub with the project's account: a private repository's
// attachments need its token, which never reaches the renderer.
const pullImage = /^\/v1\/projects\/[^/]+\/pulls\/image$/;

// mediaHost splits a URL's host into what it serves and the window it's for.
export function mediaHost(host: string): { kind: string; window?: number } {
  const m = /^w(\d+)\.(.+)$/.exec(host);
  return m ? { kind: m[2], window: Number(m[1]) } : { kind: host };
}

// handleMedia serves the scheme, from the environment of the window a URL
// names (targetOf), or the window in front's for one that names none.
export function handleMedia(targetOf: (window?: number) => Target): void {
  protocol.handle(mediaScheme, (request) => {
    if (request.method === 'OPTIONS') return new Response(null, { status: 204, headers: { ...cors, 'Access-Control-Allow-Methods': 'GET' } });
    const url = new URL(request.url);
    const host = mediaHost(url.host);
    // A page a chat rendered (main/renders.ts), which is the app's own, not the daemon's.
    if (host.kind === 'render') return renderResponse(url.pathname.replace(/^\//, ''));
    let path: string;
    if (host.kind === 'api') {
      // A picture sent in a chat or in a pull request, or a Hatch page, and nothing else of the daemon's API.
      if (pullImage.test(url.pathname)) path = url.pathname + url.search;
      else if (chatImage.test(url.pathname) || artifactPage.test(url.pathname)) path = url.pathname;
      else return new Response('not found', { status: 404, headers: cors });
    } else {
      const [id = '', ...rest] = url.pathname.replace(/^\//, '').split('/');
      const sub = rest.map(decodeURIComponent).join('/');
      path = `/v1/media/${encodeURIComponent(decodeURIComponent(id))}/file${sub ? `?path=${encodeURIComponent(sub)}` : ''}`;
    }
    const headers: Record<string, string> = {};
    const range = request.headers.get('range');
    if (range) headers.Range = range;

    const { module, options } = requestOptions(path, targetOf(host.window));
    return new Promise<Response>((resolve) => {
      const req = module.request({ ...options, method: 'GET', headers: { ...(options.headers as Record<string, string>), ...headers } }, (res) => {
        const out = new Headers(cors);
        for (const [name, value] of Object.entries(res.headers)) {
          if (typeof value === 'string') out.set(name, value);
          else if (Array.isArray(value)) out.set(name, value.join(', '));
        }
        const body = res.statusCode === 204 ? null : (Readable.toWeb(res) as ReadableStream);
        resolve(new Response(body, { status: res.statusCode ?? 502, headers: out }));
      });
      req.on('error', (err) => resolve(new Response(err.message, { status: 502, headers: cors })));
      req.end();
    });
  });
}
