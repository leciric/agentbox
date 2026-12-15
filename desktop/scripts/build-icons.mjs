// Generates every raster and fixed-colour icon from build/logo.svg, the one
// source of the logo (fixed colours and a cream halo so it reads on dark; the
// app's own copies are components/Logo.tsx and mobile/src/ui/Logo.tsx).
//
//   node desktop/scripts/build-icons.mjs [--preview <dir>]
//
// Needs a Chromium (CHROMIUM=/path, else the usual places) to rasterise: no npm
// dependency. ICO and ICNS are assembled here from PNGs. Run it after changing
// logo.svg and commit the output. --preview also writes a contact sheet of the
// results, for a pull request.
import { spawnSync } from 'node:child_process';
import { copyFileSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = resolve(dirname(fileURLToPath(import.meta.url)), '../..');
const logo = readFileSync(join(root, 'desktop/build/logo.svg'), 'utf8');
const rootTag = logo.match(/<svg[^>]*>/)[0];
const inner = logo.replace(/^[\s\S]*?<svg[^>]*>/, '').replace(/<\/svg>\s*$/, '');
const [MIN_X, , MARK_W, MARK_H] = rootTag.match(/viewBox="([^"]+)"/)[1].split(/\s+/).map(Number);
// The root's presentation attributes (fill, stroke…) apply to everything inside it.
const rootAttrs = ['fill', 'stroke', 'stroke-width', 'stroke-linejoin'].map((a) => `${a}="${rootTag.match(new RegExp(` ${a}="([^"]+)"`))[1]}"`).join(' ');
const PAPER = '#faf8ef'; // the light tile behind the mark (the logo's halo colour)

// mark places the logo centred at (cx, cy), `h` tall. mono draws an outline in black only (Android's
// themed layer is used as an alpha mask).
const mark = (cx, cy, h, mono = false) => {
  const k = h / MARK_H;
  const body = mono ? inner.replace(/<path stroke="#faf8ef"[^>]*\/>/, '').replaceAll('#191915', '#000') : inner;
  const attrs = mono ? rootAttrs.replace('fill="#ff6936"', 'fill="none"').replace('stroke="#191915"', 'stroke="#000"') : rootAttrs;
  return `<g transform="translate(${cx - (MARK_W * k) / 2 - MIN_X * k} ${cy - h / 2}) scale(${k})" ${attrs}>${body}</g>`;
};
const svgDoc = (size, body) => `<svg xmlns="http://www.w3.org/2000/svg" width="${size}" height="${size}" viewBox="0 0 ${size} ${size}">${body}</svg>`;

// Each icon is drawn on a 1024 canvas and scaled to its size by the renderer.
const C = 1024;
const tile = (inset, radius, extra = '') =>
  `<rect x="${inset}" y="${inset}" width="${C - 2 * inset}" height="${C - 2 * inset}" rx="${radius}" fill="${PAPER}"/>${extra}`;
const designs = {
  // Apple's template: an 824 squircle-ish tile with 100 of margin.
  mac: svgDoc(C, tile(100, 185) + mark(C / 2, C / 2, 480)),
  // Linux and Windows: the tile nearly fills the canvas (what the old icon did).
  tile: svgDoc(C, tile(48, 224) + mark(C / 2, C / 2, 520)),
  // iOS rounds the corners itself and refuses transparency: full-bleed.
  ios: svgDoc(C, `<rect width="${C}" height="${C}" fill="${PAPER}"/>` + mark(C / 2, C / 2, 560)),
  // Android adaptive: layers are 108dp with the middle 66% always visible.
  androidFg: svgDoc(C, mark(C / 2, C / 2, 440)),
  androidBg: svgDoc(C, `<rect width="${C}" height="${C}" fill="${PAPER}"/>`),
  androidMono: svgDoc(C, mark(C / 2, C / 2, 440, true)),
};

const find = () => {
  const c = [process.env.CHROMIUM, '/usr/bin/chromium', '/usr/bin/chromium-browser', '/usr/bin/google-chrome', '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'];
  const b = c.find((p) => p && existsSync(p));
  if (!b) throw new Error('no Chromium found: set CHROMIUM=/path/to/chromium');
  return b;
};
const browser = find();
// shoot screenshots a page. New headless is tried first; a Chromium whose new headless can't start
// (some sandboxed VMs) or a chrome-headless-shell (Playwright's, which has no mode flag) is retried with the
// other spelling, so the script runs on a normal desktop and in a sandbox alike.
function shoot(args, out) {
  let r;
  for (const mode of ['--headless=new', '--headless=old', null]) {
    r = spawnSync(browser, [...(mode ? [mode] : []), '--no-sandbox', '--disable-gpu', '--hide-scrollbars', ...args, `--screenshot=${out}`], { stdio: 'pipe', timeout: 60000 });
    if (existsSync(out)) return;
  }
  throw new Error(`render failed (set CHROMIUM to another browser, e.g. Playwright's chrome-headless-shell): ${r.stderr}`);
}
const work = mkdtempSync(join(tmpdir(), 'icons-'));
let n = 0;

// png rasterises an SVG document to a size×size PNG with a transparent background.
function png(svg, size) {
  const html = join(work, `${n}.html`);
  const out = join(work, `${n++}.png`);
  writeFileSync(html, `<!doctype html><meta charset="utf-8"><style>html,body{margin:0;background:transparent}svg{display:block;width:${size}px;height:${size}px}</style>${svg}`);
  shoot(['--default-background-color=00000000', `--window-size=${size},${size}`, `file://${html}`], out);
  return readFileSync(out);
}
const write = (rel, data) => {
  const p = join(root, rel);
  mkdirSync(dirname(p), { recursive: true });
  writeFileSync(p, data);
  console.log('wrote', rel);
};

// ICO: a directory of PNGs (Vista and later).
function ico(sizes, svg) {
  const imgs = sizes.map((s) => png(svg, s));
  const head = Buffer.alloc(6 + 16 * sizes.length);
  head.writeUInt16LE(1, 2);
  head.writeUInt16LE(sizes.length, 4);
  let off = head.length;
  sizes.forEach((s, i) => {
    const e = 6 + 16 * i;
    head[e] = s >= 256 ? 0 : s;
    head[e + 1] = s >= 256 ? 0 : s;
    head.writeUInt16LE(1, e + 4);
    head.writeUInt16LE(32, e + 6);
    head.writeUInt32LE(imgs[i].length, e + 8);
    head.writeUInt32LE(off, e + 12);
    off += imgs[i].length;
  });
  return Buffer.concat([head, ...imgs]);
}

// ICNS: PNG payloads under each OSType, including the @2x ones.
function icns(svg) {
  const types = [['icp4', 16], ['icp5', 32], ['icp6', 64], ['ic07', 128], ['ic08', 256], ['ic09', 512], ['ic10', 1024], ['ic11', 32], ['ic12', 64], ['ic13', 256], ['ic14', 512]];
  const cache = new Map();
  const parts = types.map(([t, s]) => {
    if (!cache.has(s)) cache.set(s, png(svg, s));
    const data = cache.get(s);
    const h = Buffer.alloc(8);
    h.write(t, 0, 'ascii');
    h.writeUInt32BE(data.length + 8, 4);
    return Buffer.concat([h, data]);
  });
  const body = Buffer.concat(parts);
  const h = Buffer.alloc(8);
  h.write('icns', 0, 'ascii');
  h.writeUInt32BE(body.length + 8, 4);
  return Buffer.concat([h, body]);
}

try {
  // Desktop app and packaging.
  write('desktop/build/icon.svg', svgDoc(512, `<g transform="scale(0.5)">${designs.tile.replace(/^<svg[^>]*>|<\/svg>$/g, '')}</g>`));
  write('desktop/build/icon.png', png(designs.tile, 512));
  write('desktop/build/icon.icns', icns(designs.mac));
  write('desktop/build/icon.ico', ico([16, 24, 32, 48, 64, 128, 256], designs.tile));
  copyFileSync(join(root, 'desktop/build/icon.png'), join(root, 'packaging/aur-bin/agentbox-desktop.png'));
  copyFileSync(join(root, 'desktop/build/icon.svg'), join(root, 'packaging/aur-bin/agentbox-desktop.svg'));
  // The in-app copy for the web build's favicon follows the same icon.svg (build.mjs).

  // Phone app.
  write('mobile/assets/icon.png', png(designs.ios, 1024));
  write('mobile/assets/splash-icon.png', png(designs.tile, 1024));
  write('mobile/assets/favicon.png', png(designs.tile, 48));
  write('mobile/assets/android-icon-foreground.png', png(designs.androidFg, 512));
  write('mobile/assets/android-icon-background.png', png(designs.androidBg, 512));
  write('mobile/assets/android-icon-monochrome.png', png(designs.androidMono, 432));

  // The agents' desktop wallpaper shows the app icon.
  const wp = join(root, 'internal/agent/wallpaper.svg');
  const wpSvg = readFileSync(wp, 'utf8').replace(/(<!-- BEGIN icon -->)[\s\S]*(<!-- END icon -->)/, `$1\n    <g transform="translate(-100 -100) scale(${200 / C})">${designs.tile.replace(/^<svg[^>]*>|<\/svg>$/g, '')}</g>\n    $2`);
  writeFileSync(wp, wpSvg);
  const wpHtml = join(work, 'wp.html');
  const wpOut = join(root, 'internal/agent/wallpaper.png');
  writeFileSync(wpHtml, `<!doctype html><meta charset="utf-8"><style>html,body{margin:0;background:#0b0b11}svg{display:block}</style>${wpSvg.replace(/^<!--[\s\S]*?-->\s*/, '')}`);
  rmSync(wpOut, { force: true });
  shoot(['--window-size=1440,900', `file://${wpHtml}`], wpOut);
  console.log('wrote internal/agent/wallpaper.{svg,png}');

  const pv = process.argv.indexOf('--preview');
  if (pv > 0) {
    const dir = resolve(process.argv[pv + 1]);
    mkdirSync(dir, { recursive: true });
    const cells = [['Linux/Windows 512', designs.tile], ['macOS 1024', designs.mac], ['iOS', designs.ios], ['Android fg on bg', designs.androidBg.replace('</svg>', designs.androidFg.replace(/^<svg[^>]*>/, '').replace('</svg>', '') + '</svg>')], ['Android mono', designs.androidMono]];
    const html = `<!doctype html><meta charset=utf-8><body style="margin:0;padding:24px;background:#cfd3d8;font:14px sans-serif;display:flex;gap:24px;flex-wrap:wrap;width:1560px">${cells.map(([l, s]) => `<figure style="margin:0"><div style="width:280px;height:280px;background:repeating-conic-gradient(#e6e8eb 0 25%,#fff 0 50%) 0 0/20px 20px">${s.replace('<svg ', '<svg style="width:280px;height:280px" ')}</div><figcaption>${l}</figcaption></figure>`).join('')}</body>`;
    writeFileSync(join(dir, 'icons.html'), html);
    shoot(['--window-size=1620,400', `file://${join(dir, 'icons.html')}`], join(dir, 'icons.png'));
    console.log('wrote', join(dir, 'icons.png'));
  }
} finally {
  rmSync(work, { recursive: true, force: true });
}
