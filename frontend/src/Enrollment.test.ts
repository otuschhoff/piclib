import {afterEach,beforeEach,describe,expect,it,vi} from 'vitest';
import {Enrollment,exchangeToken} from './enrollment';
import {APIError} from './api';

const challenge=(status='pending',id='request-one')=>({id,choices:['14','39','72'],expiresAt:String(Math.floor(Date.now()/1000)+120),status});
function deferred<T>(){let resolve!:(value:T)=>void;const promise=new Promise<T>(done=>resolve=done);return {promise,resolve}}
beforeEach(()=>{vi.useFakeTimers();vi.setSystemTime(new Date('2026-11-13T12:00:00Z'))});
afterEach(()=>{vi.clearAllTimers();vi.useRealTimers();vi.unstubAllGlobals()});
describe('browser enrollment',()=>{
  it('exchanges tokens only in a POST body with same-origin cookies and no storage or clipboard',async()=>{
    const fetch=vi.fn().mockResolvedValue(new Response(JSON.stringify({ok:true})));
    const storage={getItem:vi.fn(),setItem:vi.fn()},clipboard={writeText:vi.fn()};
    vi.stubGlobal('fetch',fetch);vi.stubGlobal('localStorage',storage);vi.stubGlobal('navigator',{clipboard});
    await exchangeToken('sensitive-token','Personal browser');
    expect(fetch).toHaveBeenCalledWith('/api/v1/enrollment/token',expect.objectContaining({method:'POST',credentials:'same-origin',body:JSON.stringify({token:'sensitive-token',label:'Personal browser'})}));
    expect(storage.setItem).not.toHaveBeenCalled();expect(storage.getItem).not.toHaveBeenCalled();expect(clipboard.writeText).not.toHaveBeenCalled();
  });
  it('never autoanswers and completes once only when ready after explicit approval and answer',async()=>{
    const transport=vi.fn().mockResolvedValueOnce(challenge()).mockResolvedValueOnce(challenge('approved')).mockResolvedValueOnce(challenge('ready')).mockResolvedValueOnce({ok:true});
    const authenticated=vi.fn().mockResolvedValue(undefined);
    const enrollment=new Enrollment(()=>{},authenticated,transport);
    await enrollment.start('unverified');
    await vi.advanceTimersByTimeAsync(2000);
    expect(transport.mock.calls.map(call=>call[0])).toEqual(['enrollment/start','enrollment/status']);
    await enrollment.answer('39');await vi.advanceTimersByTimeAsync(10000);
    expect(transport.mock.calls.filter(call=>call[0]==='enrollment/answer')).toEqual([['enrollment/answer','POST',{id:'request-one',number:'39'}]]);
    expect(transport.mock.calls.filter(call=>call[0]==='enrollment/complete')).toHaveLength(1);
    expect(authenticated).toHaveBeenCalledOnce();expect(vi.getTimerCount()).toBe(0);
  });
  it('permits a single answer before approval, then polls for readiness',async()=>{
    const transport=vi.fn().mockResolvedValueOnce(challenge()).mockResolvedValueOnce(challenge()).mockResolvedValueOnce(challenge('ready')).mockResolvedValue({ok:true});
    const authenticated=vi.fn().mockResolvedValue(undefined),enrollment=new Enrollment(()=>{},authenticated,transport);
    await enrollment.start('Browser');await enrollment.answer('72');await enrollment.answer('14');
    expect(enrollment.answered).toBe(true);
    await vi.advanceTimersByTimeAsync(2000);
    expect(authenticated).toHaveBeenCalledOnce();
    expect(transport.mock.calls.filter(call=>call[0]==='enrollment/answer')).toHaveLength(1);
  });
  it('consumes wrong answers and never retries or guesses',async()=>{
    const transport=vi.fn().mockResolvedValueOnce(challenge()).mockRejectedValueOnce(new APIError('wrong',401,'browser'));
    const enrollment=new Enrollment(()=>{},vi.fn(),transport);
    await enrollment.start('Browser');await enrollment.answer('14');await enrollment.answer('39');await vi.advanceTimersByTimeAsync(125000);
    expect(transport).toHaveBeenCalledTimes(2);expect(enrollment.error).toContain('consumed');
  });
  for(const status of ['rejected','expired','wrong'])it(`stops polling on ${status}`,async()=>{
    const transport=vi.fn().mockResolvedValueOnce(challenge()).mockResolvedValueOnce(challenge(status));
    const authenticated=vi.fn(),enrollment=new Enrollment(()=>{},authenticated,transport);
    await enrollment.start('Browser');await vi.advanceTimersByTimeAsync(125000);
    expect(transport).toHaveBeenCalledTimes(2);expect(authenticated).not.toHaveBeenCalled();expect(vi.getTimerCount()).toBe(0);
  });
  it('ignores stale requests after restart, unmount and stop',async()=>{
    const first=deferred<unknown>(),second=deferred<unknown>();
    const transport=vi.fn().mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise);
    const authenticated=vi.fn(),enrollment=new Enrollment(()=>{},authenticated,transport);
    const old=enrollment.start('Old'),current=enrollment.start('Current');
    first.resolve(challenge('ready','old'));await old;
    expect(enrollment.connection).toBeNull();
    enrollment.stop();second.resolve(challenge('ready','new'));await current;await vi.advanceTimersByTimeAsync(125000);
    expect(transport).toHaveBeenCalledTimes(2);expect(authenticated).not.toHaveBeenCalled();expect(enrollment.connection).toBeNull();
  });
  it('does not let an old poll overwrite an explicit answer',async()=>{
    const pending=deferred<unknown>();
    const transport=vi.fn().mockResolvedValueOnce(challenge()).mockReturnValueOnce(pending.promise).mockResolvedValueOnce(challenge('ready')).mockResolvedValueOnce({ok:true});
    const authenticated=vi.fn().mockResolvedValue(undefined),enrollment=new Enrollment(()=>{},authenticated,transport);
    await enrollment.start('Browser');await vi.advanceTimersByTimeAsync(2000);await enrollment.answer('39');
    pending.resolve(challenge());await vi.advanceTimersByTimeAsync(10000);
    expect(authenticated).toHaveBeenCalledOnce();expect(vi.getTimerCount()).toBe(0);
  });
  it('expires locally at 120 seconds even while a poll is hung; late ready never revives it',async()=>{
    const pending=deferred<unknown>(),transport=vi.fn().mockResolvedValueOnce(challenge()).mockReturnValueOnce(pending.promise);
    const authenticated=vi.fn(),enrollment=new Enrollment(()=>{},authenticated,transport);
    await enrollment.start('Browser');await vi.advanceTimersByTimeAsync(121000);pending.resolve(challenge('ready'));await Promise.resolve();
    expect(enrollment.connection?.status).toBe('expired');expect(authenticated).not.toHaveBeenCalled();expect(transport).toHaveBeenCalledTimes(2);
  });
  it('shows a clear token/password alternative when no GUI is available and stops after poll errors',async()=>{
    const transport=vi.fn().mockRejectedValueOnce(new APIError('unavailable',503,'browser'));
    const enrollment=new Enrollment(()=>{},vi.fn(),transport);
    await enrollment.start('Browser');expect(enrollment.error).toContain('token or your username and password');
    transport.mockResolvedValueOnce(challenge()).mockRejectedValueOnce(new Error('offline'));
    await enrollment.start('Browser');await vi.advanceTimersByTimeAsync(125000);
    expect(enrollment.error).toContain('failed');expect(transport).toHaveBeenCalledTimes(3);
  });
  it('surfaces app reload failures after a completed connection without silently retrying',async()=>{
    const transport=vi.fn().mockResolvedValueOnce(challenge('ready')).mockResolvedValueOnce({ok:true});
    const authenticated=vi.fn().mockRejectedValue(new Error('capabilities unavailable')),enrollment=new Enrollment(()=>{},authenticated,transport);
    await enrollment.start('Browser');await vi.advanceTimersByTimeAsync(5000);
    expect(authenticated).toHaveBeenCalledOnce();expect(enrollment.error).toContain('failed');expect(transport).toHaveBeenCalledTimes(2);
  });
});
