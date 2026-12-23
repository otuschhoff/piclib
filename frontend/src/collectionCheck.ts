import type {Client} from './api';

export async function checkTakeoutCollections(client:Client,until:(test:()=>boolean,label?:string)=>Promise<void>,click:(text:string)=>void,field:(scope:Element,label:string,value:string)=>void):Promise<void>{
  const intake=document.querySelector<HTMLDetailsElement>('[data-special-intake]');if(intake)intake.open=true;
  const panel=document.querySelector<HTMLDetailsElement>('[data-collections]');
  if(!panel)throw Error('Native mixed collection inspector missing');
  panel.open=true;
  const scopes=(await client.library.collections()).collections;
  for(const kind of ['ordinary','aperture','google_photos_takeout'])if(!scopes.some(scope=>scope.type===kind))throw Error('Native mixed parent missing '+kind);
  const scope=scopes.find(scope=>scope.type==='google_photos_takeout'&&scope.path==='Takeout/Google Photos');
  if(!scope)throw Error('Takeout wrapper incorrectly classified or inherited scope missing');
  await until(()=>!![...panel.querySelectorAll('option')].find(option=>option.value===scope.id),'Takeout collection option '+scope.id);
  field(panel,'Detected collection',scope.id);
  await until(()=>panel.textContent?.includes(scope.namespace)===true,'Takeout collection namespace '+scope.namespace);
  function consent(prefix:string):void{
    const checkbox=[...panel!.querySelectorAll('label')].find(label=>label.textContent?.trim().startsWith(prefix))?.querySelector<HTMLInputElement>('input[type=checkbox]');
    if(!checkbox)throw Error('Native Takeout consent missing: '+prefix);
    checkbox.click();
  }
  async function press(text:string):Promise<void>{
    await until(()=>[...panel!.querySelectorAll<HTMLButtonElement>('button')].some(button=>button.innerText===text&&!button.disabled),'Takeout button '+text);
    click(text);
  }
  consent('I approve this collection evidence');
  await press('Approve collection evidence');
  await until(()=>panel.textContent?.includes('Collection evidence approved')===true);
  consent('I approve this collection evidence');
  await press('Discover this collection in place');
  let photo='';
  const deadline=Date.now()+15000;
  while(Date.now()<deadline){
    const scan=(await client.library.scans()).scans.find(scan=>scan.rootId===scope.rootId&&scan.state==='completed');
    const page=await client.library.browse(new URLSearchParams({q:'phase21-takeout'}));
    if(scan&&page.total===1){photo=page.items[0]?.id??'';break}
    await new Promise(resolve=>setTimeout(resolve,30));
  }
  if(!photo)throw Error('Native inherited Takeout reference scan did not settle');
  await press('List collection media');
  const media='Takeout/Google Photos/Photos from 2024/phase21-takeout.jpg';
  await until(()=>!![...panel.querySelectorAll('label')].find(label=>label.textContent?.trim().startsWith(media)));
  const selected=[...panel.querySelectorAll('label')].find(label=>label.textContent?.trim().startsWith(media))?.querySelector<HTMLInputElement>('input[type=checkbox]');
  if(!selected)throw Error('Native bounded Takeout media selection missing');
  selected.click();
  await press('Preview Takeout metadata and associations');
  await until(()=>panel.textContent?.includes('partial/batch coverage')===true);
  const saved=await client.library.takeoutPreview(scope.id);
  if(!saved.ready||saved.complete||saved.reused!==1||!saved.report.includes('partial_batch')||saved.associations[0]?.media!==media)throw Error('Native Takeout association/reuse/coverage mismatch');
  consent('I reviewed associations');
  await press('Prepare approved Takeout import');
  await until(()=>panel.textContent?.includes('0 verified copies')===true);
  consent('Commit this reviewed reference');
  await press('Commit Takeout import');
  await until(()=>panel.textContent?.includes('Import accepted.')===true);
  if((await client.library.files(photo)).files.length!==1)throw Error('Native reference import copied originals');
  field(panel,'Takeout import mode','managed');
  const destination=(await client.library.operationRoots()).roots.find(root=>root.root.name==='native-managed'&&root.writeApproved);
  if(!destination)throw Error('Native Takeout managed destination not separately approved');
  field(panel,'Takeout managed destination',destination.root.id);
  await press('Preview Takeout metadata and associations');
  await until(()=>panel.textContent?.includes('mode managed')===true);
  consent('I reviewed associations');
  await press('Prepare approved Takeout import');
  await until(()=>panel.textContent?.includes('1 verified copies')===true);
  consent('Commit this reviewed reference');
  await press('Commit Takeout import');
  let complete=false;
  const end=Date.now()+15000;
  while(Date.now()<end){
    const run=(await client.library.migrations()).runs.find(run=>run.library===scope.namespace&&run.copies===1);
    if(run?.state==='completed'||run?.state==='completed_with_gaps'){complete=true;break}
    if(run?.state==='needs_review')throw Error('Native Takeout managed operation needs review: '+run.detail);
    await new Promise(resolve=>setTimeout(resolve,30));
  }
  if(!complete)throw Error('Native Takeout managed promotion did not complete');
  const files=(await client.library.files(photo)).files;
  if(files.length!==2||files[0]?.sha256!==files[1]?.sha256)throw Error('Native Takeout promotion lost logical identity or exact bytes');
  await press('Preview Takeout metadata and associations');
  await until(()=>panel.textContent?.includes('1 verified existing resources reused')===true);
  const repeat=await client.library.takeoutPreview(scope.id);
  const plan=await client.library.prepareTakeout({id:scope.id,snapshot:repeat.snapshot,requestId:crypto.randomUUID(),destinationRoot:destination.root.id,defaultTags:[],defaultAlbum:'',confirmed:true});
  if(plan.copies!==0)throw Error('Native Takeout reimport duplicated managed bytes');
  await client.library.applyMigration({id:plan.id,token:plan.token,confirmed:true});
  panel.open=false;
}
