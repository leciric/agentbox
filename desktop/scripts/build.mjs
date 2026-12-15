// Builds the app into out/: the main process and the preload script with
// esbuild, the renderer with Vite. Everything is bundled, so a packaged app
// needs no node_modules. out/web is the same renderer for a browser, which
// the hub's --web serves.
import { copyFileSync, mkdirSync, readdirSync, renameSync, rmSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { build as esbuild } from 'esbuild';
import { build as vite } from 'vite';
import { writeReleaseNotes } from './release-notes.mjs';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
rmSync(join(root, 'out'), { recursive: true, force: true });

// The What's new view renders CHANGELOG.md, and a nightly's own notes,
// bundled in, not fetched: written before Vite runs, so they're inlined into
// the renderer's JS like any other import (scripts/release-notes.mjs).
writeReleaseNotes(root);

// fs.cpSync's fast path corrupts files on a Mac's virtiofs-mounted worktree
// (leaves them empty and unreadable), while a plain read/write copy works.
function copyRecursive(from, to) {
  mkdirSync(to, { recursive: true });
  for (const entry of readdirSync(from, { withFileTypes: true })) {
    const src = join(from, entry.name);
    const dest = join(to, entry.name);
    if (entry.isDirectory()) copyRecursive(src, dest);
    else copyFileSync(src, dest);
  }
}

// ws can use two optional native modules, which the app doesn't ship.
const node = { bundle: true, platform: 'node', format: 'cjs', target: 'node22', external: ['electron', 'bufferutil', 'utf-8-validate'], sourcemap: true, logLevel: 'warning' };
await esbuild({ ...node, entryPoints: [join(root, 'src/main/index.ts')], outfile: join(root, 'out/main/index.cjs') });
await esbuild({ ...node, entryPoints: [join(root, 'src/preload/index.ts')], outfile: join(root, 'out/preload/index.cjs') });
await vite({ configFile: join(root, 'vite.config.mts'), logLevel: 'warn' });
// The phone page's service worker (src/renderer/web/sw.ts), at the page's
// root so its scope is the whole page, and the icons its manifest names
// besides those in src/renderer/public: phones get them from out/renderer
// (src/main/phoneweb.ts), a hub from out/web.
await esbuild({ bundle: true, format: 'iife', target: 'es2022', minify: true, logLevel: 'warning', entryPoints: [join(root, 'src/renderer/web/sw.ts')], outfile: join(root, 'out/renderer/sw.js') });
for (const icon of ['icon.svg', 'icon.png']) copyFileSync(join(root, 'build', icon), join(root, 'out/renderer', icon));
copyRecursive(join(root, 'out/renderer'), join(root, 'out/web'));
rmSync(join(root, 'out/web/index.html'));
renameSync(join(root, 'out/web/web.html'), join(root, 'out/web/index.html'));
console.log('built', join(root, 'out'));
