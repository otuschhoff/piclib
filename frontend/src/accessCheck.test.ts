import {afterEach,beforeEach,describe,expect,it,vi} from 'vitest';
import {Client} from './api';
import {checkNativeRemoteAccess} from './accessCheck';
import type {State} from './contracts';
vi.mock('./nativeSettings',()=>({openNativeSettings:vi.fn(async()=>async()=>{})}));
function clientFor(host:'browser'|'desktop',role:string,smoke=true){const client=new Client({role:host,smoke,csrf:'test',expiresAt:'1797163200'});client.accessRole=role;return client}
beforeEach(()=>{vi.useFakeTimers();vi.spyOn(console,'info').mockImplementation(()=>{});vi.stubGlobal('confirm',vi.fn(()=>{throw Error('Native access Settings must not open modal confirmations')}))});
afterEach(()=>{vi.clearAllTimers();vi.useRealTimers();vi.unstubAllGlobals()});
describe('production native access smoke safeguards',()=>{
  it('does not perform UI automation outside a native owner smoke session with a running browser',async()=>{
    for(const host of ['browser','desktop'] as const)for(const role of ['owner','editor','viewer','']){
      const client=clientFor(host,role);
      const state=vi.spyOn(client,'state').mockResolvedValue({browser:{running:false}} as State);
      await checkNativeRemoteAccess(client);
      expect(state).toHaveBeenCalledTimes(host==='desktop'&&role==='owner'?1:0);
    }
    const client=clientFor('desktop','owner',false),state=vi.spyOn(client,'state');
    await checkNativeRemoteAccess(client);expect(state).not.toHaveBeenCalled();
  });
  it('requires an exact fixture label and never serializes prompt or show-once DOM into failures',async()=>{
    const client=clientFor('desktop','owner');
    vi.spyOn(client,'state').mockResolvedValue({browser:{running:true}} as State);
    const decoy={querySelector:()=>({textContent:'Phase 20 native acceptance browser -- different request'})};
    vi.stubGlobal('document',{body:{innerText:'sensitive-token and correct number must never appear in errors'},querySelectorAll:()=>[decoy]});
    const error=checkNativeRemoteAccess(client).catch((cause:unknown)=>cause);
    await vi.advanceTimersByTimeAsync(15100);
    expect(await error).toEqual(new Error('Native access check timed out: waiting for the exact acceptance browser prompt'));
  });
  it('bounds even a non-throwing hung state request and never resumes UI work after timeout',async()=>{
    const client=clientFor('desktop','owner');
    const nativeConfirm=globalThis.confirm;
    let resolve!:(value:State)=>void;
    vi.spyOn(client,'state').mockReturnValue(new Promise(done=>resolve=done));
    const querySelectorAll=vi.fn();
    vi.stubGlobal('document',{querySelectorAll});
    const error=checkNativeRemoteAccess(client).catch((cause:unknown)=>cause);
    await vi.advanceTimersByTimeAsync(15001);
    expect(await error).toEqual(new Error('Native access check timed out: checking browser availability'));
    expect(globalThis.confirm).toBe(nativeConfirm);expect(nativeConfirm).not.toHaveBeenCalled();
    resolve({browser:{running:true}} as State);await vi.advanceTimersByTimeAsync(100);
    expect(querySelectorAll).not.toHaveBeenCalled();
  });
  it('waits for busy controls after secret display, closes across deferred toggle, then revokes',async()=>{
    const client=clientFor('desktop','owner');vi.spyOn(client,'state').mockResolvedValue({browser:{running:true}} as State);
    const nativeConfirm=globalThis.confirm;
    const actions:string[]=[],stages:string[]=[];
    let visiblePrompt=true,secret=false,busy=true,issued=false,revoked=false;
    setTimeout(()=>{busy=false},120);
    const select=(value='')=>({tagName:'SELECT',value,options:[] as {value:string}[],disabled:false,matches:()=>false,dispatchEvent:()=>{}});
    const principal=select(),role=select(),tokenPrincipal=select(),tokenRole=select(),scope=select('enroll');
    tokenPrincipal.matches=()=>busy;tokenRole.matches=()=>busy;scope.matches=()=>busy;
    principal.options=[{value:''},{value:'1'}];tokenPrincipal.options=principal.options;
    principal.dispatchEvent=()=>{role.options=[{value:''},{value:'viewer'}]};
    tokenPrincipal.dispatchEvent=()=>{tokenRole.options=[{value:'owner'},{value:'viewer'}]};
    const label={tagName:'INPUT',value:'',disabled:false,matches:()=>false,dispatchEvent:()=>{}};
    function labels(entries:[string,unknown][]){return entries.map(([textContent,element])=>({textContent,querySelector:()=>element}))}
    function button(innerText:string,click:()=>void,disabled=false,inherited=false){return {innerText,disabled:inherited?false:disabled,matches:()=>disabled,click:()=>{if(disabled)throw Error('Clicked busy control');click()}}}
    const pending={
      textContent:'Phishing warning: Unverified browser label:',
      querySelector:(selector:string)=>selector==='strong'?{textContent:'39'}:selector==='[data-connection-label]'?{textContent:'Phase 20 native acceptance browser'}:{textContent:'https://photos.example.test'},
      querySelectorAll:(selector:string)=>selector==='select'?[principal,role]:selector==='label'?labels([['Approve as principal',principal],['Approved role',role]]):[button('Approve connection',()=>{actions.push('approve');setTimeout(()=>{visiblePrompt=false},20)})],
    };
    const runtime={open:false};
    let settingsOpen=false;
    const settings={
      get open(){return settingsOpen},set open(value:boolean){settingsOpen=value;if(!value)setTimeout(()=>{secret=false},20)},
      textContent:'Absolute remote session lifetime',
      querySelector:(selector:string)=>selector.includes('output')?secret?{textContent:'must-not-log-secret'}:null:selector.includes('min=')?{}:null,
      querySelectorAll:(selector:string):unknown[]=>{
        if(selector==='select')return [tokenPrincipal,tokenRole,scope];
        if(selector==='label')return labels([['Token principal',tokenPrincipal],['Token role ceiling',tokenRole],['Token scope',scope],['Token/device label',label]]);
        if(selector==='li')return issued?[{textContent:label.value+(revoked?' revoked':' active')}]:[];
        const run=(action:string)=>{actions.push(action);busy=true;setTimeout(()=>{secret=true},20);setTimeout(()=>{issued=true;busy=false},200)};
        return [
          button('Issue token (show once)',()=>run('issue'),busy,true),
          ...(secret?[button('Close and forget token',()=>{actions.push('forget');secret=false})]:[]),
          ...(issued?[button('Rotate token '+label.value,()=>run('rotate'),busy),button('Revoke token '+label.value,()=>{actions.push('revoke');busy=true;setTimeout(()=>{revoked=true;busy=false},20)},busy)]:[]),
        ];
      },
    };
    vi.stubGlobal('document',{
      documentElement:{setAttribute:(_name:string,value:string)=>stages.push(value)},
      querySelectorAll:()=>visiblePrompt?[pending]:[],
      querySelector:(selector:string)=>selector.includes('data-library-settings')?runtime:settings,
    });
    const work=checkNativeRemoteAccess(client);
    await vi.advanceTimersByTimeAsync(2000);await work;
    expect(actions).toEqual(['approve','issue','forget','rotate','revoke']);
    expect(stages).toContain('waiting for token form readiness');expect(stages).toContain('waiting for token rotation controls');expect(stages.at(-1)).toBe('complete');
    expect(settings.open).toBe(false);expect(runtime.open).toBe(false);
    expect(console.info).not.toHaveBeenCalledWith(expect.stringContaining('must-not-log-secret'));
    expect(globalThis.confirm).toBe(nativeConfirm);expect(nativeConfirm).not.toHaveBeenCalled();
  });
  it('preserves native confirmation when a fixture check throws synchronously',async()=>{
    const client=clientFor('desktop','owner'),nativeConfirm=globalThis.confirm;
    vi.spyOn(client,'state').mockResolvedValue({browser:{running:true}} as State);
    vi.stubGlobal('document',{querySelectorAll:()=>{expect(globalThis.confirm).toBe(nativeConfirm);throw Error('Fixture DOM failure')}});
    await expect(checkNativeRemoteAccess(client)).rejects.toThrow('Fixture DOM failure');
    expect(globalThis.confirm).toBe(nativeConfirm);expect(nativeConfirm).not.toHaveBeenCalled();
  });
  it('yields a macrotask between polling attempts instead of starving timers with microtasks',async()=>{
    const client=clientFor('desktop','owner');
    vi.spyOn(client,'state').mockResolvedValue({browser:{running:true}} as State);
    let queries=0,macrotaskRan=false;
    vi.stubGlobal('document',{querySelectorAll:()=>{
      if(++queries>1&&!macrotaskRan)throw Error('Polling starved the macrotask queue');
      return [];
    }});
    const result=checkNativeRemoteAccess(client).catch((cause:unknown)=>cause);
    for(let i=0;i<5;i++)await Promise.resolve();
    expect(queries).toBe(1);
    setTimeout(()=>{macrotaskRan=true},0);
    await vi.advanceTimersByTimeAsync(30);
    expect(macrotaskRan).toBe(true);expect(queries).toBe(2);
    await vi.advanceTimersByTimeAsync(15000);
    expect(await result).toEqual(new Error('Native access check timed out: waiting for the exact acceptance browser prompt'));
  });
});
