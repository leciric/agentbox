// Updates over the air, and what the publisher requires. On launch and on
// coming back to the app it asks our server (mobile-updates/) for the policy
// and the newest update, downloads one in the background, and leaves it for
// the next cold start or a tap on Restart. It never holds the start up, and
// anything that fails lets the user in: only a requirement that was read just
// now, checked, and can be met puts a full screen over the app (UpdateGate.tsx).
//
// Trust: expo-updates checks the signature of every manifest and directive in
// native code (app.json, codeSigningCertificate) and only ever launches
// updates of the APK's own runtime version; policy.ts checks the policy's
// signature with the same key; rules.ts refuses what was signed for another
// channel, or is older than what was seen.
import * as Application from 'expo-application';
import Constants from 'expo-constants';
import * as Updates from 'expo-updates';
import { useSyncExternalStore } from 'react';
import { AppState, Platform } from 'react-native';
import { UpdateRecovery } from '../../../modules/update-recovery/index.ts';
import { finishForRestart } from '../../connection/boot.ts';
import { flushKept } from '../../connection/client.ts';
import { free } from './hold.ts';
import { keep, kept } from './kept.ts';
import { canRestart, disown, reloadScreen } from './leave.ts';
import { readPolicy, type Policy } from './policy.ts';
import { binaryRequired, distributionOf, due, forcedPatience, judge, letGo, mayForce, updateRequired, type Offer, type Running } from './rules.ts';
import type { Signed } from './signature.ts';

export type Required = { kind: 'binary'; url: string; version?: string; size?: number; message?: Policy['message'] } | { kind: 'update'; message?: Policy['message'] };

// Why the last check didn't end well. detail is the error itself, as it came.
export interface Problem {
  kind: 'policy' | 'check' | 'download' | 'crashed' | 'refused' | 'restart' | 'apk' | 'required';
  detail?: string;
  at: number;
}

export interface UpdatesState {
  phase: 'idle' | 'checking' | 'downloading' | 'restarting';
  // An update on the phone that the next start runs.
  ready?: { id: string };
  required?: Required;
  // A requirement that couldn't be met: the user was let in, and may try again.
  unmet: boolean;
  lastChecked?: number;
  problem?: Problem;
}

interface Config {
  origin: string;
  publicKey: string;
  channel: string;
}

const config = Constants.expoConfig?.extra?.updates as Config | undefined;

// Off in development and on the web, where expo-updates does nothing.
export const updatesOn: boolean = canRestart && !!config;

export const running: Running = {
  platform: Platform.OS === 'ios' ? 'ios' : 'android',
  distribution: distributionOf(UpdateRecovery?.distribution),
  channel: config?.channel ?? '',
  runtime: Updates.runtimeVersion ?? '',
  packageName: Application.applicationId ?? '',
  build: Number(Application.nativeBuildVersion) || 0,
  updateId: Updates.updateId ?? '',
  createdAt: (Updates.createdAt ?? new Date(0)).toISOString(),
  // No id is expo-updates' emergency launch, which runs the APK's own too.
  embedded: Updates.isEmbeddedLaunch || !Updates.updateId,
};

let state: UpdatesState = { phase: 'idle', unmet: false };
const listeners = new Set<() => void>();
const set = (change: Partial<UpdatesState>) => {
  state = { ...state, ...change };
  for (const fn of listeners) fn();
};
// What expo-updates keeps of an error is an object with its message.
const textOf = (err: unknown): string => (typeof (err as { message?: unknown } | null)?.message === 'string' ? (err as { message: string }).message : String(err));
const problem = (kind: Problem['kind'], err?: unknown) => set({ problem: { kind, detail: err === undefined ? undefined : textOf(err), at: Date.now() } });

export const useUpdates = (): UpdatesState =>
  useSyncExternalStore(
    (fn) => {
      listeners.add(fn);
      return () => listeners.delete(fn);
    },
    () => state,
    () => state,
  );

// ask is a request to the update server that gives up.
async function ask(url: string, init: RequestInit = {}): Promise<Response> {
  const abort = new AbortController();
  const timer = setTimeout(() => abort.abort(), 10_000);
  try {
    return await fetch(url, { ...init, signal: abort.signal, headers: { ...init.headers, 'Cache-Control': 'no-cache' } });
  } finally {
    clearTimeout(timer);
  }
}

async function fetchPolicy(want: Config): Promise<Policy | undefined> {
  const res = await ask(`${want.origin}/policy?channel=${encodeURIComponent(want.channel)}`);
  // None was ever set.
  if (res.status === 204) return undefined;
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  const policy = readPolicy((await res.json()) as Signed, { publicKey: want.publicKey, channel: want.channel, seen: kept().policySeen });
  if (policy.issuedAt !== kept().policySeen) await keep({ policySeen: policy.issuedAt });
  return policy;
}

const offerOf = (manifest: Partial<Updates.Manifest>): Offer => {
  const m = manifest as { id?: string; createdAt?: string; runtimeVersion?: string; extra?: { agentbox?: { channel?: string } } };
  return { kind: 'update', id: (m.id ?? '').toLowerCase(), createdAt: m.createdAt ?? '', runtime: m.runtimeVersion, channel: m.extra?.agentbox?.channel };
};

async function fetchOffer(): Promise<Offer> {
  const found = await Updates.checkForUpdateAsync();
  if (found.isAvailable) return offerOf(found.manifest);
  if (found.isRollBackToEmbedded) return { kind: 'rollback', commitTime: Updates.latestContext.rollback?.commitTime };
  if (found.reason === Updates.UpdateCheckResultNotAvailableReason.UPDATE_PREVIOUSLY_FAILED) problem('crashed');
  return { kind: 'none' };
}

let last: number | undefined;
let going: Promise<void> | undefined;

// check asks the server and does what it says. One at a time: a second call
// waits for the first. A person's own check (Settings, Try again) also tries
// again to restart into a required update that didn't take the first time.
export function check(byHand = false): Promise<void> {
  if (!updatesOn || !config) return Promise.resolve();
  going ??= run(config, byHand)
    .catch((err) => {
      // Nothing here may keep the user out.
      problem('check', err);
      set({ phase: 'idle', required: letGo(state.required) });
    })
    .finally(() => {
      going = undefined;
    });
  return going;
}

async function run(want: Config, byHand: boolean): Promise<void> {
  last = Date.now();
  set({ phase: 'checking', problem: undefined });
  let policy: Policy | undefined;
  try {
    policy = await fetchPolicy(want);
  } catch (err) {
    problem('policy', err);
  }
  const noApk = !(await requireBinary(policy));

  let offer: Offer = { kind: 'none' };
  try {
    offer = await fetchOffer();
  } catch (err) {
    // expo-updates throws "Failed to check for update" whatever happened, and
    // keeps the reason, a wrong signature say, in its state.
    problem('check', Updates.latestContext.checkError ?? err);
  }
  set({ lastChecked: Date.now() });
  const verdict = judge(offer, running, policy, kept().newest);
  if (verdict === 'refused' && !state.problem) problem('refused');

  const min = updateRequired(policy, running);
  if (verdict !== 'take' || offer.kind === 'none') {
    set({ phase: 'idle', unmet: !!min || noApk });
    if (min && !state.problem) problem('required');
    return;
  }
  // The new APK comes first: what is downloaded here waits for it.
  const force = !binaryRequired(policy, running) && offer.kind === 'update' && mayForce(min, offer, byHand ? undefined : kept().tried);
  await download(offer, policy, force, !!min || noApk);
}

// What requireBinary last found, so that a screen that waited isn't put up
// for a requirement lifted meanwhile.
let binary: Required | undefined;

// requireBinary puts up "Update required" for a new APK, once that APK is
// known to be there to download. It is false when it isn't: the user goes on.
// A store's page isn't asked for: the store says what it has.
async function requireBinary(policy: Policy | undefined): Promise<boolean> {
  const need = binaryRequired(policy, running);
  const now: Required | undefined = need && { kind: 'binary', ...need, message: policy?.message };
  binary = now;
  if (!now) {
    if (state.required?.kind === 'binary') set({ required: undefined });
    return true;
  }
  if (running.distribution === 'sideload') {
    try {
      const res = await ask(need!.url, { method: 'HEAD' });
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
    } catch (err) {
      problem('apk', err);
      set({ required: undefined });
      return false;
    }
  }
  // It covers the app, so not while something would be lost under it. The
  // check goes on meanwhile: text left typed may hold for as long as it likes.
  void free().then(() => {
    if (binary === now) set({ required: now });
  });
  return true;
}

async function download(offer: Exclude<Offer, { kind: 'none' }>, policy: Policy | undefined, force: boolean, needed: boolean): Promise<void> {
  set({ phase: 'downloading', unmet: needed && !force });
  // "Updating…" waits for what the user is in the middle of, and has a limit.
  let waiting = force;
  let patience: ReturnType<typeof setTimeout> | undefined;
  if (force) {
    void free().then(() => {
      if (!waiting) return;
      set({ required: { kind: 'update', message: policy?.message } });
      patience = setTimeout(() => {
        waiting = false;
        set({ required: letGo(state.required), unmet: true });
      }, forcedPatience);
    });
  }
  try {
    const got = await Updates.fetchUpdateAsync();
    if (offer.kind === 'rollback') {
      if (!got.isRollBackToEmbedded) throw new Error('the server changed its answer');
      await keep({ newest: newer(kept().newest, offer.commitTime) });
      // Already on the APK's version: nothing to restart for.
      set({ phase: 'idle', ready: running.embedded ? undefined : { id: `rollback ${offer.commitTime}` } });
      return;
    }
    if (!got.isNew) throw new Error('the update did not download');
    // What was downloaded is a second answer, which may not be the first.
    const next = offerOf(got.manifest);
    if (next.kind !== 'update' || judge(next, running, policy, kept().newest) !== 'take') {
      if (next.kind === 'update') await disown(next.id);
      problem('refused');
      return set({ phase: 'idle', ready: undefined, required: letGo(state.required), unmet: needed });
    }
    await keep({ newest: newer(kept().newest, next.createdAt) });
    set({ phase: 'idle', ready: { id: next.id } });
    if (!waiting) return;
    await free();
    if (waiting) await restart(next.id);
  } catch (err) {
    problem('download', Updates.latestContext.downloadError ?? err);
    set({ phase: 'idle', required: letGo(state.required), unmet: needed });
  } finally {
    waiting = false;
    clearTimeout(patience);
  }
}

const newer = (a: string | undefined, b: string | undefined) => (!a ? b : !b ? a : Date.parse(b) > Date.parse(a) ? b : a);

// restart runs the update on the phone now, once nothing would be cut off.
// forced is the update it restarts into without having asked.
export async function restart(forced?: string): Promise<void> {
  if (state.phase === 'restarting') return;
  set({ phase: 'restarting' });
  try {
    await free();
    // Before the restart, so that one that fails isn't made again.
    if (forced) await keep({ tried: forced });
    // What waits on a timer to be written would go with the app, and what
    // can't be written too: then it doesn't restart.
    if (!flushKept()) throw new Error('what you typed or sent could not be saved on the phone');
    await finishForRestart();
    await Updates.reloadAsync(reloadScreen);
    // The restart ends this. Should it not come, "Updating…" must not stay.
    await new Promise((done) => setTimeout(done, 15_000));
    throw new Error('the app did not restart');
  } catch (err) {
    problem('restart', err);
    set({ phase: 'idle', required: letGo(state.required) });
  }
}

let started = false;

// startUpdates checks now and whenever the app comes back to the front.
export function startUpdates(): void {
  if (started || !updatesOn || !config) return;
  started = true;
  void check();
  AppState.addEventListener('change', (next) => {
    if (next === 'active' && due(Date.now(), last, !!state.required || state.unmet)) void check();
  });
}
