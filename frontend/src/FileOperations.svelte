<script lang="ts">
  import {onMount} from 'svelte';
  import type {Client} from './api';
  import type {OperationRootDTO,OperationDTO,ImportCommand,ImportPreviewDTO,RecoveryDTO,OperationItemsDTO} from './contracts';
  import {fileSHA256,chunkSHA256,chunkBytes} from './uploads';
  let {client,onfailure}:{client:Client;onfailure:(cause:unknown)=>void}=$props();
  let roots=$state<OperationRootDTO[]>([]),operations=$state<OperationDTO[]>([]),busy=$state(false),error=$state(''),status=$state(''),opened=$state(false);
  let sourceRoot=$state(''),source=$state(''),destinationRoot=$state(''),prefix=$state('Imported'),description=$state(''),decision=$state('inspect'),reuseFile=$state(''),targetPhoto=$state(''),uploadId=$state(''),uploadFile=$state<File|null>(null);
  let prepared=$state<ImportPreviewDTO|null>(null),approved=$state(false),undoApproved=$state(false),cleanupApproved=$state(false),paused=$state(false);
  let requestID='',mounted=false,refreshing=false;
  let recovery=$state<RecoveryDTO|null>(null);
  let items=$state<OperationItemsDTO|null>(null);
  function fail(cause:unknown):void{error=cause instanceof Error?cause.message:String(cause);onfailure(cause)}
  function changed():void{prepared=null;approved=false;requestID=''}
  async function refresh():Promise<void>{
    if(refreshing)return;refreshing=true;
    try{const [r,o]=await Promise.all([client.library.operationRoots(),client.isOwner?client.library.operations():Promise.resolve(null)]);if(mounted){roots=r.roots;operations=o?.operations??[];recovery=o?.recovery??null}}catch(cause){fail(cause)}finally{refreshing=false}
  }
  async function writeApproval(item:OperationRootDTO,approved:boolean):Promise<void>{
    busy=true;error='';
    try{await client.library.approveWrites({rootId:item.root.id,expectedRevision:item.root.revision,approved});await refresh()}catch(cause){fail(cause)}finally{busy=false}
  }
  async function prepare():Promise<void>{
    busy=true;error='';approved=false;
    if(!requestID)requestID=crypto.randomUUID();
    const input:ImportCommand={requestId:requestID,sourceRoot:uploadId?'':sourceRoot,source:uploadId?'':source,uploadId,destinationRoot,prefix,description,decision,reuseFile,targetPhoto};
    try{prepared=await client.library.prepareImport(input);status=decision==='skip'?'Skipped: no catalog import or copy requested.':decision==='inspect'?'Inspection only. Choose an explicit duplicate/version decision and prepare a copy preview.':'Preview ready. Review the destination and hash, then separately approve the verified copy.'}
    catch(cause){fail(cause)}finally{busy=false}
  }
  async function apply():Promise<void>{
    if(!prepared?.token||!approved)return;busy=true;error='';
    try{const op=await client.library.applyImport({id:prepared.id,token:prepared.token,confirmed:true});status='Verified copy queued: '+op.id;changed();await refresh()}catch(cause){fail(cause)}finally{busy=false}
  }
  async function transfer():Promise<void>{
    const file=uploadFile;if(!file)return;busy=true;error='';paused=false;
    try{
      const checksum=await fileSHA256(file,n=>{status=`Hashing selected file: ${n} / ${file.size} bytes`});
      if(paused){status='Paused before staging.';return}
      const id=uploadId||crypto.randomUUID();uploadId=id;localStorage.setItem('piclib-upload-id',id);
      let upload=await client.library.createUpload({id,name:file.name,bytes:String(file.size),sha256:checksum});
      if(upload.state==='expired')throw new Error('Upload expired. Explicitly discard staging, clear its ID and start again.');
      while(Number(upload.offset)<file.size){
        if(paused){status='Transfer paused. Keep this upload ID and reselect the same file to resume.';return}
        const offset=Number(upload.offset),chunk=file.slice(offset,offset+chunkBytes);
        upload=await client.uploadChunk(id,upload.offset,chunk,await chunkSHA256(chunk));
        status=`Staged ${upload.offset} / ${upload.bytes} bytes. Resume ID: ${id}`;
      }
      upload=await client.library.completeUpload(id);changed();status=`Staging verified: ${upload.sha256}. Prepare an import preview; no source root was modified.`;
    }catch(cause){fail(cause)}finally{busy=false}
  }
  async function cleanup():Promise<void>{
    if(!uploadId||!cleanupApproved)return;busy=true;error='';
    try{await client.library.expireUpload(uploadId);uploadId='';localStorage.removeItem('piclib-upload-id');cleanupApproved=false;changed();status='Private upload staging discarded; originals and recovery files were not touched.'}catch(cause){fail(cause)}finally{busy=false}
  }
  async function control(op:OperationDTO,action:'cancel'|'retry'):Promise<void>{
    busy=true;error='';
    try{const job=await client.library.job(op.jobId);await client.library.controlJob(op.jobId,action,job.job.revision);await refresh()}catch(cause){fail(cause)}finally{busy=false}
  }
  async function undo(op:OperationDTO):Promise<void>{
    if(!undoApproved)return;busy=true;error='';
    try{await client.library.undoOperation({id:op.id,confirmed:true});undoApproved=false;await refresh()}catch(cause){fail(cause)}finally{busy=false}
  }
  onMount(()=>{mounted=true;uploadId=localStorage.getItem('piclib-upload-id')??'';const timer=setInterval(()=>{if(opened)void refresh()},2000);return()=>{mounted=false;clearInterval(timer)}});
</script>
<details data-file-operations ontoggle={event=>{opened=event.currentTarget.open;if(opened)void refresh()}}>
  <summary>{client.isOwner?'Verified imports, write approvals and recovery':'Verified imports and uploads'}</summary>
  <p>Unmanaged originals stay in place and unchanged. Copies need explicit managed destination write approval. Only already-managed files can move, with source approval and root-local recovery. Scans are blocked while an operation owns paths in a root. For discovered photos, prefer Import selected discoveries to preserve their IDs and annotations.</p>
  {#if error}<p role="alert">{error}</p>{/if}
  {#if status}<p role="status">{status}</p>{/if}
  {#if client.isOwner}<fieldset disabled={busy}><legend>Explicit root write consent (separate from read authorization)</legend>
    {#each roots as item(item.root.id)}
      <label><input type="checkbox" checked={item.writeApproved} disabled={!item.root.active||item.root.kind!=='managed'} onchange={event=>void writeApproval(item,event.currentTarget.checked)}/> Allow verified publications and conditional recovery writes in {item.root.name} ({item.root.id}, {item.root.kind==='managed'?'managed':'unmanaged: read-only'}, read grant {item.root.revision})</label>
    {/each}
  </fieldset>{/if}
  <fieldset disabled={busy}><legend>Private browser staging</legend>
    <p>8 MiB streamed chunks, full-file and chunk SHA-256, 8 GiB/file, 16 GiB/16 sessions total. Sessions expire after 24 hours; discard expired staging explicitly to release quota. No original or recovery content is purged automatically.</p>
    <label>Photo to stage<input type="file" accept=".jpg,.jpeg,.png,.tif,.tiff,.orf" onchange={event=>{uploadFile=event.currentTarget.files?.[0]??null;changed()}}/></label>
    <label>Upload/resume ID<input bind:value={uploadId} oninput={changed} placeholder="Blank creates a new session"/></label>
    <button disabled={!uploadFile} onclick={()=>void transfer()}>Stage or resume selected file</button>
    {#if client.isOwner}<label><input type="checkbox" bind:checked={cleanupApproved}/> Discard only this private upload staging, not originals or recovery</label>
    <button disabled={!uploadId||!cleanupApproved} onclick={()=>void cleanup()}>Discard private staging</button>
    {/if}
  </fieldset>
  {#if busy}<button onclick={()=>{paused=true}}>Pause after current upload chunk</button>{/if}
  <form onsubmit={event=>{event.preventDefault();void prepare()}}>
    <fieldset disabled={busy}><legend>Explicit copy import</legend>
      <p>Use a completed upload ID above, or one safe relative file in an authorized root. Inspect first to see exact duplicates; no automatic duplicate collapse occurs.</p>
      <label>Authorized source root<select bind:value={sourceRoot} onchange={()=>{if(sourceRoot)uploadId='';changed()}}><option value="">Use completed upload</option>{#each roots.filter(x=>x.root.active) as item}<option value={item.root.id}>{item.root.name} ({item.root.id})</option>{/each}</select></label>
      <label>Source relative file<input bind:value={source} oninput={changed} placeholder="folder/photo.orf"/></label>
      <label>Destination root<select bind:value={destinationRoot} onchange={changed}><option value="">Select destination</option>{#each roots.filter(x=>x.root.active&&x.root.kind==='managed') as item}<option value={item.root.id}>{item.root.name} ({item.root.id})</option>{/each}</select></label>
      <label>Destination folder<input bind:value={prefix} oninput={changed}/></label>
      <label>Description<input bind:value={description} oninput={changed}/></label>
      <label>Explicit import decision<select bind:value={decision} onchange={changed}><option value="inspect">Inspect only</option><option value="skip">Skip without importing</option><option value="separate">Keep as a separate photo, including exact duplicates</option><option value="reuse">Add another file to an exact existing representation</option><option value="version">Add as a new version of an existing photo</option></select></label>
      <label>Exact-match file ID (reuse only)<input bind:value={reuseFile} oninput={changed}/></label>
      <label>Existing photo ID (add-as-version only)<input bind:value={targetPhoto} oninput={changed}/></label>
      <button>Inspect / prepare verified copy preview</button>
    </fieldset>
  </form>
  {#if prepared}
    <section aria-label="Verified import preview">
      <p>{prepared.format}, {prepared.width} × {prepared.height}; {prepared.bytes} bytes; SHA-256 {prepared.sha256}.</p>
      {#each prepared.warnings as warning}<p>{warning}</p>{/each}
      {#if prepared.sidecarSource}<p>Unchanged XMP: {prepared.sidecarSource} → {prepared.sidecarDestination}; SHA-256 {prepared.sidecarSha256}.</p>{/if}
      {#each prepared.duplicates as duplicate}<p>Exact match: photo {duplicate.photoId}, file {duplicate.fileId}, {duplicate.path}.</p>{/each}
      {#if prepared.token}
        <p>Destination: {prepared.destination}; expires {prepared.expires}. Reservation IDs remain as hidden audit tombstones if abandoned.</p>
        <label><input type="checkbox" bind:checked={approved}/> I approve copying these verified bytes to this exact destination.</label>
        <button disabled={busy||!approved} onclick={()=>void apply()}>Approve verified import copy</button>
      {/if}
    </section>
  {/if}
  {#if client.isOwner}<section aria-label="File operation recovery">
    <h3>Recent operations and recovery manifests</h3>
    {#if recovery}<p>Journal-tracked recovery: {recovery.trackedBytes} bytes; 30-day eligible: {recovery.eligibleBytes} bytes. Staging reserved: {recovery.stagingReservedBytes} / 17179869184 bytes; committed: {recovery.stagingCommittedBytes} bytes. These are journal counts, not a physical disk-usage scan.</p>{/if}
    <p>Recovery is retained without automatic deletion. After 30 days it is eligible for a separately designed purge, not deleted. A manifest records original paths, hashes, owned inodes, checkpoints and retained recovery paths. Undo is conditional on unchanged files/catalog; conflicts retain all bytes for review.</p>
    <label><input type="checkbox" bind:checked={undoApproved}/> Approve conditional undo of the next chosen operation, restoring moved originals and retaining publications in destination recovery.</label>
    {#each operations as op(op.id)}
      <details><summary>{op.mode} {op.state}: {op.id}</summary>
        <p>Job: {op.jobState}; checkpoints: {op.processed} / {op.total}. {op.error||'No operation error reported.'} Created {op.createdAt}; updated {op.updatedAt}.</p>
        <a href={'/api/v1/operations/'+encodeURIComponent(op.id)+'/manifest'} download={'piclib-operation-'+op.id+'.json'}>Export recovery manifest</a>
        <button disabled={busy} onclick={()=>{void client.library.operationItems(op.id).then(result=>{items=result}).catch(fail)}}>Show per-file outcomes</button>
        {#if items?.id===op.id}<ul aria-label="Per-file operation outcomes">{#each items.items as item(item.ordinal)}<li>{item.source} to {item.destination}: {item.reuse?'verified reuse':item.sidecar?'sidecar copy':'verified copy'} · {item.state} {item.error}</li>{/each}</ul>{/if}
        <button disabled={busy} onclick={()=>void control(op,'cancel')}>Request safe cancellation</button>
        <button disabled={busy} onclick={()=>void control(op,'retry')}>Resume / retry after resolving errors</button>
        <button disabled={busy||!undoApproved||op.state==='undone'||op.mode==='migration-copy'} onclick={()=>void undo(op)}>Queue conditional undo / restore</button>
      </details>
    {/each}
    <button disabled={busy} onclick={()=>void refresh()}>Refresh operations and write grants</button>
  </section>{/if}
</details>
