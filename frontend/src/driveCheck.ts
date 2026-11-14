import type {Client} from './api';
import {openNativeSettings} from './nativeSettings';

export async function checkNativeDriveSettings(client:Client):Promise<void>{
  if(client.session.role!=='desktop'||!client.session.smoke||!client.isOwner)return;
  const restoreSettings=await openNativeSettings('drive');
  const settings=document.querySelector<HTMLDetailsElement>('[data-drive-settings]');
  if(!settings){await restoreSettings();throw new Error('Native Drive Settings unavailable')}
  const driveOpen=settings.open;
  settings.open=true;
  try{
    const deadline=Date.now()+10000;
    while(!settings.textContent?.includes('Drive is not configured.')){
      if(Date.now()>deadline)throw new Error('Native fixture did not show unconfigured Drive status; live authorization is never automated');
      await new Promise(resolve=>setTimeout(resolve,30));
    }
    if(settings.querySelector('input[type="password"]')||settings.querySelector('input[type="file"]')||settings.querySelector('a[href*="accounts.google.com"]'))throw new Error('Unconfigured native Drive Settings requested credentials or authorization');
    const refresh=[...settings.querySelectorAll('button')].find(button=>button.textContent==='Refresh Drive status');
    if(!refresh)throw new Error('Native Drive status refresh unavailable');
    const readyDeadline=Date.now()+10000;
    while(refresh.disabled){
      if(Date.now()>readyDeadline)throw new Error('Native initial Drive status refresh did not complete');
      await new Promise(resolve=>setTimeout(resolve,30));
    }
    refresh.click();
    await new Promise(resolve=>setTimeout(resolve,30));
    const refreshDeadline=Date.now()+10000;
    while(refresh.disabled){
      if(Date.now()>refreshDeadline)throw new Error('Native Drive status refresh did not complete');
      await new Promise(resolve=>setTimeout(resolve,30));
    }
    if(!settings.textContent?.includes('Drive is not configured.'))throw new Error('Native Drive refresh misrepresented configuration');
  }finally{settings.open=driveOpen;await restoreSettings()}
}
