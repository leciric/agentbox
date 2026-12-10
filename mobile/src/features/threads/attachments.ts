// Pictures attached to a message from the phone: taken with the camera,
// picked from the photo library or pasted. The daemon keeps each one beside
// the conversation and hands it to the AI tool as an image; one for a tool
// that can't read images (ChatSession.noImages) goes as a file, which the
// daemon puts in the chat's working directory. After the desktop's
// lib/chatImages.ts and lib/chatFiles.ts. This half is what can be tested
// without a phone; images.ts reads the pictures.
import type * as T from '../../shared/api.ts';

// The daemon's limits, api.MaxChatImages and api.MaxChatImageBytes: 5 MiB of
// base64, as the file it decodes to.
export const maxImages = 8;
export const maxImageBytes = ((5 << 20) / 4) * 3;

export interface PendingImage extends T.ChatImageUpload {
  key: string;
  size: number;
  width: number;
  height: number;
}

// base64Bytes is the size of what base64 decodes to.
export function base64Bytes(data: string): number {
  const pad = data.endsWith('==') ? 2 : data.endsWith('=') ? 1 : 0;
  return Math.floor((data.length * 3) / 4) - pad;
}

// shrinkSteps are the sizes a picture is encoded at, largest first, until it
// fits: a phone's photo is 12 megapixels and several MB, and the model
// resizes anything past about 1,568 pixels a side anyway.
export const shrinkSteps = [
  { edge: 2048, compress: 0.85 },
  { edge: 1568, compress: 0.8 },
  { edge: 1024, compress: 0.75 },
] as const;

// fit is the size a picture of width × height is drawn at to be no more than
// edge pixels a side, or undefined when it already is.
export function fit(width: number, height: number, edge: number): { width: number; height: number } | undefined {
  const long = Math.max(width, height);
  if (!long || long <= edge) return undefined;
  const scale = edge / long;
  return { width: Math.max(1, Math.round(width * scale)), height: Math.max(1, Math.round(height * scale)) };
}

// room is how many more pictures a message takes.
export const room = (pending: PendingImage[]) => Math.max(0, maxImages - pending.length);

// uploads splits what's attached into what the message request carries:
// pictures as images, or as files to a tool that can't read them.
export function uploads(pending: PendingImage[], pictures: boolean): { images?: T.ChatImageUpload[]; files?: T.ChatFileUpload[] } {
  if (pending.length === 0) return {};
  if (pictures) return { images: pending.map(({ mimeType, data, name }) => ({ mimeType, data, name })) };
  return { files: pending.map(({ mimeType, data, name }, i) => ({ mimeType, data, name: name || `image-${i + 1}.${mimeType === 'image/png' ? 'png' : 'jpg'}` })) };
}
