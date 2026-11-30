import { render } from 'svelte/server';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Client } from './api';
import MyChanges from './MyChanges.svelte';

const row = {
  id: 'change-1', kind: 'label', summary: 'Applied Travel', createdAt: '2026-11-30T20:00:00Z',
  count: 2, direction: 'undo', version: '9007199254740997',
};
const cursor = '9223372036854775807';
function client(host: 'desktop' | 'browser' = 'browser', accessRole = 'editor') {
  const active = new Client({ role: host, csrf: 'fixture', smoke: false, expiresAt: '' });
  active.accessRole = accessRole;
  return active;
}
function mockResponse(body: unknown, init?: ResponseInit) {
  const fetch = vi.fn(async () => new Response(JSON.stringify(body), init));
  vi.stubGlobal('fetch', fetch);
  return fetch;
}
afterEach(() => vi.unstubAllGlobals());

describe('My changes', () => {
  it.each([['desktop', 'owner'], ['browser', 'editor']] as const)('renders labeled history controls on %s for %s', (host, accessRole) => {
    const fetch = mockResponse({ changes: [], next: '' });
    const body = render(MyChanges, { props: { client: client(host, accessRole), revision: 1, active: false, onfailure: vi.fn() } }).body;
    for (const label of ['My changes', 'Filter my changes', 'Change type', 'Photo ID', 'Album or label ID', 'Older changes', 'Latest changes', 'role="status"']) {
      expect(body).toContain(label);
    }
    expect(fetch).not.toHaveBeenCalled();
  });

  it('does not expose history or issue requests for viewers', () => {
    const fetch = mockResponse({ changes: [], next: '' });
    expect(render(MyChanges, { props: { client: client('browser', 'viewer'), revision: 1, active: true, onfailure: vi.fn() } }).body).not.toContain('My changes');
    expect(fetch).not.toHaveBeenCalled();
  });

  it('encodes all filters and preserves an exact decimal cursor and opaque versions', async () => {
    const rows = [row, { ...row, id: 'change-2', kind: 'title', direction: '', version: 'unavailable' }];
    const fetch = mockResponse({ changes: rows, next: cursor });
    const active = client();
    expect(await active.changes(cursor, { kind: 'label', photo: 'photo+1', target: 'tag&2' })).toEqual({ changes: rows, next: cursor });
    expect(fetch).toHaveBeenLastCalledWith(`/api/v1/library/changes?before=${cursor}&kind=label&photo=photo%2B1&target=tag%262`, {
      method: 'GET', credentials: 'same-origin', headers: { 'X-Piclib-CSRF': 'fixture' },
    });
    await active.changes();
    expect(fetch).toHaveBeenLastCalledWith('/api/v1/library/changes', expect.objectContaining({ method: 'GET' }));
  });

  it('starts a new history read after catalog invalidation even if an old one is in flight', async () => {
    const finishes: Array<(response: Response) => void> = [];
    const fetch = vi.fn(() => new Promise<Response>(resolve => finishes.push(resolve)));
    vi.stubGlobal('fetch', fetch);
    const active = client();
    const older = active.changes();
    active.invalidate();
    const fresh = active.changes();
    expect(fetch).toHaveBeenCalledTimes(2);
    finishes[1]?.(Response.json({ changes: [{ ...row, direction: 'redo', version: '9007199254740998' }], next: '' }));
    finishes[0]?.(Response.json({ changes: [row], next: '' }));
    expect((await fresh).changes[0]?.direction).toBe('redo');
    expect((await older).changes[0]?.direction).toBe('undo');
  });

  it.each([
    { changes: [], next: 10 },
    { changes: [], next: '1e3' },
    { changes: null, next: '' },
    { changes: [row, row], next: '' },
    { changes: [{ ...row, direction: 'delete' }], next: '' },
    { changes: [{ ...row, version: 1 }], next: '' },
    { changes: [{ ...row, version: '' }], next: '' },
    { changes: [{ ...row, createdAt: 123 }], next: '' },
    { changes: [{ ...row, count: -1 }], next: '' },
  ])('rejects a malformed page: %j', async body => {
    mockResponse(body);
    await expect(client().changes()).rejects.toThrow();
  });

  it.each(['undo', 'redo'] as const)('posts only the exact %s intent and returns partial outcomes', async direction => {
    const fetch = mockResponse({ changed: 1, skipped: 1 });
    const intent = { id: row.id, direction, version: row.version };
    expect(await client().replayChange(intent)).toEqual({ changed: 1, skipped: 1 });
    expect(fetch).toHaveBeenCalledExactlyOnceWith('/api/v1/library/changes', {
      method: 'POST', credentials: 'same-origin', headers: { 'X-Piclib-CSRF': 'fixture', 'Content-Type': 'application/json' },
      body: JSON.stringify(intent),
    });
  });

  it('preserves conflicts without retrying a write', async () => {
    const fetch = mockResponse({ error: 'Change version is stale', code: 'revision_conflict' }, { status: 409 });
    await expect(client().replayChange({ id: row.id, direction: 'undo', version: row.version }))
      .rejects.toMatchObject({ status: 409, code: 'revision_conflict' });
    expect(fetch).toHaveBeenCalledOnce();
  });

  it('rejects a malformed replay receipt rather than reporting success', async () => {
    mockResponse({ changed: 1, skipped: '0' });
    await expect(client().replayChange({ id: row.id, direction: 'undo', version: row.version })).rejects.toThrow();
  });
});
