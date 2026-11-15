import {describe,expect,it,vi} from 'vitest';
import {Client} from './api';
import {DriveSettings,googleAuthorizationURL} from './drive';
import type {DriveStatusDTO,DrivePlanDTO,OperationRoots} from './contracts';

const authorization='https://accounts.google.com/o/oauth2/v2/auth?scope=https%3A%2F%2Fwww.googleapis.com%2Fauth%2Fdrive.file&response_type=code&code_challenge_method=S256&state=state&code_challenge=challenge';
function clientFor(role='owner'){
  const client=new Client({role:'browser',smoke:false,csrf:'test',expiresAt:'1797163200'});
  client.accessRole=role;return client;
}
const offline:DriveStatusDTO={configured:false,connected:false,account:'',selections:[],plans:[],limits:{files:100,fileBytes:'134217728',runBytes:'1073741824'},warnings:[]};
const emptyPlan:DrivePlanDTO={id:'plan',selectionId:'selection',snapshot:'snapshot',state:'preview',items:[],warnings:[],bytes:'0',processedBytes:'0',verifiedAt:'',error:'',retryAt:'',jobId:''};
describe('Drive owner Settings',()=>{
  it('only links the official narrow-scope PKCE authorization endpoint',()=>{
    expect(googleAuthorizationURL(authorization)).toBe(authorization);
    for(const url of [
      authorization.replace('https:','http:'),
      authorization.replace('accounts.google.com','accounts.google.com.evil.example'),
      authorization.replace('accounts.google.com','user:password@accounts.google.com'),
      authorization.replace('/v2/auth','/v2/other'),
      authorization.replace('drive.file','drive'),
      authorization.replace('S256','plain'),
      authorization.replace('&state=state',''),
      authorization.replace('response_type=code','response_type=token'),
      authorization+'&scope=https://www.googleapis.com/auth/drive',
      authorization+'&access_token=must-not-render',
      authorization+'#access_token=must-not-render',
      'javascript:alert(1)',
    ])expect(()=>googleAuthorizationURL(url)).toThrow();
  });
  it('never sends Drive requests for nonowners or after disposal',async()=>{
    for(const role of ['editor','viewer','']){
      const client=clientFor(role),status=vi.spyOn(client.library,'driveStatus');
      const model=new DriveSettings(client,()=>{},()=>{});
      await model.load();await model.connect();await model.disconnect();await model.preview('selection');
      expect(status).not.toHaveBeenCalled();
    }
    const client=clientFor(),status=vi.spyOn(client.library,'driveStatus');
    const model=new DriveSettings(client,()=>{},()=>{});
    model.dispose();await model.load();expect(status).not.toHaveBeenCalled();
  });
  it('discards late owner responses after role loss or unmount',async()=>{
    for(const dispose of [false,true]){
      const client=clientFor();let complete!:(status:DriveStatusDTO)=>void;
      vi.spyOn(client.library,'driveStatus').mockReturnValue(new Promise(resolve=>complete=resolve));
      vi.spyOn(client.library,'operationRoots').mockResolvedValue({roots:[]} satisfies OperationRoots);
      const model=new DriveSettings(client,()=>{},()=>{});
      const load=model.load();
      if(dispose)model.dispose();else client.accessRole='viewer';
      complete(offline);
      await load;expect(model.data).toBeNull();expect(model.roots).toEqual([]);
    }
  });
  it('rejects unsafe authorization replies and does not retain a URL after disposal',async()=>{
    const client=clientFor(),failure=vi.fn();
    vi.spyOn(client.library,'driveConnect').mockResolvedValue({url:'https://unrelated.example'});
    const model=new DriveSettings(client,()=>{},failure);
    await model.connect();expect(model.authorizationURL).toBe('');expect(model.error).not.toBe('');expect(failure).toHaveBeenCalledOnce();
    model.dispose();expect(model.authorizationURL).toBe('');
  });
  it('only exchanges a callback after an explicit original-owner finish action',async()=>{
    const client=clientFor(),finish=vi.spyOn(client.library,'driveFinish').mockResolvedValue({ok:true});
    vi.spyOn(client.library,'driveConnectionReceipt').mockResolvedValue({ready:true,receipt:'private-test-receipt'});
    vi.spyOn(client.library,'driveStatus').mockResolvedValue(offline);
    vi.spyOn(client.library,'operationRoots').mockResolvedValue({roots:[]});
    const model=new DriveSettings(client,()=>{},()=>{});
    await model.checkConnection();
    expect(model.connectionReady).toBe(true);expect(finish).not.toHaveBeenCalled();
    await model.finish();
    expect(finish).toHaveBeenCalledWith({confirmed:true,receipt:'private-test-receipt'});
    expect(model.connectionReady).toBe(false);expect(model.authorizationURL).toBe('');
  });
  it('does not restore authorization URLs or receipts after leaving their Settings section',async()=>{
    const client=clientFor();
    let url!:(reply:{url:string})=>void,receipt!:(reply:{ready:boolean;receipt:string})=>void;
    vi.spyOn(client.library,'driveConnect').mockReturnValue(new Promise(resolve=>url=resolve));
    vi.spyOn(client.library,'driveConnectionReceipt').mockReturnValue(new Promise(resolve=>receipt=resolve));
    const model=new DriveSettings(client,()=>{},()=>{});
    const connecting=model.connect();model.clearAuthorization();url({url:authorization});await connecting;
    expect(model.authorizationURL).toBe('');
    const checking=model.checkConnection();model.clearAuthorization();receipt({ready:true,receipt:'discarded-private-fixture'});await checking;
    expect(model.connectionReady).toBe(false);expect(model.authorizationURL).toBe('');
  });
  it('drops queued revision reads when the visited Drive section becomes hidden',async()=>{
    const client=clientFor();let complete!:(status:DriveStatusDTO)=>void;
    const status=vi.spyOn(client.library,'driveStatus').mockReturnValue(new Promise(resolve=>complete=resolve));
    vi.spyOn(client.library,'operationRoots').mockResolvedValue({roots:[]});
    const model=new DriveSettings(client,()=>{},()=>{});
    const loading=model.run(()=>model.load());
    model.refreshStatus();model.setVisible(false);complete(offline);await loading;
    model.refreshStatus();expect(status).toHaveBeenCalledOnce();
    model.setVisible(true);model.refreshStatus();await Promise.resolve();
    expect(status).toHaveBeenCalledTimes(2);
  });
  it('disconnect is available during a pending preview and fences its late result',async()=>{
    const client=clientFor();let complete!:(plan:DrivePlanDTO)=>void;
    vi.spyOn(client.library,'drivePreview').mockReturnValue(new Promise(resolve=>complete=resolve));
    const disconnect=vi.spyOn(client.library,'driveDisconnect').mockResolvedValue({ok:true});
    vi.spyOn(client.library,'driveStatus').mockResolvedValue(offline);
    vi.spyOn(client.library,'operationRoots').mockResolvedValue({roots:[]});
    const model=new DriveSettings(client,()=>{},()=>{});
    const preview=model.preview('selection');
    expect(model.busy).toBe(true);
    await model.disconnect();expect(disconnect).toHaveBeenCalledWith({confirmed:true});
    complete(emptyPlan);await preview;
    expect(model.plan).toBeNull();expect(model.data?.connected).toBe(false);
  });
  it('does not apply an absent or mismatched preview and reports the failure',async()=>{
    const client=clientFor(),apply=vi.spyOn(client.library,'driveApply'),failure=vi.fn();
    const model=new DriveSettings(client,()=>{},failure);
    await model.apply({id:'stale',snapshot:'old',confirmed:true,approveDeletes:false,approveRenames:false,decisions:[]});
    expect(apply).not.toHaveBeenCalled();expect(failure).toHaveBeenCalledOnce();
    expect(model.error).toContain('fresh Drive preview');
  });
  it('does not reapply a queued, completed or review-required plan',async()=>{
    for(const state of ['queued','completed','needs_review']){
      const client=clientFor(),apply=vi.spyOn(client.library,'driveApply'),failure=vi.fn();
      const model=new DriveSettings(client,()=>{},failure);
      model.plan={...emptyPlan,state};
      await model.apply({id:emptyPlan.id,snapshot:emptyPlan.snapshot,confirmed:true,approveDeletes:false,approveRenames:false,decisions:[]});
      expect(apply).not.toHaveBeenCalled();expect(failure).toHaveBeenCalledOnce();
    }
  });
  it('does not surface a late cancellation error after an explicit disconnect',async()=>{
    const client=clientFor(),failure=vi.fn();let fail!:(cause:Error)=>void;
    vi.spyOn(client.library,'drivePreview').mockReturnValue(new Promise((_,reject)=>fail=reject));
    vi.spyOn(client.library,'driveDisconnect').mockResolvedValue({ok:true});
    vi.spyOn(client.library,'driveStatus').mockResolvedValue(offline);
    vi.spyOn(client.library,'operationRoots').mockResolvedValue({roots:[]});
    const model=new DriveSettings(client,()=>{},failure),preview=model.preview('selection');
    await model.disconnect();fail(new Error('Prior preview was cancelled'));await preview;
    expect(model.error).toBe('');expect(failure).not.toHaveBeenCalled();expect(model.busy).toBe(false);
  });
  it('coalesces progress invalidations while busy and refreshes the final durable state',async()=>{
    const client=clientFor();let complete!:(status:DriveStatusDTO)=>void;
    const status=vi.spyOn(client.library,'driveStatus').mockReturnValueOnce(new Promise(resolve=>complete=resolve)).mockResolvedValue(offline);
    vi.spyOn(client.library,'operationRoots').mockResolvedValue({roots:[]});
    const model=new DriveSettings(client,()=>{},()=>{}),initial=model.run(()=>model.load());
    for(let i=0;i<10;i++)model.refreshStatus();
    expect(status).toHaveBeenCalledTimes(1);
    complete(offline);await initial;
    await vi.waitFor(()=>expect(model.busy).toBe(false));
    expect(status).toHaveBeenCalledTimes(2);expect(model.data).toEqual(offline);
    model.dispose();model.refreshStatus();expect(status).toHaveBeenCalledTimes(2);
  });
});
