import type {Client} from './api';

type Until=(test:()=>boolean,label?:string)=>Promise<void>;
type Click=(text:string)=>void;
const wait=()=>new Promise(resolve=>setTimeout(resolve,60));
function panel(workspace:'add'|'sources'='add'):HTMLDetailsElement{
  document.querySelector<HTMLButtonElement>(workspace==='sources'?'[data-manage-sources]':'[data-open-task="sources"]')?.click();
  const element=document.querySelector<HTMLDetailsElement>('[data-discovery]');
  if(!element)throw Error('Native discovery panel missing');
  element.open=true;
  const manager=element.querySelector<HTMLDetailsElement>('[data-source-manager]');if(manager)manager.open=true;
  return element;
}
function consent(scope:Element,prefix:string):void{
  const input=[...scope.querySelectorAll('label')].find(x=>x.textContent?.trim().startsWith(prefix))?.querySelector<HTMLInputElement>('input[type=checkbox]');
  if(!input)throw Error('Native discovery consent missing: '+prefix);
  if(!input.checked)input.click();
}
export async function checkUnmanagedScan(client:Client,until:Until,click:Click):Promise<void>{
  const view=panel(),roots=(await client.library.roots()).roots;
  if(roots.some(root=>root.kind==='managed'))throw Error('Guided native scan must start without managed storage');
  const root=roots.find(root=>root.active&&root.kind==='reference'&&root.files>0);
  if(!root)throw Error('Native reference scan fixture missing');
  const previous=new Set((await client.library.scans()).scans.map(scan=>scan.id));
  view.querySelector<HTMLButtonElement>('[data-add-flow="scan"]')!.click();
  await until(()=>!!view.querySelector(`[data-scan-source] option[value="${root.id}"]`));
  const source=view.querySelector<HTMLSelectElement>('[data-scan-source]')!;
  source.value=root.id;source.dispatchEvent(new Event('change',{bubbles:true}));
  await until(()=>!view.querySelector<HTMLButtonElement>('[data-start-guided-scan]')?.disabled);
  click('Scan selected folder');
  await until(()=>!!view.querySelector('[data-intake-step="scan-progress"]'));
  let completed=false;
  const deadline=Date.now()+15000;
  while(Date.now()<deadline){
    const scan=(await client.library.scans()).scans.find(item=>item.rootId===root.id&&!previous.has(item.id));
    if(scan&&['failed','completed_with_errors','cancelled'].includes(scan.state))throw Error('Native unmanaged guided scan did not complete: '+scan.state);
    if(scan?.state==='completed'&&(await client.library.job(scan.id)).job.state==='completed'){completed=true;break}
    await wait();
  }
  if(!completed)throw Error('Native unmanaged guided scan did not settle');
  if((await client.library.roots()).roots.some(root=>root.kind==='managed'))throw Error('Native guided scan implicitly converted storage');
}
export async function configureManagedDiscovery(client:Client,until:Until,click:Click):Promise<void>{
  const view=panel('sources');
  await until(()=>view.dataset.sourceWorkspace==='sources');
  await until(()=>view.textContent?.includes('Use native-managed as managed destination')===true);
  const before=await client.library.roots();
  if(before.roots.some(x=>x.kind==='managed'))throw Error('Native discovery should start without managed storage');
  consent(view,'I approve the selected directory role change');
  await until(()=>![...view.querySelectorAll<HTMLButtonElement>('button')].find(x=>x.innerText==='Use native-managed as managed destination')?.disabled);
  click('Use native-managed as managed destination');
  await until(()=>view.textContent?.includes('Default managed destination')===true);
  const after=await client.library.roots();
  if(!after.roots.some(x=>x.name==='native-managed'&&x.kind==='managed'&&x.default))throw Error('Native managed root choice was not persisted');
  await until(()=>!!document.querySelector('.photo-button[aria-label*="; JPEG;"]')&&!!document.querySelector('.photo-button[aria-label*="; ORF;"]'));
  const clear=document.querySelector<HTMLButtonElement>('[data-clear-photo-selection]');
  if(!clear)throw Error('Native discovery selection control missing');
  if(document.querySelector('[data-selection-count]')?.getAttribute('data-selection-count')!=='0')click(clear.textContent!.trim());
  await until(()=>document.querySelector('[data-selection-count]')?.getAttribute('data-selection-count')==='0');
}
export async function checkDiscovery(client:Client,until:Until,click:Click):Promise<void>{
  const view=panel();
  view.querySelector<HTMLButtonElement>('[data-add-flow="scan"]')!.click();
  await until(()=>view.textContent?.includes('Discover / rescan native-undiscovered')===true);
  const root=(await client.library.roots()).roots.find(x=>x.name==='native-undiscovered');
  if(!root||root.kind!=='reference')throw Error('Second unmanaged discovery missing');
  const source=view.querySelector<HTMLSelectElement>('[data-scan-source]');
  if(!source)throw Error('Guided scan source missing');
  source.value=root.id;source.dispatchEvent(new Event('change',{bubbles:true}));
  await until(()=>!view.querySelector<HTMLButtonElement>('[data-start-guided-scan]')?.disabled);
  click('Scan selected folder');
  await until(()=>view.querySelector('[data-intake-step="scan-progress"]')!==null);
  let photo='';
  const deadline=Date.now()+15000;
  while(Date.now()<deadline){
    const page=await client.library.browse(new URLSearchParams({root:root.id}));
    const scan=(await client.library.scans()).scans.find(x=>x.rootId===root.id);
    if(page.total===1&&scan?.state==='completed'&&(await client.library.job(scan.id)).job.state==='completed'){photo=page.items[0]?.id??'';break}
    await wait();
  }
  if(!photo)throw Error('Native discovery did not settle: '+JSON.stringify({root:(await client.library.roots()).roots.find(x=>x.id===root.id),scan:(await client.library.scans()).scans.find(x=>x.rootId===root.id),page:(await client.library.browse(new URLSearchParams({root:root.id}))).total,alerts:[...view.querySelectorAll('[role=alert]')].map(x=>x.textContent)}));
  view.querySelector<HTMLButtonElement>('[data-add-flow="copy"]')!.click();
  const query=document.querySelector<HTMLInputElement>('input[type=search]');
  if(!query)throw Error('Native global search missing');
  query.value='phase18-discovery-copy';query.dispatchEvent(new Event('input',{bubbles:true}));
  await until(()=>!!document.querySelector(`.photo-button[data-photo-id="${photo}"]`));
  document.querySelector<HTMLButtonElement>(`.photo-button[data-photo-id="${photo}"]`)!.click();
  await until(()=>view.textContent?.includes('phase18-discovery-copy.jpg')===true&&!![...view.querySelectorAll<HTMLInputElement>('input[type=checkbox]')].find(x=>x.checked&&x.closest('label')?.textContent?.includes('phase18-discovery-copy.jpg')));
  const before=await client.library.files(photo);
  if(before.files.length!==1)throw Error('Discovery copied before import');
  async function importSelection(reuse:boolean):Promise<void>{
    click('Preview import of selected discoveries');
    await until(()=>!!view.querySelector('[aria-label="Managed import preview"]'));
    if(reuse&&!view.textContent?.includes('Reuse verified managed file'))throw Error('Repeated native import did not offer verified reuse');
    const button=[...view.querySelectorAll<HTMLButtonElement>('button')].find(x=>x.innerText==='Import selected discoveries into managed storage');
    if(!button?.disabled)throw Error('Unapproved discovery import enabled');
    consent(view,'I approve these exact copies/reuses');
    await until(()=>!button.disabled);
    const previous=new Set((await client.library.operations()).operations.map(x=>x.id));
    click('Import selected discoveries into managed storage');
    let completed='';
    const deadline=Date.now()+15000;
    while(Date.now()<deadline){
      const current=(await client.library.operations()).operations.find(x=>!previous.has(x.id));
      if(current?.state==='needs_review')throw Error('Native discovery import failed: '+current.error);
      if(current?.state==='completed'&&current.jobState==='completed'){completed=current.id;break}
      await wait();
    }
    if(!completed)throw Error('Native discovery import did not settle');
    await until(()=>view.textContent?.includes(`Import ${completed}: completed`)===true,`discovery import ${completed} completed text`);
  }
  await importSelection(false);
  const copied=await client.library.files(photo);
  if(copied.files.length!==2||copied.files.some(x=>x.sha256!==before.files[0]?.sha256))throw Error('Native import lost identity or bytes');
  await importSelection(true);
  if((await client.library.files(photo)).files.length!==2)throw Error('Native repeated import created an extra copy');
}
