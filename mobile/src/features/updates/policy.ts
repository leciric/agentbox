// The update policy: what a phone needs to be used, signed by the publisher
// and served by the update server (mobile-updates/). It is read and checked
// here, by the app and by the script that writes it (scripts/updates.mjs), so
// the script can't sign one the app wouldn't take.
//
// A policy that is unsigned, unreadable, for another channel, or older than
// one this phone has seen requires nothing: the phone keeps working.
import { verified, type Signed } from './signature.ts';

export type Platform = 'android' | 'ios';

export interface MinimumUpdate {
  id: string;
  createdAt: string;
}

export interface Policy {
  version: 1;
  channel: string;
  // Later than every policy before it, which is how an old one is told apart.
  issuedAt: string;
  // The oldest sideloaded APK that may be used, and the one to download, for
  // the app of that ID alone. Until December 2026 the app was another,
  // dev.agentbox.mobile, over which no APK of this one installs. It reads its
  // requirement in "android", which is therefore never written again.
  sideload?: { packageName: string; minVersionCode: number; apk: { url: string; versionCode: number; versionName: string; size: number } };
  // The oldest build from Google Play that may be used. Its version codes are
  // EAS's, not the APK's, and its page in Play is the app's own to know. Apps
  // from before it don't read it.
  play?: { minVersionCode: number };
  // The oldest iOS build that may be used, and its page in the store.
  ios?: { minBuildNumber: number; storeUrl: string };
  // The oldest update over the air that may be used, by runtime version.
  minimumUpdates?: Partial<Record<Platform, Record<string, MinimumUpdate>>>;
  // When each runtime version was last rolled back to its APK. The directive
  // that does it doesn't name its runtime version or channel, so one signed
  // for another could be sent here: the app takes only the one named here.
  rollbacks?: Partial<Record<Platform, Record<string, string>>>;
  // What to say on the full screen, by language.
  message?: Partial<Record<string, string>>;
}

export class PolicyError extends Error {}

const object = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v);
const time = (v: unknown): v is string => typeof v === 'string' && !Number.isNaN(Date.parse(v));
const count = (v: unknown): v is number => typeof v === 'number' && Number.isSafeInteger(v) && v > 0;
const https = (v: unknown): v is string => typeof v === 'string' && /^https:\/\/[^\s/]+\/\S*$/.test(v);
const need = (ok: boolean, what: string) => {
  if (!ok) throw new PolicyError(`the update policy's ${what} is not valid`);
};

// parsePolicy reads a policy's text strictly: a wrong field fails it whole,
// rather than half of it being applied.
export function parsePolicy(body: string): Policy {
  let p: unknown;
  try {
    p = JSON.parse(body);
  } catch {
    throw new PolicyError('the update policy is not JSON');
  }
  if (!object(p)) throw new PolicyError('the update policy is not an object');
  need(p.version === 1, 'version');
  need(typeof p.channel === 'string' && p.channel !== '', 'channel');
  need(time(p.issuedAt), 'issuedAt');
  if (p.sideload !== undefined) {
    const a = p.sideload;
    need(object(a) && typeof a.packageName === 'string' && count(a.minVersionCode) && object(a.apk) && https(a.apk.url) && count(a.apk.versionCode) && typeof a.apk.versionName === 'string' && count(a.apk.size), 'sideload');
    // An APK that doesn't meet its own minimum would ask for itself forever.
    need((a as Policy['sideload'])!.apk.versionCode >= (a as Policy['sideload'])!.minVersionCode, 'sideload.apk');
  }
  if (p.play !== undefined) need(object(p.play) && count(p.play.minVersionCode), 'play');
  if (p.ios !== undefined) need(object(p.ios) && count(p.ios.minBuildNumber) && https(p.ios.storeUrl), 'ios');
  const maps = (v: unknown, each: (x: unknown) => boolean) =>
    v === undefined || (object(v) && Object.entries(v).every(([k, m]) => (k === 'android' || k === 'ios') && object(m) && Object.values(m).every(each)));
  need(maps(p.minimumUpdates, (m) => object(m) && typeof m.id === 'string' && time(m.createdAt)), 'minimumUpdates');
  need(maps(p.rollbacks, time), 'rollbacks');
  need(p.message === undefined || (object(p.message) && Object.values(p.message).every((m) => typeof m === 'string')), 'message');
  return p as unknown as Policy;
}

// readPolicy is the policy in what the server answered, once its signature,
// channel and age are right. seen is the issuedAt of the newest this phone
// has read: an older one, though signed, is somebody replaying it.
export function readPolicy(signed: Signed, want: { publicKey: string; channel: string; seen?: string }): Policy {
  if (typeof signed?.body !== 'string' || typeof signed.signature !== 'string') throw new PolicyError('the update policy is not signed');
  if (!verified(signed, want.publicKey)) throw new PolicyError("the update policy's signature is wrong");
  const policy = parsePolicy(signed.body);
  if (policy.channel !== want.channel) throw new PolicyError(`the update policy is for the ${policy.channel} channel`);
  if (want.seen && Date.parse(policy.issuedAt) < Date.parse(want.seen)) throw new PolicyError('the update policy is older than one seen before');
  return policy;
}

const own = <T>(of: Record<string, T> | undefined, key: string): T | undefined => (of && Object.hasOwn(of, key) ? of[key] : undefined);

export const minimumUpdateFor = (policy: Policy | undefined, platform: Platform, runtime: string) => own(policy?.minimumUpdates?.[platform], runtime);
export const rollbackFor = (policy: Policy | undefined, platform: Platform, runtime: string) => own(policy?.rollbacks?.[platform], runtime);
