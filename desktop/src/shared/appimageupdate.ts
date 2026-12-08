// Updating the app in place, where it can be (main/appimageupdate.ts): what the
// main process tells the renderer about it, shared by both.

// AppUpdateState is where an in-place update stands. idle is nothing asked
// for yet; ready is downloaded and waiting for a restart; failed carries why,
// and the renderer falls back to opening the release page.
export type AppUpdateState =
  | { state: 'idle' }
  | { state: 'downloading'; version: string; percent: number }
  | { state: 'ready'; version: string }
  | { state: 'installing'; version: string }
  | { state: 'failed'; version: string; error: string };

// releaseFeed is the directory a release's assets download from, given its
// page as the daemon reports it (GET /v1/update/release). A release's page is
// on GitHub, https://github.com/<owner>/<repo>/releases/tag/<tag>, and its
// files are in .../releases/download/<tag>/, latest-linux.yml among them. A
// daemon from before the move to GitHub reports the page R2 kept beside the
// release's files, .../releases/<tag>/index.html, whose directory is the feed.
// Either way the feed is one release's, so the app installs exactly the
// release the daemon picked for the update channel, nightly or stable, never
// one electron-updater would choose by itself. Undefined for anything else.
export function releaseFeed(page: string): string | undefined {
  let url: URL;
  try {
    url = new URL(page);
  } catch {
    return undefined;
  }
  if (url.protocol !== 'https:' && url.protocol !== 'http:') return undefined;
  const github = /^(\/[^/]+\/[^/]+\/releases\/)tag\/([^/]+)\/?$/.exec(url.pathname);
  const r2 = /^(.*\/releases\/[^/]+\/)index\.html$/.exec(url.pathname);
  if (url.hostname === 'github.com' && url.protocol === 'https:' && github) url.pathname = `${github[1]}download/${github[2]}/`;
  else if (url.hostname !== 'github.com' && r2) url.pathname = r2[1];
  else return undefined;
  url.search = url.hash = '';
  return url.toString();
}

// isPrerelease says a version is a prerelease (a nightly, 0.12.0-nightly.…).
export function isPrerelease(version: string): boolean {
  return /^\d+\.\d+\.\d+-/.test(version.replace(/^v/, ''));
}
