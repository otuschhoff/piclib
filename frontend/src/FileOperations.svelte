<script lang="ts">
  import {onMount} from 'svelte';
  import {APIError,type Client} from './api';
  import {estimateRemaining,formatBytes} from './format';
  import {createRefresh} from './refresh';
  import type {OperationRootDTO,OperationDTO,ImportCommand,ImportPreviewDTO,RecoveryDTO,RecoveryItemDTO,RecoveryPurgeCommand,RecoveryPurgeDTO,OperationItemsDTO,JobDTO} from './contracts';
  import JobActions from './JobActions.svelte';
  import {fileSHA256,chunkSHA256,chunkBytes} from './uploads';
  let {client,onfailure}:{client:Client;onfailure:(cause:unknown)=>void}=$props();
  let roots=$state<OperationRootDTO[]>([]),operations=$state<OperationDTO[]>([]),busy=$state(false),error=$state(''),status=$state(''),opened=$state(false);
  let sourceRoot=$state(''),source=$state(''),destinationRoot=$state(''),prefix=$state('Imported'),description=$state(''),decision=$state('inspect'),reuseFile=$state(''),targetPhoto=$state(''),uploadId=$state(''),uploadFile=$state<File|null>(null);
  let prepared=$state<ImportPreviewDTO|null>(null),approved=$state(false),undoApproved=$state(false),cleanupApproved=$state(false),paused=$state(false),transferring=$state(false);
  let requestID='',mounted=false,refreshing=false;
  let recovery=$state<RecoveryDTO|null>(null);
  let recoveryList=$state<RecoveryItemDTO[]>([]),recoveryLoaded=$state(false),recoveryEligibleOnly=$state(false),selectedRecovery=$state<string[]>([]);
  let purgeMode=$state<'trash'|'unlink'>('trash'),purgeOverrideCooling=$state(false),purgeAllowUnverified=$state(false),purgeApproved=$state(false),purgeResult=$state<RecoveryPurgeDTO|null>(null);
  let purgePending:RecoveryPurgeCommand|null=null;
  let items=$state<OperationItemsDTO|null>(null);
  let submitted=$state<OperationDTO|null>(null),job=$state<JobDTO|null>(null);
  function fail(cause:unknown):void{error=cause instanceof Error?cause.message:String(cause);onfailure(cause)}
  function changed():void{prepared=null;approved=false;requestID=''}
  function clearPurge():void{purgeApproved=false;purgePending=null}
  function recoveryKey(item:RecoveryItemDTO):string{return `${item.operationId}:${item.ordinal}`}
  const chosenRecovery=$derived(recoveryList.filter(it=>selectedRecovery.includes(recoveryKey(it))));
  const chosenBytes=$derived(chosenRecovery.reduce((sum,it)=>sum+Number(it.bytes),0));
  const chosenNeedsCoolingOverride=$derived(chosenRecovery.some(it=>!it.eligible30d));
  const chosenNeedsKeeperOverride=$derived(chosenRecovery.some(it=>it.liveKeeperCount===0));
  const refreshTask=createRefresh(refreshSnapshot,fail);
  function refresh():Promise<void>{return refreshTask.request()}
  async function refreshSnapshot():Promise<void>{
    if(refreshing)return;refreshing=true;
    const active=client,tracked=submitted;
    try{const [r,o,current]=await Promise.all([active.library.operationRoots(),active.isOwner?active.library.operations():Promise.resolve(null),tracked?active.library.job(tracked.jobId):Promise.resolve(null)]);if(mounted&&client===active){roots=r.roots;operations=o?.operations??[];recovery=o?.recovery??null;if(submitted?.id===tracked?.id)job=current?.job??null}}catch(cause){fail(cause)}finally{refreshing=false}
  }
  async function writeApproval(item:OperationRootDTO,approved:boolean):Promise<void>{
    busy=true;error='';
    try{await client.library.approveWrites({rootId:item.root.id,expectedRevision:item.root.revision,approved});changed();status='Destination consent updated. Prepare a fresh copy preview before approval.';await refresh()}catch(cause){fail(cause)}finally{busy=false}
  }
  async function prepare():Promise<void>{
    busy=true;error='';approved=false;prepared=null;
    if(!requestID)requestID=crypto.randomUUID();
    const input:ImportCommand={requestId:requestID,sourceRoot:uploadId?'':sourceRoot,source:uploadId?'':source,uploadId,destinationRoot,prefix,description,decision,reuseFile,targetPhoto};
    try{prepared=await client.library.prepareImport(input);status=decision==='skip'?'Skipped: no catalog import or copy requested.':decision==='inspect'?'Inspection only. Choose an explicit duplicate/version decision and prepare a copy preview.':'Preview ready. Review the destination and hash, then separately approve the verified copy.'}
    catch(cause){fail(cause)}finally{busy=false}
  }
  async function apply():Promise<void>{
    if(!prepared?.token||!approved)return;busy=true;error='';
    try{const op=await client.library.applyImport({id:prepared.id,token:prepared.token,confirmed:true});submitted=op;job=null;changed();await refresh();status='Verified copy queued: '+op.id}catch(cause){if(cause instanceof APIError&&cause.status===409)changed();fail(cause)}finally{busy=false}
  }
  async function transfer():Promise<void>{
    const file=uploadFile;if(!file)return;busy=true;transferring=true;error='';paused=false;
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
    }catch(cause){fail(cause)}finally{busy=false;transferring=false}
  }
  async function cleanup():Promise<void>{
    if(!uploadId||!cleanupApproved)return;busy=true;error='';
    try{await client.library.expireUpload(uploadId);uploadId='';localStorage.removeItem('piclib-upload-id');cleanupApproved=false;changed();status='Private upload staging discarded; originals and recovery files were not touched.'}catch(cause){fail(cause)}finally{busy=false}
  }
  async function control(op:OperationDTO,action:'cancel'|'retry'):Promise<void>{
    busy=true;error='';
    try{const current=await client.library.job(op.jobId);if(!client.canControlJob(current.job))throw Error('Only the initiating editor or owner can control this copy job');await client.library.controlJob(op.jobId,action,current.job.revision);await refresh()}catch(cause){fail(cause)}finally{busy=false}
  }
  async function undo(op:OperationDTO):Promise<void>{
    if(!undoApproved)return;busy=true;error='';
    try{await client.library.undoOperation({id:op.id,confirmed:true});undoApproved=false;await refresh()}catch(cause){fail(cause)}finally{busy=false}
  }
  async function loadRecoveryItems():Promise<void>{
    busy=true;error='';clearPurge();purgeResult=null;
    try{
      const res=await client.library.recoveryItems({eligibleOnly:recoveryEligibleOnly,limit:200});
      recovery=res.summary;recoveryList=res.items;recoveryLoaded=true;
      const valid=new Set(res.items.map(recoveryKey));
      selectedRecovery=selectedRecovery.filter(k=>valid.has(k));
    }catch(cause){fail(cause)}finally{busy=false}
  }
  function selectRecoveryPreset(kind:'eligible'|'duplicates'):void{
    clearPurge();
    if(kind==='eligible'){
      selectedRecovery=recoveryList.filter(it=>it.eligible30d&&it.liveKeeperCount>0).map(recoveryKey);
    }else{
      selectedRecovery=recoveryList.filter(it=>it.isDuplicateCleanup&&it.liveKeeperCount>0).map(recoveryKey);
    }
  }
  async function runPurge():Promise<void>{
    if(!chosenRecovery.length||!purgeApproved)return;
    if(chosenNeedsCoolingOverride&&!purgeOverrideCooling)return;
    if(chosenNeedsKeeperOverride&&!purgeAllowUnverified)return;
    busy=true;error='';
    try{
      purgePending??={
        requestId:crypto.randomUUID(),
        mode:purgeMode,
        items:chosenRecovery.map(it=>({operationId:it.operationId,ordinal:it.ordinal})),
        overrideCoolingOff:purgeOverrideCooling,
        allowUnverifiedKeeper:purgeAllowUnverified,
        confirmed:true
      };
      const res=await client.library.purgeRecovery(purgePending);
      purgeResult=res;
      status=`Recovery purge finished (${res.mode}): ${res.purgedCount} purged (${formatBytes(res.reclaimedBytes)} reclaimed), ${res.failedCount} skipped/failed. Operation manifests remain preserved.`;
      clearPurge();selectedRecovery=[];
      await Promise.all([refresh(),loadRecoveryItems()]);
    }catch(cause){fail(cause)}finally{busy=false}
  }
  onMount(()=>{mounted=true;uploadId=localStorage.getItem('piclib-upload-id')??'';const unsubscribe=client.subscribeInvalidation(()=>{if(opened)void refresh()});return()=>{mounted=false;unsubscribe();refreshTask.dispose()}});
</script>
<details data-file-operations ontoggle={event=>{opened=event.currentTarget.open;if(opened)void refresh()}}>
  <summary>Advanced: single-file upload &amp; recovery</summary>
  <p class="sources-hint">Stage a local file or inspect one relative file in an authorized folder, choose an explicit duplicate/version decision, and approve the verified copy; keep the upload/resume ID to resume a paused upload. For already-scanned photos, use <strong>Import selected discoveries</strong> above to preserve photo IDs and annotations.</p>
  {#if error}<p role="alert">{error}</p>{/if}
  {#if status}<p role="status">{status}</p>{/if}
  {#if submitted&&job}<section aria-label="Current file import job" data-state={job.state}><h4>4. Follow copy progress</h4><p class="sources-meta">Job <strong>{job.state}</strong>: {job.completed}/{job.total} completed · {job.failed} failed · {job.cancelled} cancelled.</p><JobActions {client} {job} {busy} oncontrol={retry=>{if(submitted)void control(submitted,retry?'retry':'cancel')}}/></section>{/if}
  {#if client.isOwner}<details data-write-consent><summary>Managed destination write consent</summary><fieldset disabled={busy}><legend>Explicit root write consent (separate from read authorization)</legend>
    {#each roots as item(item.root.id)}
      <label><input type="checkbox" checked={item.writeApproved} disabled={!item.root.active||item.root.kind!=='managed'} onchange={event=>void writeApproval(item,event.currentTarget.checked)}/> Allow verified publications and recovery writes in <strong>{item.root.name}</strong> ({item.root.id}, {item.root.kind==='managed'?'managed':'read-only'})</label>
    {/each}
  </fieldset></details>{/if}
  <fieldset disabled={busy}><legend>1. Choose a local file — Private browser staging</legend>
    <details><summary>Staging limits &amp; integrity</summary><p class="sources-hint">8 MiB SHA-256 verified chunks · up to 8 GiB/file and 16 GiB total · sessions expire after 24 hours. Discard expired staging explicitly to release quota.</p></details>
    <label>Photo to stage<input type="file" accept=".jpg,.jpeg,.png,.tif,.tiff,.orf" onchange={event=>{uploadFile=event.currentTarget.files?.[0]??null;changed()}}/></label>
    <label>Upload/resume ID<input bind:value={uploadId} oninput={changed} placeholder="Blank creates a new session"/></label>
    <button class="primary" disabled={!uploadFile} onclick={()=>void transfer()}>Stage or resume selected file</button>
    {#if client.isOwner}<label><input type="checkbox" bind:checked={cleanupApproved}/> Discard only this private upload staging, not originals or recovery</label>
    <button class="quiet" disabled={!uploadId||!cleanupApproved} onclick={()=>void cleanup()}>Discard private staging</button>
    {/if}
  </fieldset>
  {#if transferring}<button disabled={paused} onclick={()=>{paused=true}}>Pause after current upload chunk</button>{/if}
  <form onsubmit={event=>{event.preventDefault();void prepare()}}>
    <fieldset disabled={busy}><legend>2. Inspect file &amp; choose a managed destination</legend>
      <p class="sources-hint">Use a completed upload ID above, or one relative file in an authorized root. Inspect first to check for exact duplicates.</p>
      <label>Authorized source root<select bind:value={sourceRoot} onchange={()=>{if(sourceRoot)uploadId='';changed()}}><option value="">Use completed upload</option>{#each roots.filter(x=>x.root.active) as item}<option value={item.root.id}>{item.root.name} ({item.root.id})</option>{/each}</select></label>
      <label>Source relative file<input bind:value={source} oninput={changed} placeholder="folder/photo.orf"/></label>
      <label>Destination root<select bind:value={destinationRoot} onchange={changed}><option value="">Select destination</option>{#each roots.filter(x=>x.root.active&&x.root.kind==='managed') as item}<option value={item.root.id}>{item.root.name} ({item.root.id})</option>{/each}</select></label>
      <label>Destination folder<input bind:value={prefix} oninput={changed}/></label>
      <label>Description<input bind:value={description} oninput={changed}/></label>
      <label>Explicit import decision<select bind:value={decision} onchange={()=>{reuseFile='';targetPhoto='';changed()}}><option value="inspect">Inspect only</option><option value="skip">Skip without importing</option><option value="separate">Keep as a separate photo, including exact duplicates</option><option value="reuse">Add another file to an exact existing representation</option><option value="version">Add as a new version of an existing photo</option></select></label>
      {#if decision==='reuse'}<label>Exact-match file ID (reuse only)<input bind:value={reuseFile} oninput={changed}/></label>{/if}
      {#if decision==='version'}<label>Existing photo ID (add-as-version only)<input bind:value={targetPhoto} oninput={changed}/></label>{/if}
      <button class="primary">Inspect / prepare verified copy preview</button>
    </fieldset>
  </form>
  {#if prepared}
    <section aria-label="Verified import preview">
      <h4>3. Review inspection &amp; approve exact copy</h4>
      <p class="sources-meta"><strong>{prepared.format.toUpperCase()}</strong> · {prepared.width} × {prepared.height} · <strong>{formatBytes(prepared.bytes)}</strong> · SHA-256 <code>{prepared.sha256.slice(0,16)}…</code></p>
      {#each prepared.warnings as warning}<p class="sources-hint">{warning}</p>{/each}
      {#if prepared.sidecarSource}<p class="sources-meta">Unchanged XMP: {prepared.sidecarSource} → {prepared.sidecarDestination}</p>{/if}
      {#each prepared.duplicates as duplicate}<p class="sources-meta">Exact match: photo {duplicate.photoId}, file {duplicate.fileId}, {duplicate.path}.</p>{/each}
      {#if prepared.token}
        <p class="sources-meta">Destination: <strong>{prepared.destination}</strong> · preview expires {prepared.expires}.</p>
        <label><input type="checkbox" bind:checked={approved}/> I approve copying these verified bytes to this exact destination.</label>
        <button class="primary" disabled={busy||!approved} onclick={()=>void apply()}>Approve verified import copy</button>
      {/if}
    </section>
  {/if}
  {#if client.isOwner}<details data-import-recovery><summary>Copy progress, per-file outcomes &amp; recovery</summary><section aria-label="File operation recovery">
    <h3>Recent operations and recovery manifests</h3>
    {#if recovery}<p class="sources-meta">Recovery retained: <strong>{formatBytes(recovery.trackedBytes)}</strong> · 30-day eligible: <strong>{formatBytes(recovery.eligibleBytes)}</strong> · previously reclaimed: <strong>{formatBytes(recovery.purgedBytes)}</strong> · staging: {formatBytes(recovery.stagingCommittedBytes)} / {formatBytes(recovery.stagingReservedBytes)} reserved.</p>{/if}
    <p class="sources-hint">Retired files stay in root-local recovery until you explicitly undo or purge them. Export any operation's manifest below for an offline audit trail.</p>
    <label><input type="checkbox" bind:checked={undoApproved}/> Approve conditional undo of the next chosen operation, restoring moved originals and retaining publications in destination recovery.</label>
    {#each operations as op(op.id)}
      {@const opEta=op.jobState==='running'?estimateRemaining(op.processed,op.total,Date.parse(op.createdAt),Math.max(Date.now(),Date.parse(op.updatedAt)||0)):null}
      <details><summary>{op.mode} {op.state}: {op.id}</summary>
        <p>Job: {op.jobState}; checkpoints: {op.processed} / {op.total}{#if opEta} ({opEta.label}){/if}. {op.error||'No operation error reported.'} Created {op.createdAt}; updated {op.updatedAt}.</p>
        <a href={'/api/v1/operations/'+encodeURIComponent(op.id)+'/manifest'} download={'piclib-operation-'+op.id+'.json'}>Export recovery manifest</a>
        <button disabled={busy} onclick={()=>{void client.library.operationItems(op.id).then(result=>{items=result}).catch(fail)}}>Show per-file outcomes</button>
        {#if items?.id===op.id}<ul aria-label="Per-file operation outcomes">{#each items.items as item(item.ordinal)}<li>{item.source} to {item.destination}: {item.reuse?'verified reuse':item.sidecar?'sidecar copy':'verified copy'} · {item.state} {item.error}</li>{/each}</ul>{/if}
        <button disabled={busy} onclick={()=>void control(op,'cancel')}>Request safe cancellation</button>
        <button disabled={busy} onclick={()=>void control(op,'retry')}>Resume / retry after resolving errors</button>
        <button disabled={busy||!undoApproved||op.state==='undone'||op.mode==='migration-copy'} onclick={()=>void undo(op)}>Queue conditional undo / restore</button>
      </details>
    {/each}
    <details data-recovery-purge>
      <summary>Reclaim disk space from recovery (guarded purge)</summary>
      <p>Export operation manifests before purging if you want an offline audit record. Every item is re-verified against its live SHA-256 and requires a reachable live keeper on disk unless explicitly overridden.</p>
      <fieldset disabled={busy}>
        <legend>Inspect retained recovery items</legend>
        <label><input type="checkbox" bind:checked={recoveryEligibleOnly} onchange={()=>void loadRecoveryItems()}/> Only show 30-day eligible items</label>
        <button onclick={()=>void loadRecoveryItems()}>Inspect recovery items to reclaim space</button>
      </fieldset>
      {#if recoveryLoaded}
        {#if !recoveryList.length}
          <p>No unpurged recovery items match this filter.</p>
        {:else}
          <div>
            <button disabled={busy} onclick={()=>selectRecoveryPreset('eligible')}>Select 30-day eligible with live keeper</button>
            <button disabled={busy} onclick={()=>selectRecoveryPreset('duplicates')}>Select all retired duplicates with live keeper</button>
          </div>
          <ul aria-label="Retained recovery items">
            {#each recoveryList as item(recoveryKey(item))}
              <li>
                <label>
                  <input type="checkbox" value={recoveryKey(item)} bind:group={selectedRecovery} onchange={clearPurge} disabled={busy}/>
                  <strong>{item.originalPath}</strong> ({item.rootName}) · {formatBytes(item.bytes)} · {item.ageDays}d old · {item.eligible30d?'30-day eligible':'within 30-day cooling-off'} · {item.liveKeeperCount>0?`Keeper verified (${item.liveKeeperCount} live)`:'Keeper offline/missing'}
                </label>
              </li>
            {/each}
          </ul>
          <fieldset disabled={busy}>
            <legend>Purge mode &amp; safety confirmations</legend>
            <label>Removal mode
              <select bind:value={purgeMode} onchange={clearPurge}>
                <option value="trash">Move to OS Trash</option>
                <option value="unlink">Permanently delete to free space immediately</option>
              </select>
            </label>
            {#if chosenNeedsCoolingOverride}
              <label><input type="checkbox" bind:checked={purgeOverrideCooling} onchange={clearPurge}/> Override 30-day cooling-off window for recently retired files</label>
            {/if}
            {#if chosenNeedsKeeperOverride}
              <label><input type="checkbox" bind:checked={purgeAllowUnverified} onchange={clearPurge}/> Allow purging selected items that have no currently reachable live keeper</label>
            {/if}
            <label><input type="checkbox" bind:checked={purgeApproved}/> Confirm {purgeMode==='trash'?'moving to OS Trash':'permanently deleting'} {chosenRecovery.length} recovery file(s) ({formatBytes(String(chosenBytes))}); undo will no longer be available for purged operations</label>
            <button disabled={busy||!chosenRecovery.length||!purgeApproved||(chosenNeedsCoolingOverride&&!purgeOverrideCooling)||(chosenNeedsKeeperOverride&&!purgeAllowUnverified)} onclick={()=>void runPurge()}>Reclaim space from selected recovery items</button>
          </fieldset>
        {/if}
      {/if}
      {#if purgeResult}
        <p role="status">Purge {purgeResult.id}: {purgeResult.purgedCount} purged ({formatBytes(purgeResult.reclaimedBytes)}), {purgeResult.failedCount} failed.</p>
        {#if purgeResult.items.some(i=>i.status!=='purged')}
          <ul>{#each purgeResult.items.filter(i=>i.status!=='purged') as f(f.operationId+':'+f.ordinal)}<li>{f.path||f.operationId}: {f.error}</li>{/each}</ul>
        {/if}
      {/if}
    </details>
    <button disabled={busy} onclick={()=>void refresh()}>Refresh operations and write grants</button>
  </section></details>{:else}<p>Your submitted copy jobs remain in Activity, including partial results and permission-scoped cancellation/retry. Only the owner can administer root consent, recovery manifests and private staging cleanup.</p>{/if}
</details>
