export function createRefresh(work: () => Promise<void>, onerror: (cause: unknown) => void, delay = 0) {
  let dirty = false;
  let disposed = false;
  let pending: Promise<void> | null = null;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let release: (() => void) | undefined;

  async function drain(): Promise<void> {
    try {
      while (dirty && !disposed) {
        if (delay) await new Promise<void>(resolve => {
          release = resolve;
          timer = setTimeout(resolve, delay);
        });
        release = undefined;
        timer = undefined;
        if (disposed) break;
        dirty = false;
        try { await work(); }
        catch (cause) { onerror(cause); }
      }
    } finally { pending = null; }
  }

  return {
    request(): Promise<void> {
      if (disposed) return Promise.resolve();
      dirty = true;
      pending ??= Promise.resolve().then(drain);
      return pending;
    },
    dispose(): void {
      disposed = true;
      dirty = false;
      clearTimeout(timer);
      release?.();
    },
  };
}
