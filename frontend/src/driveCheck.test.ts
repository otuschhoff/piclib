import {afterEach,describe,expect,it,vi} from 'vitest';
import {Client} from './api';
import {checkNativeDriveSettings} from './driveCheck';

afterEach(()=>vi.unstubAllGlobals());
describe('native Drive Settings acceptance safeguards',()=>{
  it('does not open settings or initiate OAuth outside an explicit native owner smoke run',async()=>{
    const querySelector=vi.fn(()=>{throw Error('Unexpected UI access')});
    vi.stubGlobal('document',{querySelector});
    for(const host of ['desktop','browser'] as const)for(const smoke of [true,false])for(const role of ['owner','editor','viewer']){
      if(host==='desktop'&&smoke&&role==='owner')continue;
      const client=new Client({role:host,smoke,csrf:'',expiresAt:'0'});client.accessRole=role;
      await checkNativeDriveSettings(client);
    }
    expect(querySelector).not.toHaveBeenCalled();
  });
  it('waits for initial refresh, uses the real control and restores disclosure state',async()=>{
    let clicked=0;
    const button={textContent:'Refresh Drive status',disabled:true,click:()=>clicked++};
    const runtime={open:false};
    const settings={open:false,textContent:'Drive is not configured.',querySelector:()=>null,querySelectorAll:()=>[button]};
    vi.stubGlobal('document',{querySelector:(selector:string)=>selector.includes('data-library-settings')?runtime:settings});
    const client=new Client({role:'desktop',smoke:true,csrf:'',expiresAt:'0'});
    queueMicrotask(()=>{button.disabled=false});
    await checkNativeDriveSettings(client);
    expect(clicked).toBe(1);expect(runtime.open).toBe(false);expect(settings.open).toBe(false);
  });
});
