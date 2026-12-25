// waitUntil waits ms, or less when up says so in between: how the event stream
// waits to connect again. A full try gets dearer each time it fails (it asks for
// the VM's state and may start the daemon), so tries come up to five seconds
// apart, and the app went on saying it was disconnected for as long after a VM
// or a daemon was back. Asking whether it answers is a connection to a socket.
// over ends the wait: nobody is waiting any more. Looks never overlap, and one
// that hangs doesn't hold the wait past ms.
export async function waitUntil(ms: number, up: () => Promise<boolean>, over: () => boolean, every = 500): Promise<void> {
  const end = Date.now() + ms;
  let looking = false;
  let found = false;
  while (!found && !over()) {
    const left = end - Date.now();
    if (left <= 0) return;
    await new Promise((go) => setTimeout(go, Math.min(every, left)));
    if (looking || over() || Date.now() >= end) continue;
    looking = true;
    void up()
      .then((is) => (found = is), () => {})
      .finally(() => (looking = false));
    // A socket's answer takes a moment: found on this look, not the next.
    await new Promise((go) => setTimeout(go, Math.min(50, Math.max(0, end - Date.now()))));
  }
}
