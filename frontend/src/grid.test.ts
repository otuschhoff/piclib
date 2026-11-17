import { afterEach, describe, expect, it, vi } from 'vitest';
import { anchoredTop, defaultThumbnailFetchWorkers, ImagePool, layout, percentile, photoPage, prototypeInfo, selectionIDs } from './grid';

afterEach(() => vi.restoreAllMocks());

describe('fixed-overscan virtualizer', () => {
  it('mounts a viewport-sized window independent of dataset size', () => {
    for (const list of [false, true]) for (const size of [72, 160, 280]) for (const top of [0, 1000, 100_000]) {
      const a = layout(20_000, 1100, 550, size, top, list);
      const b = layout(100_000, 1100, 550, size, top, list);
      expect(a.end - a.start).toBeLessThanOrEqual(a.limit);
      expect(b.end - b.start).toBe(a.end - a.start);
      expect(b.limit).toBe(a.limit);
      expect(a.start % a.columns).toBe(0);
    }
  });
  it('retains the anchor row after sizing and never invents trailing cells', () => {
    const top = anchoredTop(1200, .4, 8, 174);
    const geometry = layout(20_000, 1000, 550, 112, top, false);
    expect(geometry.start).toBeLessThanOrEqual(1200);
    expect(geometry.end).toBeGreaterThan(1200);
    const end = layout(17, 1000, 550, 160, 0, false);
    expect(end.end).toBe(17);
    expect(layout(0, 1000, 550, 160, 0, false).end).toBe(0);
    const shrinking = layout(0, 1000, 550, 160, 100_000, false);
    expect(shrinking.start).toBe(0);
    expect(shrinking.end).toBe(0);
    expect(percentile([5, 1, 4, 2, 3])).toBe(5);
    expect(() => percentile([])).toThrow();
  });
});

describe('prototype transport guards', () => {
  it('rejects malformed or oversized pages and selections', () => {
    expect(() => photoPage({ items: Array(201).fill({}) })).toThrow();
    expect(() => photoPage({ items: [{ id: '../file' }] })).toThrow();
    expect(() => selectionIDs({ ids: ['../file'] })).toThrow();
    expect(() => prototypeInfo({ enabled: 'yes' })).toThrow();
    expect(selectionIDs({ ids: ['f1', 'f1', 'f2'] }).size).toBe(2);
  });
});

describe('bounded derivative requests', () => {
  it('forgets missing-source URLs and prevents in-flight responses from restoring them',async()=>{
    const revoke=vi.spyOn(URL,'revokeObjectURL');
    let finish:(response:Response)=>void=()=>{};
    const fetcher=vi.fn<typeof fetch>(async input=>{
      if(input.toString().includes('pending'))return new Promise<Response>(resolve=>{finish=resolve});
      return new Response(new Blob(['jpeg'],{type:'image/jpeg'}));
    });
    const pool=new ImagePool(()=>{},fetcher,key=>'/'+key);
    try{
      pool.want(['cached','pending']);
      await vi.waitFor(()=>expect(pool.get('cached')?.url).toMatch(/^blob:/));
      pool.forget('cached');pool.forget('pending');
      expect(revoke).toHaveBeenCalledTimes(1);
      finish(new Response(new Blob(['late JPEG'],{type:'image/jpeg'})));
      await new Promise(resolve=>setTimeout(resolve,0));
      expect(pool.get('cached')).toBeUndefined();
      expect(pool.get('pending')).toBeUndefined();
      expect(fetcher).toHaveBeenCalledTimes(2);
    }finally{pool.dispose()}
  });
  it.each([1,16,64,128])('actually admits the configured %i fetches and cancels them on disposal',concurrency=>{
    const fetcher=vi.fn<typeof fetch>((_input,init)=>new Promise<Response>((_resolve,reject)=>{
      init?.signal?.addEventListener('abort',()=>reject(new DOMException('Aborted','AbortError')),{once:true});
    }));
    const pool=new ImagePool(()=>{},fetcher,undefined,45000,concurrency);
    try{
      pool.want(Array.from({length:140},(_,i)=>'file-'+i));
      expect(fetcher).toHaveBeenCalledTimes(concurrency);
      expect(pool.maxActive).toBe(concurrency);
    }finally{pool.dispose()}
  });
  it('uses the raised default and applies live increases and reductions without aborting wanted requests',async()=>{
    const pending:(()=>void)[]=[];
    const fetcher=vi.fn<typeof fetch>((_input,init)=>new Promise<Response>((resolve,reject)=>{
      init?.signal?.addEventListener('abort',()=>reject(new DOMException('Aborted','AbortError')),{once:true});
      pending.push(()=>resolve(new Response(new Blob(['jpeg'],{type:'image/jpeg'}))));
    }));
    const pool=new ImagePool(()=>{},fetcher);
    try{
      pool.want(Array.from({length:140},(_,i)=>'file-'+i));
      expect(fetcher).toHaveBeenCalledTimes(defaultThumbnailFetchWorkers);
      expect(defaultThumbnailFetchWorkers).toBe(64);
      pool.setConcurrency(128);
      expect(fetcher).toHaveBeenCalledTimes(128);
      pool.setConcurrency(1);
      for(const complete of pending.splice(0,127))complete();
      await vi.waitFor(()=>expect(pool.entries.size).toBe(127));
      expect(fetcher).toHaveBeenCalledTimes(128);
      expect(pool.cancelled).toBe(0);
      pending.shift()!();
      await vi.waitFor(()=>expect(fetcher).toHaveBeenCalledTimes(129));
      expect(pool.maxActive).toBe(128);
      for(const value of [0,-1,129,1.5,NaN])expect(()=>pool.setConcurrency(value)).toThrow(RangeError);
    }finally{pool.dispose()}
  });
  it.each(['source_changed','root_changed','revision_conflict'])('shows the server conflict reason %s rather than discarding it behind HTTP 409',async(code)=>{
    const fetcher:typeof fetch=vi.fn(async()=>new Response(JSON.stringify({
      error:'Source unavailable or unsafe: '+code,code,
    }),{status:409,headers:{'Content-Type':'application/json'}}));
    const pool=new ImagePool(()=>{},fetcher);
    try{
      pool.want(['file/revision']);
      await vi.waitFor(()=>expect(pool.get('file/revision')?.error).toBe(`Thumbnail HTTP 409: Source unavailable or unsafe: ${code} (${code})`));
      expect(fetcher).toHaveBeenCalledTimes(1);
      expect(pool.get('file/revision')?.url).toBe('');
    }finally{pool.dispose()}
  });
  it('clears privileged cached URLs and replaces aborted requests without losing admission accounting', async () => {
    const revoke=vi.spyOn(URL,'revokeObjectURL');
    let calls=0;
    const fetcher:typeof fetch=vi.fn(async(_input,init)=>{
      calls++;
      if(calls===2)await new Promise<void>((_resolve,reject)=>init?.signal?.addEventListener('abort',()=>reject(new DOMException('Aborted','AbortError')),{once:true}));
      return new Response(new Blob(['jpeg'],{type:'image/jpeg'}));
    });
    const pool=new ImagePool(()=>{},fetcher,key=>'/protected/'+key);
    try{
      pool.want(['one']);
      await vi.waitFor(()=>expect(pool.get('one')?.url).toMatch(/^blob:/));
      pool.want(['one','two']);pool.clear();
      expect(revoke).toHaveBeenCalledTimes(1);
      expect(pool.entries.size).toBe(0);
      await vi.waitFor(()=>expect(['one','two'].every(key=>pool.get(key)?.url)).toBe(true));
      expect(pool.maxActive).toBeLessThanOrEqual(defaultThumbnailFetchWorkers);
      expect(fetcher).toHaveBeenCalledWith('/protected/one',expect.objectContaining({credentials:'same-origin'}));
    }finally{pool.dispose()}
  });
  it('cancels obsolete loads, keeps at most six requests and retries explicit errors', async () => {
    let active = 0, max = 0;
    const pending: (() => void)[] = [];
    let failed = false;
    const fetcher: typeof fetch = vi.fn(function (this: unknown, _input, init) {
      expect(this).toBe(globalThis);
      return new Promise<Response>((resolve, reject) => {
        active++; max = Math.max(max, active);
        const signal = init?.signal;
        const abort = () => { active--; reject(new DOMException('Aborted', 'AbortError')); };
        signal?.addEventListener('abort', abort, { once: true });
        pending.push(() => {
          if (signal?.aborted) return;
          signal?.removeEventListener('abort', abort);
          active--;
          if (!failed) { failed = true; resolve(new Response('', { status: 503 })); }
          else resolve(new Response(new Blob(['jpeg'], { type: 'image/jpeg' })));
        });
      });
    });
    const pool = new ImagePool(() => {}, fetcher,undefined,10000,6);
    try {
      pool.want(Array.from({ length: 20 }, (_, i) => `f${i+1}/1/320`));
      expect(fetcher).toHaveBeenCalledTimes(6);
      pool.want(['fzz/1/320']);
      await vi.waitFor(() => expect(fetcher).toHaveBeenCalledTimes(7));
      pending.at(-1)!();
      await vi.waitFor(() => expect(pool.get('fzz/1/320')?.error).toContain('503'));
      pool.retry('fzz/1/320');
      pending.at(-1)!();
      await vi.waitFor(() => expect(pool.get('fzz/1/320')?.url).toMatch(/^blob:/));
      expect(max).toBeLessThanOrEqual(6);
      expect(pool.maxActive).toBe(6);
      expect(pool.cancelled).toBe(6);
    } finally { pool.dispose(); }
    expect(pool.entries.size).toBe(0);
  });
  it('revokes evicted URLs and bounds cache across arbitrarily many scroll windows', async () => {
    const revoke = vi.spyOn(URL, 'revokeObjectURL');
    const fetcher: typeof fetch = vi.fn(async () => new Response(new Blob(['jpeg'], { type: 'image/jpeg' })));
    const pool = new ImagePool(() => {}, fetcher);
    try {
      for (let window = 0; window < 7; window++) {
        const keys = Array.from({ length: 50 }, (_, i) => `f${window*50+i+1}/1/320`);
        pool.want(keys);
        await vi.waitFor(() => expect(keys.every((key) => pool.get(key)?.url)).toBe(true));
        expect(pool.entries.size).toBeLessThanOrEqual(240);
      }
      expect(pool.maxCached).toBe(240);
      expect(revoke).toHaveBeenCalled();
    } finally { pool.dispose(); }
    expect(revoke).toHaveBeenCalledTimes(350);
  });
});
