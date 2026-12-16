// The app's windows as they are kept from one launch to the next: each one's
// place, size and zoom, the page it shows (its route, the renderer's View) and
// the computer it manages (this machine, an environment on a hub, or a
// computer of the AgentBox Connect account). Pure, so
// it's tested without Electron; windowstate.ts reads and writes the file.
import type { Rect } from './windowbounds';

// SavedTarget is a window's computer as kept on disk: a hub by its address
// only, since its session's token lives in hubs.json, encrypted.
export type SavedTarget =
  | { kind: 'local' }
  | { kind: 'hub'; hub: string; environmentId: string; environmentName: string }
  | { kind: 'connect'; machineId: string; name: string };

export interface SavedWindow {
  bounds?: Rect;
  maximized?: boolean;
  // Chromium's zoom level (Ctrl +/-, Ctrl 0), 0 at 100%, which it doesn't
  // keep across launches for a file:// page by itself.
  zoom?: number;
  route?: Route;
  target?: SavedTarget;
}

// Route is the renderer's View (App.tsx), kept as it was given: the main
// process only checks it has a kind the app knows.
export type Route = { kind: string; [key: string]: unknown };

const routeKinds = new Set(['home', 'homeChat', 'jobs', 'media', 'settings', 'project', 'agent', 'today', 'pastAgents', 'group']);
// A route is a handful of names; anything longer isn't one.
const maxRouteBytes = 2048;

export function validRoute(route: unknown): Route | undefined {
  if (!route || typeof route !== 'object' || Array.isArray(route)) return undefined;
  const kind = (route as { kind?: unknown }).kind;
  if (typeof kind !== 'string' || !routeKinds.has(kind)) return undefined;
  for (const value of Object.values(route)) if (value !== undefined && typeof value !== 'string') return undefined;
  if (JSON.stringify(route).length > maxRouteBytes) return undefined;
  return route as Route;
}

function validRect(r: unknown): Rect | undefined {
  if (!r || typeof r !== 'object') return undefined;
  const { x, y, width, height } = r as Record<string, unknown>;
  return [x, y, width, height].every((n) => typeof n === 'number' && Number.isFinite(n)) ? ({ x, y, width, height } as Rect) : undefined;
}

export function validTarget(t: unknown): SavedTarget | undefined {
  if (!t || typeof t !== 'object') return undefined;
  const v = t as Record<string, unknown>;
  if (v.kind === 'local') return { kind: 'local' };
  if (v.kind === 'hub' && typeof v.hub === 'string' && typeof v.environmentId === 'string')
    return { kind: 'hub', hub: v.hub, environmentId: v.environmentId, environmentName: typeof v.environmentName === 'string' ? v.environmentName : '' };
  if (v.kind === 'connect' && typeof v.machineId === 'string' && v.machineId)
    return { kind: 'connect', machineId: v.machineId, name: typeof v.name === 'string' ? v.name : '' };
  return undefined;
}

function validWindow(w: unknown): SavedWindow | undefined {
  if (!w || typeof w !== 'object') return undefined;
  const v = w as Record<string, unknown>;
  const out: SavedWindow = {};
  const bounds = validRect(v.bounds);
  if (bounds) out.bounds = bounds;
  if (v.maximized === true) out.maximized = true;
  if (typeof v.zoom === 'number' && Number.isFinite(v.zoom)) out.zoom = Math.max(-3, Math.min(3, v.zoom));
  const route = validRoute(v.route);
  if (route) out.route = route;
  const target = validTarget(v.target);
  if (target) out.target = target;
  return out;
}

// The most windows a launch reopens: a file that grew past it is a bug's.
export const maxWindows = 12;

// parseWindows reads windows.json, { windows: [...] }; or, from a version
// before there could be more than one, window.json's one window.
export function parseWindows(file: unknown, legacy?: unknown): SavedWindow[] {
  const list = file && typeof file === 'object' && Array.isArray((file as { windows?: unknown }).windows) ? (file as { windows: unknown[] }).windows : undefined;
  if (list) return list.map(validWindow).filter((w): w is SavedWindow => !!w).slice(0, maxWindows);
  const one = validWindow(legacy);
  return one ? [one] : [];
}

// cascade is where a new window opens, opened from another: the same size,
// down and to the right of it, as most desktops place a second window, and
// back at the top left of the area once it would run off it.
export const cascadeStep = 28;

export function cascade(from: Rect, area: Rect): Rect {
  let x = from.x + cascadeStep;
  let y = from.y + cascadeStep;
  if (x + from.width > area.x + area.width) x = area.x;
  if (y + from.height > area.y + area.height) y = area.y;
  return { x, y, width: from.width, height: from.height };
}
