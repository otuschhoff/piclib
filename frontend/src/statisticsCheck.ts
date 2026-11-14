import type {Client} from './api';
import {tick} from 'svelte';
import {openNativeSettings} from './nativeSettings';
import {statisticInteger,statisticCount} from './settingsNavigation';

export async function checkNativeStatistics(client:Client):Promise<void>{
  if(client.session.role!=='desktop'||!client.session.smoke||!client.isOwner)return;
  const restore=await openNativeSettings('overview');
  const deadline=Date.now()+15000;
  async function until(test:()=>boolean){
    while(!test()){
      if(Date.now()>deadline)throw Error('Native Settings did not render the complete owned statistics fixture');
      await new Promise(resolve=>setTimeout(resolve,30));
    }
  }
  function click(selector:string){
    const button=document.querySelector<HTMLButtonElement>(selector);
    if(!button||button.disabled)throw Error('Native statistics control unavailable');
    button.click();
  }
  try{
    await until(()=>!!document.querySelector('[data-statistics-total]'));
    const total=document.querySelector('[data-statistics-total]');
    if(!total)throw Error('Native statistics total unavailable');
    const metric=(key:string)=>{
      const value=total.querySelector(`[data-statistic-metric="${key}"]`)?.getAttribute('data-value');
      if(value===null||value===undefined)throw Error('Native statistics metric unavailable');
      statisticInteger(value);return value;
    };
    if(metric('photos')!=='3'||metric('files')!=='3')throw Error('Native initial statistics did not match the externally verified three-photo fixture');
    const bytes=metric('bytes');
    if(!total.textContent?.includes(statisticCount(bytes)+' B'))throw Error('Native statistics did not show exact recorded bytes');
    click('[data-statistics-total] [data-statistics-drill]');
    await until(()=>document.querySelectorAll('[data-statistics-record]').length===3);
    const rows=[...document.querySelectorAll<HTMLElement>('[data-statistics-record]')];
    if(new Set(rows.map(row=>row.dataset.photoId)).size!==3||rows.reduce((sum,row)=>sum+statisticInteger(row.dataset.bytes??''),0n)!==statisticInteger(bytes))throw Error('Native contributing records did not reconcile with the externally verified fixture');
    click('[data-settings-tab="storage"]');
    await tick();
    const select=document.querySelector<HTMLSelectElement>('[data-statistics-year]');
    const unknown=select&&[...select.options].find(option=>option.textContent?.includes('Unknown'));
    if(!select||!unknown)throw Error('Native Unknown capture-year bucket unavailable');
    select.value=unknown.value;select.dispatchEvent(new Event('change',{bubbles:true}));
    await tick();
    await until(()=>{
      const value=document.querySelector('[data-statistics-total] [data-statistic-metric="files"]')?.getAttribute('data-value');
      if(!value)return false;
      const count=statisticInteger(value);
      return !document.querySelector('[aria-label="Contributing file instances"][aria-busy="true"]')&&count<=3n&&BigInt(document.querySelectorAll('[data-statistics-record]').length)===count;
    });
    select.value='all';select.dispatchEvent(new Event('change',{bubbles:true}));
    await tick();
    await until(()=>document.querySelectorAll('[data-statistics-record]').length===3);
    click('[data-statistics-record] [data-statistics-open-photo]');
    await until(()=>!!document.querySelector<HTMLImageElement>('.production-viewer[open] .viewer-image')?.naturalWidth);
    if(document.querySelector<HTMLDialogElement>('[data-library-preferences]')?.open)throw Error('Native contributor action did not close Settings');
    click('.production-viewer[open] [data-close-viewer]');
  }finally{await restore()}
}
