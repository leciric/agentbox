// What to do about updates, apart from expo-updates, React and the phone's
// storage, so that Node's test runner can load it. updates.ts carries it out.
import { minimumUpdateFor, rollbackFor, type MinimumUpdate, type Platform, type Policy } from './policy.ts';

// The app on the phone: its APK or iOS build, and the update it runs.
export interface Running {
  platform: Platform;
  channel: string;
  runtime: string;
  // versionCode, or the iOS build number.
  build: number;
  updateId: string;
  createdAt: string;
  embedded: boolean;
}

// How often launches and returns to the app may ask the server.
export const checkEvery = 10 * 60_000;

// due says whether to check now. A phone held back by a requirement asks
// again every time, so that meeting or lifting it is noticed at once.
export const due = (now: number, last: number | undefined, held: boolean): boolean => held || last === undefined || now < last || now - last >= checkEvery;

// binaryRequired is what a phone whose APK or iOS build is too old must
// install, and undefined when it needn't.
export function binaryRequired(policy: Policy | undefined, running: Running): { url: string; version?: string; size?: number } | undefined {
  if (running.platform === 'android') {
    const a = policy?.android;
    // A build number that can't be read is no reason to lock a phone out.
    if (!a || !(running.build > 0) || running.build >= a.minVersionCode) return undefined;
    return { url: a.apk.url, version: a.apk.versionName, size: a.apk.size };
  }
  const i = policy?.ios;
  if (!i || !(running.build > 0) || running.build >= i.minBuildNumber) return undefined;
  return { url: i.storeUrl };
}

// updateRequired is the oldest update this phone may run, when it runs an
// older one.
export function updateRequired(policy: Policy | undefined, running: Running): MinimumUpdate | undefined {
  const min = minimumUpdateFor(policy, running.platform, running.runtime);
  return min && Date.parse(running.createdAt) < Date.parse(min.createdAt) ? min : undefined;
}

// What the server offers, as expo-updates read it: its signature is checked.
export type Offer = { kind: 'none' } | { kind: 'update'; id: string; createdAt: string; runtime?: string; channel?: string } | { kind: 'rollback'; commitTime?: string };

export type Verdict = 'take' | 'none' | 'crashed' | 'refused';

// judge is what to do with an offer. The signature says who made it; this
// says it was made for this app, is not one that crashed here, and is not
// older than what this phone was once offered. expo-updates itself refuses
// one older than what is running.
export function judge(offer: Offer, running: Running, policy: Policy | undefined, kept: { crashed: readonly string[]; newest?: string }): Verdict {
  if (offer.kind === 'none') return 'none';
  if (offer.kind === 'rollback') {
    const named = rollbackFor(policy, running.platform, running.runtime);
    if (!named || !offer.commitTime || Date.parse(named) !== Date.parse(offer.commitTime)) return 'refused';
    return 'take';
  }
  if (offer.id === running.updateId) return 'none';
  if (kept.crashed.includes(offer.id)) return 'crashed';
  if (offer.runtime !== running.runtime || offer.channel !== running.channel) return 'refused';
  if (kept.newest && Date.parse(offer.createdAt) < Date.parse(kept.newest)) return 'refused';
  return 'take';
}

// mayForce says whether to restart into what is required without asking.
// Once per update: when the restart didn't bring it (it crashed, say), doing
// it again would only repeat that, so the user is let in and may try again.
export const mayForce = (required: MinimumUpdate | undefined, offered: { id: string; createdAt: string } | undefined, tried: string | undefined): boolean =>
  !!required && !!offered && Date.parse(offered.createdAt) >= Date.parse(required.createdAt) && offered.id !== tried;

// How long "Updating…" may hold the app before it lets the user in and goes
// on in the background.
export const forcedPatience = 60_000;

// The last crashed updates, newest last: only what the server might still offer.
export const withCrashed = (crashed: readonly string[], id: string): string[] => [...crashed.filter((c) => c !== id), id].slice(-10);
