import type {Client} from './api';
import {openNativeSettings} from './nativeSettings';

export async function checkNativeTags(client:Client):Promise<void>{
  if(!client.session.smoke||!client.isOwner)return;
  const wait=(ms:number)=>new Promise(resolve=>setTimeout(resolve,ms));
  async function until(test:()=>boolean,label:string){
    const deadline=Date.now()+15000;
    while(Date.now()<deadline){if(test())return;await wait(30)}
    throw Error('Native tag acceptance timed out: '+label);
  }
  function click(scope:Element,selector:string){
    const control=scope.querySelector<HTMLButtonElement>(selector);
    if(!control||control.matches(':disabled'))throw Error('Native tag acceptance control unavailable: '+selector);
    control.click();
  }
  function input(scope:Element,selector:string,value:string){
    const control=scope.querySelector<HTMLInputElement>(selector);
    if(!control)throw Error('Native tag acceptance field unavailable: '+selector);
    control.value=value;control.dispatchEvent(new Event('input',{bubbles:true}));
  }
  const labels=['Phase24 native shared','Phase24 native independent'];
  const restore=await openNativeSettings('tags');
  const manager=document.querySelector<HTMLElement>('[data-tag-manager]');
  if(!manager){await restore();throw Error('Native tag management missing')}
  try{
    for(const label of labels){
      input(manager,'[data-tag-create-label]',label);
      click(manager,'[data-tag-create]');
      await until(()=>[...manager.querySelectorAll('[data-tag-choice]')].some(row=>row.textContent===label),'created stable label');
    }
  }finally{await restore()}
  const photos=[...document.querySelectorAll<HTMLButtonElement>('.photo-button')];
  if(photos.length!==3)throw Error('Native tag acceptance needs the isolated three-photo fixture');
  photos[0]!.click();photos[1]!.dispatchEvent(new MouseEvent('click',{ctrlKey:true,bubbles:true}));
  await until(()=>!!document.querySelector('[data-tag-bulk]'),'stable bulk selection');
  click(document.body,'[data-selection-tags]');
  await until(()=>document.querySelector<HTMLElement>('[data-tool-section="tags"]')?.hidden===false,'visible tag task');
  const panel=document.querySelector<HTMLElement>('[data-tag-bulk]')!;
  if(document.activeElement!==panel.querySelector('[data-tag-search]'))throw Error('Native label editor did not focus search');
  input(panel,'[data-tag-search]',labels[0]!);
  await until(()=>{
    if(panel.querySelector('[aria-label="Pending label changes"]'))return true;
    const list=panel.querySelector<HTMLElement>('[data-label-results-query]');
    if(!list||list.dataset.labelResultsQuery!==labels[0])return false;
    const choice=[...list.querySelectorAll<HTMLButtonElement>('[data-tag-choice]')].find(row=>row.dataset.labelName===labels[0]&&!row.matches(':disabled'));
    if(!choice)return false;
    choice.click();return false;
  },'stage matching shared label');
  await until(()=>!!panel.querySelector<HTMLButtonElement>('[data-tag-apply]')&&!panel.querySelector<HTMLButtonElement>('[data-tag-apply]')!.matches(':disabled'),'chosen tag membership readiness');
  click(panel,'[data-tag-apply]');
  await until(()=>panel.querySelector('[data-tag-membership]')?.getAttribute('data-tag-membership')==='all','all-selected shared assignment');
  const selected=photos.slice(0,2).map(photo=>photo.dataset.photoId!);
  for(const id of selected){
    const data=await client.library.metadata(id);
    if(!data.tags.includes(labels[0]!))throw Error('Native bulk assignment did not update authoritative metadata');
  }
  click(document.body,'[data-clear-photo-selection]');
  click(document.body,'[data-close-tools]');
  for(const direction of ['undo','redo']){
    const selector=`[data-catalog-change="${direction}"]:enabled`;
    await until(()=>!!document.querySelector(selector),`global ${direction} available`);
    click(document.body,selector);
    await until(()=>document.querySelector('[data-catalog-change-result]')?.textContent?.includes('2 changed')===true,`global ${direction} outcome`);
    for(const id of selected){
      if((await client.library.metadata(id)).tags.includes(labels[0]!)!==(direction==='redo'))throw Error(`Global ${direction} did not update authoritative labels`);
    }
  }
  const historyPhoto=document.querySelector<HTMLButtonElement>(`[data-photo-id="${CSS.escape(selected[0]!)}"]`);
  if(!historyPhoto)throw Error('Native photo history fixture unavailable');
  historyPhoto.dispatchEvent(new MouseEvent('dblclick',{bubbles:true}));
  await until(()=>!!document.querySelector('dialog[open] [data-photo-history-toggle]'),'photo history control');
  const history=document.querySelector<HTMLDetailsElement>('dialog[open] [data-photo-history]')!;
  history.open=true;
  await until(()=>history.textContent?.includes(labels[0]!)===true&&history.querySelectorAll('[data-history-kind="label"]').length===3,'per-photo edit, undo and redo history');
  click(document.body,'[data-close-viewer]');
  click(document.body,'[data-open-activity]');
  await until(()=>[...document.querySelectorAll<HTMLButtonElement>('button')].some(button=>button.textContent?.trim()==='My changes'),'activity history tab');
  [...document.querySelectorAll<HTMLButtonElement>('button')].find(button=>button.textContent?.trim()==='My changes')!.click();
  for(const direction of ['Undo','Redo']){
    const selector=`[aria-label="${direction}: Applied label ${labels[0]}"]`;
    await until(()=>document.querySelector(selector)?.getAttribute('aria-disabled')==='false',`${direction} history action`);
    click(document.body,selector);
    await until(()=>document.querySelector('[data-my-changes]')?.textContent?.includes(`${direction}: 2 changed, 0 skipped.`)===true,`${direction} history outcome`);
    for(const id of selected){
      if((await client.library.metadata(id)).tags.includes(labels[0]!)!==(direction==='Redo'))throw Error(`Native history ${direction} did not update authoritative labels`);
    }
  }
  click(document.body,'[data-close-activity]');
  const cleanup=await openNativeSettings('tags');
  try{
    const scope=document.querySelector('[data-tag-manager]')!;
    for(const label of labels){
      input(scope,'[data-tag-search]',label);
      await until(()=>{
        const choice=[...scope.querySelectorAll<HTMLButtonElement>('button[data-tag-choice]:enabled')].find(row=>row.textContent===label);
        if(!choice)return false;
        const selected=scope.querySelector<HTMLElement>('[data-tag-selected-id]')?.dataset.tagSelectedId;
        if(selected===choice.dataset.tagChoice)return !!scope.querySelector('button[data-tag-delete-preview]:enabled');
        choice.click();
        return false;
      },'current cleanup tag identity and revision');
      click(scope,'[data-tag-delete-preview]');
      await until(()=>!!scope.querySelector('[data-tag-impact]'),'explicit deletion impact');
      const confirm=scope.querySelector<HTMLInputElement>('[data-tag-confirm]');
      if(!confirm)throw Error('Native tag deletion consent missing');
      confirm.checked=true;confirm.dispatchEvent(new Event('change',{bubbles:true}));
      await until(()=>!!scope.querySelector<HTMLButtonElement>('[data-tag-delete]')&&!scope.querySelector<HTMLButtonElement>('[data-tag-delete]')!.matches(':disabled'),'reviewed deletion enabled');
      click(scope,'[data-tag-delete]');
      await until(()=>!!scope.querySelector('[data-tag-deleted]'),'catalog-only cleanup deletion');
    }
  }finally{await cleanup()}
  for(const id of selected)if((await client.library.metadata(id)).tags.includes(labels[0]!))throw Error('Native deletion left an explicit assignment behind');
}
