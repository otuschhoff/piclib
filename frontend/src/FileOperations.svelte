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
  function formatTime(iso:string):string{
    if(!iso)return '';
    const d=new Date(iso);
    if(Number.isNaN(d.getTime()))return iso;
    return new Intl.DateTimeFormat(undefined,{dateStyle:'medium',timeStyle:'short'}).format(d);
  }
  function isJobActive(state:string):boolean{
    return state==='queued'||state==='running'||state==='cancel_requested';
  }
  function opStatus(op:OperationDTO):{label:string;tone:'ok'|'warn'|'neutral';hint:string}{
    if(op.jobState==='queued')return {label:'Queued',tone:'warn',hint:'Waiting in the I/O queue (e.g. behind an active Google Drive sync) — starts automatically when the active job finishes or is paused.'};
    if(op.jobState==='running')return {label:'Running',tone:'ok',hint:'Copying and verifying files now…'};
    if(op.jobState==='cancel_requested')return {label:'Stopping…',tone:'warn',hint:'Will stop safely after the current file finishes.'};
    if(op.state==='completed')return {label:'Completed',tone:'ok',hint:''};
    if(op.state==='undone')return {label:'Undone',tone:'neutral',hint:'Restored original files and retained copies in recovery.'};
    if(op.state==='needs_review'||op.jobState==='failed')return {label:'Needs attention',tone:'warn',hint:'Stopped with an error. Retry after resolving the issue.'};
    if(op.jobState==='cancelled')return {label:'Cancelled',tone:'neutral',hint:'Cancelled before completion. You can resume from the last checkpoint.'};
    return {label:op.state||op.jobState,tone:'neutral',hint:''};
  }
  const hasActiveOperations=$derived(operations.some(op=>isJobActive(op.jobState)));
  $effect(()=>{
    if(!opened||!hasActiveOperations)return;
    const timer=setInterval(()=>{void refresh()},2000);
    return()=>clearInterval(timer);
  });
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
    try{
      const current=await client.library.job(op.jobId);
      if(!client.canControlJob(current.job))throw Error('Only the initiating editor or owner can control this copy job');
      await client.library.controlJob(op.jobId,action,current.job.revision);
      status=action==='retry'
        ? 'Retry queued — will start automatically as soon as the active background I/O job finishes (or if you pause Google Drive sync).'
        : 'Cancellation requested — will stop safely after the current file.';
      await refresh();
    }catch(cause){fail(cause)}finally{busy=false}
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
  onMount(()=>{mounted=true;uploadId=localStorage.getItem('piclib-upload-id')??'';const unsubCat=client.subscribeInvalidation(()=>{if(opened)void refresh()});const unsubJob=client.subscribeJobInvalidation(()=>{if(opened)void refresh()});return()=>{mounted=false;unsubCat();unsubJob();refreshTask.dispose()}});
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
  {#if client.isOwner}<details data-import-recovery><summary>Copy progress, per-file outcomes &amp; recovery</summary><section aria-label="File operation recovery" class="settings-stack" style="margin-top:.6rem">
    <div class="settings-card-header" style="margin-bottom:0">
      <div>
        <h3 style="margin:0">Recent operations and recovery manifests</h3>
        {#if recovery}<p class="sources-meta" style="margin:.2rem 0 0">Retained: <strong>{formatBytes(recovery.trackedBytes)}</strong> · 30-day eligible: <strong>{formatBytes(recovery.eligibleBytes)}</strong> · Reclaimed: <strong>{formatBytes(recovery.purgedBytes)}</strong>{#if Number(recovery.stagingReservedBytes)>0} · Staging: {formatBytes(recovery.stagingCommittedBytes)} / {formatBytes(recovery.stagingReservedBytes)}{/if}</p>{/if}
      </div>
      <button type="button" class="quiet" disabled={busy} onclick={()=>void refresh()}>Refresh</button>
    </div>
    <label class="sources-hint" style="display:flex;align-items:center;gap:.4rem;margin:0"><input type="checkbox" bind:checked={undoApproved}/> Enable undo / restore buttons for eligible move &amp; copy operations</label>
    {#if !operations.length}
      <p class="sources-hint">No file operations recorded yet.</p>
    {/if}
    {#each operations as op(op.id)}
      {@const info=opStatus(op)}
      {@const active=isJobActive(op.jobState)}
      {@const canRetry=!active&&(op.state==='needs_review'||op.jobState==='failed'||op.jobState==='cancelled')}
      {@const opEta=op.jobState==='running'?estimateRemaining(op.processed,op.total,Date.parse(op.createdAt),Math.max(Date.now(),Date.parse(op.updatedAt)||0)):null}
      <details class="settings-disclosure">
        <summary style="display:flex;align-items:center;gap:.5rem;flex-wrap:wrap">
          <span class="settings-badge" class:ok={info.tone==='ok'} class:warn={info.tone==='warn'}>{info.label}</span>
          <span style="font-weight:600">{op.mode} {op.state}: {op.id.slice(0,8)}</span>
          <span class="sources-meta" style="margin-left:auto">{op.processed} / {op.total} files · {formatTime(op.updatedAt)}</span>
          <span style="display:none">{op.id}</span>
        </summary>
        <div class="settings-stack" style="margin-top:.6rem;gap:.5rem">
          {#if op.total>0}
            <div>
              <progress class="job-progress-bar" value={op.processed} max={op.total}></progress>
              <p class="sources-meta" style="margin:.25rem 0 0">
                <strong>{op.processed} / {op.total}</strong> files completed{#if opEta} · {opEta.label}{/if} · Started {formatTime(op.createdAt)}
              </p>
            </div>
          {/if}
          {#if info.hint}
            <p class="sources-hint" style="margin:0">{info.hint}</p>
          {/if}
          {#if op.error}
            <div style="padding:.5rem .65rem;border:1px solid var(--line);border-radius:var(--radius);background:var(--surface);font-size:.86rem">
              <strong style="display:block;margin-bottom:.15rem">{active?'Previous error (retrying now)':'Error'}</strong>
              <span style="word-break:break-word">{op.error}</span>
            </div>
          {/if}
          <div class="settings-actions" style="margin:0;flex-wrap:wrap">
            {#if canRetry}
              <button type="button" class="primary" disabled={busy} onclick={()=>void control(op,'retry')}>Retry</button>
            {/if}
            {#if active}
              <button type="button" class="quiet" disabled={busy} onclick={()=>void control(op,'cancel')}>Cancel</button>
            {/if}
            <button type="button" class="quiet" disabled={busy} onclick={()=>{if(items?.id===op.id){items=null}else{void client.library.operationItems(op.id).then(result=>{items=result}).catch(fail)}}}>{items?.id===op.id?'Hide files':'View files'}</button>
            <a class="quiet" style="display:inline-flex;align-items:center;padding:.35rem .65rem;border:1px solid var(--line);border-radius:var(--radius);text-decoration:none;font-size:.85rem" href={'/api/v1/operations/'+encodeURIComponent(op.id)+'/manifest'} download={'piclib-operation-'+op.id+'.json'}>Export recovery manifest</a>
            {#if op.mode!=='migration-copy'&&op.state!=='undone'}
              <button type="button" class="quiet" disabled={busy||!undoApproved} onclick={()=>void undo(op)}>Queue conditional undo / restore</button>
            {/if}
          </div>
          {#if items?.id===op.id}
            <ul class="settings-list" aria-label="Per-file operation outcomes" style="max-height:14rem;overflow:auto;margin:0">
              {#each items.items as item(item.ordinal)}
                <li class="settings-row" style="padding:.35rem .55rem;font-size:.85rem">
                  <div class="settings-row-main">
                    <strong>{item.source}</strong> → {item.destination}
                    <p class="settings-row-meta">{item.reuse?'Verified reuse':item.sidecar?'Sidecar copy':'Verified copy'} · {item.state}{#if item.error} · {item.error}{/if}</p>
                  </div>
                </li>
              {/each}
            </ul>
          {/if}
        </div>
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
