// RemoteImage is a picture of the computer's (a screenshot, one sent in a
// chat). Once seen it is kept on the phone, so it stays on screen while the
// connection is away; one that couldn't load is asked for again when the
// connection is back.
import { Image, type ImageProps } from 'expo-image';
import { useEffect, useRef } from 'react';
import { useMediaSource } from '../connection/api.ts';

export function RemoteImage({ path, onMissing, ...props }: Omit<ImageProps, 'source' | 'onError' | 'onLoad'> & {
  path: string;
  // onMissing hears that the computer doesn't have it, or can't show it: not
  // that it couldn't be reached.
  onMissing?: () => void;
}) {
  const source = useMediaSource(path);
  const reachable = useRef(false);
  // The connection may be found gone just after a picture failed because of
  // it, and the next route's may come: neither is the computer not having it.
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => {
    reachable.current = !!source?.headers;
    return () => clearTimeout(timer.current);
  }, [source]);
  const failed = () => {
    if (!onMissing || !reachable.current) return;
    clearTimeout(timer.current);
    timer.current = setTimeout(onMissing, 500);
  };
  return <Image {...props} source={source} onError={failed} onLoad={() => clearTimeout(timer.current)} />;
}
