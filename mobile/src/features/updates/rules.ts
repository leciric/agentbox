// What to do about updates, apart from expo-updates, React and the phone's
// storage, so that Node's test runner can load it. updates.ts carries it out.
import { minimumUpdateFor, rollbackFor, type MinimumUpdate, type Platform, type Policy } from './policy.ts';

export type Distribution = 'store' | 'sideload';

// distributionOf reads what the build says of itself. Only one that says it
// was sideloaded is offered an APK: Google Play removes an app that offers one.
export const distributionOf = (said: string | null | undefined): Distribution => (said === 'sideload' ? 'sideload' : 'store');

// playPage is an app's page in Google Play, which opens in the Play app.
export const playPage = (packageName: string) => `https://play.google.com/store/apps/details?id=${encodeURIComponent(packageName)}`;

// The app on the phone: its APK or iOS build, and the update it runs.
export interface Running {
  platform: Platform;
  // From a store, which alone may install a new build, or the sideloaded APK
  // (plugins/distribution.js).
  distribution: Distribution;
  channel: string;
  runtime: string;
  // versionCode, or the iOS build number.
  build: number;
  // The application ID, which names it in Google Play.
  packageName: string;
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
  if (running.platform === 'android' && running.distribution === 'store') {
    const p = policy?.play;
    if (!p || !(running.build > 0) || running.build >= p.minVersionCode) return undefined;
    return { url: playPage(running.packageName) };
  }
  if (running.platform === 'android') {
    const a = policy?.sideload;
    // A build number that can't be read is no reason to lock a phone out, and
    // another app's APK would install beside this one, not over it.
    if (!a || a.packageName !== running.packageName || !(running.build > 0) || running.build >= a.minVersionCode) return undefined;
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

export type Verdict = 'take' | 'none' | 'refused';

// judge is what to do with an offer. The signature says who made it; this
// says it was made for this app, and is not older than what this phone was
// once offered. expo-updates itself refuses one older than what is running,
// and one that crashed here.
export function judge(offer: Offer, running: Running, policy: Policy | undefined, newest?: string): Verdict {
  if (offer.kind === 'none') return 'none';
  if (offer.kind === 'rollback') {
    const named = rollbackFor(policy, running.platform, running.runtime);
    // To the second: expo-updates tells the app no more of a directive's time.
    const second = (at: string) => Math.floor(Date.parse(at) / 1000);
    if (!named || !offer.commitTime || second(named) !== second(offer.commitTime)) return 'refused';
    return 'take';
  }
  if (offer.id === running.updateId) return 'none';
  if (offer.runtime !== running.runtime || offer.channel !== running.channel) return 'refused';
  if (newest && Date.parse(offer.createdAt) < Date.parse(newest)) return 'refused';
  return 'take';
}

// mayForce says whether to restart into what is required without asking.
// Once per update: when the restart didn't bring it (it crashed, say), doing
// it again would only repeat that, so the user is let in and may try again.
export const mayForce = (required: MinimumUpdate | undefined, offered: { id: string; createdAt: string } | undefined, tried: string | undefined): boolean =>
  !!required && !!offered && Date.parse(offered.createdAt) >= Date.parse(required.createdAt) && offered.id !== tried;

// letGo is what is still required once an update over the air couldn't be
// had: nothing of it, but a new APK all the same, which it says nothing about.
export const letGo = <R extends { kind: 'binary' | 'update' }>(required: R | undefined): R | undefined => (required?.kind === 'binary' ? required : undefined);

// How long "Updating…" may hold the app before it lets the user in and goes
// on in the background.
export const forcedPatience = 60_000;
