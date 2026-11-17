import {afterEach,beforeEach,describe,expect,it,vi} from 'vitest';
import {Enrollment,exchangeToken} from './enrollment';
import {APIError} from './api';
import type {ConnectionEventStream} from './visitorLogin';

const challenge=(status='pending',id='request-one')=>({id,choices:['14','39','72'],expiresAt:String(Math.floor(Date.now()/1000)+120),status});
function deferred<T>(){let resolve!:(value:T)=>void;const promise=new Promise<T>(done=>resolve=done);return {promise,resolve}}
function setup(transport=vi.fn().mockResolvedValue(challenge()),authenticated=vi.fn().mockResolvedValue(undefined)){
  const streams:ReturnType<typeof stream>[]=[];
  function stream(){let receive!:(event:Event)=>void;return {addEventListener:vi.fn((_type:string,listener:(event:Event)=>void)=>receive=listener),onerror:null,close:vi.fn(),emit:(value:unknown)=>receive({data:JSON.stringify(value)} as MessageEvent)}}
  const events=vi.fn(()=>{const value=stream();streams.push(value);return value});
  return {enrollment:new Enrollment(()=>{},authenticated,transport,events),streams,transport,authenticated,events};
}
beforeEach(()=>{vi.useFakeTimers();vi.setSystemTime(new Date('2026-11-13T12:00:00Z'))});
afterEach(()=>{vi.clearAllTimers();vi.useRealTimers();vi.unstubAllGlobals()});
describe('event-driven browser enrollment',()=>{
  it('exchanges tokens only in a POST body with same-origin cookies and no storage or clipboard',async()=>{
    const fetch=vi.fn().mockResolvedValue(new Response(JSON.stringify({ok:true})));
    const storage={getItem:vi.fn(),setItem:vi.fn()},clipboard={writeText:vi.fn()};
    vi.stubGlobal('fetch',fetch);vi.stubGlobal('localStorage',storage);vi.stubGlobal('navigator',{clipboard});
    await exchangeToken('sensitive-token','Personal browser');
    expect(fetch).toHaveBeenCalledWith('/api/v1/enrollment/token',expect.objectContaining({method:'POST',credentials:'same-origin',body:JSON.stringify({token:'sensitive-token',label:'Personal browser'})}));
    expect(storage.setItem).not.toHaveBeenCalled();expect(storage.getItem).not.toHaveBeenCalled();expect(clipboard.writeText).not.toHaveBeenCalled();
  });
  it('never autoanswers or polls and completes only once on ready after explicit approval and answer',async()=>{
    const transport=vi.fn().mockResolvedValueOnce(challenge()).mockResolvedValueOnce(challenge('ready')).mockResolvedValueOnce({ok:true});
    const {enrollment,streams,events,authenticated}=setup(transport);
    await enrollment.start('unverified');await vi.advanceTimersByTimeAsync(20000);
    expect(transport).toHaveBeenCalledOnce();expect(events).toHaveBeenCalledWith('/api/v1/enrollment/events?id=request-one');
    streams[0]!.emit(challenge('approved'));await enrollment.answer('39');await vi.advanceTimersByTimeAsync(10000);
    expect(transport.mock.calls.filter(call=>call[0]==='enrollment/answer')).toEqual([['enrollment/answer','POST',{id:'request-one',number:'39'}]]);
    expect(transport.mock.calls.filter(call=>call[0]==='enrollment/complete')).toHaveLength(1);
    expect(authenticated).toHaveBeenCalledOnce();expect(vi.getTimerCount()).toBe(0);
  });
  it('permits a single answer before approval, then listens for readiness',async()=>{
    const transport=vi.fn().mockResolvedValueOnce(challenge()).mockResolvedValueOnce(challenge()).mockResolvedValue({ok:true});
    const {enrollment,streams,authenticated}=setup(transport);
    await enrollment.start('Browser');await enrollment.answer('72');await enrollment.answer('14');
    expect(enrollment.answered).toBe(true);streams[1]!.emit(challenge('ready'));await vi.advanceTimersByTimeAsync(0);
    expect(authenticated).toHaveBeenCalledOnce();expect(transport.mock.calls.filter(call=>call[0]==='enrollment/answer')).toHaveLength(1);
  });
  it('consumes wrong answers and never retries or guesses',async()=>{
    const {enrollment,transport}=setup(vi.fn().mockResolvedValueOnce(challenge()).mockRejectedValueOnce(new APIError('wrong',401,'browser')));
    await enrollment.start('Browser');await enrollment.answer('14');await enrollment.answer('39');await vi.advanceTimersByTimeAsync(125000);
    expect(transport).toHaveBeenCalledTimes(2);expect(enrollment.error).toContain('consumed');
  });
  for(const status of ['rejected','expired','wrong','consumed'])it(`closes its stream on ${status}`,async()=>{
    const {enrollment,streams,transport,authenticated}=setup();await enrollment.start('Browser');streams[0]!.emit(challenge(status));await vi.advanceTimersByTimeAsync(125000);
    expect(enrollment.connection?.status).toBe(status);expect(streams[0]!.close).toHaveBeenCalledOnce();
    expect(transport).toHaveBeenCalledOnce();expect(authenticated).not.toHaveBeenCalled();expect(vi.getTimerCount()).toBe(0);
  });
  it('ignores stale requests after restart and stop',async()=>{
    const first=deferred<unknown>(),second=deferred<unknown>(),transport=vi.fn().mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise);
    const {enrollment,authenticated}=setup(transport);const old=enrollment.start('Old'),current=enrollment.start('Current');
    first.resolve(challenge('ready','old'));await old;expect(enrollment.connection).toBeNull();
    enrollment.stop();second.resolve(challenge('ready','new'));await current;await vi.advanceTimersByTimeAsync(125000);
    expect(transport).toHaveBeenCalledTimes(2);expect(authenticated).not.toHaveBeenCalled();expect(enrollment.connection).toBeNull();
  });
  it('does not let an old stream overwrite an explicit answer',async()=>{
    const transport=vi.fn().mockResolvedValueOnce(challenge()).mockResolvedValueOnce(challenge('ready')).mockResolvedValue({ok:true});
    const {enrollment,streams,authenticated}=setup(transport);await enrollment.start('Browser');await enrollment.answer('39');
    streams[0]!.emit(challenge());await vi.advanceTimersByTimeAsync(0);
    expect(authenticated).toHaveBeenCalledOnce();expect(vi.getTimerCount()).toBe(0);
  });
  it('expires locally at 120 seconds while disconnected and never accepts a late ready',async()=>{
    const {enrollment,streams,authenticated,transport}=setup();await enrollment.start('Browser');
    (streams[0] as ConnectionEventStream).onerror?.(new Event('error'));
    await vi.advanceTimersByTimeAsync(121000);streams[0]!.emit(challenge('ready'));await Promise.resolve();
    expect(enrollment.connection?.status).toBe('expired');expect(authenticated).not.toHaveBeenCalled();expect(transport).toHaveBeenCalledOnce();
  });
  it('shows token/password alternatives when no GUI is available',async()=>{
    const {enrollment}=setup(vi.fn().mockRejectedValueOnce(new APIError('unavailable',503,'browser')));
    await enrollment.start('Browser');expect(enrollment.error).toContain('token or your username and password');
  });
  it('closes on stream failure and reconnects only on explicit retry',async()=>{
    const {enrollment,streams,events,transport}=setup();await enrollment.start('Browser');
    (streams[0] as ConnectionEventStream).onerror?.(new Event('error'));
    await vi.advanceTimersByTimeAsync(10000);expect(events).toHaveBeenCalledOnce();expect(enrollment.error).toContain('disconnected');
    enrollment.retry();expect(events).toHaveBeenCalledTimes(2);
    streams[0]!.emit(challenge('wrong'));expect(enrollment.connection?.status).toBe('pending');
    streams[1]!.emit(challenge('approved'));expect(enrollment.connection?.status).toBe('approved');expect(transport).toHaveBeenCalledOnce();
  });
  it('surfaces app reload failures after a completed connection without silently retrying',async()=>{
    const {enrollment,authenticated,transport}=setup(vi.fn().mockResolvedValueOnce(challenge('ready')).mockResolvedValueOnce({ok:true}),vi.fn().mockRejectedValue(new Error('capabilities unavailable')));
    await enrollment.start('Browser');await vi.advanceTimersByTimeAsync(5000);
    expect(authenticated).toHaveBeenCalledOnce();expect(enrollment.error).toContain('failed');expect(transport).toHaveBeenCalledTimes(2);
  });
});
