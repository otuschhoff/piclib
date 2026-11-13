import { afterEach, describe, expect, it, vi } from 'vitest';
import { Client, request, sessionFrom, stateFrom } from './api';
import { parseLibraryInfo, parsePhotoPage } from './contracts';

afterEach(() => vi.unstubAllGlobals());

describe('typed API contract validation', () => {
  it('keeps canonical catalog counters as strings, including beyond JavaScript precision', () => {
    const revision = '9223372036854775807';
    expect(parseLibraryInfo({ id: 'library', schemaVersion: 3, timezone: 'UTC', revision }).revision).toBe(revision);
    expect(() => parseLibraryInfo({ id: 'library', schemaVersion: 3, timezone: 'UTC', revision: 1 })).toThrow();
    expect(parsePhotoPage({ photos: [{ id: '7zzzzzzzzzzzz', description: '', preferredVersion: null, revision }], revision, nextCursor: '' }).photos[0]?.id).toBe('7zzzzzzzzzzzz');
    expect(() => parsePhotoPage({ photos: [{ id: 1 }], revision, nextCursor: '' })).toThrow();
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
