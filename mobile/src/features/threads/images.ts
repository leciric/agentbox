// Reading a picture into what the daemon takes: from the camera, the photo
// library or the clipboard, scaled down and made a JPEG a step at a time
// until it fits (attachments.ts says how far). The camera asks for its
// permission the first time (app.json and locales/ say why).
import * as Clipboard from 'expo-clipboard';
import { ImageManipulator, SaveFormat } from 'expo-image-manipulator';
import * as ImagePicker from 'expo-image-picker';
import { t } from '../../lib/i18n.tsx';
import { base64Bytes, fit, maxImageBytes, shrinkSteps, type PendingImage } from './attachments.ts';

let next = 0;

export class Denied extends Error {}

// encode draws uri at each step's size until it fits the daemon's cap.
async function encode(uri: string, width: number, height: number, name?: string): Promise<PendingImage> {
  for (const step of shrinkSteps) {
    const size = fit(width, height, step.edge);
    const context = ImageManipulator.manipulate(uri);
    if (size) context.resize(size);
    const image = await context.renderAsync();
    const out = await image.saveAsync({ compress: step.compress, format: SaveFormat.JPEG, base64: true });
    if (!out.base64) continue;
    const bytes = base64Bytes(out.base64);
    if (bytes <= maxImageBytes) {
      return { key: `img-${++next}`, name: name?.replace(/\.[^.]+$/, '.jpg'), mimeType: 'image/jpeg', data: out.base64, size: bytes, width: out.width, height: out.height };
    }
  }
  throw new Error(t('chat.images.tooBig', { name: name || t('chat.images.theImage') }));
}

// fromCamera takes one photo.
export async function fromCamera(): Promise<PendingImage[]> {
  const perm = await ImagePicker.requestCameraPermissionsAsync();
  if (!perm.granted) throw new Denied(t('mobile.chat.cameraDenied'));
  const res = await ImagePicker.launchCameraAsync({ mediaTypes: ['images'], quality: 1 });
  if (res.canceled) return [];
  return Promise.all(res.assets.map((a) => encode(a.uri, a.width, a.height, a.fileName ?? undefined)));
}

// fromLibrary picks up to limit pictures. The system's photo picker needs no
// permission: the app sees only what was picked.
export async function fromLibrary(limit: number): Promise<PendingImage[]> {
  const res = await ImagePicker.launchImageLibraryAsync({ mediaTypes: ['images'], allowsMultipleSelection: limit > 1, selectionLimit: limit, quality: 1 });
  if (res.canceled) return [];
  return Promise.all(res.assets.slice(0, limit).map((a) => encode(a.uri, a.width, a.height, a.fileName ?? undefined)));
}

export const clipboardHasImage = () => Clipboard.hasImageAsync().catch(() => false);

// fromClipboard pastes the clipboard's picture, if it has one.
export async function fromClipboard(): Promise<PendingImage[]> {
  const img = await Clipboard.getImageAsync({ format: 'png' });
  if (!img) throw new Error(t('mobile.chat.noClipboardImage'));
  // A screenshot small enough goes as it is, a PNG.
  const data = img.data.replace(/^data:[^,]*,/, '');
  const bytes = base64Bytes(data);
  if (bytes <= maxImageBytes && !fit(img.size.width, img.size.height, shrinkSteps[0].edge)) {
    return [{ key: `img-${++next}`, mimeType: 'image/png', data, size: bytes, width: img.size.width, height: img.size.height }];
  }
  return [await encode(img.data, img.size.width, img.size.height)];
}
