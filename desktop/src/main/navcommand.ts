// Window gestures that mean back or forward: Windows' app-command (a mouse's
// side buttons, a keyboard's browser keys) and a Mac trackpad's swipe.

export type NavDirection = 'back' | 'forward';

export function appCommandDirection(command: string): NavDirection | undefined {
  return command === 'browser-backward' ? 'back' : command === 'browser-forward' ? 'forward' : undefined;
}

// Electron reports a swipe by the way the page moves, as a browser's: 'left'
// is back and 'right' is forward.
export function swipeDirection(direction: string): NavDirection | undefined {
  return direction === 'left' ? 'back' : direction === 'right' ? 'forward' : undefined;
}
