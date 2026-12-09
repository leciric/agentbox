// How fast the review plays recordings (components/ReviewZoom.tsx Clip): 1×,
// 1.5× or 2×, the last one picked remembered on this computer, as the way a
// pair is compared is (lib/compare.ts), so a reviewer who skims at 2× keeps
// skimming from one agent to the next.
import { useSyncExternalStore } from 'react';

export const speeds = [1, 1.5, 2] as const;
export type Speed = (typeof speeds)[number];

const storageKey = 'agentbox.review.speed';
const listeners = new Set<() => void>();
let current: Speed | undefined;

// parseSpeed is a stored speed, or 1× for anything it doesn't know.
export function parseSpeed(v: string | null): Speed {
  const n = Number(v);
  return (speeds as readonly number[]).includes(n) ? (n as Speed) : 1;
}

export function playbackSpeed(): Speed {
  if (current === undefined) {
    try {
      current = parseSpeed(localStorage.getItem(storageKey));
    } catch {
      current = 1;
    }
  }
  return current;
}

export function setPlaybackSpeed(speed: Speed) {
  current = speed;
  try {
    localStorage.setItem(storageKey, String(speed));
  } catch {
    // Kept for this session, if not for the next.
  }
  for (const listener of listeners) listener();
}

// nextSpeed is the speed after speed, round again after 2×.
export const nextSpeed = (speed: Speed): Speed => speeds[(speeds.indexOf(speed) + 1) % speeds.length];

// speedLabel is a speed as the player's button says it.
export const speedLabel = (speed: Speed) => `${speed}×`;

export function usePlaybackSpeed(): Speed {
  return useSyncExternalStore(
    (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    playbackSpeed,
  );
}
