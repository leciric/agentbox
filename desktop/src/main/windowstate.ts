// The windows' places, sizes, zoom, routes and computers, kept from one launch
// to the next (windowlist.ts) and kept on a display as displays come and go.
// Where a window goes is windowbounds.ts; this is the Electron side: reading
// and writing windows.json in the app's userData, and listening to each window
// and the screen.
import { app, screen, type BrowserWindow, type BrowserWindowConstructorOptions } from 'electron';
import { readFileSync, renameSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { minSize, placeWindow, refit, type Rect } from './windowbounds';
import { cascade, parseWindows, type Route, type SavedTarget, type SavedWindow } from './windowlist';

const file = () => join(app.getPath('userData'), 'windows.json');
// Before there could be more than one window, its state was here.
const legacyFile = () => join(app.getPath('userData'), 'window.json');

function readJSON(path: string): unknown {
  try {
    return JSON.parse(readFileSync(path, 'utf8'));
  } catch {
    return undefined;
  }
}

// savedWindows are the windows open when the app last closed, to open again.
export function savedWindows(): SavedWindow[] {
  const current = readJSON(file());
  return parseWindows(current, current === undefined ? readJSON(legacyFile()) : undefined);
}

function displays() {
  return screen.getAllDisplays();
}

// windowOptions are a BrowserWindow's size and place: its saved one, fitted to
// the displays there are now (placeWindow), or, opened from another window,
// cascaded from it on that window's display, or a first window's on the
// display under the pointer. It opens hidden; trackWindow shows it once it
// has painted, maximised again if it was.
export function windowOptions(saved: SavedWindow, from?: BrowserWindow): BrowserWindowConstructorOptions {
  let bounds = saved.bounds;
  if (!bounds && from && !from.isDestroyed()) {
    const own = from.isMaximized() || from.isFullScreen() ? from.getNormalBounds() : from.getBounds();
    bounds = cascade(own, screen.getDisplayMatching(own).workArea);
  }
  const fallback = screen.getDisplayNearestPoint(screen.getCursorScreenPoint());
  return { ...placeWindow(bounds, displays(), fallback), minWidth: minSize.width, minHeight: minSize.height, show: false };
}

// The windows open now, by the window manager's id, in the order they opened.
const open = new Map<number, SavedWindow>();
let quitting = false;
let timer: NodeJS.Timeout | undefined;

function writeNow(): void {
  clearTimeout(timer);
  timer = undefined;
  try {
    writeFileSync(`${file()}.tmp`, JSON.stringify({ windows: [...open.values()] }));
    renameSync(`${file()}.tmp`, file());
  } catch (err) {
    console.error('window state:', err);
  }
}

function writeLater(): void {
  clearTimeout(timer);
  timer = setTimeout(writeNow, 500);
}

// keepAllOnClose is the app quitting (Ctrl+Q, Cmd+Q, a restart into an
// update): every window closing then is kept, to open again next launch.
export function keepAllOnClose(): void {
  quitting = true;
}

// updateWindow records a window's route or computer as it changes.
export function updateWindow(id: number, change: { route?: Route; target?: SavedTarget }): void {
  const saved = open.get(id);
  if (!saved) return;
  open.set(id, { ...saved, ...change });
  writeLater();
}

// trackWindow restores a window's zoom and maximised state, shows it, saves
// its place as it changes, and brings it back onto a display when the one it
// was on goes away or changes shape. A window closed while others stay open
// is forgotten; the last one, or every one when the app quits, is kept.
export function trackWindow(id: number, win: BrowserWindow, saved: SavedWindow): void {
  open.set(id, { ...saved, bounds: win.getBounds() });
  writeLater();
  const placed = win.getBounds();
  win.once('ready-to-show', () => {
    // On Windows, a window created on a display whose scale differs from the
    // primary's can come out at the primary's scale: set it again, now that
    // it's on that display, so it's the size it was.
    if (process.platform === 'win32') win.setBounds(placed);
    if (saved.maximized) win.maximize();
    win.show();
  });
  // And if it never paints (a renderer that fails to load), show it anyway.
  setTimeout(() => {
    if (!win.isDestroyed() && !win.isVisible()) win.show();
  }, 5_000);
  const zoom = saved.zoom ?? 0;
  win.webContents.on('did-finish-load', () => {
    if (zoom) win.webContents.setZoomLevel(zoom);
  });

  // What's saved is the window's own place, not a maximised or full-screen
  // window's, whose getNormalBounds is where it goes back to. A snapped
  // window (Windows' Snap, GNOME's tiling) is saved where it's snapped.
  const record = () => {
    if (win.isDestroyed() || win.isMinimized() || !open.has(id)) return;
    const whole = win.isMaximized() || win.isFullScreen();
    open.set(id, {
      ...open.get(id),
      bounds: whole ? win.getNormalBounds() : win.getBounds(),
      maximized: win.isMaximized(),
      zoom: win.webContents.getZoomLevel(),
    });
    writeLater();
  };
  win.on('resize', record);
  win.on('move', record);
  win.on('maximize', record);
  win.on('unmaximize', record);
  win.webContents.on('zoom-changed', record);
  win.on('close', () => {
    record();
    if (!quitting && open.size > 1) open.delete(id);
    writeNow();
  });

  // A display unplugged, rotated to portrait, rescaled or moved: the OS
  // doesn't always bring the window back (X11 doesn't), so a window whose
  // title bar is now on no display, or that's bigger than its display, is
  // fitted to the nearest. A maximised one follows its display by itself.
  const onDisplays = () => {
    if (win.isDestroyed() || win.isMaximized() || win.isFullScreen() || win.isMinimized()) return;
    const next = refit(win.getBounds(), displays());
    if (next) win.setBounds(next);
  };
  screen.on('display-removed', onDisplays);
  screen.on('display-metrics-changed', onDisplays);
  // Closing the last window quits the app, so what's kept of it at 'close'
  // stays: each window closing as the app quits writes them all again.
  win.on('closed', () => {
    clearTimeout(timer);
    screen.off('display-removed', onDisplays);
    screen.off('display-metrics-changed', onDisplays);
  });
}

export type { Rect };
