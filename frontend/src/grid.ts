export interface Photo { id: string; title: string; index: number; width: number; height: number; versions: number }
export interface PhotoPage { items: Photo[]; offset: number; total: number; cursor: string; next: string; revision: number }
export interface PrototypeInfo { enabled: boolean; count: number; album: number; progress: number; intent: string; smoke: boolean }
export interface GridReport {
  count: number; engine: string; warmP95: number; frameP95: number; warmSamples: number; frames: number;
  maxCells: number; cellLimit: number; maxImages: number; maxPages: number; maxCachedImages: number;
  maxCachedPages: number; cancelled: number; interactions: boolean; error: string;
  updates: number; invalidations: number; warmVisible: number;
}

function object(value: unknown): Record<string, unknown> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) throw new Error('Invalid prototype response');
  return value as Record<string, unknown>;
}
function integer(value: unknown): number {
  if (typeof value !== 'number' || !Number.isSafeInteger(value) || value < 0) throw new Error('Invalid prototype integer');
  return value;
}
function text(value: unknown): string { if (typeof value !== 'string') throw new Error('Invalid prototype text'); return value; }
function boolean(value: unknown): boolean { if (typeof value !== 'boolean') throw new Error('Invalid prototype boolean'); return value; }
export function prototypeInfo(value: unknown): PrototypeInfo {
  const o = object(value);
  return { enabled: boolean(o.enabled), count: integer(o.count), album: integer(o.album), progress: integer(o.progress), intent: text(o.intent), smoke: boolean(o.smoke) };
}
export function photoPage(value: unknown): PhotoPage {
  const o = object(value);
  if (!Array.isArray(o.items) || o.items.length > 200) throw new Error('Photo page must have at most 200 items');
  const items = o.items.map((v: unknown) => {
    const p = object(v);
    const photo = { id: text(p.id), title: text(p.title), index: integer(p.index), width: integer(p.width), height: integer(p.height), versions: integer(p.versions) };
    if (!/^f[0-9a-z]+$/.test(photo.id) || !photo.width || !photo.height || photo.versions < 1 || photo.versions > 3) throw new Error('Invalid fixture photo');
    return photo;
  });
  return { items, offset: integer(o.offset), total: integer(o.total), cursor: text(o.cursor), next: text(o.next), revision: integer(o.revision) };
}
export function selectionIDs(value: unknown): Set<string> {
  const o = object(value);
  if (!Array.isArray(o.ids) || o.ids.length > 100_000 || !o.ids.every((id: unknown) => typeof id === 'string' && /^f[0-9a-z]+$/.test(id))) throw new Error('Invalid selection');
  return new Set(o.ids as string[]);
}

export function layout(total: number, width: number, height: number, size: number, top: number, list: boolean) {
  const columns = list ? 1 : Math.max(1, Math.floor((width + 12) / (size + 12)));
  const rowHeight = list ? 96 : size + 62;
  const rows = Math.ceil(total / columns);
  const first = Math.min(rows, Math.max(0, Math.floor(top / rowHeight) - 2));
  const last = Math.min(rows, Math.ceil((top + height) / rowHeight) + 2);
  return { columns, rowHeight, first, last, start: first * columns, end: Math.min(total, last * columns),
    height: rows * rowHeight, limit: (Math.ceil(height / rowHeight) + 5) * columns };
}
export function anchoredTop(index: number, fraction: number, columns: number, rowHeight: number): number {
  return Math.floor(index / columns) * rowHeight + fraction * rowHeight;
}
export function percentile(values: number[], p = 0.95): number {
  if (!values.length) throw new Error('No measurement samples');
  return [...values].sort((a, b) => a - b)[Math.min(values.length - 1, Math.ceil(values.length * p) - 1)]!;
}

export const defaultThumbnailFetchWorkers = 64;
export const maxThumbnailWorkers = 128;

export class ImagePool {
  readonly entries = new Map<string, { url: string; error: string }>();
  private active = new Map<string, AbortController>();
  private wanted = new Set<string>();
  private stopped = false;
  maxActive = 0;
  maxCached = 0;
  cancelled = 0;
  private changed: () => void;
  private fetcher: typeof fetch;
  private address: (key:string)=>string;
  private timeout: number;
  private concurrency: number;
  constructor(changed: () => void, fetcher: typeof fetch = fetch, address?: (key:string)=>string, timeout=10000, concurrency=defaultThumbnailFetchWorkers) {
    this.changed = changed; this.fetcher = fetcher;
    this.address=address??((key)=>{const [id,version,size]=key.split('/');return `/api/v1/prototype/thumb/${id}?version=${version}&size=${size}`});
    this.timeout=timeout;
    this.validateConcurrency(concurrency);
    this.concurrency=concurrency;
  }
  private validateConcurrency(value:number):void {
    if(!Number.isInteger(value)||value<1||value>maxThumbnailWorkers)throw new RangeError(`Thumbnail concurrency must be between 1 and ${maxThumbnailWorkers}`);
  }
  setConcurrency(value:number):void {
    this.validateConcurrency(value);
    this.concurrency=value;
    this.pump();
  }
  want(keys: string[]): void {
    this.wanted = new Set(keys);
    for (const [key, controller] of this.active) {
      if (!this.wanted.has(key) && !controller.signal.aborted) { controller.abort(); this.cancelled++; }
    }
    this.trim();
    this.pump();
  }
  private pump(): void {
    if (this.stopped) return;
    for (const key of this.wanted) {
      if (this.active.size >= this.concurrency) break;
      if (this.entries.has(key) || this.active.has(key)) continue;
      const controller = new AbortController();
      let timedOut = false;
      const timer = setTimeout(() => { timedOut = true; controller.abort(); }, this.timeout);
      this.active.set(key, controller);
      this.maxActive = Math.max(this.maxActive, this.active.size);
      void this.fetcher.call(globalThis, this.address(key), { signal: controller.signal, credentials: 'same-origin' })
        .then(async (response) => {
          if (!response.ok) {
            let detail='';
            if(response.headers.get('Content-Type')?.includes('application/json')){
              const value:unknown=await response.json();
              if(typeof value==='object'&&value!==null&&!Array.isArray(value)){
                const problem=value as Record<string,unknown>;
                const message=typeof problem.error==='string'?problem.error:'';
                const code=typeof problem.code==='string'?problem.code:'';
                detail=[message,code?`(${code})`:''].filter(Boolean).join(' ');
              }
            }
            throw new Error(`Thumbnail HTTP ${response.status}${detail?': '+detail:''}`);
          }
          const blob = await response.blob();
          if (!blob.type.startsWith('image/jpeg') || blob.size > 2 * 1024 * 1024) throw new Error('Invalid or over-budget thumbnail');
          if (controller.signal.aborted || this.stopped) return;
          this.entries.delete(key);
          this.entries.set(key, { url: URL.createObjectURL(blob), error: '' });
        })
        .catch((cause: unknown) => {
          if ((!controller.signal.aborted || timedOut) && !this.stopped && this.wanted.has(key)) this.entries.set(key, { url: '', error: timedOut ? 'Thumbnail request timed out' : cause instanceof Error ? cause.message : String(cause) });
        })
        .finally(() => {
          clearTimeout(timer);
          this.active.delete(key);
          this.trim();
          this.changed();
          this.pump();
        });
    }
  }
  private trim(): void {
    for (const [key, entry] of this.entries) {
      if (this.entries.size <= 240) break;
      if (!this.wanted.has(key)) { if (entry.url) URL.revokeObjectURL(entry.url); this.entries.delete(key); }
    }
    this.maxCached = Math.max(this.maxCached, this.entries.size);
  }
  get(key: string) { return this.entries.get(key); }
  forget(key: string): void {
    this.wanted.delete(key);
    this.active.get(key)?.abort();
    const entry = this.entries.get(key);
    if (entry?.url) URL.revokeObjectURL(entry.url);
    this.entries.delete(key);
  }
  retry(key: string): void {
    const entry = this.entries.get(key);
    if (entry?.url) URL.revokeObjectURL(entry.url);
    this.entries.delete(key);
    this.pump();
    this.changed();
  }
  clear(): void {
    for (const controller of this.active.values()) controller.abort();
    for (const entry of this.entries.values()) if (entry.url) URL.revokeObjectURL(entry.url);
    this.entries.clear();
    this.changed();
    this.pump();
  }
  dispose(): void {
    this.stopped = true;
    for (const controller of this.active.values()) controller.abort();
    for (const entry of this.entries.values()) if (entry.url) URL.revokeObjectURL(entry.url);
    this.entries.clear();
  }
}
