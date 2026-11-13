<script lang="ts">
  import {onMount} from 'svelte';
  import type {Client} from './api';
  import type {CollectionDTO,TakeoutPreviewDTO,TakeoutFileDTO,TakeoutChoiceDTO,MigrationDTO,MigrationDetailDTO,OperationRootDTO} from './contracts';
  let {client,onfailure}:{client:Client;onfailure:(cause:unknown)=>void}=$props();
  let open=$state(false),busy=$state(false),error=$state(''),status=$state('');
  let scopes=$state<CollectionDTO[]>([]),roots=$state<OperationRootDTO[]>([]),selected=$state('');
  let files=$state<TakeoutFileDTO[]>([]),selection=$state<string[]>([]),choices=$state<TakeoutChoiceDTO[]>([]),next=$state(''),total=$state(0);
  let media=$state(''),sidecar=$state(''),mode=$state('reference'),destination=$state('');
  let reviewApproved=$state(false),importApproved=$state(false),writeApproved=$state(false),applyApproved=$state(false);
  let preview=$state<TakeoutPreviewDTO|null>(null),prepared=$state<MigrationDTO|null>(null),result=$state<MigrationDetailDTO|null>(null);
  let mounted=false,generation=0;
  const scope=$derived(scopes.find(item=>item.id===selected));
  function invalidate(){preview=null;prepared=null;result=null;importApproved=false;applyApproved=false}
  function changedScope(){
    generation++;files=[];selection=[];choices=[];next='';total=0;media='';sidecar='';reviewApproved=false;invalidate();
  }
  function fail(cause:unknown){error=cause instanceof Error?cause.message:String(cause);onfailure(cause)}
  async function act(work:()=>Promise<void>){
    if(busy||!mounted||!client.isOwner)return;
    busy=true;error='';
    try{await work()}catch(cause){if(mounted)fail(cause)}finally{busy=false}
  }
  async function refresh(){
    const epoch=generation;
    const [collections,available]=await Promise.all([client.library.collections(),client.library.operationRoots()]);
    if(!mounted||epoch!==generation)return;
    scopes=collections.collections;roots=available.roots;
    if(!roots.some(item=>item.root.id===destination&&item.root.kind==='managed'&&item.root.active))destination=roots.find(item=>item.root.default&&item.root.active)?.root.id??'';
    const current=scopes.find(item=>item.id===selected);
    if(preview&&(!current||current.fingerprint!==preview.collection.fingerprint||current.state!=='reviewed'))invalidate();
  }
  function command(){
    if(!scope)throw Error('Choose a detected collection first');
    return {id:scope.id,revision:scope.revision,fingerprint:scope.fingerprint,confirmed:true};
  }
  async function review(){
    if(!reviewApproved)return;
    const epoch=generation;
    const current=await client.library.reviewCollection(command());
    if(!mounted||epoch!==generation||!open)return;
    scopes=scopes.map(item=>item.id===current.id?current:item);reviewApproved=false;
    status='Collection evidence approved. Descendants stay with this Takeout adapter; this does not copy files.';
  }
  async function discover(){
    if(!reviewApproved)return;
    const epoch=generation;
    const job=await client.library.discoverCollection(command());
    if(mounted&&epoch===generation&&open){status=`Reference discovery ${job.id} queued. Original placement is unchanged. Wait for the source scan to complete, then preview again.`;reviewApproved=false;invalidate()}
  }
  async function list(after=''){
    if(!scope)return;
    const epoch=generation;
    const page=await client.library.takeoutFiles({id:scope.id,after});
    if(!mounted||epoch!==generation)return;
    files=page.files;next=page.next;total=page.total;
  }
  function choose(name:string,checked:boolean){
    if(checked&&!selection.includes(name)){if(selection.length>=100){fail(Error('A normalized batch supports at most 100 selected media. Import this batch before continuing.'));return}selection=[...selection,name]}
    else if(!checked)selection=selection.filter(item=>item!==name);
    choices=choices.filter(item=>selection.includes(item.media));invalidate();
  }
  async function inspect(){
    if(!scope)return;
    const epoch=generation;
    const value=await client.library.previewTakeout({id:scope.id,mode,choices:[...choices],selection:[...selection]});
    if(!mounted||epoch!==generation)return;
    preview=value;prepared=null;result=null;importApproved=false;applyApproved=false;
    scopes=scopes.map(item=>item.id===value.collection.id?value.collection:item);
    status=value.complete?'Complete coverage of this bounded collection. Review provenance and the exact import mode.':'Coverage is partial or contains findings. Review every finding; selected batches never claim a complete collection import.';
  }
  async function loadSaved(){
    if(!scope)return;
    const epoch=generation;
    const value=await client.library.takeoutPreview(scope.id);
    if(!mounted||epoch!==generation||!open)return;
    preview=value;mode=value.mode;prepared=null;result=null;importApproved=false;applyApproved=false;
  }
  async function prepare(){
    if(!scope||!preview||!preview.ready||!importApproved)return;
    const epoch=generation;
    const value=await client.library.prepareTakeout({id:scope.id,snapshot:preview.snapshot,requestId:crypto.randomUUID(),destinationRoot:mode==='managed'?destination:'',confirmed:true});
    if(mounted&&epoch===generation&&open){prepared=value;applyApproved=false;status=`Prepared ${value.assets} assets and ${value.copies} verified copies (${value.bytes} bytes). Review and approve once more; no source files move.`}
  }
  async function apply(){
    if(!prepared||!applyApproved)return;
    const epoch=generation;
    const value=await client.library.applyMigration({id:prepared.id,token:prepared.token,confirmed:true});
    if(mounted&&epoch===generation&&open){result=value;applyApproved=false;status='Import accepted. Copy jobs, immutable reports, retries and local-edit conflicts are available under Portable migration.'}
  }
  onMount(()=>{mounted=true;return()=>{mounted=false;generation++}});
</script>

{#if client.isOwner}
<details data-collections ontoggle={event=>{open=event.currentTarget.open;if(open)void act(refresh);else generation++}}>
  <summary>Mixed collections and Google Photos Takeout</summary>
  <p>Discover an authorized parent first. Ordinary branches remain ordinary; a detected collection owns every descendant. Apple packages stay explicit unsupported boundaries and never block supported siblings. A multi-product Takeout wrapper is not itself Google Photos.</p>
  {#if error}<p role="alert">{error}</p>{/if}
  {#if status}<p role="status">{status}</p>{/if}
  <button disabled={busy} onclick={()=>void act(refresh)}>Refresh detected collections</button>
  <label>Detected collection<select bind:value={selected} onchange={changedScope} disabled={busy}><option value="">Choose collection</option>{#each scopes as item(item.id)}<option value={item.id}>{item.path||'(root ordinary branches)'} · {item.type} · {item.state} · root {item.rootId}</option>{/each}</select></label>
  {#if scope}
    <p>{scope.type} · {scope.state} · classifier {scope.classifier} · root revision {scope.rootRevision} · source scan {scope.scanJob}</p>
    <p>Stable source namespace: {scope.namespace}</p>
    <pre aria-label="Collection classification evidence">{scope.evidence}</pre>
    {#if scope.type==='google_photos_takeout'&&scope.state!=='missing'}
      <label><input type="checkbox" bind:checked={reviewApproved} disabled={busy}/> I approve this collection evidence or explicitly request reference discovery without moving originals.</label>
      <button disabled={busy||!reviewApproved} onclick={()=>void act(review)}>Approve collection evidence</button>
      <button disabled={busy||!reviewApproved||scope.state!=='reviewed'||scope.staged} onclick={()=>void act(discover)}>Discover this collection in place</button>
      <p>Reference imports require verified indexed files. Managed imports copy into separately write-approved storage. Archives are staged sources and require managed copies.</p>
      {#if scope.staged}<p>This is a private archive stage. Reference discovery and permanent reference imports are forbidden. Select managed-copy mode.</p>{/if}
      <label>Takeout import mode<select bind:value={mode} onchange={invalidate} disabled={busy}><option value="reference" disabled={scope.staged}>Reference existing files, no copies</option><option value="managed">Copy into managed storage</option></select></label>
      {#if mode==='managed'}
        <label>Takeout managed destination<select bind:value={destination} onchange={()=>{prepared=null;applyApproved=false}} disabled={busy}><option value="">Choose managed destination</option>{#each roots.filter(item=>item.root.kind==='managed'&&item.root.active) as item}<option value={item.root.id}>{item.root.name} · {item.writeApproved?'write approved':'separate write consent required'}</option>{/each}</select></label>
        <label><input type="checkbox" bind:checked={writeApproved} disabled={busy}/> I separately approve writes to this managed destination, never the Takeout source.</label>
        <button disabled={busy||!writeApproved||!destination} onclick={()=>void act(async()=>{const root=roots.find(item=>item.root.id===destination)?.root;if(!root)throw Error('Managed root unavailable');await client.library.approveWrites({rootId:root.id,expectedRevision:root.revision,approved:true});writeApproved=false;await refresh()})}>Approve Takeout destination writes</button>
      {/if}
      <h4>Bounded, nonmutating batches</h4>
      <p>List and select up to 100 media without rearranging folders. No selection previews the whole collection only if it fits 100 assets, 400 files and the metadata budget. Selected batches disable unsafe title-only association and never claim full-collection coverage.</p>
      <button disabled={busy||scope.state!=='reviewed'} onclick={()=>void act(()=>list())}>List collection media</button>
      <button disabled={busy||!next} onclick={()=>void act(()=>list(next))}>Next Takeout media page</button>
      <button disabled={busy} onclick={()=>{selection=[];choices=[];invalidate()}}>Clear Takeout batch selection</button>
      <p>{selection.length} selected · {total} media/artifact paths in the last inventory</p>
      <ul aria-label="Takeout media selection">{#each files as file(file.path)}<li><label><input type="checkbox" checked={selection.includes(file.path)} disabled={busy} onchange={event=>choose(file.path,event.currentTarget.checked)}/>{file.path} · {file.kind} · {file.bytes} bytes {file.error}</label></li>{/each}</ul>
      <form onsubmit={event=>{event.preventDefault();choices=[...choices.filter(item=>item.sidecar!==sidecar),{sidecar,media}];sidecar='';media='';invalidate()}}>
        <h4>Explicit ambiguous association review</h4>
        <p>Never guess truncated names. Enter exact root-relative paths for a separately reviewed association; keep it within this collection and selected batch.</p>
        <label>Takeout JSON sidecar<input bind:value={sidecar} required disabled={busy}/></label>
        <label>Takeout associated media<input bind:value={media} required disabled={busy}/></label>
        <button disabled={busy||!sidecar||!media}>Add explicit Takeout association</button>
      </form>
      <ul>{#each choices as choice}<li>{choice.sidecar} → {choice.media}</li>{/each}</ul>
      <button disabled={busy||scope.state!=='reviewed'||scope.staged&&mode!=='managed'} onclick={()=>void act(inspect)}>Preview Takeout metadata and associations</button>
      <button disabled={busy||scope.state!=='reviewed'} onclick={()=>void act(loadSaved)}>Load saved Takeout coverage</button>
      {#if preview}
        <p>{preview.ready?'Bounded manifest ready':'Association review required'} · {preview.complete?'complete collection coverage':'partial/batch coverage'} · {preview.assets} assets · {preview.albums} albums · {preview.reused} verified existing resources reused · mode {preview.mode}</p>
        <ul aria-label="Takeout associations">{#each preview.associations as association}<li>{association.sidecar} → {association.media||'UNASSIGNED'} · {association.status} · {association.method}<p>Candidates: {association.candidates.join(', ')||'none'}</p></li>{/each}</ul>
        <details><summary>Saved Takeout coverage, raw JSON and field provenance</summary><pre>{preview.report}</pre></details>
        <details><summary>Exact normalized Takeout manifest</summary><pre>{preview.manifest}</pre></details>
        <label><input type="checkbox" bind:checked={importApproved} disabled={busy}/> I reviewed associations, raw provenance, verified reuse and every gap, and approve this exact batch and mode.</label>
        <button disabled={busy||!preview.ready||!importApproved||mode==='managed'&&!destination} onclick={()=>void act(prepare)}>Prepare approved Takeout import</button>
      {/if}
      {#if prepared}
        <p>Prepared {prepared.assets} assets, {prepared.copies} physical copies, {prepared.bytes} bytes. Expires {prepared.expires}.</p>
        <label><input type="checkbox" bind:checked={applyApproved} disabled={busy}/> Commit this reviewed reference or managed-copy plan; never modify or remove the Takeout originals.</label>
        <button disabled={busy||!applyApproved} onclick={()=>void act(apply)}>Commit Takeout import</button>
      {/if}
      {#if result}<p>Migration {result.run.id}: {result.run.state} {result.run.detail}</p>{#if result.report}<details><summary>Saved Takeout completion report</summary><pre>{result.report}</pre></details>{/if}{#if result.conflicts.length}<p>{result.conflicts.length} retained local-edit conflicts; resolve explicitly in Portable migration.</p>{/if}{/if}
    {:else}
      <p>No import or nested adapter probing is permitted here. Unsupported Apple schemas require consented complete fixtures; ambiguous/changed boundaries require rediscovery and fresh review. Supported siblings remain independent.</p>
    {/if}
  {/if}
</details>
{/if}
