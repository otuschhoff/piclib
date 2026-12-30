import type {Client} from './api';
import {checkCatalogViews} from './viewCheck';
import {checkNormalizedMigration} from './migrationCheck';
import {checkPreservation} from './preservationCheck';
import {checkDiscovery,checkUnmanagedScan,configureManagedDiscovery} from './discoveryCheck';
import {checkNativeRemoteAccess} from './accessCheck';
import {checkTakeoutCollections} from './collectionCheck';
import {checkNativeArchives} from './archiveCheck';
import {checkNativeDriveSettings} from './driveCheck';
import {checkNativeStatistics} from './statisticsCheck';
import {checkNativeTags} from './tagCheck';

function showViewerAdvanced():void{
  const panel=document.querySelector<HTMLDetailsElement>('[data-viewer-advanced]');
  if(!panel)throw Error('Native advanced photo details unavailable');
  panel.open=true;
}

export async function checkProductionLibrary(client:Client):Promise<void>{
  const wait=(ms:number)=>new Promise(resolve=>setTimeout(resolve,ms));
  let step='initial library load';
  async function until(test:()=>boolean,label?:string):Promise<void>{
    const deadline=Date.now()+15000;
    while(Date.now()<deadline){if(test())return;await wait(30)}
    throw Error('Production library check timed out after '+(label??step)+': '+document.body.innerText.slice(-4000));
  }
  function click(text:string):void{
    const button=[...document.querySelectorAll('button')].find(x=>x.textContent?.trim()===text||x.getAttribute('aria-label')===text);
    if(!button||button.disabled)throw Error('Production library check: unavailable '+text);
    for(let parent=button.parentElement;parent;parent=parent.parentElement)if(parent instanceof HTMLDetailsElement)parent.open=true;
    step=text;button.click();
  }
  async function task(section:string):Promise<void>{
    const button=document.querySelector<HTMLButtonElement>(`[data-open-task="${section}"]`);
    if(!button)throw Error('Native task navigation missing: '+section);
    button.click();await until(()=>document.querySelector<HTMLElement>(`[data-tool-section="${section}"]`)?.hidden===false);
  }
  const picture=()=>document.querySelector<HTMLImageElement>('dialog[open] .viewer-image');
  await checkNativeRemoteAccess(client);
  await checkNativeDriveSettings(client);
  await checkNativeStatistics(client);
  await checkNativeTags(client);
  const gridBox=document.querySelector('.grid-viewport')?.getBoundingClientRect();
  const barBottom=document.querySelector('.application-bar')?.getBoundingClientRect().bottom;
  if(!gridBox||barBottom===undefined||innerHeight<=barBottom||gridBox.height/(innerHeight-barBottom)<.7||document.documentElement.scrollWidth>innerWidth)throw Error('Native photo-first shell failed height/overflow gate: '+JSON.stringify({gridHeight:gridBox?.height,barBottom,width:innerWidth,height:innerHeight,scrollWidth:document.documentElement.scrollWidth}));
  if(document.querySelector('.library-views'))throw Error('Native shell restored obsolete browsing modes');
  document.querySelector<HTMLButtonElement>('[data-open-tools]')!.click();
  await until(()=>!document.querySelector<HTMLElement>('.workflow-sheet')?.hidden);
  await until(()=>document.body.innerText.includes('3 matching photos'));
  await until(()=>[...document.querySelectorAll<HTMLImageElement>('.production-library .thumbnail img')].length===3&&[...document.querySelectorAll<HTMLImageElement>('.production-library .thumbnail img')].every(x=>x.naturalWidth>0));
  if(document.querySelector<HTMLElement>('[data-discovery]')?.dataset.sourceWorkspace!=='sources')throw Error('Native Sources navigation mixed with Add photos');
  const transfer=new DataTransfer();
  transfer.items.add(new File([], 'named-only-drop.jpg',{type:'image/jpeg'}));
  window.dispatchEvent(new DragEvent('drop',{dataTransfer:transfer,bubbles:true,cancelable:true}));
  await until(()=>!!document.querySelector('.import-intent[open]')&&document.body.innerText.includes('named-only-drop.jpg'));
  if(!document.body.innerText.includes('No bytes were read'))throw Error('Drop intent misrepresents execution');
  click('Dismiss without importing');
  await client.command('probe');
  const jpeg=document.querySelector<HTMLButtonElement>('.photo-button[aria-label*="; JPEG;"]');
  const raw=document.querySelector<HTMLButtonElement>('.photo-button[aria-label*="; ORF;"]');
  if(!jpeg||!raw)throw Error('Licensed RAW and JPEG fixtures not visible');
  await until(()=>!document.querySelector<HTMLButtonElement>('[data-select-all-matching]')?.disabled);
  document.querySelector<HTMLButtonElement>('[data-select-all-matching]')!.click();
  await until(()=>document.querySelector('[data-selection-count="3"]')!==null);
  click('Clear 3 selected');
  document.querySelector('#photo-library-grid')!.dispatchEvent(new KeyboardEvent('keydown',{key:'a',metaKey:true,bubbles:true,cancelable:true}));
  await until(()=>document.querySelectorAll('.photo-cell[aria-selected="true"]').length===3);
  jpeg.click();raw.dispatchEvent(new MouseEvent('click',{bubbles:true,ctrlKey:true}));
  await until(()=>document.body.innerText.includes('Clear 2 selected'));
  click('Open selected');await until(()=>!!picture()?.naturalWidth);
  showViewerAdvanced();
  const details=[...document.querySelectorAll<HTMLDetailsElement>('dialog details')].find(x=>x.querySelector('summary')?.innerText.startsWith('Expand RAW/JPEG'));
  if(!details)throw Error('Pair expansion unavailable');
  details.open=true;click('Use selected RAW and JPEG');
  await until(()=>[...details.querySelectorAll('input')].every(x=>!!x.value));
  click('Pair these independent pictures');
  await until(()=>[...document.querySelectorAll('button')].some(x=>x.innerText.startsWith('Open RAW:')));
  const openRaw=[...document.querySelectorAll('button')].find(x=>x.innerText.startsWith('Open RAW:'));
  if(!openRaw)throw Error('Paired RAW missing');step='Open RAW';openRaw.click();
  await until(()=>!!picture()?.naturalWidth&&(document.querySelector('[data-photo-overview]')?.textContent?.includes('ORF')??false));
  await client.command('probe');
  click('Zoom in');await until(()=>document.querySelector('.viewer-zoom-level')?.textContent?.trim()==='150%');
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
  await until(()=>!!sourceDetails.querySelector('pre')?.textContent?.  includes('E-M5'));
  const editor=[...document.querySelectorAll<HTMLDetailsElement>('dialog details')].find(x=>x.querySelector('summary')?.innerText==='Catalog metadata editor and provenance');
  if(!editor)throw Error('Catalog editor missing');editor.open=true;
  await until(()=>!!editor.querySelector('textarea'));
  function field(scope:Element,label:string,value:string):void{
    const element=[...scope.querySelectorAll('label')].find(x=>x.textContent?.startsWith(label))?.querySelector<HTMLInputElement|HTMLTextAreaElement|HTMLSelectElement>('input,textarea,select');
    if(!element)throw Error('Missing native field '+label);
    element.value=value;element.dispatchEvent(new Event(element.tagName==='SELECT'?'change':'input',{bubbles:true}));
  }
  field(editor,'Source precision','minute');field(editor,'Local date','2024-01-01T00:30');field(editor,'Original date text','2024-01-01T00:30');
  field(editor,'Explicit UTC offset','120');field(editor,'Source IANA timezone','');field(editor,'DST ambiguity','');
  field(editor,'Tags,','Native\nFixture');field(editor,'Rating','4');field(editor,'Latitude','0');field(editor,'Longitude','0');
  await until(()=>[...editor.querySelectorAll('button')].some(x=>x.innerText==='Save catalog metadata'&&!x.disabled));
  click('Save catalog metadata');
  await until(()=>editor.textContent?.includes('Catalog changes saved.')===true);
  const metadata=await client.library.metadata(rawPhoto.id);
  if(metadata.dateUTC!=='2023-12-31T22:30:00Z'||metadata.date?.precision!=='minute'||metadata.rating!==4||metadata.location?.latitude!==0)throw Error('Native metadata/date precision lost');
  field(editor,'Tags,','Native conflict draft');
  await client.library.editMetadata(rawPhoto.id,{expectedRevision:metadata.revision,expectedPolicyRevision:metadata.policyRevision,description:'Concurrent catalog edit',date:null,tags:null,rating:null,location:null,clear:[]});
  await wait(50);click('Save catalog metadata');
  await until(()=>editor.textContent?.includes('Revision conflict: draft preserved')===true);
  if(editor.querySelector('textarea')?.value!=='Native conflict draft')throw Error('Conflict discarded native draft');
  click('Use latest revision and keep draft');await wait(50);click('Save catalog metadata');
  await until(()=>editor.textContent?.includes('Catalog changes saved.')===true);
  const currentDescription=await client.library.description(rawPhoto.id);
  await client.library.editDescription(rawPhoto.id,{source:'Native conflict draft',expectedRevision:currentDescription.revision});
  await client.command('probe');
  await client.command('probe');
  const rawPairs=[...document.querySelectorAll<HTMLDetailsElement>('dialog details')].find(x=>x.querySelector('summary')?.innerText.startsWith('Expand RAW/JPEG'));
  if(!rawPairs)throw Error('RAW photo pairing details unavailable');
  rawPairs.open=true;
  await until(()=>document.body.innerText.includes('Unpair without changing either picture'));
  click('Unpair without changing either picture');
  await until(()=>document.body.innerText.includes('pairing controls (0)'));
  click('Close viewer');
  await checkUnmanagedScan(client,until,click);
  await configureManagedDiscovery(client,until,click);
  const restoredJPEG=document.querySelector<HTMLButtonElement>('.photo-button[aria-label*="; JPEG;"]'),restoredRAW=document.querySelector<HTMLButtonElement>('.photo-button[aria-label*="; ORF;"]');
  if(!restoredJPEG||!restoredRAW)throw Error('Original discovery selection unavailable after root configuration');
  restoredJPEG.click();restoredRAW.dispatchEvent(new MouseEvent('click',{bubbles:true,ctrlKey:true}));
  await until(()=>document.body.innerText.includes('Clear 2 selected'));
  await task('organize');
  const organizer=[...document.querySelectorAll<HTMLDetailsElement>('details')].find(x=>x.querySelector('summary')?.innerText.startsWith('Organization and naming preview'));
  if(!organizer)throw Error('Organization preview missing');organizer.open=true;
  click('Refresh authorized destinations');
  await until(()=>[...organizer.querySelectorAll('button')].some(x=>x.innerText==='Generate organization preview'&&!x.disabled));
  click('Generate organization preview');
  await until(()=>organizer.textContent?.includes('Read-only preview generated.')===true);
  if(!organizer.textContent?.includes('2023-12-31 - 22-30-00 - Native conflict draft'))throw Error('Native UTC naming preview incorrect');
  if([...organizer.querySelectorAll('button')].some(x=>x.innerText==='Apply'))throw Error('Unsafe Apply advertised');
  click('Recheck preview without changing files');
  await until(()=>organizer.textContent?.includes('Preview rechecked:')===true);
  const current=await client.library.metadata(rawPhoto.id);
  await client.library.editMetadata(rawPhoto.id,{expectedRevision:current.revision,expectedPolicyRevision:current.policyRevision,description:'Native final catalog description',date:null,tags:null,rating:null,location:null,clear:[]});
  click('Recheck preview without changing files');
  await until(()=>organizer.textContent?.includes('Preview is stale')===true);
  await client.command('probe');
  const input=document.querySelector<HTMLInputElement>('input[type=search]');
  if(!input)throw Error('Global search missing');
  step='search licensed-olympus';input.value='licensed-olympus';input.dispatchEvent(new Event('input',{bubbles:true}));
  await until(()=>document.body.innerText.includes('1 matching photos'));
  step='clear search';input.value='';input.dispatchEvent(new Event('input',{bubbles:true}));
  await until(()=>document.body.innerText.includes('3 matching photos'));
  await client.command('probe');
  click('Open selected');await until(()=>!!picture()?.naturalWidth);click('Close viewer');await client.command('probe');
  document.querySelector<HTMLButtonElement>('[data-toggle-filters]')!.click();
  await until(()=>document.querySelector<HTMLElement>('.browse-filters')?.hidden===false);
  const sourceFilter=document.querySelector<HTMLSelectElement>('[data-source-filter]');
  if(!sourceFilter||sourceFilter.options.length<2)throw Error('Native grid source filter unavailable');
  document.querySelector<HTMLButtonElement>('[data-show-filtered-photos]')!.click();
  await until(()=>document.querySelector<HTMLElement>('.browse-filters')?.hidden===true);
  document.querySelector<HTMLButtonElement>('[data-open-tools]')!.click();
  await until(()=>!!document.querySelector<HTMLDetailsElement>('[data-source-manager]')?.open);
  await client.command('probe');
  await wait(1800);
  if(!document.querySelector<HTMLDetailsElement>('[data-source-manager]')?.open||!document.body.innerText.includes('Clear 2 selected'))throw Error('Invalidation discarded native UI state');
  await task('organize');await checkCatalogOrganization(client,rawPhoto.id,until,click,field,wait);
  await client.command('probe');
  await task('sources');await checkVerifiedImport(client,until,click,field,wait);
  await client.command('probe');
  await checkCatalogViews(client,until,click,field);
  await client.command('probe');
  await task('advanced');await checkNormalizedMigration(client,until,click,field);
  await client.command('probe');
  await checkPreservation(client,until,click);
  await task('sources');await checkDiscovery(client,until,click);
  await checkTakeoutCollections(client,until,click,field);
  await checkNativeArchives(client,until,click,field);
  await client.command('desktop/quit');
}

async function checkVerifiedImport(client:Client,until:(test:()=>boolean)=>Promise<void>,click:(text:string)=>void,field:(scope:Element,label:string,value:string)=>void,wait:(ms:number)=>Promise<unknown>):Promise<void>{
  document.querySelector<HTMLButtonElement>('[data-add-flow="copy"]')?.click();
  const panel=document.querySelector<HTMLDetailsElement>('[data-file-operations]');
  if(!panel)throw Error('Verified import/recovery panel missing');
  panel.open=true;
  const writeConsent=panel.querySelector<HTMLDetailsElement>('[data-write-consent]');
  if(!writeConsent)throw Error('Native managed write consent controls missing');
  writeConsent.open=true;
  const recoveryDetails=panel.querySelector<HTMLDetailsElement>('[data-import-recovery]');if(recoveryDetails)recoveryDetails.open=true;
  await until(()=>[...panel.querySelectorAll('label')].some(x=>x.textContent?.includes('native-managed')));
  const roots=await client.library.operationRoots(),destination=roots.roots.find(x=>x.root.name==='native-managed');
  if(!destination)throw Error('Synthetic native managed root missing');
  const consent=[...writeConsent.querySelectorAll('label')].find(x=>x.textContent?.includes(`(${destination.root.id},`))?.querySelector<HTMLInputElement>('input');
  if(!consent||consent.checked||destination.writeApproved)throw Error('Write authority must start unapproved');
  if(!consent.matches(':enabled'))throw Error('Native managed write consent is unavailable');
  consent.click();
  await until(()=>{
    const error=panel.querySelector(':scope > [role=alert]');
    if(error)throw Error('Native write consent failed: '+error.textContent);
    // The enabled fieldset alone can still be the pre-click DOM before Svelte flushes.
    return panel.querySelector(':scope > [role=status]')?.textContent?.startsWith('Destination consent updated.')===true&&consent.checked&&consent.matches(':enabled');
  });
  if(!(await client.library.operationRoots()).roots.find(x=>x.root.id===destination.root.id)?.writeApproved)throw Error('Native explicit write consent not saved');
  const jpeg=(await client.library.browse(new URLSearchParams({format:'jpeg'}))).items.find(x=>x.format==='jpeg');
  if(!jpeg)throw Error('Synthetic JPEG unavailable');
  const original=await fetch('/api/v1/media/files/'+encodeURIComponent(jpeg.fileId)+'/original?revision='+encodeURIComponent(jpeg.sourceRevision));
  if(!original.ok)throw Error('Native staged fixture download failed: '+await original.text());
  const bytes=await original.arrayBuffer(),input=panel.querySelector<HTMLInputElement>('input[type=file]');
  if(!input)throw Error('Browser staging file control missing');
  const transfer=new DataTransfer();transfer.items.add(new File([bytes],'native-browser.jpg',{type:'image/jpeg'}));
  input.files=transfer.files;input.dispatchEvent(new Event('change',{bubbles:true}));
  field(panel,'Upload/resume ID','');
  await until(()=>![...panel.querySelectorAll<HTMLButtonElement>('button')].find(x=>x.innerText==='Stage or resume selected file')?.disabled);
  click('Stage or resume selected file');
  await until(()=>panel.textContent?.includes('Staging verified:')===true);
  field(panel,'Destination root',destination.root.id);
  field(panel,'Description','Native staged copy');
  field(panel,'Explicit import decision','separate');
  click('Inspect / prepare verified copy preview');
  await until(()=>!!panel.querySelector('[aria-label="Verified import preview"] input[type=checkbox]'));
  const apply=[...panel.querySelectorAll<HTMLButtonElement>('button')].find(x=>x.innerText==='Approve verified import copy');
  if(!apply?.disabled)throw Error('Unconfirmed native import unexpectedly enabled');
  panel.querySelector<HTMLInputElement>('[aria-label="Verified import preview"] input[type=checkbox]')!.click();
  await until(()=>!apply.disabled);
  click('Approve verified import copy');
  await until(()=>panel.textContent?.includes('Verified copy queued:')===true);
  let operation='';
  const deadline=Date.now()+20000;
  while(Date.now()<deadline){
    const list=await client.library.operations(),op=list.operations[0];
    if(op?.state==='needs_review')throw Error('Native staged publication failed: '+op.error);
    if(op?.state==='completed'){operation=op.id;break}
    await wait(50);
  }
  if(!operation)throw Error('Native verified copy did not complete');
  click('Refresh operations and write grants');
  await until(()=>panel.textContent?.includes(operation)===true);
  const recovery=panel.querySelector<HTMLElement>('[aria-label="File operation recovery"]');
  if(!recovery)throw Error('Recovery controls missing');
  recovery.querySelector<HTMLInputElement>('input[type=checkbox]')!.click();
  const row=[...recovery.querySelectorAll<HTMLDetailsElement>('details')].find(x=>x.querySelector('summary')?.textContent?.includes(operation));
  if(!row)throw Error('Published native operation missing');row.open=true;
  await until(()=>![...row.querySelectorAll<HTMLButtonElement>('button')].find(x=>x.innerText==='Queue conditional undo / restore')?.disabled);
  click('Queue conditional undo / restore');
  await until(()=>panel.textContent?.includes('undo undone:')===true);
  await checkDuplicateCleanup(client,panel,jpeg.id,jpeg.fileId,destination.root.id,until,click,field,wait);
  field(panel,'Upload/resume ID',panel.querySelector<HTMLInputElement>('input[placeholder="Blank creates a new session"]')?.value??'');
  const cleanup=[...panel.querySelectorAll('label')].find(x=>x.textContent?.includes('Discard only this private upload'))?.querySelector<HTMLInputElement>('input');
  if(!cleanup)throw Error('Explicit staging cleanup missing');cleanup.click();
  await until(()=>![...panel.querySelectorAll<HTMLButtonElement>('button')].find(x=>x.innerText==='Discard private staging')?.disabled);
  click('Discard private staging');
  await until(()=>panel.textContent?.includes('Private upload staging discarded')===true);
}

async function checkDuplicateCleanup(client:Client,panel:HTMLDetailsElement,keeperPhoto:string,keeperFile:string,root:string,until:(test:()=>boolean)=>Promise<void>,click:(text:string)=>void,field:(scope:Element,label:string,value:string)=>void,wait:(ms:number)=>Promise<unknown>):Promise<void>{
  field(panel,'Destination root',root);field(panel,'Description','Native exact review copy');
  click('Inspect / prepare verified copy preview');
  await until(()=>!!panel.querySelector('[aria-label="Verified import preview"] input[type=checkbox]'));
  panel.querySelector<HTMLInputElement>('[aria-label="Verified import preview"] input[type=checkbox]')!.click();
  await until(()=>![...panel.querySelectorAll<HTMLButtonElement>('button')].find(x=>x.innerText==='Approve verified import copy')?.disabled);
  click('Approve verified import copy');
  async function completed(mode:string,state:string):Promise<string>{
    const deadline=Date.now()+20000;
    while(Date.now()<deadline){
      const op=(await client.library.operations()).operations.find(x=>x.mode===mode);
      if(op?.state==='needs_review')throw Error('Native duplicate operation failed: '+op.error);
      if(op?.state===state)return op.id;
      await wait(50);
    }
    throw Error('Native duplicate operation did not reach '+mode+' '+state);
  }
  await completed('copy','completed');
  const copy=(await client.library.browse(new URLSearchParams({q:'Native exact review copy'}))).items[0];
  if(!copy)throw Error('Exact review imported copy missing');
  const originalFiles=await client.library.files(keeperPhoto);
  const keeper=originalFiles.files.find(x=>x.id===keeperFile);if(!keeper)throw Error('Native exact keeper missing');
  document.querySelector<HTMLButtonElement>('[data-open-task="duplicates"]')!.click();
  await until(()=>document.querySelector<HTMLElement>('[data-tool-section="duplicates"]')?.hidden===false);
  const review=document.querySelector<HTMLDetailsElement>('[data-duplicate-review]');if(!review)throw Error('Duplicate panel absent');review.open=true;
  await until(()=>![...review.querySelectorAll<HTMLButtonElement>('button')].find(x=>x.textContent?.trim()==='Refresh exact-copy groups')?.disabled);
  click('Refresh exact-copy groups');
  await wait(50);
  let group:HTMLButtonElement|undefined;
  await until(()=>{group=[...review.querySelectorAll<HTMLButtonElement>('button')].find(x=>x.textContent?.includes(keeper.sha256)&&!x.disabled);return !!group});
  if(!group)throw Error('Native exact group absent');group.click();
  await until(()=>review.querySelectorAll('.duplicate-members article').length>=2);
  const keep=review.querySelector<HTMLInputElement>(`input[name="duplicate-keeper"][value="${keeperFile}"]`);
  const remove=review.querySelector<HTMLInputElement>(`input[name="duplicate-remove"][value="${copy.fileId}"]`);
  if(!keep||!remove)throw Error('Exact copy locations not exposed');
  keep.click();
  await until(()=>!remove.disabled);
  remove.click();
  await until(()=>{const btn=[...review.querySelectorAll<HTMLButtonElement>('button')].find(x=>x.textContent?.trim()==='Compare metadata before cleanup');return !!btn&&!btn.disabled});
  click('Compare metadata before cleanup');await until(()=>review.textContent?.includes('Photo-preferred metadata comparison')===true);
  const retire=[...review.querySelectorAll<HTMLButtonElement>('button')].find(x=>x.textContent?.trim()==='Retire approved exact copy to recovery');
  if(!retire?.disabled)throw Error('Unapproved duplicate removal enabled');
  for(const label of review.querySelectorAll('label')){
    if(label.textContent?.includes('Approve moving only')||label.textContent?.includes('Separately approve this file removal'))label.querySelector<HTMLInputElement>('input')!.click();
  }
  await until(()=>!retire.disabled);click('Retire approved exact copy to recovery');
  const operation=await completed('exact-cleanup','completed');
  click('Open File recovery');
  await until(()=>document.querySelector<HTMLElement>('[data-tool-section="sources"]')?.hidden===false);
  click('Refresh operations and write grants');
  await until(()=>panel.textContent?.includes(operation)===true);
  const recovery=panel.querySelector<HTMLElement>('[aria-label="File operation recovery"]')!;
  const consent=recovery.querySelector<HTMLInputElement>('input[type=checkbox]')!;if(!consent.checked)consent.click();
  for(const row of recovery.querySelectorAll<HTMLDetailsElement>('details'))row.open=row.querySelector('summary')?.textContent?.includes(operation)??false;
  await until(()=>[...recovery.querySelectorAll<HTMLButtonElement>('button')].some(x=>x.innerText==='Queue conditional undo / restore'&&!x.disabled));
  const row=[...recovery.querySelectorAll<HTMLDetailsElement>('details')].find(x=>x.querySelector('summary')?.textContent?.includes(operation))!;
  const undo=[...row.querySelectorAll<HTMLButtonElement>('button')].find(x=>x.innerText==='Queue conditional undo / restore')!;undo.click();
  const deadline=Date.now()+20000;
  while(Date.now()<deadline){const op=(await client.library.operations()).operations.find(x=>x.id===operation);if(op?.state==='undone'){await checkSimilarityReview(client,copy.id,until,click,wait);return}if(op?.state==='needs_review')throw Error('Duplicate undo failed: '+op.error);await wait(50)}
  throw Error('Native duplicate restore did not complete');
}

async function checkSimilarityReview(client:Client,photo:string,until:(test:()=>boolean)=>Promise<void>,click:(text:string)=>void,wait:(ms:number)=>Promise<unknown>):Promise<void>{
  document.querySelector<HTMLButtonElement>('[data-open-task="duplicates"]')!.click();
  await until(()=>document.querySelector<HTMLElement>('[data-tool-section="duplicates"]')?.hidden===false);
  document.querySelector<HTMLButtonElement>('[data-review-mode="similar"]')!.click();
  await until(()=>!!document.querySelector<HTMLElement>('[aria-label="Perceptual similarity review"]')?.getBoundingClientRect().height);
  const review=document.querySelector<HTMLElement>('[aria-label="Perceptual similarity review"]');if(!review)throw Error('Native similarity review missing');
  click('Start / recheck similarity analysis');
  await until(()=>review.textContent?.includes('Reached the end')===true||!!review.querySelector('[role=alert]')||review.textContent?.includes('Page analyzed')===true);
  const rawPhotos=await client.library.browse(new URLSearchParams({format:'orf'})),rawFiles=new Set<string>();
  for(const p of rawPhotos.items){for(const f of (await client.library.files(p.id)).files)if(f.format==='orf')rawFiles.add(f.id)}
  for(const failure of review.querySelectorAll('[data-analysis-failures] li')){
    const match=/^File ([a-z0-9]+): similarity: render orientation is unknown$/.exec(failure.textContent??'');
    if(!match?.[1]||!rawFiles.has(match[1]))throw Error('Unexpected native descriptor failure: '+failure.textContent);
  }
  if(review.querySelector('[data-similarity-request-error]'))throw Error('Native analysis request failed: '+review.querySelector('[data-similarity-request-error]')?.textContent);
  const continuation=[...review.querySelectorAll<HTMLButtonElement>('button')].find(x=>x.innerText==='Analyze next bounded page')!;
  while(!continuation.disabled){continuation.click();await until(()=>review.textContent?.includes('Reached the end')===true||review.textContent?.includes('Page analyzed')===true);await wait(30)}
  click('Refresh photos');
  await until(()=>{
    const button=document.querySelector<HTMLButtonElement>(`.photo-button[data-photo-id="${photo}"]`);
    if(!button)return false;
    if(button.closest('.photo-cell')?.getAttribute('aria-selected')==='true')return true;
    button.click();return false;
  });
  const anchor=(await client.library.files(photo)).files.find(x=>x.status==='present');if(!anchor)throw Error('Native reviewed anchor missing');
  await until(()=>review.querySelector('[data-similarity-anchor-choice]')?.textContent?.endsWith('file '+anchor.id)===true);
  const expected=await client.library.similarityCandidates({fileId:anchor.id,after:'',limit:6});
  if(!expected.candidates.length)throw Error(`Native indexed copies did not match: anchor ${anchor.id}, examined ${expected.examined}, reranked ${expected.reranked}, more ${expected.more}`);
  await until(()=>![...review.querySelectorAll<HTMLButtonElement>('button')].find(x=>x.innerText==="Inspect selected picture's candidates")?.disabled);
  click("Inspect selected picture's candidates");
  await until(()=>review.querySelectorAll('article').length>0||!!review.querySelector('[data-similarity-request-error]'));
  if(review.querySelector('[data-similarity-request-error]'))throw Error('Native similarity candidate failure: '+review.querySelector('[data-similarity-request-error]')?.textContent);
  for(const image of review.querySelectorAll<HTMLImageElement>('img')){
    image.scrollIntoView({block:'center'});
    await until(()=>image.naturalWidth>0||!!review.querySelector('[data-similarity-preview-error]'));
    if(review.querySelector('[data-similarity-preview-error]'))throw Error('Native similarity preview failed: '+review.querySelector('[data-similarity-preview-error]')?.textContent);
  }
  await until(()=>[...review.querySelectorAll<HTMLButtonElement>('button')].find(button=>button.textContent==='Accept relationship suggestion')?.matches(':enabled')===true);
  click('Accept relationship suggestion');
  await until(()=>review.textContent?.includes('Review: accepted')===true);
  const candidates=await client.library.similarityCandidates({fileId:anchor.id,after:'',limit:6});
  if(!candidates.candidates.some(x=>x.reviewState==='accepted'))throw Error('Native accepted relationship was not persisted');
  await until(()=>[...review.querySelectorAll<HTMLButtonElement>('button')].find(button=>button.textContent==='Reject relationship suggestion')?.matches(':enabled')===true);
  click('Reject relationship suggestion');
  await until(()=>review.textContent?.includes('Review: rejected')===true);
}

async function checkCatalogOrganization(client:Client,photo:string,until:(test:()=>boolean)=>Promise<void>,click:(text:string)=>void,field:(scope:Element,label:string,value:string)=>void,wait:(ms:number)=>Promise<unknown>):Promise<void>{
  await client.command('probe');
  click('Open selected');
  await until(()=>!!document.querySelector<HTMLDetailsElement>('dialog .comments-panel'));
  await client.command('probe');
  // Open the RAW photo using the authoritative loaded grid, not a stale detached button.
  click('Close viewer');
  await client.command('probe');
  const raw=document.querySelector<HTMLButtonElement>('.photo-button[aria-label*="; ORF;"]');
  if(!raw)throw Error('Native organization RAW unavailable');
  raw.dispatchEvent(new MouseEvent('dblclick',{bubbles:true}));
  await until(()=>!!document.querySelector<HTMLDetailsElement>('dialog .comments-panel'));
  const panel=document.querySelector<HTMLDetailsElement>('dialog .comments-panel')!;panel.open=true;
  await client.command('probe');
  await until(()=>(panel.querySelectorAll('select').item(0)?.querySelectorAll('option').length??0)>1);
  panel.querySelector<HTMLButtonElement>('[data-comment-source]')!.click();await until(()=>!!panel.querySelector('textarea'));
  field(panel,'Comment source','**Native expedition** ![blocked](https://example.test/tracker.png)');
  await wait(50);
  await client.command('probe');
  click('Save comment');
  await until(()=>panel.textContent?.includes('Comment saved to catalog.')===true&&!!panel.querySelector('.comment strong'));
  if(panel.querySelector('.comment img'))throw Error('Markdown loaded a remote image');
  await client.command('probe');
  const state=await client.library.comments(photo);
  const saved=state.comments.find(c=>c.source.includes('Native expedition'));if(!saved)throw Error('Native comment missing');
  const edit=[...panel.querySelectorAll<HTMLButtonElement>('button')].find(x=>x.innerText==='Edit comment');if(!edit)throw Error('Comment edit missing');edit.click();
  await until(()=>panel.querySelector('h3')?.textContent==='Edit comment');
  panel.querySelector<HTMLButtonElement>('[data-comment-source]')!.click();await until(()=>!!panel.querySelector('textarea'));
  field(panel,'Comment source','Native retained comment draft');
  await client.library.comment({id:saved.id,photoId:photo,versionId:saved.versionId,source:'Concurrent native comment',format:'plain',expectedRevision:saved.revision,action:'edit'});
  await wait(50);click('Save comment');
  await until(()=>panel.textContent?.includes('Draft retained.')===true);
  if(panel.querySelector('textarea')?.value!=='Native retained comment draft')throw Error('Comment conflict lost draft');
  await client.command('probe');
  click('Refresh comments (keep draft)');
  await until(()=>panel.textContent?.includes('Concurrent native comment')===true);
  const reapply=[...panel.querySelectorAll<HTMLButtonElement>('button')].find(x=>x.innerText==='Use current revision for retained draft');
  if(!reapply)throw Error('Explicit conflict reapply unavailable');reapply.click();await wait(30);click('Save comment');
  await until(()=>panel.textContent?.includes('Comment saved to catalog.')===true);
  await client.command('probe');
  click('Close viewer');
  const album=await client.library.saveAlbum({id:'',parentId:'',kind:'manual',name:'Native album',description:'',rule:{search:'',format:'',year:'',minRating:null},position:0,expectedRevision:'',action:'save',photos:[]});
  client.invalidate();await until(()=>document.body.innerText.includes('Native album'));
  const target=document.querySelector<HTMLButtonElement>(`.albums-panel button[data-album-id="${CSS.escape(album.id)}"]`);if(!target)throw Error('Native album target absent');
  const transfer=new DataTransfer();transfer.setData('application/x-piclib-photo-ids',JSON.stringify([photo]));
  target.dispatchEvent(new DragEvent('drop',{dataTransfer:transfer,bubbles:true,cancelable:true}));
  await until(()=>{
    const error=document.querySelector('.albums-panel [role=alert]');
    if(error)throw Error('Native album drop: '+error.textContent);
    return document.body.innerText.includes('Album membership added')&&document.body.innerText.includes('1 matching photos');
  });
  const members=await client.library.albumMembers(album.id);if(members.photos.length!==1||members.photos[0]!==photo)throw Error('Native drop did not persist membership');
  click('All photos');await until(()=>document.body.innerText.includes('3 matching photos'));
  const group=document.querySelector<HTMLDetailsElement>('.group-versions');if(!group)throw Error('Grouping UI missing');group.open=true;
  click('Load grouping choices');await until(()=>[...group.querySelectorAll('button')].some(x=>x.innerText==='Preview version grouping'&&!x.disabled));
  click('Preview version grouping');await until(()=>group.textContent?.includes('Grouping preview')===true);
  const confirmation=group.querySelector<HTMLInputElement>('input[type=checkbox]');if(!confirmation)throw Error('Grouping conflict confirmation missing');confirmation.click();await wait(30);click('Confirm catalog version grouping');
  await until(()=>document.body.innerText.includes('2 matching photos')&&document.body.innerText.includes('Undo last grouping'));
  click('Open selected');
  await until(()=>document.querySelectorAll('dialog .versions-panel > ul > li').length>0);
  if(document.querySelectorAll('dialog .versions-panel > ul > li').length!==2)throw Error('First grouped viewer has wrong editions: '+document.querySelector('dialog h2')?.textContent+' '+[...document.querySelectorAll('dialog .versions-panel > ul > li > strong')].map(x=>x.textContent).join(','));
  showViewerAdvanced();
  const comparison=document.querySelector<HTMLDetailsElement>('dialog .versions-panel')!;comparison.open=true;
  for(const checkbox of comparison.querySelectorAll<HTMLInputElement>(':scope > ul input[type=checkbox]'))checkbox.click();
  await until(()=>comparison.querySelectorAll<HTMLImageElement>('.version-comparison img').length===2&&[...comparison.querySelectorAll<HTMLImageElement>('.version-comparison img')].every(x=>x.naturalWidth>0));
  await client.command('probe');
  click('Close viewer');
  click('Undo last grouping');await until(()=>document.body.innerText.includes('3 matching photos'));
  const restored=await client.library.editions(photo);if(restored.editions.length!==1)throw Error('Native grouping undo changed editions');
  const jpeg=document.querySelector<HTMLButtonElement>('.photo-button[aria-label*="; JPEG;"]');
  const rawAgain=document.querySelector<HTMLButtonElement>('.photo-button[aria-label*="; ORF;"]');
  if(!jpeg||!rawAgain)throw Error('Restored grouping selection unavailable');
  jpeg.click();rawAgain.dispatchEvent(new MouseEvent('click',{bubbles:true,ctrlKey:true}));
  await until(()=>document.body.innerText.includes('Clear 2 selected'));
  click('Load grouping choices');await until(()=>[...group.querySelectorAll('button')].some(x=>x.innerText==='Preview version grouping'&&!x.disabled));
  click('Preview version grouping');await until(()=>group.textContent?.includes('Grouping preview')===true);
  group.querySelector<HTMLInputElement>('input[type=checkbox]')!.click();await wait(30);click('Confirm catalog version grouping');
  await until(()=>document.body.innerText.includes('2 matching photos'));
  click('Open selected');await until(()=>document.querySelectorAll('dialog .versions-panel > ul > li').length>0);
  if(document.querySelectorAll('dialog .versions-panel > ul > li').length!==2)throw Error('Second grouped viewer has wrong editions: '+document.querySelector('dialog h2')?.textContent+' '+[...document.querySelectorAll('dialog .versions-panel > ul > li > strong')].map(x=>x.textContent).join(','));
  showViewerAdvanced();
  const versions=document.querySelector<HTMLDetailsElement>('dialog .versions-panel')!;versions.open=true;
  const rows=()=>[...versions.querySelectorAll<HTMLLIElement>(':scope > ul > li')];
  const identity=(row:HTMLLIElement)=>row.querySelector('strong')?.textContent?.split(' · ')[1]?.split(' ')[0];
  const edition=rows().find(x=>!x.querySelector('strong')?.textContent?.includes('(preferred)'))!;
  const editionID=identity(edition);
  if(!editionID)throw Error('Native edition identity missing');
  field(edition,'Version title','Native corrected edition');
  const press=(scope:Element,label:string)=>{const button=[...scope.querySelectorAll<HTMLButtonElement>('button')].find(x=>x.innerText===label);if(!button||button.disabled)throw Error('Unavailable version action '+label);button.click()};
  press(edition,'Save version title');await until(()=>versions.textContent?.includes('Version saved;')===true);
  const row=()=>rows().find(x=>identity(x)===editionID)!;
  await until(()=>![...row().querySelectorAll('button')].find(x=>x.innerText==='Prefer this version')?.disabled);
  press(row(),'Prefer this version');await until(()=>row().querySelector('strong')?.textContent?.includes('(preferred)')===true);
  const move=identity(rows()[0]!)===editionID?'Later edition':'Earlier edition';
  await until(()=>![...row().querySelectorAll('button')].find(x=>x.innerText===move)?.disabled);
  press(row(),move);await until(()=>identity(rows()[move==='Earlier edition'?0:1]!)===editionID);
  press(row(),'Detach version');await until(()=>!!versions.querySelector('[aria-label="Confirm version detach"]'));
  click('Confirm catalog detach');
  await until(()=>document.body.innerText.includes('3 matching photos')&&versions.textContent?.includes('Undo last detach')===true);
  click('Undo last detach');await until(()=>document.body.innerText.includes('2 matching photos')&&rows().length===2);
  const final=await client.library.editions((await client.library.browse(new URLSearchParams({format:'orf'}))).items[0]!.id);
  if(!final.editions.some(v=>v.id===editionID&&v.title==='Native corrected edition')||final.photo.preferredVersion!==editionID)throw Error('Native edition edits or detach undo lost identity');
  click('Close viewer');
}
