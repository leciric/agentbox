// retryRead is when a read that failed is sent once more, for every query that
// doesn't say otherwise: a moment's trouble. Not one the daemon left without an
// answer for half a minute (main/requesttimeout.ts): it is stuck, and asking
// again at once had it do the same work twice and the view wait a whole minute.
// What the view shows stays, and its next poll or event asks again.
export function retryRead(failures: number, err: unknown): boolean {
  return failures < 1 && (err as { code?: string } | null)?.code !== 'daemon_timeout';
}
