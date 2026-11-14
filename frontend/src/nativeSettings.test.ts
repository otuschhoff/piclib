import {afterEach,describe,expect,it,vi} from 'vitest';
import {openNativeSettings} from './nativeSettings';
import {settingsTabs,type SettingsTab} from './settingsNavigation';

afterEach(()=>vi.unstubAllGlobals());
function fixture(initialOpen=false,initialTab:SettingsTab='overview'){
  let open=initialOpen,tab=initialTab;
  const opener={disabled:false,click:vi.fn(()=>{open=true})};
  const close={click:vi.fn(()=>{open=false})};
  const buttons=settingsTabs.map(item=>({
    id:item.id,disabled:false,
    click:vi.fn(()=>{tab=item.id}),
    getAttribute:()=>String(tab===item.id),
  }));
  const dialog={
    get open(){return open},
    querySelector:(selector:string)=>{
      if(selector==='[data-close-settings]')return close;
      if(selector.includes('aria-selected'))return buttons.find(button=>button.id===tab);
      return buttons.find(button=>selector.includes(`"${button.id}"`));
    },
  };
  vi.stubGlobal('document',{querySelector:(selector:string)=>selector==='[data-open-settings]'?opener:dialog});
  return {dialog,opener,close,buttons,current:()=>tab};
}
describe('actual native Settings control navigation',()=>{
  it('opens the real action, activates a tab and closes via the application control',async()=>{
    const f=fixture(),restore=await openNativeSettings('drive');
    expect(f.opener.click).toHaveBeenCalledOnce();expect(f.dialog.open).toBe(true);expect(f.current()).toBe('drive');
    await restore();expect(f.close.click).toHaveBeenCalledOnce();expect(f.dialog.open).toBe(false);
  });
  it('preserves an already-open sheet and its previous tab',async()=>{
    const f=fixture(true,'storage'),restore=await openNativeSettings('users');
    expect(f.opener.click).not.toHaveBeenCalled();expect(f.current()).toBe('users');
    await restore();expect(f.dialog.open).toBe(true);expect(f.current()).toBe('storage');expect(f.close.click).not.toHaveBeenCalled();
  });
  it('accepts a contributor action that already closed Settings',async()=>{
    const f=fixture(),restore=await openNativeSettings('storage');
    f.close.click();await restore();
    expect(f.close.click).toHaveBeenCalledOnce();expect(f.dialog.open).toBe(false);
  });
  it('reports unavailable actions and restores the sheet after failed activation',async()=>{
    vi.stubGlobal('document',{querySelector:()=>null});
    await expect(openNativeSettings('overview')).rejects.toThrow('Settings action unavailable');
    const f=fixture();
    f.buttons.find(button=>button.id==='drive')!.disabled=true;
    await expect(openNativeSettings('drive')).rejects.toThrow('Settings tab unavailable');
    expect(f.dialog.open).toBe(false);
  });
});
