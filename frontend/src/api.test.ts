import { afterEach, describe, expect, it, vi } from 'vitest';
import { Client, request, sessionFrom, stateFrom, catalogEventRevision, jobEventRevision } from './api';
import { parseLibraryInfo, parsePhotoPage } from './contracts';

afterEach(() => vi.unstubAllGlobals());

describe('typed API contract validation', () => {
  const session={role:'browser' as const,csrf:'fixture',smoke:false,expiresAt:'1797163200'};
  it('deduplicates only overlapping reads within a client, not future reads',async()=>{
    let finish:((response:Response)=>void)|undefined;
    const fetch=vi.fn().mockImplementation(()=>new Promise<Response>(resolve=>{finish=resolve}));
    vi.stubGlobal('fetch',fetch);
    const client=new Client(session);
    const first=client.library.roots(),second=client.library.roots();
    expect(fetch).toHaveBeenCalledTimes(1);
    finish?.(new Response(JSON.stringify({roots:[]})));
    expect(await first).toEqual({roots:[]});
    expect(await second).toEqual({roots:[]});
    fetch.mockResolvedValue(new Response(JSON.stringify({roots:[]})));
    await client.library.roots();
    expect(fetch).toHaveBeenCalledTimes(2);
  });
  it('fences old reads on invalidation and isolates clients',async()=>{
    const finishes:((response:Response)=>void)[]=[];
    const fetch=vi.fn().mockImplementation(()=>new Promise<Response>(resolve=>{finishes.push(resolve)}));
    vi.stubGlobal('fetch',fetch);
    const client=new Client(session),other=new Client(session);
    const stale=client.library.roots();
    const invalidated=vi.fn(),unsubscribe=client.subscribeInvalidation(invalidated);
    client.invalidate();
    expect(invalidated).toHaveBeenCalledOnce();
    const fresh=client.library.roots(),isolated=other.library.roots();
    expect(fetch).toHaveBeenCalledTimes(3);
    finishes[0]?.(new Response(JSON.stringify({roots:[]})));
    await stale;
    const overlapping=client.library.roots();
    expect(fetch).toHaveBeenCalledTimes(3);
    finishes[1]?.(new Response(JSON.stringify({roots:[]})));
    finishes[2]?.(new Response(JSON.stringify({roots:[]})));
    await Promise.all([fresh,isolated,overlapping]);
    unsubscribe();client.invalidate();
    expect(invalidated).toHaveBeenCalledOnce();
  });
  it('never coalesces writes and releases failed read admission',async()=>{
    const state={revision:1,checks:0,closeRequested:false,browser:{running:false,url:'',listen:'',connections:0,error:'',accessFile:''}};
    const fetch=vi.fn().mockImplementation(async()=>new Response(JSON.stringify(state)));
    vi.stubGlobal('fetch',fetch);
    const client=new Client(session);
    await Promise.all([client.command('probe'),client.command('probe')]);
    expect(fetch).toHaveBeenCalledTimes(2);
    fetch.mockRejectedValueOnce(new Error('offline'));
    await expect(client.library.roots()).rejects.toThrow('offline');
    fetch.mockResolvedValueOnce(new Response(JSON.stringify({roots:[]})));
    await expect(client.library.roots()).resolves.toEqual({roots:[]});
    expect(fetch).toHaveBeenCalledTimes(4);
  });
  it('distinguishes catalog invalidations from runtime state and job progress',()=>{
    expect(catalogEventRevision({revision:8,catalogRevision:3,jobRevision:9})).toBe(3);
    expect(catalogEventRevision({revision:8})).toBe(8);
    expect(()=>catalogEventRevision({revision:8,catalogRevision:'3'})).toThrow();
    expect(jobEventRevision({revision:8,catalogRevision:3,jobRevision:9})).toBe(9);
    expect(jobEventRevision({revision:8,catalogRevision:3})).toBe(3);
    expect(()=>jobEventRevision({revision:8,catalogRevision:3,jobRevision:'9'})).toThrow();
  });
  it('routes job-only invalidations separately without clearing unrelated catalog reads',async()=>{
    const finishes:((response:Response)=>void)[]=[];
    const fetch=vi.fn().mockImplementation(()=>new Promise<Response>(resolve=>{finishes.push(resolve)}));
    vi.stubGlobal('fetch',fetch);
    const client=new Client(session);
    const catListener=vi.fn(),jobListener=vi.fn();
    client.subscribeInvalidation(catListener);
    const unsubJob=client.subscribeJobInvalidation(jobListener);
    const pendingJobs=client.library.jobs();
    const pendingTags=client.library.tags();
    client.invalidateJobs();
    expect(catListener).not.toHaveBeenCalled();
    expect(jobListener).toHaveBeenCalledOnce();
    const freshJobs=client.library.jobs();
    const sameTags=client.library.tags();
    expect(fetch).toHaveBeenCalledTimes(3);
    finishes[0]?.(new Response(JSON.stringify({jobs:[],nextBefore:''})));
    finishes[1]?.(new Response(JSON.stringify({tags:[],revision:'1',nextCursor:''})));
    finishes[2]?.(new Response(JSON.stringify({jobs:[],nextBefore:''})));
    await Promise.all([pendingJobs,pendingTags,freshJobs,sameTags]);
    unsubJob();client.invalidateJobs();
    expect(jobListener).toHaveBeenCalledOnce();
  });
  it('keeps canonical catalog counters as strings, including beyond JavaScript precision', () => {
    const revision = '9223372036854775807';
    expect(parseLibraryInfo({ id: 'library', schemaVersion: 3, timezone: 'UTC', revision, privacyRevision:revision }).privacyRevision).toBe(revision);
    expect(() => parseLibraryInfo({ id: 'library', schemaVersion: 3, timezone: 'UTC', revision: 1 })).toThrow();
    expect(parsePhotoPage({ photos: [{ id: '7zzzzzzzzzzzz', description: '', preferredVersion: null, revision, private:true }], revision, nextCursor: '' }).photos[0]?.private).toBe(true);
    expect(() => parsePhotoPage({ photos: [{ id: 1 }], revision, nextCursor: '' })).toThrow();
  });
  it('sends exact optimistic revisions and privacy through the authenticated generated transport',async()=>{
    const photos=[{id:'1',revision:'4'},{id:'6',revision:'9'}];
    const result={revision:'20',photos:photos.map(photo=>({...photo,description:'',preferredVersion:null,private:true}))};
    const fetch=vi.fn().mockResolvedValue(new Response(JSON.stringify(result)));
    vi.stubGlobal('fetch',fetch);
    const client=new Client({role:'browser',csrf:'privacy-csrf',smoke:false,expiresAt:'1797163200'});
    expect(await client.library.setPhotoPrivacy(photos,true)).toEqual(result);
    expect(fetch).toHaveBeenCalledWith('/api/v1/library/photos/privacy',expect.objectContaining({method:'POST',body:JSON.stringify({photos,private:true}),headers:expect.objectContaining({'X-Piclib-CSRF':'privacy-csrf'})}));
  });
  it('uses the generated command transport with CSRF and structured conflict errors', async () => {
    const fetch = vi.fn().mockResolvedValue(new Response(
      JSON.stringify({ error: 'Refresh before retrying', code: 'revision_conflict', requestId: 'request' }),
      { status: 409, headers: { 'X-Piclib-Host': 'browser', 'Content-Type': 'application/json' } },
    ));
    vi.stubGlobal('fetch', fetch);
    const client = new Client({ role: 'browser', csrf: 'csrf-fixture', smoke: false, expiresAt: '1797163200' });
    await expect(client.library.timezone({ expectedRevision: '1', zone: 'UTC' })).rejects.toMatchObject({ status: 409, code: 'revision_conflict', requestID: 'request' });
    expect(fetch).toHaveBeenCalledWith('/api/v1/library/timezone', expect.objectContaining({ method: 'POST', credentials: 'same-origin', headers: expect.objectContaining({ 'X-Piclib-CSRF': 'csrf-fixture' }) }));
  });
  it('rejects invalid roles, malformed state, and imprecise counters', () => {
    expect(() => sessionFrom(null)).toThrow();
    expect(() => sessionFrom({ role: 'admin', csrf: 'x', smoke: false })).toThrow();
    expect(() => stateFrom({ revision: 1.5 })).toThrow();
    expect(() => stateFrom({ revision: Number.MAX_SAFE_INTEGER + 1 })).toThrow();
    expect(() => stateFrom({ revision: 1, checks: 0, closeRequested: false, browser: {} })).toThrow();
  });
  it('decodes an authenticated desktop session', () => {
    expect(sessionFrom({ role: 'desktop', csrf: 'token', smoke: false, expiresAt: '1794600000' })).toEqual({
      role: 'desktop', csrf: 'token', smoke: false, expiresAt: '1794600000',
    });
  });
  it('retains the exact server-issued browser expiry and requires a string for every host',()=>{
    const expiresAt='1797163200';
    expect(sessionFrom({role:'browser',csrf:'token',smoke:false,expiresAt})).toEqual({role:'browser',csrf:'token',smoke:false,expiresAt});
    for(const role of ['desktop','browser']){
      expect(()=>sessionFrom({role,csrf:'token',smoke:false})).toThrow();
      expect(()=>sessionFrom({role,csrf:'token',smoke:false,expiresAt:1797163200})).toThrow();
    }
  });
  it('retains explicit partial progress on interrupted similarity analysis',async()=>{
    const progress={recipe:'fixture',attempted:1,stored:1,failures:[],nextCursor:'2',more:true};
    vi.stubGlobal('fetch',vi.fn().mockResolvedValue(new Response(JSON.stringify({error:'deadline exceeded',code:'analysis_interrupted',requestId:'request',progress}),{status:408})));
    const client=new Client({role:'browser',csrf:'fixture',smoke:false,expiresAt:'1797163200'});
    await expect(client.library.analyzeSimilarity({after:'',limit:8})).rejects.toMatchObject({status:408,code:'analysis_interrupted',progress});
  });
  it('distinguishes expired desktop sessions from browser pairing', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(
      JSON.stringify({ error: 'quit and reopen Piclib' }),
      { status: 401, headers: { 'X-Piclib-Host': 'desktop', 'Content-Type': 'application/json' } },
    )));
    await expect(request('session')).rejects.toMatchObject({
      status: 401, host: 'desktop', message: 'quit and reopen Piclib',
    });
  });
});
