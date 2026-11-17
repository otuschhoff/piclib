import {afterEach,beforeEach,describe,expect,it,vi} from 'vitest';
import {VisitorLoginModel,type ConnectionEventStream} from './visitorLogin';

const connection=(status='pending',attemptsRemaining=3,id='request-one')=>({id,name:'Alex',status,attemptsRemaining,expiresAt:String(Math.floor(Date.now()/1000)+300)});
function deferred<T>(){let resolve!:(value:T)=>void;const promise=new Promise<T>(done=>resolve=done);return {promise,resolve}}
function setup(transport=vi.fn().mockResolvedValue(connection()),authenticated=vi.fn().mockResolvedValue(undefined)){
  const streams:ReturnType<typeof stream>[]=[];
  function stream(){let receive!:(event:Event)=>void;return {addEventListener:vi.fn((_type:string,listener:(event:Event)=>void)=>receive=listener),onerror:null,close:vi.fn(),emit:(value:unknown)=>receive({data:JSON.stringify(value)} as MessageEvent)}}
  const events=vi.fn(()=>{const value=stream();streams.push(value);return value});
  const model=new VisitorLoginModel(()=>{},authenticated,transport,events);
  return {model,events,streams,transport,authenticated};
}
beforeEach(()=>{vi.useFakeTimers();vi.setSystemTime(new Date('2026-11-17T12:00:00Z'))});
afterEach(()=>{vi.clearAllTimers();vi.useRealTimers()});
describe('event-driven visitor PIN sign-in',()=>{
  it('only requests access after explicit name submission and listens without polling',async()=>{
    const {model,transport,events,streams,authenticated}=setup();
    expect(transport).not.toHaveBeenCalled();await model.start('  Alex  ');await model.answer('0001');
    expect(transport).toHaveBeenCalledWith('visitor/start','POST',{name:'Alex'});
    expect(events).toHaveBeenCalledWith('/api/v1/visitor/events?id=request-one');
    await vi.advanceTimersByTimeAsync(20000);expect(transport).toHaveBeenCalledTimes(1);
    streams[0]!.emit(connection('approved'));expect(model.connection?.status).toBe('approved');expect(authenticated).not.toHaveBeenCalled();
  });
  it('preserves leading zeroes, never guesses, and completes after the POST sets its cookie',async()=>{
    const answer=deferred<unknown>(),transport=vi.fn().mockResolvedValueOnce(connection('approved')).mockReturnValueOnce(answer.promise);
    const {model,streams,authenticated}=setup(transport);
    await model.start('Alex');const pending=model.answer('0007');
    expect(streams[0]!.close).toHaveBeenCalledOnce();
    streams[0]!.emit(connection('authenticated'));expect(authenticated).not.toHaveBeenCalled();
    answer.resolve(connection('authenticated'));await pending;await vi.advanceTimersByTimeAsync(600000);
    expect(transport).toHaveBeenLastCalledWith('visitor/answer','POST',{id:'request-one',pin:'0007'});
    expect(authenticated).toHaveBeenCalledOnce();expect(vi.getTimerCount()).toBe(0);
  });
  it('allows three wrong answers and never automatically restarts a locked request',async()=>{
    const transport=vi.fn().mockResolvedValueOnce(connection('approved')).mockResolvedValueOnce(connection('approved',2)).mockResolvedValueOnce(connection('approved',1)).mockResolvedValueOnce(connection('locked',0));
    const {model,authenticated}=setup(transport);
    await model.start('Alex');await model.answer('1111');
    expect(model.error).toContain('2 tries remaining');expect(model.retryable).toBe(false);
    await model.answer('2222');expect(model.error).toContain('1 try remaining');
    await model.answer('3333');await model.answer('4444');await vi.advanceTimersByTimeAsync(600000);
    expect(model.connection?.status).toBe('locked');expect(transport).toHaveBeenCalledTimes(4);expect(authenticated).not.toHaveBeenCalled();
  });
  it.each(['rejected','expired','cancelled','locked'])('closes the stream on %s',async status=>{
    const {model,streams,transport}=setup();await model.start('Alex');streams[0]!.emit(connection(status));
    await vi.advanceTimersByTimeAsync(600000);
    expect(model.connection?.status).toBe(status);expect(streams[0]!.close).toHaveBeenCalledOnce();
    expect(transport).toHaveBeenCalledOnce();expect(vi.getTimerCount()).toBe(0);
  });
  it('ignores a closed stream and stale pending POST after disposal',async()=>{
    const {model,streams,authenticated}=setup();await model.start('Alex');model.dispose();
    streams[0]!.emit(connection('authenticated'));expect(model.connection).toBeNull();expect(authenticated).not.toHaveBeenCalled();
    const pending=deferred<unknown>(),other=setup(vi.fn().mockReturnValue(pending.promise));
    const operation=other.model.start('Alex');other.model.dispose();pending.resolve(connection('authenticated'));await operation;
    expect(other.model.connection).toBeNull();expect(other.authenticated).not.toHaveBeenCalled();
  });
  it('cancels the bound server request explicitly before resetting the form',async()=>{
    const {model,transport}=setup(vi.fn().mockResolvedValueOnce(connection()).mockResolvedValueOnce(connection('cancelled')));
    await model.start('Alex');await model.cancel();await vi.advanceTimersByTimeAsync(600000);
    expect(transport).toHaveBeenLastCalledWith('visitor/cancel','POST',{id:'request-one'});
    expect(model.connection).toBeNull();expect(vi.getTimerCount()).toBe(0);
  });
  it('closes on stream errors and reconnects only on explicit retry with stale-event fencing',async()=>{
    const {model,streams,events,transport}=setup();await model.start('Alex');
    (streams[0] as ConnectionEventStream).onerror?.(new Event('error'));
    await vi.advanceTimersByTimeAsync(10000);expect(model.error).toContain('disconnected');expect(model.retryable).toBe(true);
    expect(events).toHaveBeenCalledOnce();await model.retry();expect(events).toHaveBeenCalledTimes(2);
    streams[0]!.emit(connection('rejected'));expect(model.connection?.status).toBe('pending');
    streams[1]!.emit(connection('approved'));expect(model.connection?.status).toBe('approved');expect(transport).toHaveBeenCalledOnce();
  });
  it('expires locally while disconnected and cannot be revived by old events',async()=>{
    const {model,streams,authenticated}=setup();await model.start('Alex');
    (streams[0] as ConnectionEventStream).onerror?.(new Event('error'));
    await vi.advanceTimersByTimeAsync(300000);streams[0]!.emit(connection('authenticated'));
    expect(model.connection?.status).toBe('expired');expect(model.retryable).toBe(false);expect(authenticated).not.toHaveBeenCalled();expect(vi.getTimerCount()).toBe(0);
  });
  it('does not resubmit a PIN when opening the authenticated library fails',async()=>{
    const authenticated=vi.fn().mockRejectedValueOnce(Error('Library unavailable')).mockResolvedValue(undefined);
    const {model,transport}=setup(vi.fn().mockResolvedValueOnce(connection('approved')).mockResolvedValueOnce(connection('authenticated')),authenticated);
    await model.start('Alex');await model.answer('0007');expect(model.error).toBe('Library unavailable');
    await model.retry();expect(authenticated).toHaveBeenCalledTimes(2);expect(transport).toHaveBeenCalledTimes(2);
  });
});
