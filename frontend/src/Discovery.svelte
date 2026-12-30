<script lang="ts">
  import {onMount,tick,untrack} from 'svelte';
  import Collections from './Collections.svelte';
  import Archives from './Archives.svelte';
  import FileOperations from './FileOperations.svelte';
  import ScanCenter from './ScanCenter.svelte';
  import JobActions from './JobActions.svelte';
  import ScanProgress from './ScanProgress.svelte';
  import Icon from './Icon.svelte';
  import {APIError,type Client} from './api';
  import {estimateRemaining,formatBytes} from './format';
  import {explainOperationError} from './operationErrors';
  import {createRefresh} from './refresh';
  import type {RootDTO,FileDTO,OrganizationCommand,OrganizationResult,OperationDTO,OperationItemsDTO,JobDTO,ScanDTO,CollectionDTO} from './contracts';
  let {client,revision,desktop,photos,active=false,flow=$bindable(null),workspace=$bindable('add'),onfailure,onchanged=()=>{},onmigrateroot}:{client:Client;revision:number;desktop:boolean;photos:string[];active?:boolean;flow?:'scan'|'copy'|'takeout'|null;workspace?:'add'|'sources'|'repair';onfailure:(cause:unknown)=>void;onchanged?:()=>void|Promise<void>;onmigrateroot?:(rootId:string)=>void|Promise<void>}=$props();
  let takeoutSource=$state<'dir'|'zip'>('dir'),takeoutRefresh=$state(0),takeoutExistingRoot=$state(''),lastTakeoutScanCompleted=$state('');
  let detectTypes=$state({ordinary:true,takeoutExtracted:true,takeoutZip:true,apple:true});
  const bulkFileThreshold=200;
  const pageChunk=100;
  let roots=$state<RootDTO[]>([]),files=$state.raw<{photo:string;file:FileDTO}[]>([]);
  let detectedCollections=$state<CollectionDTO[]>([]);
  let approvedRoots=$state<string[]>([]);
  let chosen=$state.raw<string[]>([]),path=$state(''),destination=$state(''),prefix=$state('');
  let managedPath=$state(''),managedCreateDir=$state(true),managedMakeDefault=$state(true),managedApproveWrites=$state(false);
  let showAddManaged=$state(false),showAddLinked=$state(false);
  let busy=$state(false),error=$state(''),status=$state(''),confirmed=$state(false),largeBatchConfirmed=$state(false),roleApproved=$state(false),writeApproved=$state(false);
  let transferMode=$state<'copy'|'move'>('copy'),retireUnmanagedApproved=$state(false);
  let plan=$state.raw<OrganizationResult|null>(null),operation=$state<OperationDTO|null>(null),jobOutcomes=$state.raw<OperationItemsDTO|null>(null),open=$state(false);
  let filesListOpen=$state(false),filesVisible=$state(pageChunk),planListOpen=$state(false),planVisible=$state(pageChunk),outcomesVisible=$state(pageChunk);
  let nowMs=$state(Date.now());
  let migratingRootId=$state('');
  let scanRoot=$state(''),scanID=$state(''),job=$state<JobDTO|null>(null),managerOpen=$state(false),copySubmitted=$state(false);
  let runs=$state<ScanDTO[]>([]),startingRoot=$state('');
  let repairApprovedFor=$state(''),repairRootID=$state('');
  const repairRoot=$derived(roots.find(root=>root.id===repairRootID&&!root.forgotten));
  const scanRun=$derived(runs.find(run=>run.id===scanID)??null);
  let loading=$state(false),loaded=$state(false),loadError=$state('');
  const scanSource=$derived(roots.find(root=>root.id===scanRoot));
  const copyStep=$derived(plan?'review':copySubmitted?'progress':'select');
  const managed=$derived(roots.filter(root=>root.kind==='managed'&&root.active&&!root.forgotten));
  const bulkSelection=$derived(photos.length>bulkFileThreshold);
  const chosenSet=$derived(new Set(chosen));
  const rootNames=$derived(new Map(roots.map(r=>[r.id,r.name])));
  const approvedRootSet=$derived(new Set(approvedRoots));
  let mounted=false,generation=0,selection='',chosenRevision=0,saved:OrganizationCommand|null=null,requestID='',grantStamp='';
  let pendingScan:{root:string;repair:boolean;key:string}|null=null;
  function fail(cause:unknown):void{error=cause instanceof Error?cause.message:String(cause);onfailure(cause)}
  function invalidate():void{plan=null;planListOpen=false;planVisible=pageChunk;saved=null;confirmed=false;largeBatchConfirmed=false;retireUnmanagedApproved=false;writeApproved=false;requestID='';copySubmitted=false}
  function setChosen(next:string[]):void{chosen=next;chosenRevision++}
  function intentStamp():string{return `${selection}|${chosenRevision}|${destination}|${prefix}|${grantStamp}`}
  async function showRepair(rootID=''):Promise<void>{
    workspace='repair';repairRootID=rootID;repairApprovedFor='';
    await tick();
    const heading=document.querySelector<HTMLElement>('[data-repair-heading]');
    heading?.focus({preventScroll:true});heading?.scrollIntoView({block:'start'});
  }
  function scanRunning(root:RootDTO):boolean{
    const scanStates=['queued','inventory','processing','reconciling','interrupted','cancel_requested'];
    const observed=scanStates.includes(root.scanState)||runs.some(run=>run.rootId===root.id&&scanStates.includes(run.state));
    const submitted=job?.kind==='scan-reference-v1'&&job.rootId===root.id&&['queued','running','interrupted','cancel_requested'].includes(job.state);
    return observed||submitted;
  }
  const refreshTask=createRefresh(refresh,cause=>{if(mounted)fail(cause)});
  function load():Promise<void>{return refreshTask.request()}
  async function refresh():Promise<void>{
    if(!mounted||loading||!open)return;loading=true;
    const active=client,stamp=photos.join(','),epoch=generation;
    const shouldFetchFiles=workspace==='add'&&flow==='copy'&&photos.length>0&&photos.length<=bulkFileThreshold&&selection!==stamp;
    try{
      const [current,history,colls]=await Promise.all([active.library.operationRoots(),active.library.scans(),active.isOwner?active.library.collections().catch(()=>({collections:[]})):Promise.resolve({collections:[]})]);
      const entries:{photo:string;result:{files:FileDTO[]}}[]=[];
      if(shouldFetchFiles){
        for(let i=0;i<photos.length;i+=24){
          const batch=await Promise.all(photos.slice(i,i+24).map(async photo=>({photo,result:await active.library.files(photo)})));
          entries.push(...batch);
        }
      }
      if(!mounted||client!==active||!active.canEdit||epoch!==generation||stamp!==photos.join(','))return;
      const grants=JSON.stringify(current.roots.map(item=>[item.root.id,item.root.revision,item.root.active,item.root.kind,item.writeApproved]));
      if(grantStamp&&grantStamp!==grants){invalidate();repairApprovedFor='';pendingScan=null;status='Source or destination authorization changed. Generate a fresh preview; previous approval is no longer current.'}
      grantStamp=grants;loaded=true;
      roots=current.roots.map(x=>x.root);runs=history.scans;approvedRoots=current.roots.filter(x=>x.writeApproved).map(x=>x.root.id);detectedCollections=colls.collections;
      const sources=new Set(roots.filter(x=>x.kind==='reference'&&!x.forgotten).map(x=>x.id));
      if(photos.length===0||photos.length>bulkFileThreshold){
        if(files.length)files=[];
        if(chosen.length)setChosen([]);
        if(selection!==stamp){selection=stamp;filesListOpen=false;filesVisible=pageChunk;invalidate()}
      }else if(shouldFetchFiles){
        const nextFiles=entries.flatMap(x=>x.result.files.filter(f=>sources.has(f.rootId)&&f.status==='present').map(file=>({photo:x.photo,file})));
        files=nextFiles;
        selection=stamp;
        filesListOpen=nextFiles.length<=5;
        filesVisible=pageChunk;
        setChosen(nextFiles.map(x=>x.file.id));
        invalidate();
      }else if(files.length){
        const nextFiles=files.filter(x=>sources.has(x.file.rootId)&&x.file.status==='present');
        if(nextFiles.length!==files.length){
          files=nextFiles;
          const fileIds=new Set(nextFiles.map(x=>x.file.id));
          if(chosen.some(id=>!fileIds.has(id))){
            const hadPlan=!!plan;
            setChosen(chosen.filter(id=>fileIds.has(id)));
            invalidate();
            if(hadPlan)status='Source availability changed. Review the remaining physical file selection and generate a fresh preview.';
          }
        }
      }
      if(!roots.some(x=>x.id===destination&&x.kind==='managed'&&x.active)){destination=roots.find(x=>x.default&&x.active)?.id??roots.find(x=>x.kind==='managed'&&x.active)?.id??'';invalidate()}
      if(!roots.some(root=>root.id===scanRoot&&root.active&&!root.forgotten))scanRoot=roots.find(root=>root.active&&!root.forgotten)?.id??'';
      const id=flow==='copy'?operation?.jobId:scanID;
      if(id){
        const result=await active.library.job(id);
        if(mounted&&client===active&&id===(flow==='copy'?operation?.jobId:scanID))job=result.job;
      }
      if(operation&&active.isOwner){const result=await active.library.operations();if(mounted&&client===active)operation=result.operations.find(x=>x.id===operation?.id)??operation}
      if(mounted&&client===active&&epoch===generation)loadError='';
    }catch(cause){if(mounted&&client===active&&epoch===generation){loadError=cause instanceof Error?cause.message:String(cause);onfailure(cause)}}finally{loading=false}
  }
  async function act(work:()=>Promise<void>):Promise<void>{
    if(busy)return;busy=true;error='';
    try{await work();await load()}catch(cause){if(cause instanceof APIError&&cause.status===409){const hadPlan=!!plan;invalidate();status=hadPlan?'The source, destination or approval changed. Review the current inputs and generate a fresh preview.':'State changed. Refresh the source or job before retrying.'}fail(cause)}finally{busy=false}
  }
  async function scan(root:RootDTO,repair=false,keepFlow=false):Promise<void>{
    if(pendingScan?.root!==root.id||pendingScan.repair!==repair)pendingScan={root:root.id,repair,key:crypto.randomUUID()};
    if(!keepFlow)flow='scan';
    scanRoot=root.id;startingRoot=root.id;scanID='';job=null;
    status=`Starting scan of ${root.name}… Waiting for the server to accept the job.`;
    try{
      const receipt=await client.library.scan({rootId:root.id,requestKey:pendingScan.key,forceHash:repair,repairDeviceChanges:repair,expectedRootRevision:repair?root.revision:''});
      pendingScan=null;scanID=receipt.id;job=receipt;
      repairApprovedFor='';
      status=`Scan ${receipt.id} accepted for ${root.name}. Follow its phase and file counts below; originals stay in place.`;
      await tick();
      document.querySelector<HTMLElement>('[data-intake-job]')?.scrollIntoView({block:'start'});
      await onchanged();
    }finally{startingRoot=''}
  }
  async function scanTakeoutDirectory():Promise<void>{
    const raw=path.trim();
    if(!raw)return;
    const root=await client.library.discoverRoot(raw);
    path='';
    await onchanged();
    await scan(root,false,true);
    takeoutRefresh++;
  }
  async function manage(root:RootDTO,action:string):Promise<void>{
    await client.library.manageRoot({rootId:root.id,expectedRevision:root.revision,action,confirmed:true});
    takeoutRefresh++;
    await onchanged();
    roleApproved=false;invalidate();
    status=action==='forget'?'Catalog references retired. Source files and retained annotations/history were not deleted.':action==='pause'?'Scan cancellation requested; completed observations remain. Rescan to continue.':'Directory configuration updated. Write consent, if needed, is separate.';
  }
  async function preview():Promise<void>{
    await act(async()=>{
      const input:OrganizationCommand=bulkSelection
        ? {photos:[...photos],files:[],rootId:destination,prefix,labelOriginal:false,token:''}
        : {photos:[...new Set(files.filter(x=>chosenSet.has(x.file.id)).map(x=>x.photo))],files:[...chosen],rootId:destination,prefix,labelOriginal:false,token:''};
      const stamp=intentStamp(),result=await client.library.organization(input);
      if(!mounted||stamp!==intentStamp()){invalidate();status='Selection changed during preview. Generate a fresh import preview.';return}
      saved=input;plan=result;planListOpen=result.items.length<=5;planVisible=pageChunk;
      requestID=crypto.randomUUID();confirmed=false;status='Review the exact files, metadata warnings and verified reuse before approval.';
    });
  }
  async function apply():Promise<void>{
    if(!plan||!saved||!confirmed||loadError||!plan.canApply||!approvedRootSet.has(destination))return;
    if(transferMode==='move'&&(!client.isOwner||!retireUnmanagedApproved))return;
    const preview={...saved,token:plan.token},id=requestID;
    const mode=transferMode,retireUnmanaged=transferMode==='move'&&retireUnmanagedApproved;
    await act(async()=>{
      operation=await client.library.applyOrganization({preview,requestId:id,mode,confirmed:true,retireUnmanaged});
      status=mode==='move'
        ? `Managed move accepted (${operation.id}). Verified managed files will be created (via APFS clone when on the same volume) and unmanaged originals retired to source-local .piclib-recovery/ (reversible via Undo).`
        : `Managed import accepted (${operation.id}). Uses APFS copy-on-write clone when on the same volume (verified copy otherwise); originals stay unchanged.`;
      invalidate();
      copySubmitted=true;
    });
  }
  function chooseFlow(value:'scan'|'copy'|'takeout'):void{flow=value;job=null;jobOutcomes=null;error='';void load()}
  async function loadJobOutcomes():Promise<void>{
    if(!operation)return;
    const id=operation.id;
    try{jobOutcomes=await client.library.operationItems(id);outcomesVisible=pageChunk}catch(cause){fail(cause)}
  }
  function dismissJobCard():void{job=null;operation=null;jobOutcomes=null;copySubmitted=false;status=''}
  async function openRecovery():Promise<void>{
    workspace='add';flow='copy';
    await tick();
    const ops=document.querySelector<HTMLDetailsElement>('[data-file-operations]');
    if(ops)ops.open=true;
    const rec=document.querySelector<HTMLDetailsElement>('[data-import-recovery]');
    if(rec){rec.open=true;rec.scrollIntoView({block:'start'})}
  }
  async function pickFolder(target:'scan'|'managed'='scan'):Promise<void>{
    await act(async()=>{
      const picked=await client.library.chooseFolder();
      if(picked.path){
        if(target==='managed')managedPath=picked.path;
        else path=picked.path;
      }
    });
  }
  async function addManagedFolder():Promise<void>{
    const target=managedPath.trim();
    if(!target)return;
    await act(async()=>{
      const approved=managedApproveWrites;
      const created=await client.library.createManagedRoot({
        path:target,
        createIfMissing:managedCreateDir,
        makeDefault:managedMakeDefault,
        approveWrites:approved,
        confirmed:true
      });
      managedPath='';managedApproveWrites=false;showAddManaged=false;
      await onchanged();
      status=`Managed folder "${created.name}" is ready${created.default?' (default)':''}${approved?' with writes approved':''}.`;
    });
  }
  async function toggleRootWriteConsent(root:RootDTO,approved:boolean):Promise<void>{
    await act(async()=>{
      await client.library.approveWrites({rootId:root.id,expectedRevision:root.revision,approved});
      invalidate();
      status=approved?`Write consent enabled for ${root.name}.`:`Write consent disabled for ${root.name}.`;
    });
  }
  async function control(retry:boolean):Promise<void>{
    if(!job||!client.canControlJob(job))return;
    const current=job;
    await act(async()=>{await client.library.controlJob(current.id,retry?'retry':'cancel',current.revision);status='Job control requested. Completed file checkpoints remain; refresh progress before retrying.'});
  }
  const operationRunning=$derived(!!operation&&!['completed','failed','cancelled','needs_review','undone'].includes(operation.state));
  $effect(()=>{if(active){open=true;void load()}});
  $effect(()=>{
    revision;
    const stamp=photos.join(',');
    untrack(()=>{
      if(stamp!==selection){generation++;invalidate();void load();return}
      if(operationRunning)return;
      void load();
    });
  });
  $effect(()=>{
    if(!mounted||!operationRunning||!operation)return;
    const opId=operation.id,jobId=operation.jobId,activeClient=client;
    let inFlight=false;
    const poll=async()=>{
      if(inFlight||!mounted||client!==activeClient)return;
      inFlight=true;
      try{
        const [opRes,jobRes]=await Promise.all([
          activeClient.isOwner?activeClient.library.operations().catch(()=>null):Promise.resolve(null),
          jobId?activeClient.library.job(jobId).catch(()=>null):Promise.resolve(null),
        ]);
        if(!mounted||client!==activeClient)return;
        if(jobRes&&jobId===operation?.jobId)job=jobRes.job;
        const found=opRes?.operations.find(x=>x.id===opId);
        if(found){
          operation=found;
          if(['completed','failed','cancelled','needs_review','undone'].includes(found.state)){
            void load();
            void onchanged();
          }
        }
      }finally{inFlight=false}
    };
    const timer=setInterval(()=>{nowMs=Date.now();void poll()},1200);
    return()=>clearInterval(timer);
  });
  $effect(()=>{if(workspace==='sources')managerOpen=true});
  $effect(()=>{
    if(flow==='takeout'&&job&&job.kind==='scan-reference-v1'&&job.state==='completed'&&job.id!==lastTakeoutScanCompleted){
      lastTakeoutScanCompleted=job.id;
      takeoutRefresh++;
      void load();
    }
  });
  onMount(()=>{mounted=true;void load();return()=>{mounted=false;generation++;refreshTask.dispose()}});
</script>

{#if client.canEdit}
<details class="discovery-flat" data-discovery data-source-workspace={workspace} bind:open ontoggle={()=>void load()}>
  <summary class="workflow-disclosure-title sr-only">Add photos — scan or copy</summary>
  <nav class="sources-tabs" aria-label="Sources workspace">
    <button type="button" class="quiet" aria-pressed={workspace==='add'} disabled={busy} onclick={()=>{workspace='add'}}>Add &amp; migrate</button>
    <button type="button" class="quiet" data-manage-sources aria-pressed={workspace==='sources'} disabled={busy} onclick={()=>{workspace='sources';managerOpen=true}}>Folders ({roots.filter(r=>!r.forgotten).length})</button>
    {#if client.isOwner}<button type="button" class="quiet" data-open-device-repairs aria-pressed={workspace==='repair'} disabled={busy} onclick={()=>void showRepair()}>Repair source identities</button>{/if}
    {#if client.isOwner}<button type="button" class="quiet" data-open-recovery-tab disabled={busy} onclick={()=>void openRecovery()}>Recovery &amp; purge</button>{/if}
  </nav>
  <div class="intake-choices" class:compact={!!flow} hidden={workspace!=='add'} aria-label="How to add photos">
    <button data-add-flow="scan" aria-pressed={flow==='scan'} disabled={busy} onclick={()=>chooseFlow('scan')}><strong>Scan a folder</strong><span>Link an existing folder in place (read-only). No managed storage needed.</span></button>
    <button data-add-flow="copy" aria-pressed={flow==='copy'} disabled={busy} onclick={()=>chooseFlow('copy')}><strong>Migrate to managed storage</strong><span>{#if photos.length}{photos.length} photo{photos.length===1?'':'s'} selected — clone (APFS) or move into managed storage.{:else}Clone or move photos into managed storage while keeping searchable origin paths.{/if}</span></button>
    {#if client.isOwner}<button data-add-flow="takeout" aria-pressed={flow==='takeout'} disabled={busy} onclick={()=>chooseFlow('takeout')}><strong>Import Google Takeout</strong><span>Import from Takeout ZIP(s) or an extracted folder directly into managed storage with default tags &amp; album.</span></button>{/if}
  </div>
  {#if workspace==='add'&&!flow}<p class="sources-hint">Choose how to add photos. Opening this panel never starts a scan, uploads a file or grants write access.</p>{/if}
  {#if error}<p role="alert">{error}</p>{/if}
  {#if status}<p role="status" class="settings-row-actions">{#if busy}<span class="settings-spinner" aria-hidden="true"></span>{/if}<span>{status}</span></p>{/if}
  {#if loadError}<p role="alert">Could not refresh authorized sources: {loadError}. {loaded?'Previously observed sources are retained; refresh before approving copies.':'Storage availability is unknown, not empty.'}</p>{/if}
  {#if !loaded}<p role="status" class="settings-row-actions">{#if loading}<span class="settings-spinner" aria-hidden="true"></span>{/if}<span>{loading?'Loading authorized sources and storage…':'Sources have not been loaded yet.'}</span></p>{/if}
  {#if !loaded||loadError}<button data-retry-intake-sources disabled={loading} onclick={()=>void load()}>Load / retry authorized sources</button>{/if}
  {#if flow&&job}
    {@const settled=!['queued','running','cancel_requested'].includes(job.state)}
    {@const isScan=job.kind==='scan-reference-v1'}
    {@const isFailed=job.state==='failed'||operation?.state==='needs_review'||!!operation?.error}
    {@const isDone=!isFailed&&(job.state==='completed'||operation?.state==='completed')}
    <section class="intake-step intake-progress" class:failed={isFailed} class:completed={isDone} aria-label="Current intake job" data-intake-job={job.id} data-state={job.state} data-intake-step={workspace!=='add'&&isScan?'scan-progress':undefined}>
      <div class="job-card-header">
        <div>
          <h3>{roots.find(root=>root.id===job?.rootId)?.name||'Current job'}</h3>
          <span class="source-badge" class:managed={isDone} class:error-badge={isFailed}>{isFailed?'Needs attention':isDone?'Completed':job.state.replaceAll('_',' ')}</span>
        </div>
        {#if settled}<button type="button" class="quiet" onclick={dismissJobCard}>Dismiss</button>{/if}
      </div>
      {#if isScan}
        {@const jobTakeouts=detectedCollections.filter(c=>c.rootId===job?.rootId&&(c.type==='google_photos_takeout'||c.type==='google_photos_takeout_zip')&&c.state!=='missing')}
        {#if scanRun}<ScanProgress run={scanRun}/>{:else}<p role="status" class="sources-meta">Reading per-file scan progress…</p>{/if}
        {#if isDone && jobTakeouts.length > 0}
          <div class="job-success-box" role="status" style="margin-top:.5rem">
            <strong>{jobTakeouts.length} Google Takeout {jobTakeouts.length===1?'collection':'collections'} detected in this folder.</strong>
            {#if flow==='takeout'}
              <span>Use <strong>Quick import into managed storage</strong> below to import all {jobTakeouts.length} into your photo library.</span>
            {:else}
              <span>Takeout folders are imported separately so their <code>.json</code> timestamps, GPS, and albums are preserved.</span>
              <div class="source-card-actions" style="margin-top:.4rem">
                <button type="button" class="primary" onclick={()=>{workspace='add';flow='takeout';takeoutRefresh++}}>Import {jobTakeouts.length} Takeout{jobTakeouts.length===1?'':'s'} →</button>
              </div>
            {/if}
          </div>
        {:else if isDone && flow==='takeout'}
          <p class="sources-hint" role="status">Ordinary files outside Takeout folders are counted above. Detected Google Takeout collections appear in the <strong>Detected collection</strong> panel below.</p>
        {/if}
      {:else}
        {#if operation && operation.total > 0}
          {@const startedMs=Date.parse(operation.createdAt)}
          {@const updatedMs=Date.parse(operation.updatedAt)}
          {@const eta=!settled?estimateRemaining(operation.processed,operation.total,startedMs,Math.max(nowMs,Number.isFinite(updatedMs)?updatedMs:0)):null}
          <progress class="job-progress-bar" value={operation.processed} max={operation.total}></progress>
          <p role="status" class="sources-meta"><strong>{operation.processed.toLocaleString()} of {operation.total.toLocaleString()}</strong> file{operation.total===1?'':'s'} finished{#if eta} · <span data-operation-eta>{eta.label}</span>{/if} · job {job.state}{#if job.failed} · {job.failed} failed{/if}{#if job.cancelled} · {job.cancelled} cancelled{/if}.</p>
        {:else}
          <p role="status" class="sources-meta">Job {job.state}: {job.completed}/{job.total} completed · {job.failed} failed · {job.cancelled} cancelled. Completed checkpoints are retained.</p>
        {/if}
        {#if isFailed}
          {@const guidance=explainOperationError(operation?.error||'')}
          <div class="job-error-box" role="alert" data-job-error-guidance>
            <strong>{guidance.title}</strong>
            <p>{guidance.hint}</p>
            {#if guidance.raw}<details><summary>Technical error details</summary><code>{guidance.raw}</code></details>{/if}
            <div class="source-card-actions">
              {#if operation}<button type="button" class="quiet" disabled={busy} onclick={()=>void loadJobOutcomes()}>Show per-file outcomes</button>{/if}
              {#if client.isOwner}<button type="button" class="quiet" disabled={busy} onclick={()=>void openRecovery()}>Open Recovery &amp; undo</button>{/if}
            </div>
          </div>
        {:else if isDone}
          <div class="job-success-box" role="status">
            <strong>Migration complete.</strong> Original paths remain searchable in Global search.
            <div class="source-card-actions">
              {#if migratingRootId && onmigrateroot}<button type="button" class="primary" disabled={busy} onclick={()=>{const rid=migratingRootId;dismissJobCard();void onmigrateroot(rid)}}>Load next 100 unmanaged photos</button>{/if}
              {#if client.isOwner}<button type="button" class="quiet" disabled={busy} onclick={()=>void openRecovery()}>Recovery &amp; undo</button>{/if}
            </div>
          </div>
        {/if}
        {#if jobOutcomes && operation && jobOutcomes.id===operation.id}
          <ul class="migration-preview-list" aria-label="Per-file operation outcomes">
            {#each jobOutcomes.items.slice(0,outcomesVisible) as item(item.ordinal)}
              <li>
                <span class="migration-path"><strong>{item.source}</strong> → {item.destination}</span>
                <span class="source-badge" class:managed={item.state==='cataloged'||item.state==='retired'} class:error-badge={!!item.error}>{item.state}{item.error?`: ${item.error}`:''}</span>
              </li>
            {/each}
          </ul>
          {#if jobOutcomes.items.length>outcomesVisible}
            <button type="button" class="quiet" onclick={()=>{outcomesVisible+=pageChunk}}>Show {Math.min(pageChunk,jobOutcomes.items.length-outcomesVisible)} more outcomes ({jobOutcomes.items.length-outcomesVisible} remaining)</button>
          {/if}
        {/if}
      {/if}
      <JobActions {client} {job} {busy} oncontrol={retry=>void control(retry)}/>
    </section>
  {/if}
  {#if workspace==='add'&&flow==='scan'}
  <section class="intake-step" data-intake-step={scanID?'scan-progress':'scan-source'} aria-label="Scan a folder">
    <h4>{scanID?'2. Follow scan progress':'1. Choose a folder to scan'}</h4>
    <p class="sources-hint">Index JPEG, PNG, TIFF and Olympus ORF in place without modifying files. Albums, tags and comments organize the catalog, not your original folders.</p>
  {#if client.isOwner && desktop}
    <div class="scan-option-card">
      <h5>Link a new folder</h5>
      <form class="folder-picker-form" onsubmit={event=>{event.preventDefault();void act(async()=>{const root=await client.library.discoverRoot(path);path='';await scan(root)})}}>
        <label>Link an existing folder (read-only)
          <span class="folder-picker-row">
            <input bind:value={path} placeholder="/absolute/photo/folder" required/>
            <button type="button" class="quiet" data-choose-folder disabled={busy} onclick={()=>void pickFolder()}>Choose folder…</button>
          </span>
        </label>
        <button class:primary={!!path.trim()} disabled={busy||!path.trim()}>Link &amp; scan folder</button>
      </form>
    </div>
  {:else}
    <p class="sources-hint">The server owner authorizes directories with <code>--authorize-root</code> before they can be discovered here. Browser paths are never treated as server filesystem authority. {client.isOwner?'Use an authorized folder below, or ask the server administrator to add one.':'Only the owner can authorize a new folder; editors can scan existing authorized folders.'}</p>
  {/if}
    <div class="scan-option-card">
      <h5>Rescan an existing folder</h5>
      <div class="scan-existing-row">
        <label>Folder to scan<select data-scan-source bind:value={scanRoot} disabled={busy} onchange={()=>{scanID='';job=null}}><option value="">Choose an authorized folder</option>{#each roots.filter(root=>root.active&&!root.forgotten) as root}<option value={root.id}>{root.name} ({root.kind==='managed'?'Managed':'Linked'}) · {root.availability}</option>{/each}</select></label>
        <button class="primary" data-start-guided-scan disabled={busy||!scanSource||scanSource.availability!=='available'||scanRunning(scanSource)} onclick={()=>{if(scanSource)void act(()=>scan(scanSource))}}><Icon name="search"/>Scan selected folder</button>
      </div>
      {#if loaded&&!roots.some(root=>root.active&&!root.forgotten)}<p class="sources-hint">No authorized folders yet. {desktop&&client.isOwner?'Choose or enter a folder above to link it read-only.':'Ask the owner to authorize a folder on the server.'}</p>{/if}
      {#if scanSource}<p class="sources-meta" data-scan-progress><strong>{scanSource.name}</strong>: {scanSource.scanState||'Not scanned yet'} · {scanSource.photos} photos · {scanSource.files} files · {scanSource.missing} missing/offline. {scanSource.scanError}</p>{/if}
    </div>
  </section>
  {/if}
  <details class="source-manager-flat" data-source-manager hidden={workspace!=='sources'} bind:open={managerOpen}>
  <summary class="sr-only">Source management &amp; scan history</summary>
  {#each ['managed','reference'] as kind}
    {@const groupRoots=roots.filter(x=>x.kind===kind&&!x.forgotten)}
    <div class="sources-group-header">
      <h4 class="sources-group-heading">{kind==='managed'?'Managed folders':'Linked folders (read-only)'} <span class="sources-count">{groupRoots.length}</span></h4>
      {#if client.isOwner && desktop}
        {#if kind==='managed'}
          <button type="button" class="quiet icon-button" data-add-managed-root aria-expanded={showAddManaged} aria-label="Add or create a managed folder" title="Add or create a managed folder" disabled={busy} onclick={()=>{showAddManaged=!showAddManaged}}><Icon name="add"/></button>
        {:else}
          <button type="button" class="quiet icon-button" data-add-linked-root aria-expanded={showAddLinked} aria-label="Link an existing folder" title="Link an existing folder" disabled={busy} onclick={()=>{showAddLinked=!showAddLinked}}><Icon name="add"/></button>
        {/if}
      {/if}
    </div>
    {#if kind==='managed' && client.isOwner && desktop && showAddManaged}
      <div class="scan-option-card" data-create-managed-root>
        <form class="folder-picker-form" onsubmit={event=>{event.preventDefault();void addManagedFolder()}}>
          <label>Folder path
            <span class="folder-picker-row">
              <input bind:value={managedPath} placeholder="~/Pictures/Piclib Managed" required disabled={busy}/>
              <button type="button" class="quiet" data-choose-managed-folder disabled={busy} onclick={()=>void pickFolder('managed')}>Choose…</button>
            </span>
          </label>
          <div class="compact-checks">
            <label class="inline-check"><input type="checkbox" bind:checked={managedCreateDir} disabled={busy}/> Create folder if missing</label>
            <label class="inline-check"><input type="checkbox" bind:checked={managedMakeDefault} disabled={busy}/> Set as default destination</label>
            <label class="inline-check"><input type="checkbox" bind:checked={managedApproveWrites} disabled={busy}/> Approve writes now</label>
          </div>
          <div class="source-card-actions">
            <button class="primary" type="submit" data-submit-managed-root disabled={busy||!managedPath.trim()}>Add managed folder</button>
            <button type="button" class="quiet" disabled={busy} onclick={()=>{showAddManaged=false}}>Cancel</button>
          </div>
        </form>
      </div>
    {:else if kind==='reference' && client.isOwner && desktop && showAddLinked}
      <div class="scan-option-card" data-create-linked-root>
        <form class="folder-picker-form" onsubmit={event=>{event.preventDefault();void act(async()=>{const root=await client.library.discoverRoot(path);path='';showAddLinked=false;await scan(root)})}}>
          <label>Folder path (read-only)
            <span class="folder-picker-row">
              <input bind:value={path} placeholder="/absolute/photo/folder" required disabled={busy}/>
              <button type="button" class="quiet" data-choose-folder disabled={busy} onclick={()=>void pickFolder()}>Choose…</button>
            </span>
          </label>
          <div class="source-card-actions">
            <button class="primary" type="submit" disabled={busy||!path.trim()}>Link &amp; scan</button>
            <button type="button" class="quiet" disabled={busy} onclick={()=>{showAddLinked=false}}>Cancel</button>
          </div>
        </form>
      </div>
    {:else if loaded&&groupRoots.length===0}
      <p class="sources-empty">{kind==='managed'?(desktop&&client.isOwner?'No managed folder yet. Click + above to create or choose one.':'No managed folder configured.'):(desktop&&client.isOwner?'No linked folders yet. Click + above to link a read-only photo folder.':'No linked folders.')}</p>
    {/if}
    <ul class="source-card-list" aria-label={kind==='managed'?'Managed folders':'Linked folders (read-only)'}>
      {#each groupRoots as root(root.id)}
        {@const latest=runs.find(run=>run.rootId===root.id)}
        {@const canWrite=approvedRoots.includes(root.id)}
        <li class="source-card" data-discovery-root={root.id}>
          <div class="source-card-heading">
            <div>
              <strong>{root.name}</strong>
              {#if root.pathHint}<span class="source-path-hint" title={root.pathHint}>{root.pathHint}</span>{/if}
            </div>
            <span class="source-badges">
              <span class="source-badge" class:managed={kind==='managed'}>{kind==='managed'?'Managed':'Read-only'}</span>
              {#if root.default}<span class="source-badge default">Default managed destination</span>{/if}
              {#if kind==='managed'&&root.active}<span class="source-badge" class:write-on={canWrite}>{canWrite?'Writes approved':'Writes locked'}</span>{/if}
              <span class="source-badge status">{root.availability}</span>
            </span>
          </div>
          <p class="sources-meta">{root.photos} photos · {root.files} files · {formatBytes(root.bytes)}{#if root.missing} · {root.missing} missing/offline{/if}{#if root.scanError} · {root.scanError}{/if}</p>
          {#if startingRoot===root.id}<p role="status">Starting scan…</p>
          {:else if latest}
            {#if scanRunning(root)}<ScanProgress run={latest}/>
            {:else}<p class="sources-meta">Last scan: {latest.state.replaceAll('_',' ')}{#if latest.review} · {latest.review} need review{/if}{#if latest.failed} · {latest.failed} failed{/if}</p>{/if}
          {/if}
          {#if root.availability==='root_changed'}
            <p role="status">Folder identity changed (remount or replacement). {#if kind==='reference'}Verify it is the intended folder, then remove &amp; reconnect it (do not forget references).{:else}Revoke and reauthorize this managed root before rescanning.{/if}</p>
          {/if}
          <div class="source-card-actions">
            {#if root.active}
              {@const rootTakeouts=detectedCollections.filter(c=>c.rootId===root.id&&(c.type==='google_photos_takeout'||c.type==='google_photos_takeout_zip')&&c.state!=='missing')}
              <button disabled={busy||root.availability!=='available'||scanRunning(root)} onclick={()=>void act(()=>scan(root))}>Discover / rescan {root.name}</button>
              {#if client.isOwner&&rootTakeouts.length>0}
                <button type="button" class="primary" disabled={busy} onclick={()=>{workspace='add';flow='takeout';takeoutRefresh++}}>Import {rootTakeouts.length} Takeout{rootTakeouts.length===1?'':'s'}…</button>
              {/if}
              {#if kind==='reference'&&root.photos>0&&onmigrateroot}
                <button type="button" class="quiet" data-migrate-root={root.id} disabled={busy||root.availability!=='available'} onclick={()=>{migratingRootId=root.id;void onmigrateroot(root.id)}}>Migrate folder…</button>
              {/if}
              {#if client.isOwner&&kind==='managed'}
                <button type="button" class="quiet" disabled={busy} onclick={()=>void toggleRootWriteConsent(root,!canWrite)}>{canWrite?'Revoke write consent':'Approve writes'}</button>
              {/if}
              {#if client.isOwner}<button class="quiet" onclick={()=>void showRepair(root.id)}>Repair identity</button>{/if}
            {:else if client.isOwner}
              <button disabled={busy} onclick={()=>void act(()=>manage(root,'reconnect'))}>Reconnect {root.name}</button>
              {#if kind==='reference'}
                <label class="inline-check inline-unlock"><input type="checkbox" bind:checked={roleApproved}/> Confirm forgetting offline catalog references</label>
                <button class="quiet" disabled={busy||!roleApproved} onclick={()=>void act(()=>manage(root,'forget'))}>Forget catalog references for {root.name}</button>
              {/if}
            {/if}
          </div>
          {#if root.active&&client.isOwner}
            <details class="source-options">
              <summary>Folder settings &amp; role</summary>
              <p class="sources-meta">Root {root.id} · last successful scan: {root.lastScan||'Never'}.</p>
              <label class="inline-check inline-unlock"><input type="checkbox" bind:checked={roleApproved}/> I approve the selected directory role change or removal</label>
              <div class="source-card-actions">
                <button disabled={busy||!['queued','inventory','processing','reconciling','interrupted'].includes(root.scanState)} onclick={()=>void act(()=>manage(root,'pause'))}>Pause scan {root.name}</button>
                {#if kind==='reference'}
                  <button disabled={busy||!roleApproved} onclick={()=>void act(()=>manage(root,'managed'))}>Use {root.name} as managed destination</button>
                  <button disabled={busy||!roleApproved} onclick={()=>void act(()=>manage(root,'remove'))}>Remove {root.name}, retain offline catalog</button>
                {:else}
                  <button disabled={busy||!roleApproved} onclick={()=>void act(()=>manage(root,'default'))}>Make {root.name} default</button>
                  <button disabled={busy||!roleApproved} onclick={()=>void act(()=>manage(root,'reference'))}>Make {root.name} unmanaged / read-only</button>
                {/if}
              </div>
              {#if latest&&!scanRunning(root)}<ScanProgress run={latest}/>{/if}
            </details>
          {/if}
        </li>
      {/each}
    </ul>
  {/each}
  <details data-detailed-scan-history><summary>Detailed scan history &amp; manual relinking</summary>{#if managerOpen&&workspace==='sources'}<ScanCenter {client} {revision} {onfailure}/>{/if}</details>
  </details>
  {#if workspace==='repair'&&client.isOwner}
    <section class="identity-repair" aria-labelledby="identity-repair-heading">
      <h3 id="identity-repair-heading" data-repair-heading tabindex="-1">Repair a source identity</h3>
      <p>Choose one folder, verify its unchanged files, then update catalog identities. Originals are never modified. Opening this view does not start a scan.</p>
      <label>Source to repair<select data-repair-source bind:value={repairRootID} disabled={busy} onchange={()=>{repairApprovedFor=''}}><option value="">Choose a source</option>{#each roots.filter(root=>!root.forgotten) as root}<option value={root.id}>{root.name} · {root.availability}</option>{/each}</select></label>
      {#if loaded&&!roots.some(root=>!root.forgotten)}<p>No registered sources. Authorize a folder before repairing its catalog identities.</p>{/if}
      {#if repairRoot}
        <section data-device-repair={repairRoot.id}>
          <h4>{repairRoot.name}</h4>
          <p>Full-hash verification preserves photo IDs, comments and albums for proven device-only changes. Unproven replacements stay in review.</p>
          <details><summary>What verification checks</summary><p>macOS may assign a new device number after a restart or remount. Repair requires the same path, inode, nonzero birth time, size, timestamps, mode and full SHA-256. A known different volume is never adopted. The latest scan need not have review entries or appear in recent history.</p></details>
          {#if !repairRoot.active}<p>Reconnect this source in Sources before approving repair.</p>
          {:else if repairRoot.availability!=='available'}<p>This source is unavailable ({repairRoot.availability}). Verify and reconnect the intended folder before approving repair.</p>
          {:else if scanRunning(repairRoot)}<p>Wait for the current scan to finish, or cancel it in Activity before approving repair.</p>{/if}
          <label><input data-approve-device-repair type="checkbox" disabled={busy||!!loadError||!repairRoot.active||repairRoot.availability!=='available'||scanRunning(repairRoot)} checked={repairApprovedFor===repairRoot.id} onchange={event=>{repairApprovedFor=event.currentTarget.checked?repairRoot.id:''}}/> I approve full-hash verification and catalog-only repair of unchanged files in {repairRoot.name}.</label>
          <button class="primary" data-start-device-repair disabled={busy||!!loadError||!repairRoot.active||repairApprovedFor!==repairRoot.id||repairRoot.availability!=='available'||scanRunning(repairRoot)} onclick={()=>{if(repairRoot)void act(()=>scan(repairRoot,true))}}>Verify and repair changed device IDs</button>
        </section>
      {/if}
    </section>
  {/if}
  <div hidden={workspace!=='add'||flow!=='copy'}>
  <section class="intake-step" data-intake-step={'copy-'+copyStep} aria-label="Copy selected discoveries">
  <h4>{copyStep==='select'?'1. Destination & mode':copyStep==='review'?'2. Review & confirm':'3. Progress'}</h4>
  {#if loaded&&!managed.length}<p class="sources-hint" data-no-managed-storage>No managed folder yet — open <strong>Folders</strong> and click <strong>+</strong> to create one.</p>{/if}
  <fieldset disabled={busy}>
    {#if bulkSelection}
      <div class="selected-files-summary" data-bulk-selection-summary>
        <span><strong>{photos.length.toLocaleString()}</strong> photos selected (bulk mode — all present files will be resolved on preview)</span>
      </div>
    {:else if files.length}
      <div class="selected-files-summary">
        <span><strong>{chosen.length}</strong> of {files.length} file{files.length===1?'':'s'} ({photos.length} photo{photos.length===1?'':'s'})</span>
        <span class="selected-files-actions">
          <button type="button" class="quiet" disabled={busy||chosen.length===files.length} onclick={()=>{setChosen(files.map(x=>x.file.id));invalidate()}}>Select all</button>
          <button type="button" class="quiet" disabled={busy||chosen.length===0} onclick={()=>{setChosen([]);invalidate()}}>None</button>
        </span>
      </div>
      <details class="selected-files-disclosure" bind:open={filesListOpen}>
        <summary>{files.length<=5?'Selected files':`Inspect ${files.length} selected files`}</summary>
        {#if filesListOpen}
          <ul class="selected-files-list">
            {#each files.slice(0,filesVisible) as entry(entry.file.id)}
              <li title={`Photo ${entry.photo} · file ${entry.file.id} · SHA-256 ${entry.file.sha256}`}>
                <label><input type="checkbox" checked={chosenSet.has(entry.file.id)} onchange={event=>{setChosen(event.currentTarget.checked?[...chosen,entry.file.id]:chosen.filter(x=>x!==entry.file.id));invalidate()}}/> <span class="selected-file-path">{entry.file.path}</span> <span class="source-badge">{entry.file.format.toUpperCase()}</span> <small>{rootNames.get(entry.file.rootId)||'Source'}</small></label>
              </li>
            {/each}
          </ul>
          {#if files.length>filesVisible}
            <button type="button" class="quiet" onclick={()=>{filesVisible+=pageChunk}}>Show {Math.min(pageChunk,files.length-filesVisible)} more files ({files.length-filesVisible} remaining)</button>
          {/if}
        {/if}
      </details>
    {/if}
    {#if !photos.length}<p class="sources-hint" data-intake-selection-help>Select unmanaged photos in the library grid first, then return here to migrate them.</p>{/if}
    <div class="form-row-2">
      <label>Destination
        <select data-import-destination bind:value={destination} onchange={invalidate}><option value="">Choose managed folder</option>{#each managed as root}<option value={root.id}>{root.name}</option>{/each}</select>
      </label>
      <label>Subfolder (optional)
        <input bind:value={prefix} placeholder="Blank → YYYY/YYYY-MM/" oninput={invalidate}/>
      </label>
    </div>
    <p class="sources-meta">
      {#if destination}<span class="source-badge" class:write-on={approvedRootSet.has(destination)} data-destination-consent={approvedRootSet.has(destination)?'approved':'required'}>{approvedRootSet.has(destination)?'Writes approved':'Write consent needed'}</span>{' '}{/if}
      <code>{managed.find(r=>r.id===destination)?.name||'Managed'}/{prefix.trim()?`${prefix.trim().replace(/^\/+|\/+$/g,'')}/`:''}YYYY/YYYY-MM/…</code>
    </p>
    <div class="transfer-mode-group" role="group" aria-label="Transfer mode" data-migrate-mode={transferMode}>
      <span class="transfer-mode-label">Mode</span>
      <div class="transfer-mode-choices">
        <button type="button" class="transfer-mode-card" aria-pressed={transferMode==='copy'} disabled={busy} onclick={()=>{transferMode='copy';confirmed=false;retireUnmanagedApproved=false}}>
          <strong>Clone / copy</strong>
          <span>Keeps originals. Uses APFS zero-copy clone on same volume.</span>
        </button>
        {#if client.isOwner}
          <button type="button" class="transfer-mode-card" aria-pressed={transferMode==='move'} disabled={busy} onclick={()=>{transferMode='move';confirmed=false;retireUnmanagedApproved=false}}>
            <strong>Move</strong>
            <span>Retires originals to recovery. Keeps searchable origin path.</span>
          </button>
        {/if}
      </div>
    </div>
    {#if photos.length>100}
      <label class="inline-check inline-unlock" data-large-batch-confirm><input type="checkbox" bind:checked={largeBatchConfirmed}/> Confirm large batch ({photos.length.toLocaleString()} photos)</label>
    {/if}
    {#if client.isOwner && (!destination || !approvedRootSet.has(destination))}
      <label class="inline-check"><input type="checkbox" bind:checked={writeApproved}/> Approve writes to this managed folder</label>
      <button disabled={!destination||!writeApproved} onclick={()=>void act(async()=>{const root=roots.find(x=>x.id===destination);if(!root)throw Error('Refresh directories before write approval');await client.library.approveWrites({rootId:root.id,expectedRevision:root.revision,approved:true});writeApproved=false;invalidate();status='Managed write consent saved.'})}>Approve managed destination writes</button>
    {/if}
    <button class="primary" disabled={!destination||(!bulkSelection&&!chosen.length)||(photos.length>100&&!largeBatchConfirmed)} onclick={()=>void preview()}>{transferMode==='move'?'Preview move':'Preview import of selected discoveries'}</button>
  </fieldset>
  {#if plan}
    {@const reuseCount=plan.items.filter(i=>!!i.reuseFileId).length}
    {@const copyCount=plan.items.length-reuseCount}
    <section class="preview-summary-card" aria-label="Managed import preview">
      <div class="preview-summary-top">
        <strong>{plan.items.length} file{plan.items.length===1?'':'s'} · {formatBytes(plan.requiredBytes)}</strong>
        <span class="sources-meta">{formatBytes(plan.availableBytes)} free{#if reuseCount} · {reuseCount} reused, {copyCount} new{/if}</span>
      </div>
      {#if !approvedRootSet.has(destination)}<p role="alert">Approve managed destination writes above before importing.</p>{/if}
      {#each plan.errors as issue}<p role="alert">{issue}</p>{/each}
      <div class="compact-checks">
        <label class="inline-check"><input type="checkbox" bind:checked={confirmed}/> I approve these exact copies/reuses and unchanged source sidecars.</label>
        {#if transferMode==='move' && client.isOwner}
          <label class="inline-check"><input type="checkbox" data-retire-unmanaged bind:checked={retireUnmanagedApproved}/> Retire unmanaged originals to source-local recovery (undoable).</label>
        {/if}
      </div>
      <div class="source-card-actions">
        <button class="primary" disabled={busy||!!loadError||!confirmed||!plan.canApply||!approvedRootSet.has(destination)||(transferMode==='move'&&(!client.isOwner||!retireUnmanagedApproved))} onclick={()=>void apply()}>{transferMode==='move'?'Move selected discoveries into managed storage':'Import selected discoveries into managed storage'}</button>
      </div>
      <details class="selected-files-disclosure" bind:open={planListOpen}>
        <summary>{plan.items.length<=5?'Planned paths':`Inspect ${plan.items.length} planned paths`}</summary>
        {#if planListOpen}
          <ul class="migration-preview-list">
            {#each plan.items.slice(0,planVisible) as item(item.fileId)}
              {@const notableWarnings=item.warnings.filter(w=>w!=='Description uses the original filename stem')}
              <li title={`File ${item.fileId}`}>
                <span class="migration-path"><strong>{item.source}</strong> → {item.destination}</span>
                {#if item.reuseFileId}<span class="source-badge managed">Reuse verified managed file {item.reuseFileId}</span>{/if}
                {#each item.errors as issue}<p role="alert">{issue}</p>{/each}
                {#each notableWarnings as warning}<small class="sources-meta">{warning}</small>{/each}
              </li>
            {/each}
          </ul>
          {#if plan.items.length>planVisible}
            <button type="button" class="quiet" onclick={()=>{planVisible+=pageChunk}}>Show {Math.min(pageChunk,plan.items.length-planVisible)} more paths ({plan.items.length-planVisible} remaining)</button>
          {/if}
        {/if}
      </details>
      {#if plan.warnings.length}
        <details class="selected-files-disclosure">
          <summary>About this preview ({plan.warnings.length})</summary>
          {#each plan.warnings as warning}<p class="sources-hint">{warning}</p>{/each}
        </details>
      {/if}
    </section>
  {/if}
  {#if operation}{#if client.isOwner}<p class="sources-meta">Import {operation.id}: {operation.state} ({operation.processed}/{operation.total}). {operation.error}</p>{:else}<p class="sources-meta">Copy submitted ({operation.id}).</p>{/if}{/if}
  </section>
  <FileOperations {client} {onfailure}/>
  </div>
  {#if client.isOwner && workspace==='add' && flow==='takeout'}
    <section class="intake-step settings-stack" data-intake-step="takeout" aria-label="Import Google Photos Takeout">
      <div class="settings-card-header" style="margin-bottom:0">
        <div>
          <h4>Smart import: Folders &amp; Google Takeout</h4>
          <p>Point at any folder containing normal photos, extracted Takeouts (<code>Google Photos</code> / <code>Google Fotos</code>), and/or <code>takeout-*.zip</code> archives — or upload ZIPs directly.</p>
        </div>
        <div class="settings-presets" role="group" aria-label="Takeout source format" style="margin:0">
          <button type="button" class="quiet" aria-pressed={takeoutSource==='dir'} onclick={()=>{takeoutSource='dir'}}>From folder (auto-detect)</button>
          <button type="button" class="quiet" aria-pressed={takeoutSource==='zip'} onclick={()=>{takeoutSource='zip'}}>Upload ZIP file(s)</button>
        </div>
      </div>
      {#if takeoutSource==='zip'}
        <Archives {client} {onfailure} defaultOpen={true} onclassified={()=>{takeoutRefresh++}}/>
      {:else}
        <section class="settings-card">
          <h4>1. Choose a folder to scan</h4>
          <p class="settings-hint">Works on a single <code>Takeout/</code>, <code>Google Photos/</code>, <code>Google Fotos/</code>, a mixed folder of normal photos + Takeouts, or a parent folder with multiple extracted/zipped Takeouts.</p>
          {#if desktop}
            <form onsubmit={event=>{event.preventDefault();void act(scanTakeoutDirectory)}}>
              <div class="path-picker-row">
                <input bind:value={path} placeholder="Choose or enter folder path" disabled={busy} required/>
                <button type="button" class="quiet" disabled={busy} onclick={()=>void pickFolder('scan')}>Choose folder…</button>
              </div>
              <div class="settings-actions">
                <button class="primary" disabled={busy||!path.trim()}>Link &amp; scan folder</button>
              </div>
            </form>
          {:else}
            <p class="settings-hint">Authorize the directory on the desktop host or server, then select the detected collection below.</p>
          {/if}
          <div style="margin-top:.75rem;padding-top:.75rem;border-top:1px solid var(--line)">
            <span class="settings-hint" style="display:block;margin-bottom:.35rem">Auto-detect types (click to toggle):</span>
            <div class="settings-presets" role="group" aria-label="Auto-detect source types" style="margin:0">
              <button type="button" class="quiet" aria-pressed={detectTypes.ordinary} onclick={()=>{detectTypes={...detectTypes,ordinary:!detectTypes.ordinary}}}>Normal photos</button>
              <button type="button" class="quiet" aria-pressed={detectTypes.takeoutExtracted} onclick={()=>{detectTypes={...detectTypes,takeoutExtracted:!detectTypes.takeoutExtracted}}}>Google Takeout (extracted)</button>
              <button type="button" class="quiet" aria-pressed={detectTypes.takeoutZip} onclick={()=>{detectTypes={...detectTypes,takeoutZip:!detectTypes.takeoutZip}}}>Google Takeout (ZIPs)</button>
              <button type="button" class="quiet" aria-pressed={detectTypes.apple} onclick={()=>{detectTypes={...detectTypes,apple:!detectTypes.apple}}}>Apple Photos</button>
            </div>
          </div>
          {#if roots.some(r=>r.active&&!r.forgotten)}
            <div style="margin-top:.75rem;padding-top:.75rem;border-top:1px solid var(--line)">
              <label>Or rescan an already-linked folder
                <div class="path-picker-row" style="margin-top:.35rem">
                  <select bind:value={takeoutExistingRoot} disabled={busy}>
                    <option value="">Choose an already-linked folder…</option>
                    {#each roots.filter(r=>r.active&&!r.forgotten) as r(r.id)}
                      <option value={r.id}>{r.name} ({r.kind==='managed'?'managed':'linked'})</option>
                    {/each}
                  </select>
                  <button type="button" class="quiet" disabled={busy||!takeoutExistingRoot} onclick={()=>{const r=roots.find(x=>x.id===takeoutExistingRoot);if(r)void act(async()=>{await scan(r,false,true);takeoutRefresh++})}}>Rescan folder</button>
                </div>
              </label>
            </div>
          {/if}
        </section>
      {/if}
      <Collections {client} {onfailure} defaultOpen={true} refreshTrigger={takeoutRefresh} {detectTypes} {onchanged}/>
    </section>
  {/if}
  {#if client.isOwner}<details data-special-intake hidden={workspace!=='add'||flow==='scan'||flow==='takeout'}><summary>Other imports: Takeout, archives &amp; Apple libraries</summary>
    <p class="sources-hint">Google Photos Takeout requires collection evidence and coverage review. ZIP archives extract to private staging before managed copy. Aperture, iPhoto and Photos packages are detected as unsupported.</p>
    <Collections {client} {onfailure}/><Archives {client} {onfailure}/>
  </details>{:else}<p class="sources-hint">Google Takeout, archive intake and folder role changes require the library owner.</p>{/if}
  <details class="safety-note"><summary>How Piclib protects your files</summary><p>Scanning is strictly read-only. Changing a folder's role never grants write permission. Managed copies, clones, moves, and recovery purges each require separate approval and live SHA-256 verification.</p></details>
</details>
{/if}
