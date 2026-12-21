// A fake localStorage for tests of modules that keep a choice in it.
export function fakeStorage(initial: Record<string, string> = {}, opts: { throws?: boolean } = {}) {
  const data = new Map(Object.entries(initial));
  return {
    data,
    getItem(k: string) {
      if (opts.throws) throw new Error('blocked');
      return data.get(k) ?? null;
    },
    setItem(k: string, v: string) {
      if (opts.throws) throw new Error('full');
      data.set(k, v);
    },
  };
}

export function installStorage(s: ReturnType<typeof fakeStorage>): void {
  Object.defineProperty(globalThis, 'localStorage', { value: s, configurable: true, writable: true });
}
