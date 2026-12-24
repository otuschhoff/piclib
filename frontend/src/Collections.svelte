<script lang="ts">
  import {onMount} from 'svelte';
  import type {Client} from './api';
  import {formatBytes} from './format';
  import type {CollectionDTO,TakeoutPreviewDTO,TakeoutFileDTO,TakeoutChoiceDTO,MigrationDTO,MigrationDetailDTO,OperationRootDTO} from './contracts';
  export interface DetectTypes {
    ordinary: boolean;
    takeoutExtracted: boolean;
    takeoutZip: boolean;
    apple: boolean;
  }
  const allDetectTypes: DetectTypes = {ordinary:true,takeoutExtracted:true,takeoutZip:true,apple:true};
  let {client,onfailure,defaultOpen=false,refreshTrigger=0,detectTypes=allDetectTypes,onopenzip}:{client:Client;onfailure:(cause:unknown)=>void;defaultOpen?:boolean;refreshTrigger?:number;detectTypes?:DetectTypes;onopenzip?:()=>void}=$props();
  // svelte-ignore state_referenced_locally
  let open=$state(defaultOpen),busy=$state(false),error=$state(''),status=$state('');
  let scopes=$state<CollectionDTO[]>([]),roots=$state<OperationRootDTO[]>([]),selected=$state('');
  let files=$state<TakeoutFileDTO[]>([]),selection=$state<string[]>([]),choices=$state<TakeoutChoiceDTO[]>([]),next=$state(''),total=$state(0);
  // svelte-ignore state_referenced_locally
  let media=$state(''),sidecar=$state(''),mode=$state(defaultOpen?'managed':'reference'),destination=$state('');
  let defaultTagsInput=$state(''),defaultAlbum=$state('');
  let reviewApproved=$state(false),importApproved=$state(false),writeApproved=$state(false),applyApproved=$state(false);
  let preview=$state<TakeoutPreviewDTO|null>(null),prepared=$state<MigrationDTO|null>(null),result=$state<MigrationDetailDTO|null>(null);
  let mounted=false,generation=0;
  let detailsEl=$state<HTMLDetailsElement|null>(null);
  function typeEnabled(kind:string):boolean{
    if(kind==='ordinary')return detectTypes.ordinary;
    if(kind==='google_photos_takeout'||kind==='ambiguous')return detectTypes.takeoutExtracted;
    if(kind==='google_photos_takeout_zip')return detectTypes.takeoutZip;
    if(kind==='apple'||kind==='photos'||kind==='iphoto'||kind==='aperture')return detectTypes.apple;
    return true;
  }
  const visibleScopes=$derived(scopes.filter(item=>typeEnabled(item.type)));
  const hiddenScopeCount=$derived(scopes.length-visibleScopes.length);
  const scope=$derived(visibleScopes.find(item=>item.id===selected)??scopes.find(item=>item.id===selected));
  const managedRoots=$derived(roots.filter(item=>item.root.kind==='managed'&&item.root.active&&!item.root.forgotten));
  const parsedDefaultTags=$derived([...new Set(defaultTagsInput.split(',').map(t=>t.trim()).filter(Boolean))].slice(0,20));
  const destinationApproved=$derived(managedRoots.some(item=>item.root.id===destination&&item.writeApproved));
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
    if(!roots.some(item=>item.root.id===destination&&item.root.kind==='managed'&&item.root.active)){
      destination=roots.find(item=>item.root.default&&item.root.active)?.root.id??roots.find(item=>item.root.kind==='managed'&&item.root.active&&!item.root.forgotten)?.root.id??'';
    }
    if(!selected&&scopes.length===1)selected=scopes[0]!.id;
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
    const value=await client.library.prepareTakeout({
      id:scope.id,
      snapshot:preview.snapshot,
      requestId:crypto.randomUUID(),
      destinationRoot:mode==='managed'?destination:'',
      defaultTags:parsedDefaultTags,
      defaultAlbum:defaultAlbum.trim(),
      confirmed:true,
    });
    if(mounted&&epoch===generation&&open){prepared=value;applyApproved=false;status=`Prepared ${value.assets} assets and ${value.copies} verified copies (${formatBytes(value.bytes)}). Confirm below to start the import.`}
  }
  async function apply(){
    if(!prepared||!applyApproved)return;
    const epoch=generation;
    const value=await client.library.applyMigration({id:prepared.id,token:prepared.token,confirmed:true});
    if(mounted&&epoch===generation&&open){result=value;applyApproved=false;status='Import accepted. Copy jobs and reports are available under recovery.'}
  }
  $effect(()=>{if(refreshTrigger&&mounted&&open)void act(refresh)});
  onMount(()=>{mounted=true;if(defaultOpen&&detailsEl)detailsEl.open=true;return()=>{mounted=false;generation++}});
</script>

{#if client.isOwner}
<details class="settings-disclosure" data-collections bind:this={detailsEl} ontoggle={event=>{open=event.currentTarget.open;if(open)void act(refresh);else generation++}}>
  <summary>Mixed collections and Google Photos Takeout</summary>
  <div class="settings-stack" style="margin-top:.75rem">
    <div class="settings-card-header" style="margin-bottom:0">
      <p class="settings-hint" style="margin:0">In mixed folders, a detected collection owns every descendant. Apple packages stay explicit unsupported boundaries. A multi-product Takeout wrapper is not itself Google Photos.</p>
      <button class="quiet" disabled={busy} onclick={()=>void act(refresh)}>Refresh detected collections</button>
    </div>
    {#if error}<p role="alert">{error}</p>{/if}
    {#if status}<p role="status">{status}</p>{/if}
    <section class="settings-card">
      <label>Detected collection<select bind:value={selected} onchange={changedScope} disabled={busy}><option value="">Choose collection</option>{#each visibleScopes as item(item.id)}<option value={item.id}>{item.path||'(root)'} · {item.type.replaceAll('_',' ')} · {item.state}</option>{/each}</select></label>
      {#if hiddenScopeCount>0}<p class="settings-hint">{hiddenScopeCount} detected item{hiddenScopeCount===1?'':'s'} hidden by your auto-detect filter above.</p>{/if}
      {#if !visibleScopes.length}<p class="settings-hint">No matching Takeout collections detected yet. Scan a folder above or stage a ZIP, then click Refresh.</p>{/if}
    </section>
    {#if scope}
      <section class="settings-card">
        <div class="settings-card-header">
          <div>
            <h4>{scope.path||'(root collection)'}</h4>
            <p>{scope.type.replaceAll('_',' ')}{#if scope.staged} · Private ZIP stage{/if}</p>
          </div>
          <span class="settings-badge" class:ok={scope.state==='reviewed'} class:warn={scope.state!=='reviewed'}>{scope.state}</span>
        </div>
        <details class="settings-disclosure"><summary>Classification evidence &amp; technical details</summary>
          <p class="settings-hint">Classifier: {scope.classifier} · Namespace: {scope.namespace} · Root {scope.rootId} (rev {scope.rootRevision})</p>
          <pre aria-label="Collection classification evidence">{scope.evidence}</pre>
        </details>
        {#if scope.type==='google_photos_takeout'&&scope.state!=='missing'}
          <div style="margin-top:.75rem">
            <label><input type="checkbox" bind:checked={reviewApproved} disabled={busy}/> I approve this collection evidence or explicitly request reference discovery without moving originals.</label>
            <div class="settings-actions">
              <button class="primary" disabled={busy||!reviewApproved} onclick={()=>void act(review)}>Approve collection evidence</button>
              <button class="quiet" disabled={busy||!reviewApproved||scope.state!=='reviewed'||scope.staged} onclick={()=>void act(discover)}>Discover this collection in place</button>
            </div>
          </div>
          {#if scope.state==='reviewed'}
            <div class="settings-form-grid" style="margin-top:.75rem">
              <label>Takeout import mode
                <select bind:value={mode} onchange={invalidate} disabled={busy}>
                  <option value="managed">Copy into managed storage (recommended)</option>
                  <option value="reference" disabled={scope.staged}>Reference existing files, no copies</option>
                </select>
              </label>
              {#if mode==='managed'}
                <label>Takeout managed destination
                  <select bind:value={destination} onchange={()=>{prepared=null;applyApproved=false}} disabled={busy}>
                    <option value="">Choose managed destination</option>
                    {#each managedRoots as item}<option value={item.root.id}>{item.root.name} · {item.writeApproved?'writes approved':'write consent needed'}</option>{/each}
                  </select>
                </label>
              {/if}
              <label>Default tags (optional, comma-separated)
                <input data-takeout-default-tags bind:value={defaultTagsInput} placeholder="e.g. google-takeout, 2024" disabled={busy} oninput={()=>{prepared=null;applyApproved=false}}/>
              </label>
              <label>Default album (optional)
                <input data-takeout-default-album bind:value={defaultAlbum} maxlength="128" placeholder="e.g. Google Takeout Import" disabled={busy} oninput={()=>{prepared=null;applyApproved=false}}/>
              </label>
            </div>
            {#if parsedDefaultTags.length}
              <p class="settings-hint">Tags to apply to every imported photo: {#each parsedDefaultTags as tag}<span class="settings-badge" style="margin-right:.25rem">{tag}</span>{/each}</p>
            {/if}
            {#if mode==='managed' && destination && !destinationApproved}
              <label><input type="checkbox" bind:checked={writeApproved} disabled={busy}/> Approve writes to this managed destination folder.</label>
              <div class="settings-actions">
                <button disabled={busy||!writeApproved||!destination} onclick={()=>void act(async()=>{const root=roots.find(item=>item.root.id===destination)?.root;if(!root)throw Error('Managed root unavailable');await client.library.approveWrites({rootId:root.id,expectedRevision:root.revision,approved:true});writeApproved=false;await refresh()})}>Approve Takeout destination writes</button>
              </div>
            {/if}
            <div class="settings-actions">
              <button type="button" class="quiet" disabled={busy} onclick={()=>void act(()=>list())}>List collection media</button>
              {#if next}<button type="button" class="quiet" disabled={busy} onclick={()=>void act(()=>list(next))}>Next Takeout media page</button>{/if}
              {#if selection.length}<button type="button" class="quiet" disabled={busy} onclick={()=>{selection=[];choices=[];invalidate()}}>Clear Takeout batch selection</button>{/if}
            </div>
            {#if files.length}
              <p class="settings-hint">{selection.length} selected · {total} paths in inventory</p>
              <ul class="settings-list" aria-label="Takeout media selection">{#each files as file(file.path)}<li class="settings-row"><label><input type="checkbox" checked={selection.includes(file.path)} disabled={busy} onchange={event=>choose(file.path,event.currentTarget.checked)}/>{file.path} · {file.kind} · {formatBytes(file.bytes)} {file.error}</label></li>{/each}</ul>
            {/if}
            <details class="settings-disclosure">
              <summary>Resolve ambiguous sidecar associations ({choices.length} overrides)</summary>
              <form style="margin-top:.75rem" onsubmit={event=>{event.preventDefault();choices=[...choices.filter(item=>item.sidecar!==sidecar),{sidecar,media}];sidecar='';media='';invalidate()}}>
                <div class="settings-form-grid">
                  <label>JSON sidecar path<input bind:value={sidecar} required disabled={busy}/></label>
                  <label>Matching media path<input bind:value={media} required disabled={busy}/></label>
                </div>
                <button class="quiet" disabled={busy||!sidecar||!media}>Add explicit association</button>
              </form>
              {#if choices.length}<ul class="settings-list">{#each choices as choice}<li class="settings-row">{choice.sidecar} → {choice.media}</li>{/each}</ul>{/if}
            </details>
            <div class="settings-actions">
              <button class="primary" disabled={busy||(scope.staged&&mode!=='managed')} onclick={()=>void act(inspect)}>Preview Takeout metadata and associations</button>
              <button class="quiet" disabled={busy} onclick={()=>void act(loadSaved)}>Load saved Takeout coverage</button>
            </div>
          {/if}
          {#if preview}
            <section class="settings-card" style="margin-top:.75rem">
              <div class="settings-card-header">
                <div>
                  <h4>{preview.ready?'Ready to import':'Association review required'}</h4>
                  <p>{preview.assets} assets · {preview.albums} albums{#if defaultAlbum.trim()} + "{defaultAlbum.trim()}"{/if} · {preview.reused} verified existing resources reused · {preview.complete?'complete collection coverage':'partial/batch coverage'} · mode {preview.mode}</p>
                </div>
                <span class="settings-badge" class:ok={preview.ready} class:warn={!preview.ready}>{preview.mode}</span>
              </div>
              {#if preview.associations.some(a=>a.status!=='associated')}
                <ul class="settings-list" aria-label="Takeout associations">{#each preview.associations.filter(a=>a.status!=='associated') as association}<li class="settings-row"><div class="settings-row-main"><strong>{association.sidecar}</strong> → {association.media||'UNASSIGNED'} <span class="settings-badge warn">{association.status}</span><p class="settings-row-meta">Candidates: {association.candidates.join(', ')||'none'}</p></div></li>{/each}</ul>
              {/if}
              <details class="settings-disclosure"><summary>Inspect associations &amp; raw Takeout report ({preview.associations.length})</summary>
                <pre>{preview.report}</pre>
                <details><summary>Normalized manifest</summary><pre>{preview.manifest}</pre></details>
              </details>
              <label style="margin-top:.75rem"><input type="checkbox" bind:checked={importApproved} disabled={busy}/> I reviewed associations, provenance, and verified reuse, and approve this batch ({mode==='managed'?'copy into managed folder':'reference in place'}).</label>
              <div class="settings-actions">
                <button class="primary" disabled={busy||!preview.ready||!importApproved||(mode==='managed'&&!destination)} onclick={()=>void act(prepare)}>Prepare approved Takeout import</button>
              </div>
            </section>
          {/if}
          {#if prepared}
            <section class="settings-card" style="margin-top:.75rem">
              <p>Prepared <strong>{prepared.assets} assets</strong> and {prepared.copies} verified copies ({formatBytes(prepared.bytes)}). Originals are never modified or deleted.</p>
              <label><input type="checkbox" bind:checked={applyApproved} disabled={busy}/> Commit this reviewed reference or managed-copy plan; never modify or remove originals.</label>
              <div class="settings-actions">
                <button class="primary" disabled={busy||!applyApproved} onclick={()=>void act(apply)}>Commit Takeout import</button>
              </div>
            </section>
          {/if}
          {#if result}
            <section class="settings-card" style="margin-top:.75rem">
              <p role="status">Import {result.run.id.slice(0,8)}…: <strong>{result.run.state}</strong> {result.run.detail}</p>
              {#if result.conflicts.length}<p class="settings-hint">{result.conflicts.length} local-edit conflicts retained for review.</p>{/if}
              {#if result.report}<details class="settings-disclosure"><summary>Completion report</summary><pre>{result.report}</pre></details>{/if}
            </section>
          {/if}
        {:else if scope.type==='google_photos_takeout_zip'}
          <p class="settings-hint" style="margin-top:.5rem">Detected Google Takeout ZIP archive (<code>{scope.path}</code>). Extract it into this folder and rescan for large exports, or stage it directly using the ZIP uploader (up to 128 MiB per set).</p>
          {#if onopenzip}
            <div class="settings-actions">
              <button type="button" class="primary" onclick={onopenzip}>Open ZIP staging uploader</button>
            </div>
          {/if}
        {:else}
          <p class="settings-hint">Unsupported or changed collection boundary. Supported sibling folders remain independent.</p>
        {/if}
      </section>
    {/if}
  </div>
</details>
{/if}
