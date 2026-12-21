// What a project's and a folder's icon pickers share: the emoji they
// suggest, and what an uploaded image may be (projecticon.ParseImage, which
// the daemon checks again).

// A few to pick from without a keyboard's emoji panel.
export const SUGGESTED_EMOJI = ['🚀', '🧪', '📦', '🛠️', '🎨', '📱', '🌐', '🤖', '📚', '🔒', '⚡', '🐳', '🦀', '🐍', '🧩', '🗂️'];

// MAX_ICON_UPLOAD is the most an uploaded icon may weigh, decoded.
export const MAX_ICON_UPLOAD = 512 * 1024;

// ICON_ACCEPT is the file input's accept: the types the daemon keeps.
export const ICON_ACCEPT = 'image/png,image/jpeg,image/gif,image/webp,image/svg+xml,image/x-icon,.ico';

const iconTypes = ['image/png', 'image/jpeg', 'image/gif', 'image/webp', 'image/svg+xml', 'image/x-icon', 'image/vnd.microsoft.icon'];

// uploadProblem is why a picked file can't be an icon, before it is read:
// 'tooBig', 'type', or undefined for none. A file with no type (some .ico)
// is left to the daemon, which sniffs it.
export function uploadProblem(f: { size: number; type: string; name: string }): 'tooBig' | 'type' | undefined {
  if (f.size > MAX_ICON_UPLOAD) return 'tooBig';
  if (f.type && !iconTypes.includes(f.type) && !f.name.toLowerCase().endsWith('.ico')) return 'type';
  return undefined;
}

// iconDataURL fixes the type of a file's data URL before it is kept. A .ico
// often has no File.type, so readAsDataURL says `data:;base64,` or
// `data:application/octet-stream;base64,`, which the daemon refuses by its
// declared type: say image/x-icon instead.
export function iconDataURL(url: string, f: { name: string }): string {
  const m = /^data:([^;,]*)/.exec(url);
  if (!m || !f.name.toLowerCase().endsWith('.ico')) return url;
  if (iconTypes.includes(m[1])) return url;
  if (m[1] !== '' && m[1] !== 'application/octet-stream') return url;
  return 'data:image/x-icon' + url.slice(m[0].length);
}
