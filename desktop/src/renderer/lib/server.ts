// An AgentBox server is a daemon with no Incus and no VM that runs every agent
// on one pool (internal/daemon/serverpool.go). GET /v1/version says so
// (T.VersionInfo.server), and what needs Incus answers 501 with the code
// not-on-server (T.ErrorNotOnServer) and a sentence saying why. The app hides
// those things up front, with one line saying why where something is left
// out; this is the part of that with no React in it, so it can be tested.
import * as T from '../../shared/api.ts';
import { t, type MessageKey } from '../../shared/i18n/index.ts';

// serverReason is the one line that says why something isn't there on a
// server.
export function serverReason(server: T.ServerInfo): string {
  return t('server.reason', { pool: server.pool });
}

// isNotOnServer is a request a server refused for needing Incus: what it
// says is the daemon's own sentence, which names the feature and the pool.
export function isNotOnServer(err: unknown): err is Error & { code: string } {
  return err instanceof Error && (err as { code?: string }).code === T.ErrorNotOnServer;
}

// refusedKeys words each feature a server refuses (T.Error.feature, one of
// the ServerFeature* constants), in the app's language.
const refusedKeys: Record<string, MessageKey> = {
  [T.ServerFeatureSnapshots]: 'server.refused.snapshots',
  [T.ServerFeatureFork]: 'server.refused.fork',
  [T.ServerFeatureRecreate]: 'server.refused.recreate',
  [T.ServerFeatureAndroid]: 'server.refused.android',
  [T.ServerFeatureIOS]: 'server.refused.ios',
  [T.ServerFeatureMachineDisk]: 'server.refused.machineDisk',
  [T.ServerFeatureProjectBase]: 'server.refused.projectBase',
  [T.ServerFeatureBaseImage]: 'server.refused.baseImage',
  [T.ServerFeatureStoppedMachines]: 'server.refused.stoppedMachines',
  [T.ServerFeatureTransfer]: 'server.refused.transfer',
  [T.ServerFeaturePastAgentRestore]: 'server.refused.pastAgentRestore',
  [T.ServerFeatureDiskTrim]: 'server.refused.diskTrim',
  [T.ServerFeaturePackageCache]: 'server.refused.packageCache',
  [T.ServerFeatureHostCommands]: 'server.refused.hostCommands',
  [T.ServerFeatureVMShare]: 'server.refused.vmShare',
  [T.ServerFeatureAddFolder]: 'server.refused.addFolder',
  [T.ServerFeatureCloneFolder]: 'server.refused.cloneFolder',
  [T.ServerFeatureNesting]: 'server.refused.nesting',
  [T.ServerFeaturePlacement]: 'server.refused.placement',
};

// notOnServerSentence is what a 501 not-on-server says: the app's own words
// for the feature refused, or the daemon's English sentence (daemon) for one
// this app doesn't know, such as a newer daemon's.
export function notOnServerSentence(feature: string | undefined, daemon: string): string {
  const key = feature && Object.hasOwn(refusedKeys, feature) ? refusedKeys[feature] : undefined;
  return key ? t(key) : daemon;
}

// serverSettings are the settings, by SettingEntry id, that a server has no
// use for: the VM and its disk, the base image, Incus's GPU and nesting,
// stopped machines, moving machines between computers, and the iOS
// Simulator's ports on a Mac. A section of Settings that loses one says why in
// one line (withoutServerSettings).
export const serverSettings: ReadonlySet<string> = new Set([
  // Settings → Resources: each agent's share of the VM's memory, the VM's
  // disk and caches, and the VM itself; a pool's pods have their own limits.
  'agent-memory',
  'fewer-workers',
  'slow-writers',
  'docker-prune',
  'disk-usage',
  'disk-floor',
  'docker-image-cache',
  'package-caches',
  'local-node-modules',
  'vm-size',
  'vm-swap',
  // Settings → Setup: moving this machine into a VM, and the base image.
  'move-to-vm',
  'opencode-image',
  // Settings → Agents and Experimental: Incus's GPU, stopped machines, and
  // freeing the VM's memory.
  'agent-gpu',
  'remove-stopped',
  'idle-reclaim',
  // Settings → Transfer.
  'export',
  'import',
  // A project's: nesting is a machine's own Incus, iOS ports are a Mac's, and
  // a base is a machine's image.
  'nesting',
  'ios-ports',
  'base',
]);

type Group<E> = { entries: E[] };

// withoutServerGroups is groups without the entries a server has no use for,
// and without a group left empty.
export function withoutServerGroups<E extends { id: string }, G extends Group<E>>(groups: G[]): G[] {
  return groups.map((g) => ({ ...g, entries: g.entries.filter((e) => !serverSettings.has(e.id)) })).filter((g) => g.entries.length > 0);
}

// withoutServerSettings is Settings' sections as a server shows them: the
// settings it has no use for left out, a section left empty left out too,
// and one that lost some saying why under its title (note).
export function withoutServerSettings<E extends { id: string }, G extends Group<E>, S extends { groups: G[] }>(sections: S[], note: (s: S) => S): S[] {
  const out: S[] = [];
  for (const section of sections) {
    const before = section.groups.reduce((n, g) => n + g.entries.length, 0);
    const groups = withoutServerGroups<E, G>(section.groups);
    const after = groups.reduce((n, g) => n + g.entries.length, 0);
    if (after === 0 && before > 0) continue;
    out.push(after < before ? note({ ...section, groups }) : section);
  }
  return out;
}
