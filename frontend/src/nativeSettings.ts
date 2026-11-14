import type {SettingsTab} from './settingsNavigation';

async function until(test:()=>boolean,message:string):Promise<void>{
  const deadline=Date.now()+10000;
  while(!test()){
    if(Date.now()>deadline)throw new Error(message);
    await new Promise(resolve=>setTimeout(resolve,30));
  }
}

export async function openNativeSettings(tab:SettingsTab):Promise<()=>Promise<void>>{
  let dialog=document.querySelector<HTMLDialogElement>('[data-library-preferences]');
  const wasOpen=dialog?.open??false;
  const previous=dialog?.querySelector<HTMLButtonElement>('[role="tab"][aria-selected="true"]');
  if(!wasOpen){
    const opener=document.querySelector<HTMLButtonElement>('[data-open-settings]');
    if(!opener||opener.disabled)throw new Error('Native Settings action unavailable');
    opener.click();
  }
  await until(()=>{
    dialog=document.querySelector<HTMLDialogElement>('[data-library-preferences]');
    return !!dialog?.open;
  },'Native Settings sheet did not open');
  const restore=async()=>{
    if(!dialog?.open)return;
    if(wasOpen){previous?.click();return}
    const close=dialog?.querySelector<HTMLButtonElement>('[data-close-settings]');
    if(!close)throw new Error('Native Settings close action unavailable');
    close.click();
    await until(()=>!dialog?.open,'Native Settings sheet did not close');
  };
  let activated=false;
  try{
    const selected=dialog?.querySelector<HTMLButtonElement>(`[data-settings-tab="${tab}"]`);
    if(!selected||selected.disabled)throw new Error('Native Settings tab unavailable: '+tab);
    selected.click();
    await until(()=>selected.getAttribute('aria-selected')==='true','Native Settings tab did not activate: '+tab);
    activated=true;
    return restore;
  }finally{if(!activated)await restore()}
}
