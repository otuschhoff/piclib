import {afterEach,beforeEach,describe,expect,it,vi} from 'vitest';
import {VisitorLoginModel} from './visitorLogin';

const connection=(status='pending',attemptsRemaining=3,id='request-one')=>({id,name:'Alex',status,attemptsRemaining,expiresAt:String(Math.floor(Date.now()/1000)+300)});
function deferred<T>(){let resolve!:(value:T)=>void;const promise=new Promise<T>(done=>resolve=done);return {promise,resolve}}
beforeEach(()=>{vi.useFakeTimers();vi.setSystemTime(new Date('2026-11-17T12:00:00Z'))});
afterEach(()=>{vi.clearAllTimers();vi.useRealTimers()});
describe('simple visitor PIN sign-in',()=>{
  it('only requests access after explicit name submission and waits for approval',async()=>{
    const transport=vi.fn().mockResolvedValueOnce(connection()).mockResolvedValue(connection('approved'));
    const authenticated=vi.fn(),model=new VisitorLoginModel(()=>{},authenticated,transport);
    expect(transport).not.toHaveBeenCalled();
    await model.start('  Alex  ');await model.answer('0001');
    expect(transport).toHaveBeenCalledTimes(1);
    expect(transport).toHaveBeenCalledWith('visitor/start','POST',{name:'Alex'});
    await vi.advanceTimersByTimeAsync(2000);
    expect(model.connection?.status).toBe('approved');expect(authenticated).not.toHaveBeenCalled();
  });
  it('preserves leading zeroes, never guesses, and completes after a correct PIN',async()=>{
    const transport=vi.fn().mockResolvedValueOnce(connection('approved')).mockResolvedValueOnce(connection('authenticated'));
    const authenticated=vi.fn().mockResolvedValue(undefined),model=new VisitorLoginModel(()=>{},authenticated,transport);
    await model.start('Alex');await model.answer('0007');await vi.advanceTimersByTimeAsync(600000);
    expect(transport).toHaveBeenLastCalledWith('visitor/answer','POST',{id:'request-one',pin:'0007'});
    expect(authenticated).toHaveBeenCalledOnce();expect(vi.getTimerCount()).toBe(0);
  });
  it('allows three wrong answers and never automatically restarts a locked request',async()=>{
    const transport=vi.fn().mockResolvedValueOnce(connection('approved')).mockResolvedValueOnce(connection('approved',2)).mockResolvedValueOnce(connection('approved',1)).mockResolvedValueOnce(connection('locked',0));
    const authenticated=vi.fn(),model=new VisitorLoginModel(()=>{},authenticated,transport);
    await model.start('Alex');await model.answer('1111');
    expect(model.error).toContain('2 tries remaining');expect(model.retryable).toBe(false);
    await model.answer('2222');expect(model.error).toContain('1 try remaining');
    await model.answer('3333');await model.answer('4444');await vi.advanceTimersByTimeAsync(600000);
    expect(model.connection?.status).toBe('locked');expect(transport).toHaveBeenCalledTimes(4);expect(authenticated).not.toHaveBeenCalled();
  });
  it.each(['rejected','expired','cancelled','locked'])('stops polling when %s',async status=>{
    const transport=vi.fn().mockResolvedValueOnce(connection()).mockResolvedValueOnce(connection(status));
    const model=new VisitorLoginModel(()=>{},vi.fn(),transport);
    await model.start('Alex');await vi.advanceTimersByTimeAsync(600000);
    expect(transport).toHaveBeenCalledTimes(2);expect(vi.getTimerCount()).toBe(0);
  });
  it('invalidates an in-flight poll before submitting an answer',async()=>{
    const poll=deferred<unknown>();
    const transport=vi.fn().mockResolvedValueOnce(connection('approved')).mockReturnValueOnce(poll.promise).mockResolvedValueOnce(connection('approved',2));
    const model=new VisitorLoginModel(()=>{},vi.fn(),transport);
    await model.start('Alex');await vi.advanceTimersByTimeAsync(2000);await model.answer('1111');
    poll.resolve(connection('pending'));await Promise.resolve();await Promise.resolve();
    expect(model.connection?.status).toBe('approved');expect(model.connection?.attemptsRemaining).toBe(2);
  });
  it('cancels the bound server request explicitly before resetting the form',async()=>{
    const transport=vi.fn().mockResolvedValueOnce(connection()).mockResolvedValueOnce(connection('cancelled'));
    const model=new VisitorLoginModel(()=>{},vi.fn(),transport);
    await model.start('Alex');await model.cancel();await vi.advanceTimersByTimeAsync(600000);
    expect(transport).toHaveBeenLastCalledWith('visitor/cancel','POST',{id:'request-one'});
    expect(model.connection).toBeNull();expect(vi.getTimerCount()).toBe(0);
  });
  it('ignores requests completed after disposal',async()=>{
    const pending=deferred<unknown>(),transport=vi.fn().mockReturnValue(pending.promise),authenticated=vi.fn();
    const model=new VisitorLoginModel(()=>{},authenticated,transport);
    const operation=model.start('Alex');model.dispose();pending.resolve(connection('authenticated'));await operation;
    expect(model.connection).toBeNull();expect(authenticated).not.toHaveBeenCalled();
  });
  it('pauses on a network failure and retries only on explicit action',async()=>{
    const transport=vi.fn().mockResolvedValueOnce(connection()).mockRejectedValueOnce(Error('Offline')).mockResolvedValue(connection('approved'));
    const model=new VisitorLoginModel(()=>{},vi.fn(),transport);
    await model.start('Alex');await vi.advanceTimersByTimeAsync(10000);
    expect(model.error).toBe('Offline');expect(model.retryable).toBe(true);expect(transport).toHaveBeenCalledTimes(2);
    await model.retry();expect(model.connection?.status).toBe('approved');
  });
  it('does not resubmit a PIN when opening the authenticated library fails',async()=>{
    const transport=vi.fn().mockResolvedValueOnce(connection('approved')).mockResolvedValueOnce(connection('authenticated'));
    const authenticated=vi.fn().mockRejectedValueOnce(Error('Library unavailable')).mockResolvedValue(undefined),model=new VisitorLoginModel(()=>{},authenticated,transport);
    await model.start('Alex');await model.answer('0007');expect(model.error).toBe('Library unavailable');
    await model.retry();expect(authenticated).toHaveBeenCalledTimes(2);expect(transport).toHaveBeenCalledTimes(2);
  });
});
