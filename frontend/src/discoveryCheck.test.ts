import {afterEach,describe,expect,it,vi} from 'vitest';
import {Client} from './api';
import type {RootDTO} from './contracts';
import {configureManagedDiscovery} from './discoveryCheck';

afterEach(()=>{vi.unstubAllGlobals();vi.restoreAllMocks()});

describe('native managed-discovery checkpoint',()=>{
  it('waits for the reloaded grid after selection clears, not just for root configuration',async()=>{
    const client=new Client({role:'desktop',csrf:'fixture',smoke:true,expiresAt:'1794600000'});
    vi.spyOn(client.library,'roots')
      .mockResolvedValueOnce({roots:[]})
      .mockResolvedValueOnce({roots:[{name:'native-managed',kind:'managed',default:true} as RootDTO]});
    let gridReady=false,waitedForReload=false;
    const button={innerText:'Use native-managed as managed destination',disabled:false};
    const view={
      open:false,
      textContent:'Use native-managed as managed destination',
      querySelectorAll:(selector:string)=>selector==='label'
        ? [{textContent:'I approve the selected directory role change',querySelector:()=>({checked:true})}]
        : [button],
    };
    vi.stubGlobal('document',{
      body:{innerText:'Clear 0 selected'},
      querySelector:(selector:string)=>selector==='[data-discovery]'?view:gridReady?{}:null,
    });
    const until=async(predicate:()=>boolean)=>{
      if(predicate())return;
      waitedForReload=true;
      expect(gridReady).toBe(false);
      await Promise.resolve();
      gridReady=true;
      expect(predicate()).toBe(true);
    };
    await configureManagedDiscovery(client,until,()=>{view.textContent='Default managed destination'});
    expect(waitedForReload).toBe(true);
    expect(gridReady).toBe(true);
  });
});
