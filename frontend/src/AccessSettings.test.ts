import {afterEach,describe,expect,it,vi} from 'vitest';
import {render} from 'svelte/server';
import {AccessSettings,rolesFor,exactTime,nativeApprovalAllowed} from './access';
import {APIError,Client} from './api';
import Settings from './AccessSettings.svelte';
import type {AccessSettingsDTO,PrincipalDTO,TokenIssueCommand,TokenIssuedDTO} from './contracts';
const owner:PrincipalDTO={id:'owner',username:'owner',role:'owner',disabled:false,revision:'1'};
const data:AccessSettingsDTO={policy:{revision:'3',maxAgeSeconds:'2592000'},tokens:[],devices:[]};
const input:TokenIssueCommand={principalId:'owner',role:'owner',scope:'enroll',label:'Browser',lifetimeSeconds:'86400'};
const issued:TokenIssuedDTO={token:'secret-one',credential:{id:'token',principalId:'owner',username:'owner',role:'owner',scope:'enroll',label:'Browser',createdAt:'1794571200',expiresAt:'1794657600',revision:'1',revoked:false}};
function clientFor(role='owner',host:'browser'|'desktop'='browser'){const client=new Client({role:host,csrf:'test',smoke:false,expiresAt:host==='browser'?'1797163200':'1794600000'});client.accessRole=role;return client}
function fixture(){
  const client=clientFor();
  vi.spyOn(client.library,'accessSettings').mockResolvedValue(data);
  vi.spyOn(client.library,'users').mockResolvedValue({users:[owner]});
  vi.spyOn(client.library,'issueToken').mockResolvedValue(issued);
  vi.spyOn(client.library,'rotateToken').mockResolvedValue({...issued,token:'secret-two'});
  const changed=vi.fn(),onfailure=vi.fn(),model=new AccessSettings(client,changed,onfailure);
  return {client,model,changed,onfailure};
}
afterEach(()=>vi.unstubAllGlobals());
describe('owner remote access settings',()=>{
  it('hides settings from non-owners including uninitialized roles',async()=>{
    for(const role of ['viewer','editor','']){
      const client=clientFor(role),read=vi.spyOn(client.library,'accessSettings');
      expect(render(Settings,{props:{client,onfailure:()=>{}}}).body).not.toContain('Issue an access token');
      const model=new AccessSettings(client,()=>{},()=>{});await model.load();await model.issue(input);
      expect(read).not.toHaveBeenCalled();
    }
    const body=render(Settings,{props:{client:clientFor(),onfailure:()=>{}}}).body;
    expect(body).toContain('Absolute remote session lifetime');expect(body).toContain('default 30 days');expect(body).not.toContain('secret-one');
    expect(body).toContain('This browser session expires at');expect(body).toContain('2026-12-13T12:00:00.000Z');
    expect(render(Settings,{props:{client:clientFor('owner','desktop'),onfailure:()=>{}}}).body).not.toContain('This browser session expires at');
  });
  it('limits role choices to enabled principals without elevation',()=>{
    expect(rolesFor(owner)).toEqual(['owner','editor','viewer']);
    expect(rolesFor({...owner,role:'editor'})).toEqual(['editor','viewer']);
    expect(rolesFor({...owner,role:'viewer'})).toEqual(['viewer']);
    expect(rolesFor({...owner,disabled:true})).toEqual([]);expect(rolesFor(undefined)).toEqual([]);
  });
  it('shows issue and rotation secrets only in memory and clears on close/change/dispose',async()=>{
    const storage={setItem:vi.fn(),getItem:vi.fn()},clipboard={writeText:vi.fn()};
    vi.stubGlobal('localStorage',storage);vi.stubGlobal('navigator',{clipboard});
    const {model,client}=fixture();
    await model.load(true);await model.issue(input);expect(model.secret).toBe('secret-one');
    expect(JSON.stringify(model.data)).not.toContain('secret-one');
    model.clearSecret();expect(model.secret).toBe('');
    await model.rotate('token','1');expect(model.secret).toBe('secret-two');
    expect(client.library.rotateToken).toHaveBeenCalledWith({id:'token',expectedRevision:'1'});
    model.dispose();expect(model.secret).toBe('');
    expect(storage.setItem).not.toHaveBeenCalled();expect(storage.getItem).not.toHaveBeenCalled();expect(clipboard.writeText).not.toHaveBeenCalled();
  });
  it('does not re-show a pending secret after close or unmount',async()=>{
    const {model,client}=fixture();let resolve!:(value:TokenIssuedDTO)=>void;
    vi.mocked(client.library.issueToken).mockReturnValue(new Promise(done=>resolve=done));
    const work=model.issue(input);model.clearSecret();resolve(issued);await work;expect(model.secret).toBe('');
    const next=model.issue(input);model.dispose();resolve(issued);await next;expect(model.secret).toBe('');
  });
  it('displays the issued secret before refresh settles and never redisplays it after close',async()=>{
    const {model,client}=fixture();
    let resolve!:(value:AccessSettingsDTO)=>void;
    vi.mocked(client.library.accessSettings).mockReturnValue(new Promise(done=>resolve=done));
    const pending=model.issue(input);
    await Promise.resolve();
    expect(model.secret).toBe('secret-one');expect(model.busy).toBe(true);
    model.clearSecret();resolve(data);await pending;
    expect(model.secret).toBe('');expect(model.busy).toBe(false);
  });
  it('does not withhold a rotation secret behind a stalled user roster refresh',async()=>{
    const {model,client}=fixture();
    let resolve!:(value:{users:PrincipalDTO[]})=>void;
    vi.mocked(client.library.users).mockReturnValue(new Promise(done=>resolve=done));
    const pending=model.rotate('token','1');await Promise.resolve();
    expect(model.secret).toBe('secret-two');model.clearSecret();
    resolve({users:[owner]});await pending;expect(model.secret).toBe('');
  });
  it('retains the proposed policy after CAS conflict, refreshes current and requires explicit retry then save',async()=>{
    const {model,client}=fixture();
    await model.load(true);model.proposedAge='3600';
    const save=vi.spyOn(client.library,'remotePolicy').mockRejectedValueOnce(new APIError('conflict',409,'browser')).mockResolvedValueOnce({revision:'5',maxAgeSeconds:'3600'});
    vi.mocked(client.library.accessSettings).mockResolvedValue({...data,policy:{revision:'4',maxAgeSeconds:'7776000'}});
    await model.savePolicy();
    expect(model.proposedAge).toBe('3600');expect(model.data?.policy.revision).toBe('4');expect(model.conflict).toBe(true);
    await model.savePolicy();expect(save).toHaveBeenCalledTimes(1);
    model.retryPolicy();expect(save).toHaveBeenCalledTimes(1);
    await model.savePolicy();expect(save).toHaveBeenLastCalledWith({expectedRevision:'4',maxAgeSeconds:'3600'});
  });
  it('formats Unix-second expiries exactly without overflowing unsafe strings',()=>{
    expect(exactTime('1794571200')).toBe('2026-11-13T12:00:00.000Z');
    expect(exactTime('9007199254740993')).toBe('Unavailable');
  });
  it('does not rebase a policy conflict against stale data if refreshing current policy fails',async()=>{
    const {model,client}=fixture();
    await model.load(true);model.proposedAge='3600';
    const save=vi.spyOn(client.library,'remotePolicy').mockRejectedValue(new APIError('conflict',409,'browser'));
    vi.mocked(client.library.accessSettings).mockRejectedValue(new Error('offline'));
    await model.savePolicy();model.retryPolicy();await model.savePolicy();
    expect(model.conflict).toBe(true);expect(model.data).toBeNull();expect(model.proposedAge).toBe('3600');expect(save).toHaveBeenCalledOnce();
  });
  it('only permits native owner approval, never a browser owner or initializing native client',()=>{
    for(const host of ['browser','desktop'] as const)for(const role of ['','viewer','editor','owner'])expect(nativeApprovalAllowed(clientFor(role,host))).toBe(host==='desktop'&&role==='owner');
  });
});
