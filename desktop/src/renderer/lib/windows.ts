// The app's windows, from the renderer's side (main/windows.ts does the rest):
// whether there can be more than one (not in the web app), opening one, the
// route this window opens on and reports as it changes, and whether it leads
// its computer's alerts.

import type { View as Route } from '../App';

const bridge = () => (typeof window === 'undefined' ? undefined : window.agentbox?.windows);

// canOpenWindows is false in the web app and the dev preview, which have one page.
export function canOpenWindows(): boolean {
  return !!bridge();
}

// openWindow opens a new window on this window's computer, on route or Home.
export function openWindow(route?: Route): void {
  bridge()?.open(route);
}

// initialRoute is the route this window opens on, or undefined for Home.
// The main process kept it as the window gave it (main/windowlist.ts checks its kind).
export function initialRoute(): Route | undefined {
  const route = bridge()?.initialRoute();
  return route && typeof route === 'object' && typeof (route as Route).kind === 'string' ? (route as Route) : undefined;
}

let lastRoute = '';
// reportRoute tells the main process the page this window shows, when it changes.
export function reportRoute(route: Route): void {
  const json = JSON.stringify(route);
  if (json === lastRoute) return;
  lastRoute = json;
  bridge()?.setRoute(route);
}

// Only one window per computer chimes and shows OS notifications: the one
// last in front. A window outside Electron has nobody to share with.
let leads = true;
const b = bridge();
if (b) {
  void b.leadsAlerts().then((v) => (leads = v));
  b.onLeadsAlerts((v) => (leads = v));
}

export function leadsAlerts(): boolean {
  return leads;
}
