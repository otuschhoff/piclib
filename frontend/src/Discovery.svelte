<script lang="ts">
  import {onMount,untrack} from 'svelte';
  import Collections from './Collections.svelte';
  import Archives from './Archives.svelte';
  import FileOperations from './FileOperations.svelte';
  import ScanCenter from './ScanCenter.svelte';
  import JobActions from './JobActions.svelte';
  import ScanProgress from './ScanProgress.svelte';
  import {APIError,type Client} from './api';
  import type {RootDTO,FileDTO,OrganizationCommand,OrganizationResult,OperationDTO,JobDTO,ScanDTO} from './contracts';
  let {client,revision,desktop,photos,flow=$bindable(null),onfailure,onchanged=()=>{}}:{client:Client;revision:number;desktop:boolean;photos:string[];flow?:'scan'|'copy'|null;onfailure:(cause:unknown)=>void;onchanged?:()=>void|Promise<void>}=$props();
  let roots=$state<RootDTO[]>([]),files=$state<{photo:string;file:FileDTO}[]>([]);
  let approvedRoots=$state<string[]>([]);
  let chosen=$state<string[]>([]),path=$state(''),destination=$state(''),prefix=$state('Imported');
  let busy=$state(false),error=$state(''),status=$state(''),confirmed=$state(false),roleApproved=$state(false),writeApproved=$state(false);
  let plan=$state<OrganizationResult|null>(null),operation=$state<OperationDTO|null>(null),open=$state(false);
  let scanRoot=$state(''),scanID=$state(''),job=$state<JobDTO|null>(null),managerOpen=$state(false),copySubmitted=$state(false);
  let runs=$state<ScanDTO[]>([]),startingRoot=$state('');
  const scanRun=$derived(runs.find(run=>run.id===scanID)??null);
  let loading=$state(false),loaded=$state(false),loadError=$state('');
  const scanSource=$derived(roots.find(root=>root.id===scanRoot));
  const copyStep=$derived(plan?'review':copySubmitted?'progress':'select');
  const managed=$derived(roots.filter(root=>root.kind==='managed'&&root.active&&!root.forgotten));
  let mounted=false,generation=0,selection='',saved:OrganizationCommand|null=null,requestID='',grantStamp='';
  let pendingScan:{root:string;key:string}|null=null;
  function fail(cause:unknown):void{error=cause instanceof Error?cause.message:String(cause);onfailure(cause)}
  function invalidate():void{plan=null;saved=null;confirmed=false;writeApproved=false;requestID='';copySubmitted=false}
  function intentStamp():string{return JSON.stringify([photos,chosen,destination,prefix,grantStamp])}
  function scanRunning(root:RootDTO):boolean{
    const scanStates=['queued','inventory','processing','reconciling','interrupted','cancel_requested'];
    const observed=scanStates.includes(root.scanState)||runs.some(run=>run.rootId===root.id&&scanStates.includes(run.state));
    const submitted=job?.kind==='scan-reference-v1'&&job.rootId===root.id&&['queued','running','interrupted','cancel_requested'].includes(job.state);
    return observed||submitted;
  }
  let loadTask:Promise<void>|null=null;
  async function load(afterCurrent=false):Promise<void>{
    if(loadTask){await loadTask;if(afterCurrent)await load();return}
    loadTask=refresh();
    try{await loadTask}finally{loadTask=null}
  }
  async function refresh():Promise<void>{
    if(!mounted||loading||!open)return;loading=true;
    const active=client,stamp=photos.join(','),epoch=generation;
    try{
      const [current,history]=await Promise.all([active.library.operationRoots(),active.library.scans()]);
      const entries=await Promise.all(photos.length<=100?photos.map(async photo=>({photo,result:await active.library.files(photo)})) : []);
      if(!mounted||client!==active||!active.canEdit||epoch!==generation||stamp!==photos.join(','))return;
      const grants=JSON.stringify(current.roots.map(item=>[item.root.id,item.root.revision,item.root.active,item.root.kind,item.writeApproved]));
      if(grantStamp&&grantStamp!==grants){invalidate();status='Source or destination authorization changed. Generate a fresh preview; previous approval is no longer current.'}
      grantStamp=grants;loaded=true;
      roots=current.roots.map(x=>x.root);runs=history.scans;approvedRoots=current.roots.filter(x=>x.writeApproved).map(x=>x.root.id);
      const sources=new Set(roots.filter(x=>x.kind==='reference'&&!x.forgotten).map(x=>x.id));
      files=entries.flatMap(x=>x.result.files.filter(f=>sources.has(f.rootId)&&f.status==='present').map(file=>({photo:x.photo,file})));
      if(selection!==stamp){selection=stamp;chosen=files.map(x=>x.file.id);invalidate()}
      else if(chosen.some(id=>!files.some(x=>x.file.id===id))){chosen=chosen.filter(id=>files.some(x=>x.file.id===id));invalidate();status='Source availability changed. Review the remaining physical file selection and generate a fresh preview.'}
      if(!roots.some(x=>x.id===destination&&x.kind==='managed'&&x.active)){destination=roots.find(x=>x.default&&x.active)?.id??roots.find(x=>x.kind==='managed'&&x.active)?.id??'';invalidate()}
      if(!roots.some(root=>root.id===scanRoot&&root.active&&!root.forgotten))scanRoot=roots.find(root=>root.active&&!root.forgotten)?.id??'';
      if(operation&&active.isOwner){const result=await active.library.operations();if(mounted&&client===active)operation=result.operations.find(x=>x.id===operation?.id)??operation}
      const id=flow==='copy'?operation?.jobId:scanID;
      if(id){
        const result=await active.library.job(id);
        if(mounted&&client===active&&id===(flow==='copy'?operation?.jobId:scanID))job=result.job;
      }
      if(mounted&&client===active&&epoch===generation)loadError='';
    }catch(cause){if(mounted&&client===active&&epoch===generation){loadError=cause instanceof Error?cause.message:String(cause);onfailure(cause)}}finally{loading=false}
  }
  async function act(work:()=>Promise<void>):Promise<void>{
    if(busy)return;busy=true;error='';
    try{await work();await load(true)}catch(cause){if(cause instanceof APIError&&cause.status===409){const hadPlan=!!plan;invalidate();status=hadPlan?'The source, destination or approval changed. Review the current inputs and generate a fresh preview.':'State changed. Refresh the source or job before retrying.'}fail(cause)}finally{busy=false}
  }
  async function scan(root:RootDTO):Promise<void>{
    if(pendingScan?.root!==root.id)pendingScan={root:root.id,key:crypto.randomUUID()};
    flow='scan';scanRoot=root.id;startingRoot=root.id;scanID='';job=null;
    status=`Starting scan of ${root.name}… Waiting for the server to accept the job.`;
    try{
      const receipt=await client.library.scan({rootId:root.id,requestKey:pendingScan.key,forceHash:false});
      pendingScan=null;scanID=receipt.id;job=receipt;
      status=`Scan ${receipt.id} accepted for ${root.name}. Follow its phase and file counts below; originals stay in place.`;
      await onchanged();
    }finally{startingRoot=''}
  }
  async function manage(root:RootDTO,action:string):Promise<void>{
    await client.library.manageRoot({rootId:root.id,expectedRevision:root.revision,action,confirmed:true});
    await onchanged();
    roleApproved=false;invalidate();
    status=action==='forget'?'Catalog references retired. Source files and retained annotations/history were not deleted.':action==='pause'?'Scan cancellation requested; completed observations remain. Rescan to continue.':'Directory configuration updated. Write consent, if needed, is separate.';
  }
  async function preview():Promise<void>{
    await act(async()=>{
      const selected=new Set(chosen);
      const input:OrganizationCommand={photos:[...new Set(files.filter(x=>selected.has(x.file.id)).map(x=>x.photo))],files:[...chosen],rootId:destination,prefix,labelOriginal:false,token:''};
      const stamp=intentStamp(),result=await client.library.organization(input);
      if(!mounted||stamp!==intentStamp()){invalidate();status='Selection changed during preview. Generate a fresh import preview.';return}
      saved=input;plan=result;
      requestID=crypto.randomUUID();confirmed=false;status='Review the exact files, metadata warnings and verified reuse before approval.';
    });
  }
  async function apply():Promise<void>{
    if(!plan||!saved||!confirmed||loadError||!plan.canApply||!approvedRoots.includes(destination))return;
    const preview={...saved,token:plan.token},id=requestID;
    await act(async()=>{
      operation=await client.library.applyOrganization({preview,requestId:id,mode:'copy',confirmed:true});
      status=`Managed import accepted (${operation.id}). Originals stay unchanged. Follow current job status below; Activity retains partial results.`;
      invalidate();
      copySubmitted=true;
    });
  }
  function chooseFlow(value:'scan'|'copy'):void{flow=value;job=null;error='';void load()}
  async function control(retry:boolean):Promise<void>{
    if(!job||!client.canControlJob(job))return;
    const current=job;
    await act(async()=>{await client.library.controlJob(current.id,retry?'retry':'cancel',current.revision);status='Job control requested. Completed file checkpoints remain; refresh progress before retrying.'});
  }
  $effect(()=>{revision;const stamp=photos.join(',');untrack(()=>{if(stamp!==selection){generation++;invalidate()}void load()})});
  onMount(()=>{mounted=true;const timer=setInterval(()=>void load(),1500);return()=>{mounted=false;generation++;clearInterval(timer)}});
</script>

{#if client.canEdit}
<details data-discovery bind:open ontoggle={()=>void load()}>
  <summary>Add photos — scan or copy</summary>
  <div class="intake-choices" aria-label="How to add photos">
    <button data-add-flow="scan" aria-pressed={flow==='scan'} disabled={busy} onclick={()=>chooseFlow('scan')}><strong>Scan a folder</strong><span>Leave originals where they are. No managed storage needed.</span></button>
    <button data-add-flow="copy" aria-pressed={flow==='copy'} disabled={busy} onclick={()=>chooseFlow('copy')}><strong>Copy into managed storage</strong><span>Keep originals and create separately approved, verified copies.</span></button>
  </div>
  {#if !flow}<p>Choose how to add photos. Opening this panel never starts a scan, uploads a file or grants write access.</p>{/if}
  {#if error}<p role="alert">{error}</p>{/if}
  {#if status}<p role="status">{status}</p>{/if}
  {#if loadError}<p role="alert">Could not refresh authorized sources: {loadError}. {loaded?'Previously observed sources are retained; refresh before approving copies.':'Storage availability is unknown, not empty.'}</p>{/if}
  {#if !loaded}<p role="status">{loading?'Loading authorized sources and storage…':'Sources have not been loaded yet.'}</p>{/if}
  {#if !loaded||loadError}<button data-retry-intake-sources disabled={loading} onclick={()=>void load()}>Load / retry authorized sources</button>{/if}
  {#if flow==='scan'}
  <section class="intake-step" data-intake-step={scanID?'scan-progress':'scan-source'} aria-label="Scan a folder">
    <h4>{scanID?'2. Follow scan progress':'1. Choose a folder'}</h4>
    <p>Scan in place: inventory, index and preview JPEG, PNG, TIFF and Olympus ORF without changing source bytes or names. Albums, tags and comments organize the catalog, not your original folders.</p>
  {#if client.isOwner && desktop}
    <form onsubmit={event=>{event.preventDefault();void act(async()=>{const root=await client.library.discoverRoot(path);path='';await scan(root)})}}>
      <label>Discover an unmanaged directory<input bind:value={path} placeholder="/absolute/photo/folder" required/></label>
      <button disabled={busy}>Discover in place</button>
    </form>
  {:else}
    <p>The server owner authorizes directories with --authorize-root before they can be discovered here. Browser paths are never treated as server filesystem authority. {client.isOwner?'Use an authorized folder below, or ask the server administrator to add one.':'Only the owner can authorize a new folder; editors can scan existing authorized folders.'}</p>
  {/if}
    <label>Folder to scan<select data-scan-source bind:value={scanRoot} disabled={busy} onchange={()=>{scanID='';job=null}}><option value="">Choose an authorized folder</option>{#each roots.filter(root=>root.active&&!root.forgotten) as root}<option value={root.id}>{root.name} · {root.availability}</option>{/each}</select></label>
    <button class="primary" data-start-guided-scan disabled={busy||!scanSource||scanSource.availability!=='available'||scanRunning(scanSource)} onclick={()=>{if(scanSource)void act(()=>scan(scanSource))}}>Scan selected folder</button>
    {#if loaded&&!roots.some(root=>root.active&&!root.forgotten)}<p>No authorized folders yet. {desktop&&client.isOwner?'Enter a folder above to authorize read-only discovery.':'Ask the owner to authorize a folder on the server. You can still use the copy flow to stage a local file privately.'}</p>{/if}
    {#if scanSource}<p data-scan-progress>{scanSource.name}: {scanSource.scanState||'Not scanned yet'} · {scanSource.photos} photos · {scanSource.files} files · {scanSource.missing} missing/offline. {scanSource.scanError}</p>{/if}
    <p>Offline or incomplete scans never mark absent files missing. Cancellation retains completed observations; rescan the folder to continue. Detailed outcomes and identity review are under Source management below.</p>
  </section>
  {/if}
  <details data-source-manager bind:open={managerOpen}>
  <summary>Source management &amp; scan history</summary>
  <p>Unmanaged directories are read-only sources. Configure managed storage only when ready to import. Changing a directory role is an owner decision, never a consequence of choosing or dropping photos.</p>
  {#if client.isOwner}<label><input type="checkbox" bind:checked={roleApproved}/> I approve the selected directory role change or removal. Managed files may receive separately approved writes; forgetting references retires catalog instances, not originals.</label>{/if}
  {#each ['managed','reference'] as kind}
    <h4>{kind==='managed'?'Managed directories':'Unmanaged discoveries'}</h4>
    <ul aria-label={kind==='managed'?'Managed directories':'Unmanaged discoveries'}>
      {#each roots.filter(x=>x.kind===kind&&!x.forgotten) as root(root.id)}
        {@const latest=runs.find(run=>run.rootId===root.id)}
        <li data-discovery-root={root.id}>
          <strong>{root.name}</strong> ({root.id}) {root.default?'Default managed destination':''} · {root.availability}
          {#if startingRoot===root.id}<p role="status">Starting scan… Waiting for the server to accept the job.</p>
          {:else if latest}<p>Scan {latest.id}</p><ScanProgress run={latest}/>{/if}
          {#if root.availability==='root_changed'}
            <p role="status">This folder's filesystem identity no longer matches its authorization. A remount, restored folder or replacement directory may cause this; Piclib cannot assume it is the same source. Thumbnail retry does not reauthorize it.</p>
            {#if kind==='reference'}
              <p>First verify that this is your intended folder. The owner can approve removal below, choose “Remove {root.name}, retain offline catalog”, then “Reconnect {root.name}” and rescan. Do not choose Forget catalog references. Reconnection trusts the folder currently at the registered path; rescan revalidates files and may require identity review. Originals and annotations are retained.</p>
            {:else}
              <p>Ask the local operator to verify and explicitly revoke and reauthorize this registered root before rescanning. Do not change directory roles or grant writes merely to restore thumbnails; existing copy approvals must remain subject to the current root revision.</p>
            {/if}
          {/if}
          <p>{root.photos} photos / {root.files} files / {root.bytes} last-observed bytes; {root.missing} missing/offline catalog instances. Last successful scan: {root.lastScan||'Never'}; latest scan {root.scanState||'Not started'} {root.scanError}</p>
          {#if root.active}
            <button disabled={busy||root.availability!=='available'||scanRunning(root)} onclick={()=>void act(()=>scan(root))}>Discover / rescan {root.name}</button>
            {#if client.isOwner}<button disabled={busy||!['queued','inventory','processing','reconciling','interrupted'].includes(root.scanState)} onclick={()=>void act(()=>manage(root,'pause'))}>Pause scan {root.name}</button>
            {#if kind==='reference'}
              <button disabled={busy||!roleApproved} onclick={()=>void act(()=>manage(root,'managed'))}>Use {root.name} as managed destination</button>
              <button disabled={busy||!roleApproved} onclick={()=>void act(()=>manage(root,'remove'))}>Remove {root.name}, retain offline catalog</button>
            {:else}
              <button disabled={busy||!roleApproved} onclick={()=>void act(()=>manage(root,'default'))}>Make {root.name} default</button>
              <button disabled={busy||!roleApproved} onclick={()=>void act(()=>manage(root,'reference'))}>Make {root.name} unmanaged / read-only</button>
            {/if}{/if}
          {:else}
            {#if client.isOwner}<button disabled={busy} onclick={()=>void act(()=>manage(root,'reconnect'))}>Reconnect {root.name}</button>
            {#if kind==='reference'}<button disabled={busy||!roleApproved} onclick={()=>void act(()=>manage(root,'forget'))}>Forget catalog references for {root.name}</button>{/if}{/if}
          {/if}
        </li>
      {/each}
    </ul>
  {/each}
  <p>Use a separate non-overlapping authorized directory as the managed destination. Changing roles clears write consent and invalidates old approvals; active jobs/operations must settle first.</p>
  {#if managerOpen}<ScanCenter {client} {revision} {onfailure}/>{/if}
  </details>
  <div hidden={flow!=='copy'}>
  <section class="intake-step" data-intake-step={'copy-'+copyStep} aria-label="Copy selected discoveries">
  <h4>{copyStep==='select'?'1. Select photos and destination':copyStep==='review'?'2. Review exact copies':'3. Follow copy progress'}</h4>
  <p>Import selected discoveries without losing their photo IDs or annotations. Choosing files or a destination is not permission to write.</p>
  <p>Managed copies need a configured destination and separate write consent. Scanning needs neither.</p>
  {#if loaded&&!managed.length}<p data-no-managed-storage>No managed storage is configured. Scanning still works. The owner must explicitly choose a separate, non-overlapping authorized folder in Source management, change its role, then approve destination writes. Browser paths and drops cannot configure server storage.</p>{/if}
  {#if photos.length>100||chosen.length>200}<p role="alert">Select at most 100 photos and 200 physical files per import.</p>{/if}
  <p>Select photos in the library, then choose exact physical files below (all versions/representations are listed). Byte-identical files belonging to different photos retain separate annotations and are not silently merged; inspect duplicates before importing.</p>
  <p>Select at most 100 photos and 200 physical files per import. Oversized selections are not silently reduced.</p>
  <fieldset disabled={busy}>
    {#each files as entry(entry.file.id)}
      <label><input type="checkbox" checked={chosen.includes(entry.file.id)} onchange={event=>{chosen=event.currentTarget.checked?[...chosen,entry.file.id]:chosen.filter(x=>x!==entry.file.id);invalidate()}}/> {entry.file.path} · {entry.file.format.toUpperCase()} · {roots.find(root=>root.id===entry.file.rootId)?.name||'Source folder'}</label>
      <details><summary>Source identity &amp; integrity</summary><p>Photo {entry.photo}, file {entry.file.id}, root {entry.file.rootId}; SHA-256 {entry.file.sha256}.</p></details>
    {/each}
    {#if !photos.length}<p data-intake-selection-help>Close this panel, select photos in the library, then return to Copy into managed storage. For files not yet in the library, use Files from your computer or an authorized folder below.</p>{/if}
    <label>Managed import destination<select data-import-destination bind:value={destination} onchange={invalidate}><option value="">Choose managed destination</option>{#each managed as root}<option value={root.id}>{root.name}</option>{/each}</select></label>
    {#if destination}<p data-destination-consent={approvedRoots.includes(destination)?'approved':'required'}>Destination write consent: {approvedRoots.includes(destination)?'approved separately':'required from the owner before copying'}. A read grant or preview is not write permission.</p>{/if}
    <label>Managed import folder<input bind:value={prefix} oninput={invalidate}/></label>
    {#if client.isOwner}<label><input type="checkbox" bind:checked={writeApproved}/> I separately approve verified publications in this managed destination.</label>
    <button disabled={!destination||!writeApproved} onclick={()=>void act(async()=>{const root=roots.find(x=>x.id===destination);if(!root)throw Error('Refresh directories before write approval');await client.library.approveWrites({rootId:root.id,expectedRevision:root.revision,approved:true});writeApproved=false;invalidate();status='Managed write consent saved. Generate a fresh import preview.'})}>Approve managed destination writes</button>
    {/if}<button disabled={!destination||!chosen.length||chosen.length>200||photos.length>100} onclick={()=>void preview()}>Preview import of selected discoveries</button>
  </fieldset>
  {#if plan}
    <section aria-label="Managed import preview">
      <p>{plan.requiredBytes} bytes to copy, {plan.availableBytes} bytes available. Expires {plan.expires}.</p>
      {#if !approvedRoots.includes(destination)}<p>Approve managed destination writes separately above before importing. A preview never grants filesystem authority.</p>{/if}
      {#each plan.errors as issue}<p role="alert">{issue}</p>{/each}
      {#each plan.warnings as warning}<p>{warning}</p>{/each}
      {#each plan.items as item}<p>File {item.fileId}: {item.source} to {item.destination}. {item.reuseFileId?`Reuse verified managed file ${item.reuseFileId}`:'Copy and verify; retain original'}.</p>{#each item.errors as issue}<p role="alert">{issue}</p>{/each}{#each item.warnings as warning}<p>{warning}</p>{/each}{/each}
      <label><input type="checkbox" bind:checked={confirmed}/> I approve these exact copies/reuses and unchanged source sidecars. No unmanaged original will move or be deleted.</label>
      <button disabled={busy||!!loadError||!confirmed||!plan.canApply||!approvedRoots.includes(destination)} onclick={()=>void apply()}>Import selected discoveries into managed storage</button>
    </section>
  {/if}
  {#if operation}{#if client.isOwner}<p>Import {operation.id}: {operation.state}; {operation.processed}/{operation.total} file checkpoints, job {operation.jobState}. {operation.error}</p>{:else}<p>Copy submitted ({operation.id}). Follow the current job status below or inspect your file outcomes in Activity.</p>{/if}{/if}
  <p>Closing this panel does not cancel submitted jobs. Progress and failures persist in Activity. Copies retain originals; a partial or cancelled job is not a complete import. Resume unfinished copy work only after resolving its reported errors.</p>
  </section>
  <FileOperations {client} {onfailure}/>
  </div>
  {#if flow&&job}<section class="intake-step" aria-label="Current intake job" data-intake-job={job.id} data-state={job.state}>
    {#if job.kind==='scan-reference-v1'}
      {#if scanRun}<ScanProgress run={scanRun}/>{:else}<p role="status">Reading per-file scan progress. Open Source management &amp; scan history if this run is no longer on the recent page.</p>{/if}
    {:else}<p role="status">Job {job.state}: {job.completed}/{job.total} completed · {job.failed} failed · {job.cancelled} cancelled. Completed checkpoints are retained.</p>{/if}
    <JobActions {client} {job} {busy} oncontrol={retry=>void control(retry)}/>
  </section>{/if}
  {#if client.isOwner}<details data-special-intake><summary>Google Takeout, archives &amp; Apple libraries</summary>
    <p>Supported Google Photos Takeout requires collection evidence and coverage review; partial batches remain partial. ZIP archives require private staging and managed copies, never permanent references to a temporary stage. Aperture, iPhoto and Photos packages are detected but unsupported; export originals separately. No adapter is guessed from descendants inside a detected collection.</p>
    <Collections {client} {onfailure}/><Archives {client} {onfailure}/>
  </details>{:else}<p>Google Takeout evidence review, archive intake and source role changes require the library owner. Ordinary file staging and approved copies remain available to editors.</p>{/if}
</details>
{/if}
