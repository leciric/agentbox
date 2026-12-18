// microphoneOnly is a media request for audio and nothing else.
export function microphoneOnly(mediaTypes: string[] | undefined): boolean {
  return !!mediaTypes && mediaTypes.length > 0 && mediaTypes.every((t) => t === 'audio');
}
