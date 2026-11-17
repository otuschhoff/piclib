import { afterEach, describe, expect, it, vi } from 'vitest';
import { anchoredTop, defaultThumbnailFetchWorkers, ImagePool, layout, maxCachedThumbnails, percentile, photoPage, prototypeInfo, selectionIDs, thumbnailWindow } from './grid';

afterEach(() => vi.restoreAllMocks());

describe('fixed-overscan virtualizer', () => {
  it.each([120,180,260])('reserves no caption strip below %ipx overlay thumbnails',size=>{
    const geometry=layout(100000,1100,550,size,0,false,true);
    expect(geometry.rowHeight).toBe(size+18);
    expect(geometry.height).toBe(Math.ceil(100000/geometry.columns)*(size+18));
    expect(geometry.end-geometry.start).toBeLessThanOrEqual(geometry.limit);
    const top=anchoredTop(1200,.4,geometry.columns,geometry.rowHeight);
    const scrolled=layout(100000,1100,550,size,top,false,true);
    expect(scrolled.start).toBeLessThanOrEqual(1200);
    expect(scrolled.end).toBeGreaterThan(1200);
    expect(layout(100000,1100,550,size,0,true,true).rowHeight).toBe(96);
    expect(layout(100000,1100,550,size,0,false).rowHeight).toBe(size+62);
  });
  it('mounts a viewport-sized window independent of dataset size', () => {
    for (const overlay of [false,true]) for (const list of [false, true]) for (const size of [72, 160, 280]) for (const top of [0, 1000, 100_000]) {
      const a = layout(20_000, 1100, 550, size, top, list, overlay);
      const b = layout(100_000, 1100, 550, size, top, list, overlay);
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

describe('viewport thumbnail readahead',()=>{
  it.each([
    {name:'stationary',direction:0,want:[54,47,55,46]},
    {name:'scrolling down',direction:1,want:[54,55,47,46]},
    {name:'scrolling up',direction:-1,want:[47,46,54,55]},
  ])('prioritizes the viewport and nearby photos when $name',({direction,want})=>{
    const geometry=layout(1000,1000,192,160,50*96,true);
    const window=thumbnailWindow(1000,geometry,50*96,192,direction);
    expect(window.foreground).toEqual([50,51,48,49,52,53]);
    expect(window.prefetch).toEqual(want);
    expect(new Set([...window.foreground,...window.prefetch]).size).toBe(10);
  });
  it.each([
    {name:'next page',top:196*96,direction:1,required:[0],pages:[0,200]},
    {name:'previous page',top:202*96,direction:-1,required:[200],pages:[200,0]},
  ])('loads the $name before the mounted window crosses its boundary',({top,direction,required,pages})=>{
    const window=thumbnailWindow(1000,layout(1000,1000,192,160,top,true),top,192,direction);
    expect(window.requiredPages).toEqual(required);
    expect(window.pages).toEqual(pages);
  });
  it('bounds extra work independently of catalog size and mounted overscan',()=>{
    for(const overlay of [false,true])for(const list of [false,true])for(const size of [72,160,280]){
      const top=10000;
      const small=thumbnailWindow(20000,layout(20000,1100,550,size,top,list,overlay),top,550,1);
      const large=thumbnailWindow(100000,layout(100000,1100,550,size,top,list,overlay),top,550,1);
      expect(small).toEqual(large);
      expect(small.prefetch.length).toBeLessThanOrEqual(Math.max(0,maxCachedThumbnails-small.foreground.length));
    }
    const geometry=layout(100000,2560,1600,72,10000,false);
    const window=thumbnailWindow(100000,geometry,10000,1600,1);
    expect(window.foreground.length).toBeGreaterThan(maxCachedThumbnails);
    expect(window.prefetch).toEqual([]);
  });
  it('clamps both ends and still refreshes an empty catalog',()=>{
    const window=thumbnailWindow(17,layout(17,1000,550,160,0,false),0,550);
    expect(window.foreground).toEqual(Array.from({length:17},(_,index)=>index));
    expect(window.prefetch).toEqual([]);
    const empty=thumbnailWindow(0,layout(0,1000,550,160,10000,false),10000,550);
    expect(empty).toEqual({foreground:[],prefetch:[],requiredPages:[0],pages:[0]});
  });
});

describe('bounded derivative requests', () => {
  it('pauses active thumbnail transfers for catalog pages without clearing cached images or starting queued work',async()=>{
    const pending=new Map<string,{signal:AbortSignal;finish:()=>void}>();
    const fetcher=vi.fn<typeof fetch>((input,init)=>new Promise<Response>((resolve,reject)=>{
      const signal=init?.signal;
      if(!signal)throw Error('Missing cancellation signal');
      signal.addEventListener('abort',()=>reject(new DOMException('Fetch is aborted','AbortError')),{once:true});
      pending.set(String(input),{signal,finish:()=>resolve(new Response(new Blob(['jpeg'],{type:'image/jpeg'})))});
    }));
    const pool=new ImagePool(()=>{},fetcher,key=>key,45000,2);
    try{
      pool.want(['cached','loading']);
      pending.get('cached')!.finish();
      await vi.waitFor(()=>expect(pool.get('cached')?.url).toMatch(/^blob:/));
      const cached=pool.get('cached')!.url;
      pool.setPaused(true);
      pool.setPaused(true);
      expect(pending.get('loading')!.signal.aborted).toBe(true);
      await vi.waitFor(()=>expect(pool.cancelled).toBe(1));
      pool.want(['cached','loading','next'],['adjacent']);
      pool.setConcurrency(3);
      await new Promise(resolve=>setTimeout(resolve,0));
      expect(fetcher).toHaveBeenCalledTimes(2);
      expect(pool.get('cached')?.url).toBe(cached);
      expect(pool.get('loading')).toBeUndefined();
      pool.setPaused(false);
      await vi.waitFor(()=>expect(fetcher).toHaveBeenCalledTimes(4));
      expect(fetcher.mock.calls.slice(2).map(([url])=>url)).toEqual(['loading','next']);
      expect(pending.get('loading')!.signal.aborted).toBe(false);
      pending.get('loading')!.finish();pending.get('next')!.finish();
      await vi.waitFor(()=>expect(pending.has('adjacent')).toBe(true));
      expect(pool.maxActive).toBeLessThanOrEqual(3);
    }finally{pool.dispose()}
  });
  it('defers admission before the first page and never resumes a disposed thumbnail pool',async()=>{
    const fetcher=vi.fn<typeof fetch>(async()=>new Response(new Blob(['jpeg'],{type:'image/jpeg'})));
    const pool=new ImagePool(()=>{},fetcher,key=>key);
    pool.setPaused(true);
    pool.want(['visible'],['adjacent']);
    expect(fetcher).not.toHaveBeenCalled();
    pool.dispose();
    pool.setPaused(false);
    expect(fetcher).not.toHaveBeenCalled();
  });
  it('does not turn a delayed scroll cancellation into a cached timeout when the photo returns',async()=>{
    vi.useFakeTimers();
    let rejectCancelled:(cause:unknown)=>void=()=>{};
    const fetcher=vi.fn<typeof fetch>((_input,init)=>{
      if(init?.signal?.aborted)throw Error('New request started with a cancelled signal');
      if(fetcher.mock.calls.length===1)return new Promise<Response>((_resolve,reject)=>{rejectCancelled=reject});
      return Promise.resolve(new Response(new Blob(['jpeg'],{type:'image/jpeg'})));
    });
    const pool=new ImagePool(()=>{},fetcher,key=>key,1000,1);
    try{
      pool.want(['returning']);
      pool.want([]);
      expect(fetcher.mock.calls[0]?.[1]?.signal?.aborted).toBe(true);
      pool.want(['returning']);
      await vi.advanceTimersByTimeAsync(1001);
      rejectCancelled(new DOMException('Fetch is aborted','AbortError'));
      await vi.advanceTimersByTimeAsync(0);
      expect(fetcher).toHaveBeenCalledTimes(2);
      await vi.waitFor(()=>expect(pool.get('returning')?.url).toMatch(/^blob:/));
      expect(pool.get('returning')?.error).toBe('');
    }finally{pool.dispose();vi.useRealTimers()}
  });
  it('still reports genuine thumbnail timeouts and allows an explicit retry',async()=>{
    vi.useFakeTimers();
    const fetcher=vi.fn<typeof fetch>((_input,init)=>new Promise<Response>((_resolve,reject)=>{
      init?.signal?.addEventListener('abort',()=>reject(new DOMException('Fetch is aborted','AbortError')),{once:true});
    }));
    const pool=new ImagePool(()=>{},fetcher,key=>key,1000,1);
    try{
      pool.want(['slow']);
      await vi.advanceTimersByTimeAsync(999);
      expect(pool.get('slow')).toBeUndefined();
      await vi.advanceTimersByTimeAsync(1);
      expect(pool.get('slow')?.error).toBe('Thumbnail request timed out');
      fetcher.mockResolvedValueOnce(new Response(new Blob(['jpeg'],{type:'image/jpeg'})));
      pool.retry('slow');
      await vi.advanceTimersByTimeAsync(0);
      expect(fetcher).toHaveBeenCalledTimes(2);
      await vi.waitFor(()=>expect(pool.get('slow')?.url).toMatch(/^blob:/));
    }finally{pool.dispose();vi.useRealTimers()}
  });
  it('does not hide abort errors that were not caused by the pool',async()=>{
    const fetcher=vi.fn<typeof fetch>(async()=>{throw new DOMException('Unexpected transport abort','AbortError')});
    const pool=new ImagePool(()=>{},fetcher,key=>key);
    try{
      pool.want(['visible']);
      await vi.waitFor(()=>expect(pool.get('visible')?.error).toBe('Unexpected transport abort'));
      expect(fetcher.mock.calls[0]?.[1]?.signal?.aborted).toBe(false);
    }finally{pool.dispose()}
  });
  it('uses only spare prefetch capacity and preempts it for newly visible photos',async()=>{
    const pending=new Map<string,{finish:()=>void;signal:AbortSignal}>();
    const fetcher=vi.fn<typeof fetch>((input,init)=>new Promise<Response>((resolve,reject)=>{
      const signal=init?.signal;
      if(!signal)throw Error('Missing cancellation signal');
      const key=input.toString().slice(1);
      signal.addEventListener('abort',()=>reject(new DOMException('Aborted','AbortError')),{once:true});
      pending.set(key,{signal,finish:()=>resolve(new Response(new Blob(['jpeg'],{type:'image/jpeg'})))});
    }));
    const pool=new ImagePool(()=>{},fetcher,key=>'/'+key,45000,4);
    try{
      pool.want(['v1','v2'],['next','far']);
      expect(fetcher.mock.calls.map(([url])=>url)).toEqual(['/v1','/v2']);
      pending.get('v1')!.finish();pending.get('v2')!.finish();
      await vi.waitFor(()=>expect(pending.has('next')).toBe(true));
      expect(fetcher.mock.calls[2]?.[1]?.priority).toBe('low');
      pool.want(['v3','v4','v5','v6'],['next','far']);
      expect(pending.get('next')!.signal.aborted).toBe(true);
      await vi.waitFor(()=>expect(pending.has('v6')).toBe(true));
      expect(fetcher.mock.calls.map(([url])=>url)).toEqual(['/v1','/v2','/next','/v3','/v4','/v5','/v6']);
      expect(pool.maxActive).toBeLessThanOrEqual(4);
    }finally{pool.dispose()}
  });
  it('promotes an in-flight adjacent thumbnail without canceling or fetching it twice',async()=>{
    const pending=new Map<string,{finish:()=>void;signal:AbortSignal}>();
    const fetcher=vi.fn<typeof fetch>((input,init)=>new Promise<Response>((resolve,reject)=>{
      const signal=init?.signal;
      if(!signal)throw Error('Missing cancellation signal');
      signal.addEventListener('abort',()=>reject(new DOMException('Aborted','AbortError')),{once:true});
      pending.set(input.toString(),{signal,finish:()=>resolve(new Response(new Blob(['jpeg'],{type:'image/jpeg'})))});
    }));
    const pool=new ImagePool(()=>{},fetcher,key=>key,45000,1);
    try{
      pool.want(['visible'],['adjacent','far']);
      expect([...pending.keys()]).toEqual(['visible']);
      pending.get('visible')!.finish();
      await vi.waitFor(()=>expect(pending.has('adjacent')).toBe(true));
      pool.want(['adjacent'],['far']);
      expect(pending.get('adjacent')!.signal.aborted).toBe(false);
      expect(fetcher).toHaveBeenCalledTimes(2);
      pending.get('adjacent')!.finish();
      await vi.waitFor(()=>expect(pool.get('adjacent')?.url).toMatch(/^blob:/));
      pool.want(['adjacent'],['far']);
      expect(fetcher.mock.calls.filter(([url])=>url==='adjacent')).toHaveLength(1);
      expect(pool.cancelled).toBe(0);
    }finally{pool.dispose()}
  });
  it('retries a failed speculative fetch once when it becomes visible',async()=>{
    let adjacentCalls=0;
    const fetcher=vi.fn<typeof fetch>(async input=>{
      if(input.toString()==='adjacent'&&++adjacentCalls===1)return new Response('',{status:503});
      return new Response(new Blob(['jpeg'],{type:'image/jpeg'}));
    });
    const pool=new ImagePool(()=>{},fetcher,key=>key);
    try{
      pool.want(['visible'],['adjacent']);
      await vi.waitFor(()=>expect(pool.get('adjacent')?.error).toContain('503'));
      pool.want(['visible'],['adjacent']);
      expect(adjacentCalls).toBe(1);
      pool.want(['adjacent'],['visible']);
      await vi.waitFor(()=>expect(pool.get('adjacent')?.url).toMatch(/^blob:/));
      expect(adjacentCalls).toBe(2);
    }finally{pool.dispose()}
  });
  it('keeps foreground errors explicit rather than retrying them as speculative failures',async()=>{
    const fetcher=vi.fn<typeof fetch>(async()=>new Response('',{status:503}));
    const pool=new ImagePool(()=>{},fetcher,key=>key);
    try{
      pool.want(['visible']);
      await vi.waitFor(()=>expect(pool.get('visible')?.error).toContain('503'));
      pool.want([]);pool.want(['visible']);
      expect(fetcher).toHaveBeenCalledTimes(1);
      pool.retry('visible');
      await vi.waitFor(()=>expect(fetcher).toHaveBeenCalledTimes(2));
    }finally{pool.dispose()}
  });
  it('deduplicates prefetches and shares the URL budget across scroll windows',async()=>{
    const fetcher=vi.fn<typeof fetch>(async()=>new Response(new Blob(['jpeg'],{type:'image/jpeg'})));
    const revoke=vi.spyOn(URL,'revokeObjectURL');
    const pool=new ImagePool(()=>{},fetcher,key=>key);
    try{
      for(let offset=0;offset<1000;offset+=200){
        const visible=Array.from({length:40},(_,i)=>String(offset+i));
        const adjacent=Array.from({length:300},(_,i)=>String(offset+i));
        pool.want(visible,adjacent);
        const wanted=Array.from({length:maxCachedThumbnails},(_,i)=>String(offset+i));
        await vi.waitFor(()=>expect(wanted.every(key=>pool.get(key)?.url)).toBe(true));
        expect(pool.entries.size).toBeLessThanOrEqual(maxCachedThumbnails);
        expect(new Set(fetcher.mock.calls.map(([url])=>url)).size).toBe(fetcher.mock.calls.length);
      }
      expect(pool.maxCached).toBe(maxCachedThumbnails);
      expect(revoke).toHaveBeenCalled();
    }finally{pool.dispose()}
  });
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
