import {afterEach,beforeEach,describe,expect,it,vi} from 'vitest';
import {render} from 'svelte/server';
import {Client} from './api';
import DesktopConnections from './DesktopConnections.svelte';
import ConnectionDecision from './ConnectionDecision.svelte';
import {parseDesktopConnectionDTO} from './contracts';
import {connectionDecision} from './access';
const lifecycle=vi.hoisted(()=>({mounts:[] as (()=>unknown)[]}));
vi.mock('svelte',async importOriginal=>{
  const actual=await importOriginal<typeof import('svelte')>();
  return {...actual,onMount:(callback:()=>unknown)=>lifecycle.mounts.push(callback)};
});
const cleanups:(()=>void)[]=[];
function mount(role:string,host:'browser'|'desktop'){
  const client=new Client({role:host,csrf:'test',smoke:false,expiresAt:host==='browser'?'1797163200':'1794600000'});client.accessRole=role;
  const pending=vi.spyOn(client.library,'desktopConnections').mockResolvedValue({requests:[]});
  const users=vi.spyOn(client.library,'users').mockResolvedValue({users:[]});
  const onfailure=vi.fn();
  const body=render(DesktopConnections,{props:{client,onfailure}}).body;
  for(const callback of lifecycle.mounts.splice(0)){const cleanup=callback();if(typeof cleanup==='function')cleanups.push(cleanup as ()=>void)}
  return {client,pending,users,onfailure,body};
}
beforeEach(()=>vi.useFakeTimers());
afterEach(()=>{for(const cleanup of cleanups.splice(0))cleanup();lifecycle.mounts.length=0;vi.clearAllTimers();vi.useRealTimers()});
describe('trusted native connection invalidation',()=>{
  it('requires native request status in generated DTOs',()=>{
    const request={id:'request',label:'Unverified label',origin:'https://photos.example.test',correctNumber:'39',expiresAt:'1797163200',answered:true};
    for(const status of ['pending','approved','ready'])expect(parseDesktopConnectionDTO({...request,status}).status).toBe(status);
    expect(()=>parseDesktopConnectionDTO(request)).toThrow();
  });
  for(const status of ['pending','approved','ready'])it(`renders explicit ${status} controls without allowing duplicate approval`,()=>{
    const body=render(ConnectionDecision,{props:{status,busy:false,hasSelection:true,onapprove:()=>{},oncancel:()=>{}}}).body;
    const approve=body.match(/<button[^>]*>Approve connection<\/button>/)?.[0];
    expect(approve).toBeDefined();
    expect(approve?.includes('disabled')).toBe(status!=='pending');
    expect(body).toContain(`Request status: ${status}`);
    expect(body).toContain(status==='pending'?'Reject connection':'Cancel pending approval');
    expect(body).toMatch(status==='pending'?/<button[^>]*>Reject connection<\/button>/:/<button[^>]*>Cancel pending approval<\/button>/);
    const cancel=body.match(/<button[^>]*>(?:Reject connection|Cancel pending approval)<\/button>/)?.[0];
    expect(cancel).not.toContain('disabled');
    if(status!=='pending')expect(body).toContain('You can still cancel');
  });
  it('requires an explicit selection to approve but not to reject or cancel',()=>{
    for(const status of ['pending','approved','ready']){
      const body=render(ConnectionDecision,{props:{status,busy:false,hasSelection:false,onapprove:()=>{},oncancel:()=>{}}}).body;
      expect(body).toMatch(/<button[^>]*disabled[^>]*>Approve connection<\/button>/);
      expect(body.match(/<button[^>]*>(?:Reject connection|Cancel pending approval)<\/button>/)?.[0]).not.toContain('disabled');
    }
    const busy=render(ConnectionDecision,{props:{status:'approved',busy:true,hasSelection:true,onapprove:()=>{},oncancel:()=>{}}}).body;
    expect(busy.match(/<button[^>]*disabled/g)).toHaveLength(2);
  });
  it('builds cancellation for every unconsumed status, rejects duplicate approval and never elevates roles',()=>{
    const client=new Client({role:'desktop',csrf:'test',smoke:false,expiresAt:String(Math.floor(Date.now()/1000)+28800)});
    const request={id:'request',label:'Unverified label',origin:'https://photos.example.test',correctNumber:'39',expiresAt:String(Math.floor(Date.now()/1000)+120),answered:true};
    const principal={id:'viewer',username:'alice',role:'viewer',disabled:false,revision:'1'};
    const selected={principalId:'viewer',role:'viewer'};
    for(const status of ['pending','approved','ready']){
      const item={...request,status};
      expect(connectionDecision(client,item,false,undefined,[])).toEqual({id:'request',approve:false,principalId:'',role:''});
      expect(connectionDecision(client,item,true,selected,[principal])).toEqual(status==='pending'?{id:'request',approve:true,...selected}:null);
      expect(connectionDecision(client,item,true,{...selected,role:'owner'},[principal])).toBeNull();
    }
    expect(connectionDecision(client,{...request,status:'expired'},false,undefined,[])).toBeNull();
    expect(connectionDecision(client,{...request,status:'ready',expiresAt:'1'},false,undefined,[])).toBeNull();
    client.accessRole='viewer';
    expect(connectionDecision(client,{...request,status:'ready'},false,undefined,[])).toBeNull();
    const browser=new Client({...client.session,role:'browser'});browser.accessRole='owner';
    expect(connectionDecision(browser,{...request,status:'ready'},false,undefined,[])).toBeNull();
  });
  it('does not request the native endpoint for browser owners, editors, viewers or initialization',async()=>{
    for(const host of ['browser','desktop'] as const)for(const role of ['owner','editor','viewer','']){
      if(host==='desktop'&&role==='owner')continue;
      const {pending,users,body}=mount(role,host);
      await vi.advanceTimersByTimeAsync(5000);
      expect(pending).not.toHaveBeenCalled();expect(users).not.toHaveBeenCalled();expect(body).not.toContain('Trusted desktop connection approvals');
    }
  });
  it('reads only for native owner on mount and invalidation and unsubscribes on unmount',async()=>{
    const {client,pending,users,body}=mount('owner','desktop');
    expect(body).toContain('Trusted desktop connection approvals');
    expect(pending).toHaveBeenCalledOnce();expect(users).toHaveBeenCalledOnce();
    await vi.advanceTimersByTimeAsync(20000);expect(pending).toHaveBeenCalledOnce();
    client.invalidate();await vi.advanceTimersByTimeAsync(0);expect(pending).toHaveBeenCalledTimes(2);
    cleanups.pop()!();client.invalidate();await vi.advanceTimersByTimeAsync(10000);expect(pending).toHaveBeenCalledTimes(2);expect(vi.getTimerCount()).toBe(0);
  });
  it('does not continue on a pending reply after unmount or access loss',async()=>{
    const {client,pending}=mount('owner','desktop');
    await vi.advanceTimersByTimeAsync(0);
    let resolve!:(value:{requests:[]})=>void;
    pending.mockReturnValue(new Promise(done=>resolve=done));
    client.invalidate();await vi.advanceTimersByTimeAsync(0);client.accessRole='viewer';cleanups.pop()!();
    resolve({requests:[]});await vi.advanceTimersByTimeAsync(10000);
    expect(pending).toHaveBeenCalledTimes(2);expect(vi.getTimerCount()).toBe(0);
  });
  it('surfaces read errors and stops instead of busy-looping or approving',async()=>{
    const {pending,onfailure,client}=mount('owner','desktop');
    const decide=vi.spyOn(client.library,'decideConnection');
    await vi.advanceTimersByTimeAsync(0);pending.mockRejectedValue(new Error('offline'));client.invalidate();
    await vi.advanceTimersByTimeAsync(10000);
    expect(pending).toHaveBeenCalledTimes(2);expect(onfailure).toHaveBeenCalledOnce();expect(decide).not.toHaveBeenCalled();expect(vi.getTimerCount()).toBe(0);
  });
  it('coalesces multiple invalidations during a read without losing the trailing refresh',async()=>{
    const {client,pending}=mount('owner','desktop');await vi.advanceTimersByTimeAsync(0);
    let resolve!:(value:{requests:[]})=>void;
    pending.mockReturnValueOnce(new Promise(done=>resolve=done));
    client.invalidate();client.invalidate();client.invalidate();
    expect(pending).toHaveBeenCalledTimes(2);
    resolve({requests:[]});await vi.advanceTimersByTimeAsync(0);
    expect(pending).toHaveBeenCalledTimes(3);expect(vi.getTimerCount()).toBe(0);
  });
});
