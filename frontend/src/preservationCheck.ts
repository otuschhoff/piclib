import type {Client} from './api';

export async function checkPreservation(client:Client,until:(test:()=>boolean)=>Promise<void>,click:(text:string)=>void):Promise<void>{
  const wait=()=>new Promise(resolve=>setTimeout(resolve,30));
  async function settled(id:string,state:string):Promise<void>{
    const deadline=Date.now()+15000;
    while(Date.now()<deadline){
      const op=(await client.library.operations()).operations.find(item=>item.id===id);
      if(op?.state==='needs_review')throw Error('Native metadata reconciliation failed: '+op.error);
      if(op?.state===state&&op.jobId&&(await client.library.job(op.jobId)).job.state==='completed')return;
      await wait();
    }
    throw Error('Native metadata did not settle: '+id+' '+state);
  }
  function consent(scope:Element,text:string):void{
    const input=[...scope.querySelectorAll('label')].find(label=>label.textContent?.includes(text))?.querySelector<HTMLInputElement>('input[type=checkbox]');
    if(!input)throw Error('Native preservation approval missing: '+text);
    if(!input.checked)input.click();
  }
  const search=document.querySelector<HTMLInputElement>('input[type=search]');
  if(!search)throw Error('Native preservation global search unavailable');
  search.value='Native migration fixture';search.dispatchEvent(new Event('input',{bubbles:true}));
  await until(()=>document.body.innerText.includes('1 matching photos'));
  const photo=(await client.library.browse(new URLSearchParams({q:search.value}))).items[0];
  if(!photo)throw Error('Owned managed preservation fixture missing');
  await until(()=>!!document.querySelector(`.photo-button[data-photo-id="${photo.id}"]`));
  const button=document.querySelector<HTMLButtonElement>(`.photo-button[data-photo-id="${photo.id}"]`)!;button.click();
  click('Open selected');
  await until(()=>!!document.querySelector('dialog [data-metadata-sync]'));
  const advanced=document.querySelector<HTMLDetailsElement>('dialog [data-viewer-advanced]');
  if(!advanced)throw Error('Native advanced photo details unavailable');
  advanced.open=true;
  const sync=document.querySelector<HTMLDetailsElement>('dialog [data-metadata-sync]')!;sync.open=true;
  await until(()=>sync.querySelector<HTMLInputElement>('input')?.value===photo.fileId);
  const media='/api/v1/media/files/'+encodeURIComponent(photo.fileId)+'/original?revision='+encodeURIComponent(photo.sourceRevision);
  async function original():Promise<string>{
    const response=await fetch(media);if(!response.ok)throw Error('Native preservation original unavailable');
    return [...new Uint8Array(await crypto.subtle.digest('SHA-256',await response.arrayBuffer()))].map(x=>x.toString(16).padStart(2,'0')).join('');
  }
  const before=await original();
  [...sync.querySelectorAll<HTMLButtonElement>('button')].find(x=>x.innerText==='Preview metadata conflicts without writing')!.click();
  await until(()=>!!sync.querySelector('[aria-label="Metadata synchronization conflict preview"]'));
  if(await original()!==before)throw Error('Native metadata preview mutated original bytes');
  const apply=[...sync.querySelectorAll<HTMLButtonElement>('button')].find(x=>x.innerText==='Approve recoverable metadata synchronization');
  if(!apply?.disabled)throw Error('Native metadata synchronization enabled without consent');
  consent(sync,'I approve this exact target');consent(sync,'I reviewed current/proposed values');
  await until(()=>!apply.disabled);apply.click();
  let operation='';const deadline=Date.now()+15000;
  while(Date.now()<deadline){
    const op=(await client.library.operations()).operations.find(item=>item.mode==='metadata-sync');
    if(op){operation=op.id;break}await wait();
  }
  if(!operation)throw Error('Native metadata operation was not queued');
  await settled(operation,'completed');
  if(await original()!==before)throw Error('Native sidecar synchronization changed JPEG source');
  await client.library.undoOperation({id:operation,confirmed:true});await settled(operation,'undone');
  click('Close viewer');
  const panel=document.querySelector<HTMLDetailsElement>('[data-preservation]');if(!panel)throw Error('Native preservation panel unavailable');panel.open=true;
  const queue=[...panel.querySelectorAll<HTMLButtonElement>('button')].find(x=>x.innerText==='Queue portable export');
  if(!queue?.disabled)throw Error('Native export lacked unchanged-private-metadata disclosure gate');
  consent(panel,'I explicitly approve disclosure');await until(()=>!queue.disabled);click('Queue portable export');
  let anchor:HTMLAnchorElement|null=null;
  const exportDeadline=Date.now()+15000;
  while(Date.now()<exportDeadline){
    if(![...panel.querySelectorAll<HTMLButtonElement>('button')].find(x=>x.innerText==='Refresh export progress')?.disabled)click('Refresh export progress');await wait();
    anchor=[...panel.querySelectorAll('a')].find(a=>a.innerText==='Download portable archive')??null;
    if(anchor)break;
  }
  if(!anchor)throw Error('Native durable export did not publish archive');
  const archive=await fetch(anchor.href);if(!archive.ok||(await archive.arrayBuffer()).byteLength<512)throw Error('Native portable archive download failed');
  const exportID=new URL(anchor.href).pathname.split('/').at(-2);if(!exportID)throw Error('Native export identity missing');
  let copiesSettled=false;const copiesDeadline=Date.now()+15000;
  while(Date.now()<copiesDeadline){
    const status=await client.library.portableExport(exportID);
    if(status.jobs.some(job=>job.failed))throw Error('Native export file job failed');
    if(status.jobs.every(job=>job.state==='completed')){copiesSettled=true;break}await wait();
  }
  if(!copiesSettled)throw Error('Native export copied bytes but did not settle jobs');
  const backup=[...panel.querySelectorAll<HTMLButtonElement>('button')].find(x=>x.innerText==='Create verified private backup');
  if(!backup?.disabled)throw Error('Native private backup lacked separate consent');
  consent(panel,'I approve copying private catalog data');await until(()=>!backup.disabled);click('Create verified private backup');
  await until(()=>[...panel.querySelectorAll('a')].some(a=>a.innerText==='Download private backup'));
  click('Verify archive and isolated restore');
  await until(()=>panel.textContent?.includes('archived components')===true);
  const inventories=await client.library.preservationArtifacts();
  if(inventories.backups.length!==1||inventories.exports.length!==1)throw Error('Native preservation artifacts were not durable/discoverable');
  click('Refresh saved exports and private backups');
  await until(()=>panel.textContent?.includes('Inspect saved export')===true);
  const discard=[...panel.querySelectorAll<HTMLButtonElement>('button')].find(x=>x.innerText==='Discard private backup artifact');
  if(!discard?.disabled)throw Error('Native artifact deletion lacks explicit approval');
  consent(panel,'I separately approve permanent deletion');await until(()=>!discard.disabled);click('Discard private backup artifact');
  await until(()=>!panel.textContent?.includes('Discard private backup artifact'));
  if((await client.library.preservationArtifacts()).backups.length)throw Error('Native confirmed archive deletion failed');
}
