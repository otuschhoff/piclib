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
  const cleanup=await openNativeSettings('tags');
  try{
    const scope=document.querySelector('[data-tag-manager]')!;
    for(const label of labels){
      input(scope,'[data-tag-search]',label);
      await until(()=>[...scope.querySelectorAll('[data-tag-choice]')].some(row=>row.textContent===label),'cleanup tag lookup');
      const choice=[...scope.querySelectorAll<HTMLButtonElement>('[data-tag-choice]')].find(row=>row.textContent===label)!;
      choice.click();
      await until(()=>scope.querySelector<HTMLElement>('[data-tag-selected-id]')?.dataset.tagSelectedId===choice.dataset.tagChoice&&!!scope.querySelector<HTMLButtonElement>('[data-tag-delete-preview]')&&!scope.querySelector<HTMLButtonElement>('[data-tag-delete-preview]')!.matches(':disabled'),'current cleanup tag identity and revision');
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
