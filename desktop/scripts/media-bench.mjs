// Times the Media views from the click that opens them to what they paint,
// in the dev preview at scale, built for production as the app is (React's
// development build is several times slower to render):
//
//   node scripts/media-bench.mjs [--scale 10000] [--runs 5] [--size 1920x1080]
//
// or against a preview already running (`npm run preview`), with --url.
//
// Each view (an agent's, every project's) is opened in a fresh
// browser context, cold, then closed and opened again, warm, as the app's
// reopen is (the query cache kept). What's painted comes from Element Timing
// (dev/mediaBench.tsx). Screenshots and recordings are real files, --size
// PNGs and 10 s H.264 MP4s that ffmpeg makes once into --media (default
// $TMPDIR/agentbox-media-bench-<size>), served the way the daemon serves them:
// with ranges and immutable caching, and their 480px JPEG thumbnails at
// /thumb/, as GET /v1/media/{id}/thumb makes them. On a busy machine keep
// --size small: a gallery of 1080p videos is a lot for Chromium to decode.
import { execFileSync } from 'node:child_process';
import { copyFileSync, createReadStream, existsSync, mkdirSync, statSync } from 'node:fs';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import { dirname, extname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const args = { url: '', scale: 10_000, runs: 5, size: '1920x1080', media: '', views: 'agent,all', settle: 2_000, hover: 150, css: '' };
for (let i = 2; i < process.argv.length; i++) {
  const key = process.argv[i].replace(/^--/, '');
  if (!(key in args)) throw new Error(`Unknown argument: ${process.argv[i]}`);
  args[key] = typeof args[key] === 'number' ? Number(process.argv[++i]) : process.argv[++i];
}
args.media ||= join(tmpdir(), `agentbox-media-bench-${args.size}`);

const shots = 24;
const recordings = 8;
function makeFiles(dir) {
  mkdirSync(dir, { recursive: true });
  const ff = (...a) => execFileSync('ffmpeg', ['-loglevel', 'error', '-y', ...a]);
  const thumb = ['-vf', 'scale=480:-2', '-frames:v', '1', '-q:v', '5'];
  for (let i = 0; i < shots; i++) {
    const out = join(dir, `shot${i}.png`);
    if (!existsSync(out)) ff('-f', 'lavfi', '-i', `testsrc2=size=${args.size}:rate=1,drawtext=text='shot ${i}':fontsize=h/9:x=w/10:y=h/3:fontcolor=white`, '-frames:v', '1', out);
    if (!existsSync(`${out}.jpg`)) ff('-i', out, ...thumb, `${out}.jpg`);
  }
  for (let i = 0; i < recordings; i++) {
    const out = join(dir, `rec${i}.mp4`);
    if (!existsSync(out)) ff('-f', 'lavfi', '-i', `testsrc2=size=${args.size}:rate=30`, '-t', '10', '-c:v', 'libx264', '-preset', 'veryfast', '-pix_fmt', 'yuv420p', '-movflags', '+faststart', out);
    if (!existsSync(`${out}.jpg`)) ff('-ss', '0.5', '-i', out, ...thumb, `${out}.jpg`);
  }
}

// serve answers /media/<id>.png|mp4 with one of the files, by the item's
// number, and /thumb/<id>.png|mp4 with its thumbnail.
function serve(dir) {
  const server = createServer((req, res) => {
    const m = new URL(req.url, 'http://x').pathname.match(/^\/(media|thumb)\/m(\d+)\.(png|mp4)$/);
    const headers = { 'Access-Control-Allow-Origin': '*', 'Timing-Allow-Origin': '*', 'Cache-Control': 'private, max-age=31536000, immutable', 'Accept-Ranges': 'bytes' };
    if (!m) return res.writeHead(404, headers).end();
    const n = Number(m[2]);
    let file = join(dir, m[3] === 'png' ? `shot${n % shots}.png` : `rec${n % recordings}.mp4`);
    headers['Content-Type'] = m[3] === 'png' ? 'image/png' : 'video/mp4';
    if (m[1] === 'thumb') {
      file += '.jpg';
      headers['Content-Type'] = 'image/jpeg';
    }
    const size = statSync(file).size;
    const range = req.headers.range?.match(/bytes=(\d+)-(\d*)/);
    if (!range) return createReadStream(file).pipe(res.writeHead(200, { ...headers, 'Content-Length': size }));
    const start = Number(range[1]);
    const end = range[2] ? Math.min(Number(range[2]), size - 1) : size - 1;
    createReadStream(file, { start, end }).pipe(res.writeHead(206, { ...headers, 'Content-Length': end - start + 1, 'Content-Range': `bytes ${start}-${end}/${size}` }));
  });
  return new Promise((resolve) => server.listen(0, '127.0.0.1', () => resolve({ server, url: `http://127.0.0.1:${server.address().port}` })));
}

// buildPreview builds dev/preview.html for production and serves it.
async function buildPreview() {
  const desktop = join(dirname(fileURLToPath(import.meta.url)), '..');
  const out = join(tmpdir(), 'agentbox-media-bench-preview');
  const { build, loadConfigFromFile, mergeConfig } = await import('vite');
  const { config } = await loadConfigFromFile({ command: 'build', mode: 'production' }, join(desktop, 'vite.config.mts'));
  copyFileSync(join(desktop, '../CHANGELOG.md'), join(desktop, 'src/renderer/changelog.md'));
  const preview = mergeConfig(config, { logLevel: 'warn', build: { outDir: out, emptyOutDir: true, minify: !process.env.BENCH_NO_MINIFY } });
  preview.build.rollupOptions.input = { preview: join(desktop, 'src/renderer/dev/preview.html') };
  await build({ ...preview, configFile: false });
  const types = { '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css', '.svg': 'image/svg+xml', '.woff2': 'font/woff2', '.png': 'image/png', '.wasm': 'application/wasm' };
  const server = createServer((req, res) => {
    const file = join(out, decodeURIComponent(new URL(req.url, 'http://x').pathname));
    if (!file.startsWith(out) || !existsSync(file) || statSync(file).isDirectory()) return res.writeHead(404).end();
    createReadStream(file).pipe(res.writeHead(200, { 'Content-Type': types[extname(file)] ?? 'application/octet-stream' }));
  });
  return new Promise((resolve) => server.listen(0, '127.0.0.1', () => resolve({ server, url: `http://127.0.0.1:${server.address().port}` })));
}

const median = (xs) => [...xs].sort((a, b) => a - b)[Math.floor(xs.length / 2)];

makeFiles(args.media);
const files = await serve(args.media);
const built = args.url ? null : await buildPreview();
if (built) args.url = built.url;
const { chromium } = await import('playwright');
// Playwright's own headless shell (`npx playwright install chromium-headless-shell`),
// or the system's Chromium without it.
const browser = await chromium.launch().catch(() => chromium.launch({ executablePath: '/usr/bin/chromium' }));
const rows = [];
// Three opens of each view: cold, a fresh page clicked with no hover first;
// hovered, a fresh page whose Open the pointer rests on for --hover ms before
// the click, as a person's does (the app reads ahead on hover); and warm, the
// hovered page's view closed and opened again. Clicks are dispatched on the
// element, so the cold one has no pointer coming first.
const open = (page) => page.$eval('[data-bench-open]', (el) => el.click());
const measure = (page) => page.evaluate((settle) => window.mediaBench.measure(settle), args.settle);
for (const view of args.views.split(',')) {
  const runs = { cold: [], hovered: [], warm: [] };
  for (let r = 0; r < args.runs; r++) {
    for (const hover of [false, true]) {
      const context = await browser.newContext({ viewport: { width: 1440, height: 900 } });
      const page = await context.newPage();
      await page.goto(`${args.url}/dev/preview.html?media=${view}&scale=${args.scale}&files=${encodeURIComponent(files.url)}&bench=1`, { waitUntil: 'networkidle' });
      await page.evaluate(() => window.mediaBench.ready());
      // --css tries a style change without building again: what it saves.
      if (args.css) await page.addStyleTag({ content: args.css });
      if (hover) {
        await page.hover('[data-bench-open]');
        await page.waitForTimeout(args.hover);
      }
      await open(page);
      runs[hover ? 'hovered' : 'cold'].push(await measure(page));
      if (hover) {
        await page.$eval('[data-bench-close]', (el) => el.click());
        await page.waitForTimeout(200);
        await open(page);
        runs.warm.push(await measure(page));
      }
      await context.close();
    }
  }
  for (const when of ['cold', 'hovered', 'warm']) {
    const of = (key) => median(runs[when].map((run) => run[key]));
    rows.push({ view, when, floor: of('floor'), frame: of('frame'), content: of('content'), thumb: of('thumb'), thumbs: of('thumbs'), painted: `${of('painted')}/${of('inView')}` });
  }
}
await browser.close();
files.server.close();
built?.server.close();
console.log(`${args.scale} items, ${args.size}, median of ${args.runs}, ms from the click`);
console.log('view     open     floor  card frame  card painted  first thumb  screenful of thumbs  painted');
for (const r of rows) console.log(`${r.view.padEnd(8)} ${r.when.padEnd(8)} ${r.floor.toFixed(0).padStart(5)} ${r.frame.toFixed(0).padStart(10)} ${r.content.toFixed(0).padStart(13)} ${r.thumb.toFixed(0).padStart(12)} ${r.thumbs.toFixed(0).padStart(20)}  ${r.painted}`);
