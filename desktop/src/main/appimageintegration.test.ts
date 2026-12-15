// Run with `npm test` (node's own test runner, which strips the types).
import assert from 'node:assert/strict';
import { mkdir, mkdtemp, readFile, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import { refreshIntegration } from './appimageintegration.ts';

async function setup() {
  const root = await mkdtemp(join(tmpdir(), 'integ-'));
  const home = join(root, 'home');
  const appDir = join(root, 'mnt');
  const appImage = join(home, 'AppImages/AgentBox-0.2.0-x86_64.AppImage');
  await mkdir(join(home, 'AppImages/.icons'), { recursive: true });
  await mkdir(join(home, '.local/share/applications'), { recursive: true });
  await mkdir(appDir, { recursive: true });
  await writeFile(join(appDir, '.DirIcon'), 'NEW');
  const calls: string[] = [];
  const run = async (cmd: string, args: string[]) => void calls.push([cmd, ...args].join(' '));
  return { home, appDir, appImage, calls, run, env: { home, appDir, appImage } };
}

test('rewrites the copied icons and the hicolor ones, then refreshes caches', async () => {
  const s = await setup();
  await writeFile(join(s.home, 'AppImages/.icons/agentbox.png'), 'OLD');
  const apps = join(s.home, '.local/share/icons/hicolor/256x256/apps');
  await mkdir(apps, { recursive: true });
  await writeFile(join(apps, 'appimagekit_agentbox.png'), 'OLD');
  await writeFile(join(apps, 'other.png'), 'OLD');
  assert.equal(await refreshIntegration(s.env, { run: s.run, resize: (b, n) => Buffer.from(`${b}${n}`) }), true);
  assert.equal(await readFile(join(s.home, 'AppImages/.icons/agentbox.png'), 'utf8'), 'NEW');
  assert.equal(await readFile(join(apps, 'appimagekit_agentbox.png'), 'utf8'), 'NEW256');
  assert.equal(await readFile(join(apps, 'other.png'), 'utf8'), 'OLD');
  assert.equal(s.calls.some((c) => c.startsWith('gtk-update-icon-cache')), true);
  // Nothing differs the second time: no writes, no cache refresh.
  s.calls.length = 0;
  assert.equal(await refreshIntegration(s.env, { run: s.run, resize: (b, n) => Buffer.from(`${b}${n}`) }), false);
  assert.deepEqual(s.calls, []);
});

test('repoints a launcher entry whose AppImage and icon are gone', async () => {
  const s = await setup();
  const icon = join(s.home, 'AppImages/.icons/agentbox.png');
  await writeFile(icon, 'OLD');
  const entry = join(s.home, '.local/share/applications/appimagekit-agentbox.desktop');
  await writeFile(entry, `[Desktop Entry]\nExec=${s.home}/AppImages/AgentBox-0.1.0-x86_64.AppImage --no-sandbox %U\nIcon=${s.home}/AppImages/.icons/agentbox-old.png\nName=AgentBox\n`);
  assert.equal(await refreshIntegration(s.env, { run: s.run }), true);
  const text = await readFile(entry, 'utf8');
  assert.match(text, new RegExp(`^Exec=${s.appImage} --no-sandbox %U$`, 'm'));
  assert.match(text, new RegExp(`^Icon=${icon}$`, 'm'));
  assert.equal(s.calls.some((c) => c.startsWith('update-desktop-database')), true);
});

test('leaves a launcher entry that still points at existing files', async () => {
  const s = await setup();
  await writeFile(s.appImage, 'x');
  const icon = join(s.home, 'AppImages/.icons/agentbox.png');
  await writeFile(icon, 'NEW');
  const entry = join(s.home, '.local/share/applications/agentbox.desktop');
  const body = `[Desktop Entry]\nExec="${s.appImage}" %U\nIcon=${icon}\n`;
  await writeFile(entry, body);
  assert.equal(await refreshIntegration(s.env, { run: s.run }), false);
  assert.equal(await readFile(entry, 'utf8'), body);
});

test('installs nothing when there is no integration, or no AppImage', async () => {
  const s = await setup();
  assert.equal(await refreshIntegration(s.env, { run: s.run }), false);
  assert.equal(await refreshIntegration({ home: s.home }, { run: s.run }), false);
  assert.deepEqual(s.calls, []);
});
