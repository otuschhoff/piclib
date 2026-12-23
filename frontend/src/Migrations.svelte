<script lang="ts">
  import {onMount} from 'svelte';
  import type {Client} from './api';
  import type {MigrationDTO,MigrationDetailDTO,MigrationConflictDTO,OperationRootDTO} from './contracts';
  let {client,onfailure}:{client:Client;onfailure:(cause:unknown)=>void}=$props();
  let opened=$state(false),busy=$state(false),error=$state(''),manifest=$state(''),destinationRoot=$state(''),approved=$state(false);
  let runs=$state<MigrationDTO[]>([]),roots=$state<OperationRootDTO[]>([]),preview=$state<MigrationDTO|null>(null),detail=$state<MigrationDetailDTO|null>(null);
  let requestID='',mounted=false;
  function fail(cause:unknown):void{error=cause instanceof Error?cause.message:String(cause);onfailure(cause)}
  function changed():void{preview=null;approved=false;requestID=''}
  async function refresh():Promise<void>{
    busy=true;error='';
    try{const [r,p]=await Promise.all([client.library.migrations(),client.library.operationRoots()]);if(mounted){runs=r.runs;roots=p.roots;if(detail)detail=await client.library.migration(detail.run.id)}}catch(cause){fail(cause)}finally{busy=false}
  }
  async function read(file:File|undefined):Promise<void>{
    if(!file)return;
    if(file.size>768*1024){fail(new Error('Normalized manifest exceeds 768 KiB'));return}
    try{manifest=await file.text();changed()}catch(cause){fail(cause)}
  }
  async function prepare():Promise<void>{
    busy=true;error='';approved=false;
    if(!requestID)requestID=crypto.randomUUID();
    try{preview=await client.library.prepareMigration({requestId:requestID,destinationRoot,manifest});detail=await client.library.migration(preview.id)}catch(cause){fail(cause)}finally{busy=false}
  }
  async function select(run:MigrationDTO):Promise<void>{
    busy=true;error='';
    try{detail=await client.library.migration(run.id);preview=null;approved=false;requestID=''}catch(cause){fail(cause)}finally{busy=false}
  }
  async function resume():Promise<void>{
    if(!detail)return;
    requestID=detail.run.id;destinationRoot=detail.run.destinationRoot;manifest=detail.manifest;await prepare();
  }
  async function apply():Promise<void>{
    if(!preview||!approved)return;busy=true;error='';
    try{detail=await client.library.applyMigration({id:preview.id,token:preview.token,confirmed:true});preview=null;approved=false;requestID='';runs=(await client.library.migrations()).runs}catch(cause){fail(cause)}finally{busy=false}
  }
  async function resolve(conflict:MigrationConflictDTO,decision:'keep_local'|'use_source'):Promise<void>{
    if(!detail)return;
    if(decision==='use_source'&&!confirm('Use this source value as a photo-wide user override? This affects all versions. The earlier local value remains in metadata history.'))return;
    busy=true;error='';
    try{await client.library.resolveMigration({run:detail.run.id,id:conflict.id,revision:conflict.revision,decision});detail=await client.library.migration(detail.run.id)}catch(cause){fail(cause)}finally{busy=false}
  }
  function download():void{
    if(!detail?.report)return;
    const url=URL.createObjectURL(new Blob([detail.report],{type:'application/json'})),a=document.createElement('a');
    a.href=url;a.download=`piclib-preservation-${detail.run.id}.json`;a.click();URL.revokeObjectURL(url);
  }
  onMount(()=>{mounted=true;return()=>{mounted=false}});
</script>
<details data-migrations ontoggle={event=>{opened=event.currentTarget.open;if(opened)void refresh()}}>
  <summary>Normalized migration infrastructure — Apple adapters blocked</summary>
  <p>Aperture and Photos schema adapters remain unsupported pending complete, consented fixtures. This developer-facing workflow accepts only <code>piclib-normalized-v1</code> manifests, not Apple packages or catalog databases. No file-only fallback, cloud download, alias guessing or automatic duplicate collapse is performed.</p>
  <p>Every present resource requires an explicitly authorized root, relative path and expected SHA-256. The destination must be separate from source roots and have write approval in Verified imports below. Preview does not copy files. Approval retains provenance, unavailable versions and unsupported attributes; only verified copies become catalog originals.</p>
  {#if error}<p role="alert">{error}</p>{/if}
  <fieldset disabled={busy}>
    <legend>Review a normalized manifest</legend>
    <label>Normalized JSON file<input type="file" accept=".json,application/json" onchange={event=>void read(event.currentTarget.files?.[0])}/></label>
    <label>Manifest JSON<textarea rows="8" bind:value={manifest} oninput={changed}></textarea></label>
    <label>Separate destination<select bind:value={destinationRoot} onchange={changed}><option value="">Select an approved root</option>{#each roots.filter(r=>r.root.active&&r.writeApproved) as r}<option value={r.root.id}>{r.root.name} ({r.root.id})</option>{/each}</select></label>
    <button disabled={busy||!manifest||!destinationRoot} onclick={()=>void prepare()}>Prepare migration preview</button>
    {#if preview}<p>{preview.assets} source assets; {preview.copies} verified copies, {preview.bytes} bytes. Expires {preview.expires}.</p>
      <label><input type="checkbox" bind:checked={approved}/> I reviewed the normalized source data, explicit reuse choices, unavailable/unsupported resources and destination, and approve this migration.</label>
      <button disabled={!approved} onclick={()=>void apply()}>Approve normalized migration</button>
    {/if}
    <button onclick={()=>void refresh()}>Refresh migration history</button>
    {#each runs as run(run.id)}<button onclick={()=>void select(run)}>{run.id} — {run.state} ({run.assets} assets)</button>{/each}
  </fieldset>
  {#if detail}
    <h3>Preservation review: {detail.run.state}</h3>
    <p>{detail.run.detail}</p>
    <p>Retry or cancel copy jobs in Verified imports. Migration-aware rollback is not implemented; generic file undo is disabled for these jobs. Existing version/album titles and hierarchy stay local; membership is additive, and source removals never delete objects.</p>
    {#if detail.run.state==='prepared'&&!preview}<button disabled={busy} onclick={()=>void resume()}>Resume unexpired preview</button>{/if}
    <details><summary>Preserved normalized source snapshot</summary><pre>{detail.manifest}</pre></details>
    {#if detail.report}<button onclick={download}>Download saved preservation report</button><details><summary>Immutable completion report</summary><pre>{detail.report}</pre></details>{/if}
    {#each detail.conflicts as conflict(conflict.id)}
      <section aria-label="Imported metadata conflict"><h4>{conflict.source} — {conflict.field}: {conflict.state}</h4>
        <p>Local: <code>{conflict.local}</code></p><p>Source: <code>{conflict.incoming}</code></p>
        {#if conflict.state==='unresolved'}<button disabled={busy} onclick={()=>void resolve(conflict,'keep_local')}>Keep local value</button><button disabled={busy} onclick={()=>void resolve(conflict,'use_source')}>Use source as photo-wide override</button>{/if}
      </section>
    {/each}
  {/if}
  {#if busy}<p role="status">Processing normalized migration…</p>{/if}
</details>
<style>textarea{display:block;width:100%;font-family:monospace}pre{white-space:pre-wrap;overflow-wrap:anywhere;max-height:30rem;overflow:auto}button{margin:.25rem}</style>
