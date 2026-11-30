import {afterEach, describe, expect, it, vi} from 'vitest';
import {APIError, Client} from './api';
import {changeFailure, changeShortcut} from './changeHistory';

const client = new Client({role:'browser', csrf:'fixture', smoke:false, expiresAt:'1797163200'});
const response = (body: object, status = 200) => new Response(JSON.stringify(body), {status});

afterEach(() => vi.unstubAllGlobals());

describe('shared catalog history API', () => {
  it('reads the stack and submits the exact version and direction', async () => {
    const fetch = vi.fn()
      .mockResolvedValueOnce(response({version:'opaque', undo:'Apply labels', redo:''}))
      .mockResolvedValueOnce(response({changed:2, skipped:0}));
    vi.stubGlobal('fetch', fetch);
    const stack = await client.changeStack();
    expect(stack).toEqual({version:'opaque', undo:'Apply labels', redo:''});
    expect(await client.replayStack(stack.version, 'undo')).toEqual({changed:2, skipped:0});
    expect(fetch.mock.calls.map(([url]) => url)).toEqual(Array(2).fill('/api/v1/library/changes/stack'));
    expect(fetch.mock.calls[1]?.[1]).toMatchObject({
      method:'POST', body:JSON.stringify({version:'opaque', direction:'undo'}), headers:{'X-Piclib-CSRF':'fixture'},
    });
  });

  it('keeps server conflicts visible without replaying automatically', async () => {
    const fetch = vi.fn().mockResolvedValueOnce(response({error:'Stack version has changed'}, 409));
    vi.stubGlobal('fetch', fetch);
    await expect(client.replayStack('stale','redo')).rejects.toMatchObject({status:409});
    expect(changeFailure(new APIError('Stack version has changed',409,''))).toContain('Conflict: Stack version has changed');
    expect(fetch).toHaveBeenCalledOnce();
  });

  it('paginates photo history and can restore an empty title using the current photo revision', async () => {
    const event = {id:'14', actor:'Editor', createdAt:'2026-11-30T22:00:00Z', kind:'title',
      direction:'', summary:'Edited version title', before:'', after:'New title', canRestore:true};
    const fetch = vi.fn()
      .mockResolvedValueOnce(response({events:[event], next:'13'}))
      .mockResolvedValueOnce(response({changed:1, skipped:0}));
    vi.stubGlobal('fetch', fetch);
    expect(await client.photoHistory('12', '15')).toEqual({events:[event], next:'13'});
    expect(fetch.mock.calls[0]?.[0]).toBe('/api/v1/library/photos/12/history?before=15');
    await client.restorePhotoHistory('12', event.id, 'before', '32');
    expect(fetch.mock.calls[1]).toMatchObject(['/api/v1/library/photos/12/history', {
      method:'POST', body:JSON.stringify({id:'14',side:'before',expectedRevision:'32'}),
    }]);
  });

  it('sends grouping as a header and keeps the generated label body unchanged', async () => {
    const fetch = vi.fn().mockResolvedValueOnce(response({error:'fixture'}, 409));
    vi.stubGlobal('fetch', fetch);
    const input = {tagId:'1', expectedTagRevision:'2', action:'add', photos:[{photoId:'3', expectedRevision:'4'}]};
    const group = '00000000-0000-4000-8000-000000000001';
    await expect(client.mutateGroupedTags(input, group)).rejects.toMatchObject({status:409});
    expect(fetch.mock.calls[0]).toMatchObject(['/api/v1/tags/mutate', {
      method:'POST', body:JSON.stringify(input), headers:{'X-Piclib-Change-Group':group,'X-Piclib-CSRF':'fixture'},
    }]);
  });
});

describe('catalog keyboard shortcuts', () => {
  const key = (overrides: Partial<KeyboardEvent> = {}) => ({
    key:'z', ctrlKey:true, metaKey:false, shiftKey:false, altKey:false, defaultPrevented:false,
    isComposing:false, repeat:false, composedPath:() => [], ...overrides,
  }) as KeyboardEvent;

  it('supports Cmd/Ctrl+Z, Cmd/Ctrl+Shift+Z and Ctrl+Y', () => {
    expect(changeShortcut(key())).toBe('undo');
    expect(changeShortcut(key({key:'Z', metaKey:true, ctrlKey:false}))).toBe('undo');
    expect(changeShortcut(key({key:'Z', shiftKey:true, metaKey:true, ctrlKey:false}))).toBe('redo');
    expect(changeShortcut(key({shiftKey:true}))).toBe('redo');
    expect(changeShortcut(key({key:'y'}))).toBe('redo');
    expect(changeShortcut(key({key:'y', metaKey:true, ctrlKey:false}))).toBeUndefined();
  });

  it('ignores editor paths, interrupted input and key autorepeat', () => {
    class TestElement {
      readonly selector:string;
      constructor(selector:string){this.selector=selector}
      matches(selector:string){return selector.includes(this.selector)}
    }
    vi.stubGlobal('Element', TestElement);
    for (const selector of ['input','textarea','select','[contenteditable]','[role="textbox"]']) {
      const path = [new TestElement('span'),new TestElement(selector)] as unknown as EventTarget[];
      expect(changeShortcut(key({composedPath:() => path}))).toBeUndefined();
    }
    for (const overrides of [{defaultPrevented:true}, {isComposing:true}, {altKey:true}, {repeat:true}, {metaKey:true}]) {
      expect(changeShortcut(key(overrides))).toBeUndefined();
    }
  });
});
