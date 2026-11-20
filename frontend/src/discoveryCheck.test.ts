import {afterEach,describe,expect,it,vi} from 'vitest';
import {Client} from './api';
import type {RootDTO} from './contracts';
import {configureManagedDiscovery} from './discoveryCheck';

afterEach(()=>{vi.unstubAllGlobals();vi.restoreAllMocks()});

describe('native managed-discovery checkpoint',()=>{
  it.each([0,2])('waits for the reloaded grid and explicitly resets %d retained selections',async(initialSelection)=>{
    const client=new Client({role:'desktop',csrf:'fixture',smoke:true,expiresAt:'1794600000'});
    vi.spyOn(client.library,'roots')
      .mockResolvedValueOnce({roots:[]})
      .mockResolvedValueOnce({roots:[{name:'native-managed',kind:'managed',default:true} as RootDTO]});
    let gridReady=false,waitedForReload=false;
    const button={innerText:'Use native-managed as managed destination',disabled:false};
    let selection=initialSelection;
    const clear={get textContent(){return `Clear ${selection} selected`}},body={innerText:`Clear ${initialSelection} selected`};
    let explicitlyCleared=false;
    const view={
      open:false,
      dataset:{sourceWorkspace:'sources'},
      textContent:'Use native-managed as managed destination',
      querySelector:()=>null,
      querySelectorAll:(selector:string)=>selector==='label'
        ? [{textContent:'I approve the selected directory role change',querySelector:()=>({checked:true})}]
        : [button],
    };
    vi.stubGlobal('document',{
      body,
      querySelector:(selector:string)=>selector==='[data-discovery]'?view:selector==='[data-clear-photo-selection]'?clear:selector==='[data-selection-count]'?{getAttribute:()=>String(selection)}:gridReady&&['.photo-button[aria-label*="; JPEG;"]','.photo-button[aria-label*="; ORF;"]'].includes(selector)?{}:null,
      querySelectorAll:()=>[clear],
    });
    const until=async(predicate:()=>boolean)=>{
      if(predicate())return;
      waitedForReload=true;
      expect(gridReady).toBe(false);
      await Promise.resolve();
      gridReady=true;
      expect(predicate()).toBe(true);
    };
    await configureManagedDiscovery(client,until,label=>{
      if(label==='Use native-managed as managed destination')view.textContent='Default managed destination';
      else if(label===clear.textContent){explicitlyCleared=true;selection=0;body.innerText=clear.textContent}
      else throw Error('Unexpected native action: '+label);
    });
    expect(waitedForReload).toBe(true);
    expect(gridReady).toBe(true);
    expect(explicitlyCleared).toBe(initialSelection>0);
  });
});
