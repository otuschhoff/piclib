import type {Client} from './api';
import type {BrowseItem,FaceDTO} from './contracts';

async function checkAIFacePreview(client:Client,photo:BrowseItem,region:FaceDTO,scope:HTMLElement,until:(test:()=>boolean)=>Promise<void>,click:(text:string)=>void):Promise<void>{
  const context=await client.library.faceContext({fileId:photo.fileId,sourceRevision:photo.sourceRevision});
  const preview:unknown=JSON.parse(context.provenance);
  const originalStatus=client.library.aiStatus,originalReview=client.library.aiReview,originalFaces=client.library.faces;
  let stale=false;
  client.library.aiStatus=async()=>({enabled:true,recognition:true,revision:'synthetic-preview-review',profile:'synthetic-preview-review',ready:true,problem:'',analyses:0,faces:1,embeddings:0});
  client.library.aiReview=async()=>({faces:[{id:region.id,photoId:photo.id,fileId:region.fileId,sourceRevision:region.sourceRevision,revision:region.revision,person:region.person,score:.8}],clusters:[],more:false,nextAfter:'',galleryLimited:false});
  client.library.faces=async id=>id!==photo.id?originalFaces.call(client.library,id):{faces:[{...region,provenance:JSON.stringify({
    model:'synthetic-fixture',confidence:.95,transform:{profile:'synthetic-fixture',detector:'fixture',recognizer:'fixture',preview:stale?{stale:true}:preview},
  })}]};
  const button=(label:string)=>[...scope.querySelectorAll<HTMLButtonElement>('button')].find(item=>item.innerText===label);
  try{
    const panel=[...scope.querySelectorAll<HTMLDetailsElement>('details')].find(item=>item.querySelector('summary')?.innerText==='Optional local face AI');
    if(!panel)throw Error('Native AI review panel missing');
    panel.open=true;
    click('Refresh AI status');
    await until(()=>scope.textContent?.includes('profile synthetic-preview-review')===true);
    click('Load face suggestions');
    await until(()=>!!button('Inspect photo and face boxes')&&!button('Inspect photo and face boxes')?.disabled);
    click('Inspect photo and face boxes');
    await until(()=>scope.textContent?.includes('Inspecting an AI review source')===true&&
      button('Confirm suggested identity')?.disabled===false&&
      scope.querySelectorAll('.face-canvas svg rect[stroke="#52d9b8"]').length===1&&
      scope.querySelectorAll('.face-canvas svg rect[data-selected="true"]').length===1);
    stale=true;
    click('Inspect photo and face boxes');
    await until(()=>scope.textContent?.includes('matching source and region could not be inspected')===true&&
      button('Confirm suggested identity')?.disabled===true&&
      scope.querySelectorAll('.face-canvas svg rect[stroke="#52d9b8"]').length===0);
  }finally{
    client.library.aiStatus=originalStatus;client.library.aiReview=originalReview;client.library.faces=originalFaces;
    button('Return to grid-selected picture')?.click();
    button('Refresh AI status')?.click();
  }
}

export async function checkCatalogViews(client:Client,until:(test:()=>boolean)=>Promise<void>,click:(text:string)=>void,field:(scope:Element,label:string,value:string)=>void):Promise<void>{
  const photo=(await client.library.browse(new URLSearchParams({format:'jpeg'}))).items[0];
  if(!photo)throw Error('Native views require the synthetic JPEG fixture');
  const metadata=await client.library.metadata(photo.id);
  await client.library.editMetadata(photo.id,{expectedRevision:metadata.revision,expectedPolicyRevision:metadata.policyRevision,description:'Native place fixture',date:{original:'fixture offset',local:'2024-01-01T00:15',precision:'minute',offsetMinutes:120,zone:'',ambiguity:''},tags:null,rating:null,location:{latitude:51.5,longitude:-.1,altitude:null,place:'Native Greenwich',country:'',city:'',placeProvider:'',placeAttribution:''},clear:[]});
  const search=document.querySelector<HTMLInputElement>('input[type=search]');
  if(!search)throw Error('Native global search missing');
  search.value='Native place fixture';search.dispatchEvent(new Event('input',{bubbles:true}));
  await until(()=>document.body.innerText.includes('1 matching photos'));
  document.querySelector<HTMLButtonElement>('[data-toggle-filters]')!.click();
  await until(()=>document.querySelector<HTMLElement>('.browse-filters')?.hidden===false);
  const dates=document.querySelector<HTMLDetailsElement>('[data-filter-section="dates"]');
  if(!dates)throw Error('Native date filters missing');
  dates.querySelector('summary')!.click();
  await until(()=>dates.open);
  field(dates,'From','2023-12-31');field(dates,'Through','2023-12-31');
  await until(()=>document.querySelector('[data-filter-chip="date"]')?.textContent?.includes('2023-12-31')===true&&document.body.innerText.includes('1 matching photos'));
  field(dates,'Through','2024-01-01');field(dates,'From','2024-01-01');
  await until(()=>document.body.innerText.includes('0 matching photos'));
  field(dates,'From','2023-12-31');field(dates,'Through','2023-12-31');
  await until(()=>document.body.innerText.includes('1 matching photos')&&!!document.querySelector(`.photo-button[data-photo-id="${photo.id}"]`));
  const timeline=await client.library.viewGroups(new URLSearchParams({q:'Native place fixture',groups:'timeline',level:'day'}));
  if(timeline.groups[0]?.key!=='2023-12-31')throw Error('Native timeline guessed local day instead of UTC');
  const location=document.querySelector<HTMLDetailsElement>('[data-filter-section="location"]');
  if(!location)throw Error('Native location filters missing');
  location.querySelector('summary')!.click();
  await until(()=>location.open);
  field(location,'Find a place','Native Greenwich');
  await until(()=>!!location.querySelector('[data-saved-place]'));
  location.querySelector<HTMLButtonElement>('[data-saved-place]')!.click();
  await until(()=>!!document.querySelector('[data-filter-chip="location"]')&&document.body.innerText.includes('1 matching photos'));
  if(search.value!=='Native place fixture')throw Error('Location filter discarded search');
  location.querySelector<HTMLButtonElement>('[data-open-location]')!.click();
  await until(()=>!!document.querySelector('.location-picker[open] [data-location-pin]'));
  const config=await client.library.mapProvider();
  if(config.tilesEnabled||config.geocoderEnabled)throw Error('Native map services were not offline by default');
  if(document.querySelector('.world-map image'))throw Error('Native map requested tiles without configuration');
  document.querySelector<HTMLButtonElement>('[data-location-done]')!.click();
  await until(()=>!document.querySelector('.location-picker[open]'));
  if(!document.querySelector('[data-filter-chip="date"]'))throw Error('Native location filter discarded date range');
  document.querySelector<HTMLButtonElement>('[data-filter-chip="date"]')!.click();
  document.querySelector<HTMLButtonElement>('[data-filter-chip="location"]')!.click();
  document.querySelector<HTMLButtonElement>('[data-show-filtered-photos]')!.click();
  await until(()=>document.querySelector<HTMLElement>('.browse-filters')?.hidden===true);
  await until(()=>!!document.querySelector<HTMLButtonElement>(`.photo-button[data-photo-id="${photo.id}"]`));
  const selectedPhoto=document.querySelector<HTMLButtonElement>(`.photo-button[data-photo-id="${photo.id}"]`);
  if(!selectedPhoto)throw Error('Native people fixture missing from filtered grid');
  selectedPhoto.click();
  document.querySelector<HTMLButtonElement>('[data-open-people]')!.click();
  const panel=()=>document.querySelector<HTMLElement>('[aria-label="Manual people"]');
  await until(()=>!!panel());
  await until(()=>{
    const button=document.querySelector<HTMLButtonElement>(`.photo-button[data-photo-id="${photo.id}"]`);
    if(!button)return false;
    if(button.closest('[role=gridcell]')?.getAttribute('aria-selected')!=='true')button.click();
    return panel()?.textContent?.includes(`Photo ${photo.id};`)===true;
  });
  const scope=panel();if(!scope)throw Error('Native manual people panel missing');
  await until(()=>scope.textContent?.includes('Detection disabled')===true);
  const aiStatus=await client.library.aiStatus();
  if(aiStatus.enabled||aiStatus.recognition||aiStatus.ready||aiStatus.embeddings)throw Error('Native optional AI did not remain disabled without installed models');
  const aiControls=[...scope.querySelectorAll<HTMLButtonElement>('button')];
  if(!aiControls.find(button=>button.textContent?.trim()==='Download face models')?.disabled||
     !aiControls.find(button=>button.textContent?.trim()==='Analyze selected files')?.disabled)throw Error('Native AI permitted implicit download/analysis');
  await until(()=>!!scope.querySelector<HTMLImageElement>('.face-canvas img')?.naturalWidth);
  field(scope,'Person name','Native manual fixture');
  await until(()=>![...scope.querySelectorAll<HTMLButtonElement>('button')].find(b=>b.innerText==='Create person')?.disabled);
  click('Create person');
  await until(()=>scope.textContent?.includes('Native manual fixture (0 regions)')===true);
  await until(()=>!!scope.querySelector<HTMLImageElement>('.face-canvas img')?.naturalWidth&&![...scope.querySelectorAll<HTMLButtonElement>('button')].find(b=>b.innerText==='Create person')?.disabled);
  const person=(await client.library.people()).people.find(p=>p.name==='Native manual fixture');
  if(!person)throw Error('Native person was not persisted');
  field(scope,'X','0.2');field(scope,'Y','0.3');field(scope,'Width','0.2');field(scope,'Height','0.2');
  field(scope,'Review state','confirmed');field(scope,'Identity',person.id);
  await until(()=>![...scope.querySelectorAll<HTMLButtonElement>('button')].find(b=>b.innerText==='Save new region')?.disabled);
  click('Save new region');
  await until(()=>scope.textContent?.includes('Native manual fixture (1 regions)')===true);
  const regions=await client.library.faces(photo.id);
  if(regions.faces.length!==1||regions.faces[0]?.person!==person.id||regions.faces[0]?.x!==.2||regions.faces[0]?.y!==.3)throw Error('Native manual region geometry/identity lost');
  const nativeRegion=regions.faces[0];if(!nativeRegion)throw Error('Native manual region missing');
  await checkAIFacePreview(client,photo,nativeRegion,scope,until,click);
  click('Native manual fixture (1 regions)');
  await until(()=>document.body.innerText.includes('1 matching photos')&&document.querySelector('[data-filter-chip="people"]')?.textContent?.includes('Native manual fixture')===true);
  const filtered=await client.library.browse(new URLSearchParams({person:person.id}));
  if(filtered.total!==1||filtered.items[0]?.id!==photo.id)throw Error('Native people/grid link failed');
  const history=await client.library.people();
  const last=history.history[0];if(!last||last.action!=='face-save')throw Error('Native face history missing');
  await client.library.editPerson({action:'undo',id:last.id,name:'',expectedRevision:'',target:'',targetRevision:'',faces:[]});
  if((await client.library.faces(photo.id)).faces.length)throw Error('Native assignment undo failed');
  document.querySelector<HTMLButtonElement>('[data-filter-chip="people"]')!.click();
  if(document.querySelector<HTMLElement>('.workflow-sheet')?.hidden!==true)throw Error('Native people filter did not return to grid');
  if(search.value!=='Native place fixture')throw Error('Filter navigation discarded global search');
}
