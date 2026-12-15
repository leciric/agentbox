// Desktop integration for an AppImage that's already set up (by AppImageLauncher,
// appimaged or by hand): it copies the AppImage's icon out to disk and writes a
// .desktop entry pointing at the AppImage and that icon. An update swaps the
// AppImage but leaves those copies, so the launcher keeps showing the old icon
// (and an Exec that may point at a file that's gone). On each start,
// refreshIntegration rewrites the icons that exist for AgentBox from the
// running AppImage's own icon, repoints a .desktop entry's Exec/Icon if they
// name a file that's gone, and refreshes the desktop's caches when anything
// changed. It never installs integration that wasn't there.
//
// No Electron in this file, so its tests run under node.
import { spawn } from 'node:child_process';
import * as fsp from 'node:fs/promises';
import { basename, dirname, join } from 'node:path';

export interface IntegrationEnv {
  appImage?: string; // $APPIMAGE: the running AppImage file
  appDir?: string; // $APPDIR: where it's mounted
  home: string;
}

export interface IntegrationDeps {
  // resize scales PNG bytes to size×size, for a hicolor copy the AppImage has no icon of that size for.
  resize?: (png: Buffer, size: number) => Buffer;
  // run starts a command, answering whether it ran; absent commands are fine.
  run?: (cmd: string, args: string[]) => Promise<void>;
}

const isAgentBox = (name: string) => /agentbox/i.test(name);

async function exists(path: string): Promise<boolean> {
  return fsp.stat(path).then(() => true, () => false);
}

async function readDir(dir: string): Promise<string[]> {
  return fsp.readdir(dir).catch(() => []);
}

// bundledIcons finds the AppImage's icons: its size-specific ones by size, and
// the one big icon (.DirIcon, or the png beside AppRun) as the fallback.
async function bundledIcons(appDir: string): Promise<{ main?: Buffer; bySize: Map<number, Buffer> }> {
  const bySize = new Map<number, Buffer>();
  const base = join(appDir, 'usr/share/icons/hicolor');
  for (const dir of await readDir(base)) {
    const m = /^(\d+)x\1$/.exec(dir);
    if (!m) continue;
    const apps = join(base, dir, 'apps');
    const png = (await readDir(apps)).find((f) => f.endsWith('.png') && isAgentBox(f)) ?? (await readDir(apps)).find((f) => f.endsWith('.png'));
    if (png) bySize.set(Number(m[1]), await fsp.readFile(join(apps, png)));
  }
  let main: Buffer | undefined = await fsp.readFile(join(appDir, '.DirIcon')).catch(() => undefined);
  if (!main) {
    const png = (await readDir(appDir)).find((f) => f.endsWith('.png'));
    if (png) main = await fsp.readFile(join(appDir, png)).catch(() => undefined);
  }
  if (!main && bySize.size) main = bySize.get(Math.max(...bySize.keys()));
  return { main, bySize };
}

async function rewrite(path: string, data: Buffer): Promise<boolean> {
  const old = await fsp.readFile(path).catch(() => undefined);
  if (old && old.equals(data)) return false;
  await fsp.writeFile(path, data);
  return true;
}

// shellToken reads the .desktop Exec's first word, which may be quoted.
function execPath(exec: string): string {
  const m = /^"((?:[^"\\]|\\.)*)"|^(\S+)/.exec(exec.trim());
  return m ? (m[1] ?? m[2] ?? '') : '';
}

// refreshIntegration answers whether it changed anything.
export async function refreshIntegration(env: IntegrationEnv, deps: IntegrationDeps = {}): Promise<boolean> {
  if (!env.appImage || !env.appDir) return false;
  const icons = await bundledIcons(env.appDir);
  if (!icons.main) return false;
  let changed = false;
  let iconsChanged = false;

  // The copy AppImageLauncher-style integrations keep beside the AppImages.
  const copies: string[] = [];
  for (const dir of [join(dirname(env.appImage), '.icons'), join(env.home, 'AppImages/.icons')]) {
    for (const f of await readDir(dir)) if (isAgentBox(f) && /\.(png)$/i.test(f)) copies.push(join(dir, f));
  }
  for (const p of new Set(copies)) {
    if (await rewrite(p, icons.main)) iconsChanged = true;
  }

  // hicolor copies, at the size of the directory each sits in.
  const hicolor = join(env.home, '.local/share/icons/hicolor');
  for (const dir of await readDir(hicolor)) {
    const m = /^(\d+)x\1$/.exec(dir);
    if (!m) continue;
    const size = Number(m[1]);
    const apps = join(hicolor, dir, 'apps');
    for (const f of await readDir(apps)) {
      if (!isAgentBox(f) || !f.endsWith('.png')) continue;
      const data = icons.bySize.get(size) ?? (deps.resize ? deps.resize(icons.main, size) : icons.main);
      if (await rewrite(join(apps, f), data)) iconsChanged = true;
    }
  }

  // The launcher entries: repoint what names a file that's gone.
  const appsDir = join(env.home, '.local/share/applications');
  const iconCopy = copies.find((p) => !p.includes('hicolor'));
  let desktopChanged = false;
  for (const f of await readDir(appsDir)) {
    if (!isAgentBox(f) || !f.endsWith('.desktop')) continue;
    const path = join(appsDir, f);
    const text = await fsp.readFile(path, 'utf8').catch(() => '');
    let touched = false;
    const lines = await Promise.all(
      text.split('\n').map(async (line) => {
        const exec = /^Exec=(.*)$/.exec(line);
        if (exec) {
          const bin = execPath(exec[1]);
          if (bin && bin !== env.appImage && /\.AppImage$/i.test(bin) && isAgentBox(basename(bin)) && !(await exists(bin))) {
            touched = true;
            const quoted = exec[1].trim().startsWith('"');
            return `Exec=${exec[1].replace(quoted ? `"${bin}"` : bin, quoted ? `"${env.appImage}"` : env.appImage!)}`;
          }
        }
        const icon = /^Icon=(\/.*)$/.exec(line);
        if (icon && iconCopy && icon[1] !== iconCopy && !(await exists(icon[1]))) {
          touched = true;
          return `Icon=${iconCopy}`;
        }
        return line;
      }),
    );
    if (touched) {
      await fsp.writeFile(path, lines.join('\n'));
      desktopChanged = true;
    }
  }

  changed = iconsChanged || desktopChanged;
  if (changed) {
    const run = deps.run ?? runIfPresent;
    if (desktopChanged) await run('update-desktop-database', [appsDir]).catch(() => {});
    if (iconsChanged && (await exists(hicolor))) await run('gtk-update-icon-cache', ['-f', '-t', hicolor]).catch(() => {});
  }
  return changed;
}

// runIfPresent runs a command, quietly passing over one that isn't installed.
function runIfPresent(cmd: string, args: string[]): Promise<void> {
  return new Promise((resolve) => {
    const child = spawn(cmd, args, { stdio: 'ignore' });
    child.on('error', () => resolve());
    child.on('close', () => resolve());
  });
}
