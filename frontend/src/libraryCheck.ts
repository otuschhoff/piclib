import type {Client} from './api';

export async function checkProductionLibrary(client:Client):Promise<void>{
  const wait=(ms:number)=>new Promise(resolve=>setTimeout(resolve,ms));
  async function until(test:()=>boolean):Promise<void>{
    for(let i=0;i<500;i++){if(test())return;await wait(30)}
    throw Error('Production library check timed out: '+document.body.innerText.slice(-4000));
  }
  function click(text:string):void{
    const button=[...document.querySelectorAll('button')].find(x=>x.innerText===text);
    if(!button||button.disabled)throw Error('Production library check: unavailable '+text);
    button.click();
  }
  const picture=()=>document.querySelector<HTMLImageElement>('dialog[open] .viewer-image');
  await until(()=>document.body.innerText.includes('3 matching photos'));
  await until(()=>[...document.querySelectorAll<HTMLImageElement>('.production-library .thumbnail img')].length===3&&[...document.querySelectorAll<HTMLImageElement>('.production-library .thumbnail img')].every(x=>x.naturalWidth>0));
  if(!document.body.innerText.includes('Choose files for import intent'))throw Error('Native chooser not advertised');
  const transfer=new DataTransfer();
  transfer.items.add(new File([], 'named-only-drop.jpg',{type:'image/jpeg'}));
  window.dispatchEvent(new DragEvent('drop',{dataTransfer:transfer,bubbles:true,cancelable:true}));
  await until(()=>!!document.querySelector('.import-intent[open]')&&document.body.innerText.includes('named-only-drop.jpg'));
  if(!document.body.innerText.includes('No bytes were read'))throw Error('Drop intent misrepresents execution');
  click('Dismiss without importing');
  await client.command('probe');
  const jpeg=document.querySelector<HTMLButtonElement>('.photo-button[aria-label*="; jpeg;"]');
  const raw=document.querySelector<HTMLButtonElement>('.photo-button[aria-label*="; orf;"]');
  if(!jpeg||!raw)throw Error('Licensed RAW and JPEG fixtures not visible');
  jpeg.click();raw.dispatchEvent(new MouseEvent('click',{bubbles:true,ctrlKey:true}));
  await until(()=>document.body.innerText.includes('Clear 2 selected'));
  click('List');await until(()=>!!document.querySelector('.grid-viewport.list'));
  click('Grid');click('Open selected');await until(()=>!!picture()?.naturalWidth);
  const details=[...document.querySelectorAll<HTMLDetailsElement>('dialog details')].find(x=>x.querySelector('summary')?.innerText.startsWith('Expand RAW/JPEG'));
  if(!details)throw Error('Pair expansion unavailable');
  details.open=true;click('Use selected RAW and JPEG');
  await until(()=>[...details.querySelectorAll('input')].every(x=>!!x.value));
  click('Pair these independent pictures');
  await until(()=>[...document.querySelectorAll('button')].some(x=>x.innerText.startsWith('Open RAW:')));
  const openRaw=[...document.querySelectorAll('button')].find(x=>x.innerText.startsWith('Open RAW:'));
  if(!openRaw)throw Error('Paired RAW missing');openRaw.click();
  await until(()=>!!picture()?.naturalWidth&&document.body.innerText.includes('RAW preview'));
  await client.command('probe');
  click('Zoom in');await until(()=>document.body.innerText.includes('Zoom 150%'));
  const original=document.querySelector<HTMLAnchorElement>('dialog a[download]');
  if(!original)throw Error('Original link absent');
  const response=await fetch(original.href);
  if(!response.ok||response.headers.get('Content-Type')!=='application/octet-stream')throw Error('Original RAW not served unchanged');
  const data=await response.arrayBuffer();
  const rawPage=await client.library.browse(new URLSearchParams({format:'orf'}));
  const rawPhoto=rawPage.items[0];if(!rawPhoto||rawPage.total!==1)throw Error('RAW source observation missing');
  const files=await client.library.files(rawPhoto.id);
  const observed=files.files.find(x=>x.id===rawPhoto.fileId);
  const digest=[...new Uint8Array(await crypto.subtle.digest('SHA-256',data))].map(x=>x.toString(16).padStart(2,'0')).join('');
  if(!observed||observed.sha256!==digest)throw Error('Native original bytes differ from scanned source');
  const sourceDetails=[...document.querySelectorAll<HTMLDetailsElement>('dialog details')].find(x=>x.querySelector('summary')?.innerText.startsWith('Source details'));
  if(!sourceDetails)throw Error('Native source inspector missing');sourceDetails.open=true;
  await until(()=>!!sourceDetails.querySelector('pre')?.textContent?.includes('E-P3'));
  await client.command('probe');
  await until(()=>document.body.innerText.includes('Unpair without changing either picture'));
  click('Unpair without changing either picture');
  await until(()=>document.body.innerText.includes('pairing controls (0)'));
  click('Close viewer');
  await client.command('probe');
  const input=document.querySelector<HTMLInputElement>('input[type=search]');
  if(!input)throw Error('Global search missing');
  input.value='licensed-olympus';input.dispatchEvent(new Event('input',{bubbles:true}));
  await until(()=>document.body.innerText.includes('1 matching photos'));
  input.value='';input.dispatchEvent(new Event('input',{bubbles:true}));
  await until(()=>document.body.innerText.includes('3 matching photos'));
  await client.command('probe');
  click('Details');click('Timeline');click('Folders');click('Grid');
  click('Manage sources and scans');
  await until(()=>!!document.querySelector<HTMLDetailsElement>('[data-library-settings]')?.open);
  await client.command('probe');
  await wait(1800);
  if(!document.querySelector<HTMLDetailsElement>('[data-library-settings]')?.open||!document.body.innerText.includes('Clear 2 selected'))throw Error('Invalidation discarded native UI state');
  await client.command('desktop/quit');
}
