<script lang="ts">
  import {onMount,tick} from 'svelte';
  import type {Client} from './api';
  import type {BrowseItem,PeopleDTO,PersonDTO,FaceDTO,FaceContextDTO,PeopleCommand,AIReviewFaceDTO} from './contracts';
  import LocalFaceAI from './LocalFaceAI.svelte';
  import FaceBoxes from './FaceBoxes.svelte';
  import {canInspectAIFace,faceMatchesContext} from './faceAI';
  let {client,photo,selected=[],revision=0,onfilter,onchanged,onfailure}:{client:Client;photo:BrowseItem|undefined;selected?:BrowseItem[];revision?:number;onfilter:(person:string,state:string,name?:string)=>void;onchanged:()=>void;onfailure:(cause:unknown)=>void}=$props();
  let inspected=$state<Pick<BrowseItem,'id'|'fileId'|'sourceRevision'>|null>(null);
  let selectedFaceID=$state('');
  let regionHeading:HTMLHeadingElement;
  const activePhoto=$derived(inspected??photo);
  let data=$state<PeopleDTO|null>(null),faces=$state<FaceDTO[]>([]),context=$state<FaceContextDTO|null>(null);
  let name=$state(''),person=$state(''),reviewState=$state('unknown'),target=$state(''),edit=$state(''),expected=$state(''),error=$state(''),message=$state(''),busy=$state(false),ready=$state(false),after=$state(''),needsRedraw=$state(false);
  let x=$state(.1),y=$state(.1),w=$state(.2),h=$state(.2),split=$state(new Set<string>());
  let mounted=false,generation=0,peopleEpoch=0,start:{x:number;y:number}|null=null;
  const photoKey=$derived(activePhoto?`${activePhoto.id}/${activePhoto.fileId}/${activePhoto.sourceRevision}`:'');
  const inspectedRegion=$derived(faces.find(face=>face.id===selectedFaceID&&faceMatchesContext(face,context)));
  async function inspect(face:AIReviewFaceDTO):Promise<boolean>{
    if(busy)return false;
    inspected={id:face.photoId,fileId:face.fileId,sourceRevision:face.sourceRevision};
    await tick();await loadPhoto(photoKey);
    regionHeading?.focus();regionHeading?.scrollIntoView({block:'start'});
    const matches=canInspectAIFace(face,faces,context);
    selectedFaceID=matches?face.id:'';
    return matches;
  }
  function aiChanged():void{void refresh().catch(fail);void loadPhoto(photoKey);onchanged()}
  async function refresh():Promise<void>{
    const epoch=++peopleEpoch,result=await client.library.people(after);if(mounted&&epoch===peopleEpoch)data=result;
  }
  function fail(cause:unknown):void{if(mounted){error=String(cause);onfailure(cause)}}
  async function loadPhoto(key:string):Promise<void>{
    const epoch=++generation;context=null;faces=[];ready=false;edit='';expected='';split=new Set();needsRedraw=false;selectedFaceID='';
    const [photoId,fileId,sourceRevision]=key.split('/');
    if(!photoId||!fileId||!sourceRevision)return;
    try{
      const [regions,preview]=await Promise.all([client.library.faces(photoId),client.library.faceContext({fileId,sourceRevision})]);
      if(mounted&&epoch===generation){faces=regions.faces;context=preview}
    }catch(cause){if(epoch===generation)fail(cause)}
  }
  async function run(action:()=>Promise<unknown>,text:string):Promise<void>{
    if(busy)return;busy=true;error='';message='';
    try{await action();if(!mounted)return;message=text;await refresh();await loadPhoto(photoKey);onchanged()}
    catch(cause){fail(cause)}
    finally{busy=false}
  }
  function command(action:string,p?:PersonDTO):PeopleCommand{
    return {action,id:p?.id??'',name,expectedRevision:p?.revision??'',target,targetRevision:data?.people.find(p=>p.id===target)?.revision??'',faces:[...split]};
  }
  function adopt(face:FaceDTO):void{
    selectedFaceID='';
    edit=face.id;expected=face.revision;person=face.person;reviewState=face.state;x=face.x;y=face.y;w=face.w;h=face.h;
    needsRedraw=!faceMatchesContext(face,context);
    if(needsRedraw)message='This region is stale. Redraw it on the current preview before saving; the old geometry will not be projected automatically.';
  }
  function point(event:PointerEvent):{x:number;y:number}{
    const rect=event.currentTarget instanceof Element?event.currentTarget.getBoundingClientRect():null;
    if(!rect)return {x:0,y:0};
    return {x:Math.max(0,Math.min(1,(event.clientX-rect.left)/rect.width)),y:Math.max(0,Math.min(1,(event.clientY-rect.top)/rect.height))};
  }
  function move(event:PointerEvent):void{
    if(!start)return;const p=point(event);x=Math.min(start.x,p.x);y=Math.min(start.y,p.y);w=Math.abs(p.x-start.x);h=Math.abs(p.y-start.y);
  }
  async function save():Promise<void>{
    if(!context||!ready||!activePhoto)return;
    const file=activePhoto.fileId,revision=activePhoto.sourceRevision;
    if(needsRedraw)return;
    const original=faces.find(face=>face.id===edit);
    const stateOnly=!!original&&faceMatchesContext(original,context)&&original.x===x&&original.y===y&&original.w===w&&original.h===h;
    await run(()=>client.library.saveFace({action:stateOnly?'state':'save',id:edit,fileId:file,sourceRevision:revision,expectedRevision:expected,person:reviewState==='confirmed'?person:'',state:reviewState,x:stateOnly?null:x,y:stateOnly?null:y,w:stateOnly?null:w,h:stateOnly?null:h}),'Manual region saved in the catalog; source pixels are unchanged.');
  }
  $effect(()=>{const key=photoKey;if(mounted)void loadPhoto(key)});
  $effect(()=>{revision;if(mounted)void refresh().catch(fail)});
  onMount(()=>{mounted=true;void refresh().catch(fail);void loadPhoto(photoKey);return()=>{mounted=false;generation++}});
</script>
<section aria-label="Manual people">
  <h2>People — manual, local-only</h2>
  <p>Manual annotations need no AI, models or network requests and do not export face metadata. Optional local face AI is separately consented below. Regions belong to a representation and retain render/crop provenance. Deleting a person unassigns their faces, never photos. Recoverable history and ordinary backups retain earlier annotations.</p>
  {#if client.isOwner}<LocalFaceAI {client} {selected} {revision} people={data?.people??[]} oninspect={inspect} onchanged={aiChanged} {onfailure}/>{/if}
  {#if error}<p role="alert">{error}</p>{/if}{#if message}<p role="status">{message}</p>{/if}
  {#if client.canEdit}<label>Person name<input bind:value={name} maxlength="128"/></label>
  <button disabled={busy||!name.trim()} onclick={()=>void run(()=>client.library.editPerson(command('create')),'Person created.')}>Create person</button>{/if}
  <button onclick={()=>onfilter('','')}>All people</button>
  {#each ['unknown','ignored','not_face'] as value}<button onclick={()=>onfilter('',value)}>{value==='not_face'?'Not a face':value}</button>{/each}
  {#if client.canEdit}<label>Merge target / region identity<select bind:value={target}><option value="">Choose identity</option>{#each data?.people??[] as p(p.id)}<option value={p.id}>{p.name}</option>{/each}</select></label>{/if}
  {#each data?.people??[] as p(p.id)}
    <div class="person-card">
      <button onclick={()=>onfilter(p.id,'confirmed',p.name)}>{p.name} ({p.count} regions)</button>
      {#if client.canEdit}<button disabled={busy||!name.trim()} onclick={()=>void run(()=>client.library.editPerson(command('rename',p)),'Person renamed.')}>Rename to entered name</button>
      <button disabled={busy||!target||target===p.id} onclick={()=>{if(confirm(`Merge ${p.name} into the selected target? Faces move; photos and files do not.`))void run(()=>client.library.editPerson(command('merge',p)),'Identities merged; immediate undo is available.')}}>Merge into target</button>
      <button disabled={busy||!name.trim()||!split.size} onclick={()=>void run(()=>client.library.editPerson(command('split',p)),'Selected regions split into a new identity.')}>Split checked faces into entered name</button>
      <button disabled={busy} onclick={()=>{if(confirm(`Delete identity ${p.name} and mark their faces unknown? Photos remain untouched.`))void run(()=>client.library.editPerson(command('delete',p)),'Identity removed; faces are unknown.')}}>Delete identity</button>{/if}
    </div>
  {/each}
  <button disabled={busy||!after} onclick={()=>{after='';void refresh().catch(fail)}}>First people</button><button disabled={busy||!data?.more} onclick={()=>{const last=data?.people.at(-1);if(last){after=last.id;void refresh().catch(fail)}}}>Next people</button>
  <button disabled={busy} onclick={()=>void refresh().catch(fail)}>Refresh people</button>
  <h3 bind:this={regionHeading} tabindex="-1">Selected picture regions</h3>
  {#if inspected}<p>Inspecting an AI review source, independently of grid selection.</p><button disabled={busy} onclick={()=>{inspected=null;selectedFaceID=''}}>Return to grid-selected picture</button>{/if}
  {#if inspectedRegion}<p role="status">Inspected face {inspectedRegion.id}: thick dashed, shaded rectangle. Normalized region: x {inspectedRegion.x}, y {inspectedRegion.y}, width {inspectedRegion.w}, height {inspectedRegion.h}. Other faces retain thin outlines.</p>{/if}
  <button disabled={busy||!photoKey} onclick={()=>void loadPhoto(photoKey)}>Reload selected picture regions</button>
  {#if !activePhoto}<p>Select a picture in the linked grid to draw or adjust a face region.</p>
  {:else if context}
    <p>Photo {activePhoto.id}; representation {context.representation}. Coordinate basis: {context.basis}. {context.needsReview?'Full-image orientation/crop mapping is uncertain: this region stays on this preview representation for review.':'Normalized upright full-image coordinates.'} {context.offline?'Cached offline preview: region saving disabled.':''}</p>
    <div class="face-canvas">
      <img src={`/api/v1/media/files/${encodeURIComponent(context.fileId)}/preview?revision=${encodeURIComponent(context.sourceRevision)}`} alt="Selected source for manual regions" onload={()=>{ready=true}} onerror={()=>{ready=false;error='Preview failed; region saving disabled.'}}/>
      <svg viewBox="0 0 1 1" preserveAspectRatio="none" role="img" aria-label={inspectedRegion?`Inspected face ${inspectedRegion.id} has a thick dashed, shaded rectangle; other faces have thin outlines.`:'Draw manual face rectangle; numeric controls below are the keyboard alternative'}
        onpointerdown={event=>{if(client.canEdit&&ready){selectedFaceID='';start=point(event);event.currentTarget.setPointerCapture(event.pointerId)}}} onpointermove={move} onpointerup={event=>{move(event);if(start)needsRedraw=false;start=null}} onpointercancel={()=>{start=null}}>
        <FaceBoxes {faces} {context} selectedID={selectedFaceID}/>
        {#if !inspectedRegion}<rect {x} {y} width={w} height={h} fill="#ffd16622" stroke="#ffd166" stroke-width=".005"/>{/if}
      </svg>
    </div>
    <p>Drag on the actual upright preview, or enter a normalized rectangle. Select an existing region to adjust it; New region does not overwrite a saved region.</p>
    {#if client.canEdit}<div class="grid-toolbar">
      <label>X<input type="number" min="0" max="1" step=".001" bind:value={x} oninput={()=>{needsRedraw=false;selectedFaceID=''}}/></label><label>Y<input type="number" min="0" max="1" step=".001" bind:value={y} oninput={()=>{needsRedraw=false;selectedFaceID=''}}/></label>
      <label>Width<input type="number" min=".001" max="1" step=".001" bind:value={w} oninput={()=>{needsRedraw=false;selectedFaceID=''}}/></label><label>Height<input type="number" min=".001" max="1" step=".001" bind:value={h} oninput={()=>{needsRedraw=false;selectedFaceID=''}}/></label>
      <label>Review state<select bind:value={reviewState}><option value="unknown">Unknown person</option><option value="confirmed">Confirmed identity</option><option value="ignored">Ignore</option><option value="not_face">Not a face</option></select></label>
      <label>Identity<select bind:value={person}><option value="">Choose identity</option>{#each data?.people??[] as p(p.id)}<option value={p.id}>{p.name}</option>{/each}</select></label>
      <button disabled={busy||!ready||needsRedraw||context.offline||(reviewState==='confirmed'&&!person)} onclick={()=>void save()}>{edit?'Save adjusted region':'Save new region'}</button>
      <button onclick={()=>{edit='';expected='';person='';reviewState='unknown';needsRedraw=false;selectedFaceID=''}}>New region</button>
    </div>{/if}
    {#each faces as f(f.id)}
      <div>
        {#if client.canEdit}<label><input type="checkbox" checked={split.has(f.id)} onchange={event=>{const next=new Set(split);if(event.currentTarget.checked)next.add(f.id);else next.delete(f.id);split=next}}/>Select for split</label>{/if}
        <button disabled={f.representation!==context.representation} onclick={()=>adopt(f)}>{f.state} · {data?.people.find(p=>p.id===f.person)?.name??'No identity'} · {f.basis} {!faceMatchesContext(f,context)?'(stale source / transform; redraw)':''}</button>
        {#if client.canEdit}<button disabled={busy} onclick={()=>void run(()=>client.library.saveFace({action:'delete',id:f.id,fileId:'',sourceRevision:'',expectedRevision:f.revision,person:'',state:'',x:0,y:0,w:0,h:0}),'Region removed; immediate undo is available.')}>Remove region</button>{/if}
      </div>
    {/each}
  {/if}
  <details><summary>Recent reversible people changes</summary><p>Undo is conservative: later catalog changes prevent an older undo from overwriting them. Histories persist across reopening.</p>
    {#each data?.history??[] as change(change.id)}<p>{change.action} {change.undone?'(undone)':''} {#if client.isOwner}<button disabled={busy||change.undone} onclick={()=>void run(()=>client.library.editPerson({action:'undo',id:change.id,name:'',expectedRevision:'',target:'',targetRevision:'',faces:[]}),'People change undone.')}>Undo</button>{/if}</p>{/each}
  </details>
</section>
<style>
  section{padding:1rem;border:1px solid #526477;border-radius:.5rem}.person-card{padding:.4rem;border-bottom:1px solid #526477}.face-canvas{position:relative;max-width:800px}.face-canvas img{width:100%;display:block}.face-canvas svg{position:absolute;inset:0;width:100%;height:100%;touch-action:none}input[type=number]{max-width:7rem}button{margin:.2rem}
</style>
