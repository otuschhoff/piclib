import {afterEach,describe,expect,it,vi} from 'vitest';
import {render} from 'svelte/server';
import {Client} from './api';
import VisitorApprovals from './VisitorApprovals.svelte';

const lifecycle=vi.hoisted(()=>({mounts:[] as (()=>unknown)[]}));
vi.mock('svelte',async importOriginal=>{
  const actual=await importOriginal<typeof import('svelte')>();
  return {...actual,onMount:(callback:()=>unknown)=>lifecycle.mounts.push(callback)};
});
const cleanups:(()=>void)[]=[];
function mount(role='owner'){
  const client=new Client({role:'browser',csrf:'test',smoke:false,expiresAt:'1797163200'});client.accessRole=role;
  const requests=vi.spyOn(client.library,'visitorRequests').mockResolvedValue({requests:[]});
  const body=render(VisitorApprovals,{props:{client}}).body;
  for(const callback of lifecycle.mounts.splice(0)){const cleanup=callback();if(typeof cleanup==='function')cleanups.push(cleanup as ()=>void)}
  return {client,requests,body};
}
const settle=async()=>{await Promise.resolve();await Promise.resolve();await Promise.resolve()};
afterEach(()=>{for(const cleanup of cleanups.splice(0))cleanup();lifecycle.mounts.length=0});
describe('visitor owner approval invalidation',()=>{
  it.each(['editor','viewer',''])('does not read owner requests as %s',async role=>{
    const {client,requests,body}=mount(role);client.invalidate();await settle();
    expect(requests).not.toHaveBeenCalled();expect(body).not.toContain('data-visitor-approvals');
  });
  it('reads on mount and invalidation and unsubscribes cleanly',async()=>{
    const {client,requests}=mount();await settle();expect(requests).toHaveBeenCalledOnce();
    client.invalidate();await settle();expect(requests).toHaveBeenCalledTimes(2);
    cleanups.pop()!();client.invalidate();await settle();expect(requests).toHaveBeenCalledTimes(2);
  });
  it('coalesces invalidations during an outstanding read and fences disposal',async()=>{
    const {client,requests}=mount();await settle();
    let resolve!:(value:{requests:[]})=>void;
    requests.mockReturnValueOnce(new Promise(done=>resolve=done));
    client.invalidate();client.invalidate();client.invalidate();
    expect(requests).toHaveBeenCalledTimes(2);
    resolve({requests:[]});await settle();expect(requests).toHaveBeenCalledTimes(3);
    requests.mockReturnValueOnce(new Promise(done=>resolve=done));
    client.invalidate();client.invalidate();cleanups.pop()!();resolve({requests:[]});await settle();
    expect(requests).toHaveBeenCalledTimes(4);
  });
  it('does not turn a failed read into a timer-driven retry',async()=>{
    const {client,requests}=mount();await settle();requests.mockRejectedValueOnce(Error('offline'));
    client.invalidate();await settle();expect(requests).toHaveBeenCalledTimes(2);
    await settle();expect(requests).toHaveBeenCalledTimes(2);
    client.invalidate();await settle();expect(requests).toHaveBeenCalledTimes(3);
  });
});
