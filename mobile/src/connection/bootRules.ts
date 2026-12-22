// The rules of boot.ts, apart from its storage so that Node's test runner
// can load them. A start counts as unfinished from launch until the app has
// stayed up a while or gone to the background; one still unfinished at the
// next launch is a crash on start.

export interface BootRecord {
  // unfinished starts in a row: 0 once a start finished.
  starts: number;
  // the error that ended the last start, when the app saw it.
  error?: string;
  // the update over the air that start ran; absent for the APK's own.
  update?: string;
}

export type BootMode =
  // the last start finished: start as usual.
  | 'normal'
  // the last start crashed: clear what was kept of the computer's data, then start.
  | 'recovered'
  // the starts before crashed too: wait for the user before syncing again.
  | 'safe'
  // those starts all ran the same update over the air, which never finished
  // one: leave it for the version before it (features/updates/leave.ts).
  // expo-updates only does this for a crash before anything was drawn, and
  // this app draws its empty root before it reads anything.
  | 'leave';

// After this many crashed starts in a row the app waits for the user.
export const safeAfter = 2;

// A start that stayed up this long finished.
export const healthyAfterMs = 15_000;

export function parseBoot(raw: string | null | undefined): BootRecord {
  if (!raw) return { starts: 0 };
  try {
    const v = JSON.parse(raw) as Partial<BootRecord> | null;
    const starts = typeof v?.starts === 'number' && Number.isFinite(v.starts) && v.starts > 0 ? Math.floor(v.starts) : 0;
    return { starts, error: typeof v?.error === 'string' ? v.error : undefined, ...(typeof v?.update === 'string' ? { update: v.update } : {}) };
  } catch {
    // Unreadable: count it as a crash, which costs nothing but a cleared cache.
    return { starts: 1 };
  }
}

// begin is what a launch finds and what it records: the mode it starts in,
// the previous start's error, and the record to store before going on.
// update is the update over the air it runs, if any. Crashes are counted for
// each: what an update did wrong says nothing of the one that replaces it,
// which gets its own tries, on a cleared cache.
export function begin(prev: BootRecord, update?: string): { mode: BootMode; crashes: number; error?: string; record: BootRecord } {
  const crashes = prev.starts;
  const same = prev.update === update;
  const mode: BootMode = crashes === 0 ? 'normal' : !same || crashes < safeAfter ? 'recovered' : update ? 'leave' : 'safe';
  return { mode, crashes, error: crashes > 0 ? prev.error : undefined, record: { starts: (same ? crashes : 0) + 1, ...(update ? { update } : {}) } };
}
