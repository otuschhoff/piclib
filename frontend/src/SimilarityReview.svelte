<script lang="ts">
  import {onMount,tick} from 'svelte';
  import {APIError,type Client} from './api';
  import {formatBytes,parseMinMiBToBytes} from './format';
  import {parseSimilarityAnalysisDTO,type BrowseItem,type SimilarityAnalysisDTO,type SimilarityFailureDTO,type SimilarityCandidatesDTO,type SimilarityCandidateDTO,type SimilarityJobDTO,type SimilarityClustersDTO,type SimilarityClusterDTO,type SimilarityClusterMemberDTO} from './contracts';
  import {actionableClusterOthers,analyzeGroupDates,captureDeltaLabel,defaultClusterKeeper,extractMeaningfulPhotoName,formatMegapixels,mergePreviewDetails,metadataBadges,photoNameTier,removeStagedRetirement,resolutionDeltaLabel,similarMatchReason,stageSimilarRetirements,totalStagedBytes,type StagedSimilarRetirement} from './duplicateTriage';
  let {client,selected,onfailure,onchanged=()=>{}}:{client:Client;selected:BrowseItem[];onfailure:(cause:unknown)=>void;onchanged?:()=>void}=$props();
  let busy=$state(false),error=$state(''),message=$state(''),cursor=$state(''),more=$state(true),attempted=$state(0),stored=$state(0),recipe=$state('');
  let failures=$state<SimilarityFailureDTO[]>([]),page=$state<SimilarityCandidatesDTO|null>(null),previewErrors=$state<string[]>([]);
  let anchorPath=$state(''),previewAttempt=$state(0);
  let readyPreviews=$state<string[]>([]);
  let jobState=$state<SimilarityJobDTO|null>(null);
  let clusterPage=$state<SimilarityClustersDTO|null>(null),clusterOffset=$state(0),clusterConfirm=$state<Record<string,boolean>>({});
  let clusterKind=$state<''|'resized_recompressed'|'near_identical'>('');
  let clusterManagedOnly=$state(true);
  let clusterMinMB=$state<string|number|null>('');
  let clusterPathPrefix=$state('');
  let triageMode=$state<'focus'|'list'>('focus');
  let focusIndex=$state(0);
  let focusCandidateIndex=$state(0);
  let blinkMode=$state(false);
  let blinkShowingOther=$state(false);
  let fsDialog=$state<HTMLDialogElement|null>(null);
  let fsOpen=$state(false);
  let keeperOverrides=$state<Record<string,string>>({});
  let staged=$state<StagedSimilarRetirement[]>([]);
  let stageUndoStack=$state<StagedSimilarRetirement[][]>([]);
  let stageConsolidate=$state(true);
  let stageApproved=$state(false);
  let stageVersionApproved=$state(false);
  let stagedRequestId=$state('');
  let mounted=$state(false);
  let panel:HTMLElement;
  const clusterLimit=20;

  const stagedRemoveSet=$derived(new Set(staged.map(s=>s.removeId)));
  const stagedTotalBytes=$derived(totalStagedBytes(staged));
  const focusedCluster=$derived<SimilarityClusterDTO|null>(clusterPage?.clusters[focusIndex]??null);
  const focusedKeeper=$derived<SimilarityClusterMemberDTO|undefined>(focusedCluster?defaultClusterKeeper(focusedCluster,keeperOverrides[focusedCluster.clusterId]):undefined);
  const focusedOthers=$derived<SimilarityClusterMemberDTO[]>(focusedCluster&&focusedKeeper?focusedCluster.members.filter(m=>m.fileId!==focusedKeeper.fileId):[]);
  const focusedOther=$derived<SimilarityClusterMemberDTO|undefined>(focusedOthers[Math.min(focusCandidateIndex,Math.max(0,focusedOthers.length-1))]);
  const focusedReason=$derived(focusedCluster&&focusedKeeper?similarMatchReason(focusedCluster.kind,focusedKeeper,focusedOthers):null);
  const focusedDates=$derived(focusedCluster?analyzeGroupDates(focusedCluster.members):null);
  const focusedMergeDetails=$derived(focusedCluster&&focusedKeeper?mergePreviewDetails(focusedKeeper,actionableClusterOthers(focusedCluster,focusedKeeper.fileId)):mergePreviewDetails(null,[]));
  const focusedMergePreview=$derived(focusedMergeDetails.summary);

  onMount(()=>{mounted=true;return()=>{mounted=false}});

  // Automatically poll background similarity scan status every 2s while running,
  // and refresh the cluster queue as soon as the scan completes.
  $effect(()=>{
    if(!mounted||!jobState?.running)return;
    const timer=setInterval(()=>{
      void client.library.similarityJob({action:'status'}).then(next=>{
        if(!mounted)return;
        const wasRunning=jobState?.running;
        jobState=next;
        recipe=next.recipe;
        if(wasRunning&&!next.running&&next.state==='completed'){
          message=`Background similarity scan complete (${next.stored.toLocaleString()} analyzed, ${next.clusters.toLocaleString()} near-duplicate clusters).`;
          void loadClusters(0,false);
        }
      }).catch(()=>{});
    },2000);
    return()=>clearInterval(timer);
  });

  function fail(cause:unknown):void{error=cause instanceof Error?cause.message:String(cause);onfailure(cause)}
  function clearStagedApproval():void{stageApproved=false;stageVersionApproved=false;stagedRequestId=''}
  function minClusterBytes():string{return parseMinMiBToBytes(clusterMinMB)}

  async function controlJob(action:'start'|'status'|'cancel'):Promise<void>{
    busy=true;error='';
    try{
      jobState=await client.library.similarityJob({action});
      recipe=jobState.recipe;
      if(action==='start')message='Background similarity scan started. Progress updates automatically below.';
      else if(action==='cancel')message='Background similarity scan cancellation requested.';
    }catch(cause){fail(cause)}finally{busy=false}
  }
  async function loadClusters(nextOffset=0,rebuild=false):Promise<void>{
    busy=true;error='';clusterConfirm={};
    try{
      clusterPage=await client.library.similarityClusters({
        offset:nextOffset,
        limit:clusterLimit,
        rebuild,
        kind:clusterKind,
        managedOnly:clusterManagedOnly,
        minBytes:minClusterBytes(),
        pathPrefix:clusterPathPrefix.trim(),
      });
      clusterOffset=nextOffset;
      focusIndex=0;
      focusCandidateIndex=0;
      blinkShowingOther=false;
      recipe=clusterPage.recipe;
    }catch(cause){fail(cause)}finally{busy=false}
  }
  function swapKeeper(clusterId:string,newKeeperId:string):void{
    keeperOverrides={...keeperOverrides,[clusterId]:newKeeperId};
    focusCandidateIndex=0;
    blinkShowingOther=false;
  }
  function stageClusterOthers(cluster:SimilarityClusterDTO,keeper:SimilarityClusterMemberDTO,others:SimilarityClusterMemberDTO[],advance=false):void{
    if(!others.length)return;
    error='';
    const additions:StagedSimilarRetirement[]=others.map(other=>({
      clusterId:cluster.clusterId,
      keeperId:keeper.fileId,
      keeperPath:keeper.path,
      keeperRevision:keeper.sourceRevision,
      removeId:other.fileId,
      removePath:other.path,
      removeRevision:other.sourceRevision,
      removeRootName:other.rootName,
      bytes:Number(other.bytes)||0,
    }));
    const res=stageSimilarRetirements(staged,additions);
    if(res.error){error=res.error;return}
    stageUndoStack=[...stageUndoStack.slice(-49),staged];
    staged=res.staged;
    clearStagedApproval();
    message=`Staged ${additions.length} ${additions.length===1?'copy':'copies'} to retire (${formatBytes(String(totalStagedBytes(staged)))} total in review tray).`;
    if(advance)advanceFocus(1);
  }
  function unstageItem(removeId:string):void{
    stageUndoStack=[...stageUndoStack.slice(-49),staged];
    staged=removeStagedRetirement(staged,removeId);
    clearStagedApproval();
  }
  function undoLastStage():void{
    const prev=stageUndoStack.at(-1);
    if(!prev)return;
    stageUndoStack=stageUndoStack.slice(0,-1);
    staged=prev;
    clearStagedApproval();
    message='Undid last staged triage choice.';
  }
  function advanceFocus(delta:number):void{
    if(!clusterPage||!clusterPage.clusters.length)return;
    const next=focusIndex+delta;
    if(next>=0&&next<clusterPage.clusters.length){
      focusIndex=next;
      focusCandidateIndex=0;
      blinkShowingOther=false;
    }else if(delta>0&&clusterPage.more){
      void loadClusters(clusterOffset+clusterLimit,false);
    }else if(delta<0&&clusterOffset>0){
      void loadClusters(Math.max(0,clusterOffset-clusterLimit),false);
    }
  }
  async function openFullscreen():Promise<void>{
    if(!clusterPage)await loadClusters(0,false);
    if(!clusterPage?.clusters.length)return;
    triageMode='focus';
    fsOpen=true;
    if(fsDialog&&!fsDialog.open&&typeof fsDialog.showModal==='function'){
      fsDialog.showModal();
    }
  }
  function closeFullscreen():void{
    fsOpen=false;
    if(fsDialog?.open)fsDialog.close();
  }
  async function retireClusterNow(cluster:SimilarityClusterDTO,keeper:SimilarityClusterMemberDTO,targets:SimilarityClusterMemberDTO[]):Promise<void>{
    if(!clusterPage||!targets.length)return;
    busy=true;error='';
    const fetchFreshRevision=async ():Promise<string>=>{
      const fresh=await client.library.similarityClusters({
        offset:clusterOffset,
        limit:1,
        rebuild:false,
        kind:clusterKind,
        managedOnly:clusterManagedOnly,
        minBytes:minClusterBytes(),
        pathPrefix:clusterPathPrefix.trim(),
      });
      if(clusterPage)clusterPage={...clusterPage,revision:fresh.revision};
      return fresh.revision;
    };
    const submit=(expectedRevision:string)=>client.library.batchCleanupSimilar({
      requestId:crypto.randomUUID(),
      expectedRevision,
      confirmed:true,
      versionRemovalConfirmed:true,
      byteCompare:false,
      consolidateNonConflicting:stageConsolidate,
      smartMerge:true,
      items:targets.map(item=>({
        keeper:keeper.fileId,
        remove:item.fileId,
        keeperRevision:keeper.sourceRevision,
        removeRevision:item.sourceRevision,
      })),
    });
    try{
      // Refresh catalog revision before submitting (and retry once if a prior
      // background retirement job bumped catalog_clock.revision mid-request);
      // per-file keeperRevision/removeRevision still guard against file changes.
      const rev1=await fetchFreshRevision();
      let op;
      try{
        op=await submit(rev1);
      }catch(cause){
        if(cause instanceof APIError&&cause.status===409){
          const rev2=await fetchFreshRevision();
          if(rev2!==rev1){
            op=await submit(rev2);
          }else{
            throw cause;
          }
        }else{
          throw cause;
        }
      }
      for(const t of targets)staged=removeStagedRetirement(staged,t.fileId);
      message=`Queued retirement of ${targets.length} ${targets.length===1?'duplicate':'duplicates'} to recovery (${op.id}). Undoable in File recovery.`;
      onchanged();
      const remaining=clusterPage.clusters.filter(c=>c.clusterId!==cluster.clusterId);
      if(remaining.length>0){
        clusterPage={...clusterPage,clusters:remaining,total:Math.max(0,clusterPage.total-1)};
        focusIndex=Math.min(focusIndex,remaining.length-1);
        focusCandidateIndex=0;
        blinkShowingOther=false;
      }else{
        await loadClusters(clusterOffset,true);
        if(!clusterPage?.clusters.length)closeFullscreen();
      }
    }catch(cause){fail(cause)}finally{busy=false}
  }
  async function rejectWholeCluster(keeper:SimilarityClusterMemberDTO,others:SimilarityClusterMemberDTO[]):Promise<void>{
    const eligible=others.filter(o=>Boolean(keeper.candidateRevision&&o.candidateRevision));
    if(!eligible.length)return;
    busy=true;error='';
    try{
      for(const other of eligible){
        await client.library.reviewSimilarity({fileA:keeper.fileId,fileB:other.fileId,revisionA:keeper.candidateRevision,revisionB:other.candidateRevision,decision:'rejected',expectedRevision:'0'});
        staged=removeStagedRetirement(staged,other.fileId);
      }
      message='Marked as not a duplicate — keeping all copies.';
      await loadClusters(clusterOffset,true);
      if(clusterPage&&clusterPage.clusters.length>0){
        focusIndex=Math.min(focusIndex,clusterPage.clusters.length-1);
      }else{
        closeFullscreen();
      }
    }catch(cause){fail(cause)}finally{busy=false}
  }
  async function runStagedBatch():Promise<void>{
    if(!clusterPage||!staged.length||!stageApproved||!stageVersionApproved)return;
    busy=true;error='';
    const reqId=stagedRequestId||crypto.randomUUID();
    stagedRequestId=reqId;
    try{
      const op=await client.library.batchCleanupSimilar({
        requestId:reqId,
        expectedRevision:clusterPage.revision,
        confirmed:true,
        versionRemovalConfirmed:true,
        byteCompare:false,
        consolidateNonConflicting:stageConsolidate,
        smartMerge:true,
        items:staged.map(item=>({
          keeper:item.keeperId,
          remove:item.removeId,
          keeperRevision:item.keeperRevision,
          removeRevision:item.removeRevision,
        })),
      });
      const count=staged.length;
      staged=[];stageUndoStack=[];clearStagedApproval();
      message=`Queued batch retirement of ${count} reviewed near-duplicate ${count===1?'copy':'copies'} (${op.id}). Originals moved to root-local recovery; open File recovery for undo or guarded purge.`;
      onchanged();
      await loadClusters(0,true);
    }catch(cause){fail(cause)}finally{busy=false}
  }
  async function retireLowerRes(keeper:SimilarityClusterMemberDTO,remove:SimilarityClusterMemberDTO):Promise<void>{
    if(!clusterPage||!clusterConfirm[remove.fileId])return;
    busy=true;error='';
    try{
      const op=await client.library.cleanupSimilar({
        requestId:crypto.randomUUID(),
        keeper:keeper.fileId,
        remove:remove.fileId,
        keeperRevision:keeper.sourceRevision,
        removeRevision:remove.sourceRevision,
        expectedRevision:clusterPage.revision,
        confirmed:true,
        versionRemovalConfirmed:true
      });
      message=`Lower-resolution copy retirement queued (${op.id}). Original retained in root-local recovery; open File recovery for undo or guarded purge.`;
      clusterConfirm={...clusterConfirm,[remove.fileId]:false};
      onchanged();
      await loadClusters(clusterOffset,false);
    }catch(cause){fail(cause)}finally{busy=false}
  }
  async function rejectClusterPair(keeper:SimilarityClusterMemberDTO,other:SimilarityClusterMemberDTO,advance=false):Promise<void>{
    if(!keeper.candidateRevision||!other.candidateRevision)return;
    busy=true;error='';
    try{
      await client.library.reviewSimilarity({fileA:keeper.fileId,fileB:other.fileId,revisionA:keeper.candidateRevision,revisionB:other.candidateRevision,decision:'rejected',expectedRevision:'0'});
      staged=removeStagedRetirement(staged,other.fileId);
      message='Marked as not a duplicate. Refreshing near-duplicate clusters.';
      await loadClusters(clusterOffset,true);
      if(advance&&clusterPage&&clusterPage.clusters.length>0){
        focusIndex=Math.min(focusIndex,clusterPage.clusters.length-1);
      }
    }catch(cause){fail(cause)}finally{busy=false}
  }
  function onFocusKeydown(event:KeyboardEvent):void{
    if(event.key==='Escape'&&fsOpen){
      event.preventDefault();
      event.stopPropagation();
      closeFullscreen();
      return;
    }
    if(triageMode!=='focus'||!focusedCluster||!focusedKeeper||busy)return;
    const target=event.target as HTMLElement|null;
    if(target&&(target.tagName==='INPUT'||target.tagName==='TEXTAREA'||target.tagName==='SELECT'||target.isContentEditable))return;
    if(event.metaKey||event.ctrlKey||event.altKey)return;
    const key=event.key.toLowerCase();
    if(key==='arrowright'||key==='s'){event.preventDefault();advanceFocus(1)}
    else if(key==='arrowleft'){event.preventDefault();advanceFocus(-1)}
    else if(key===' '){event.preventDefault();if(!blinkMode){blinkMode=true;blinkShowingOther=true}else{blinkShowingOther=!blinkShowingOther}}
    else if(key==='k'&&client.isOwner){
      event.preventDefault();
      const targets=actionableClusterOthers(focusedCluster,focusedKeeper.fileId);
      if(targets.length)stageClusterOthers(focusedCluster,focusedKeeper,targets,true);
      else message='No managed copies to retire in this cluster (unmanaged copies are read-only).';
    }else if(key==='n'&&client.canEdit&&focusedOthers.length){
      event.preventDefault();
      void rejectWholeCluster(focusedKeeper,focusedOthers);
    }else if(key==='z'&&stageUndoStack.length>0){
      event.preventDefault();
      undoLastStage();
    }
  }
  function progress(p:SimilarityAnalysisDTO):void{
    recipe=p.recipe;cursor=p.nextCursor;more=p.more;attempted+=p.attempted;stored+=p.stored;failures=[...failures,...p.failures].slice(-128);
  }
  async function analyze(restart=false):Promise<void>{
    if(restart){cursor='';more=true;attempted=0;stored=0;failures=[];page=null}
    busy=true;error='';message='';
    try{progress(await client.library.analyzeSimilarity({after:cursor,limit:8}));message=more?'Page analyzed. Continue when ready; no analysis runs automatically.':'Reached the end of currently eligible files. Restart to retry failures or detect earlier source changes.'}
    catch(cause){
      if(cause instanceof APIError&&cause.progress!==undefined){
        try{progress(parseSimilarityAnalysisDTO(cause.progress))}catch(invalid){fail(invalid);busy=false;return}
      }
      fail(cause);
    }finally{busy=false}
  }
  async function candidates(next=false):Promise<void>{
    const file=next?page?.fileId:selected[0]?.fileId;
    if(!file)return;busy=true;error='';
    const path=next?anchorPath:(selected[0]?.path??file);
    try{page=await client.library.similarityCandidates({fileId:file,after:next?(page?.nextCursor??''):'',limit:6});anchorPath=path;previewErrors=[];readyPreviews=[];message='';previewAttempt++}
    catch(cause){fail(cause)}finally{busy=false}
  }
  async function review(c:SimilarityCandidateDTO,decision:'accepted'|'rejected'):Promise<void>{
    if(!page)return;busy=true;error='';
    try{
      const state=await client.library.reviewSimilarity({fileA:page.fileId,fileB:c.fileId,revisionA:c.sourceRevision,revisionB:c.candidateRevision,decision,expectedRevision:c.reviewRevision});
      page={...page,candidates:page.candidates.map(item=>item.fileId===c.fileId?{...item,reviewState:state.state,decision:state.decision,reviewRevision:state.revision}:item)};
      message='Review saved. Relationships are pairwise, not transitive, and never permit removal or automatically group versions.';
    }catch(cause){fail(cause)}finally{busy=false}
  }
  function media(file:string,revision:string):string{return `/api/v1/media/files/${encodeURIComponent(file)}/preview?revision=${encodeURIComponent(revision)}`}
  function previewResult(file:string,attempt:number,ok:boolean):void{
    if(attempt!==previewAttempt)return;
    if(ok)readyPreviews=[...new Set([...readyPreviews,file])];else previewErrors=[...new Set([...previewErrors,file])];
  }
  async function retryPreviews():Promise<void>{
    previewErrors=[];readyPreviews=[];previewAttempt++;await tick();
    if(document.activeElement===document.body)panel.querySelector<HTMLElement>('h3')?.focus();
  }
</script>
<section aria-label="Perceptual similarity review" bind:this={panel} class="sim-root">
  <h3 tabindex="-1" class="sr-only">Similar photo comparison</h3>
  <details data-similarity-clusters open class="sim-clusters-section">
    <summary class="sr-only">Near-duplicate &amp; lower-res review queue (ranked by space savings)</summary>
    <div class="sim-toolbar">
      <div class="sim-toolbar-left">
        <button class="primary" disabled={busy} onclick={()=>void loadClusters(0,false)}>Load near-duplicate queue</button>
        {#if client.canEdit}
          <button class="quiet" disabled={busy||jobState?.running} onclick={()=>void controlJob('start')}>Run background similarity scan</button>
          {#if jobState?.running}<button class="quiet" disabled={busy} onclick={()=>void controlJob('cancel')}>Cancel scan</button>{/if}
        {/if}
        <button class="quiet" data-similarity-open-fullscreen disabled={busy} onclick={()=>void openFullscreen()}>Fullscreen</button>
        {#if clusterPage}
          <span class="sim-summary-pill" data-similarity-summary><strong>{clusterPage.summary.totalClusters.toLocaleString()}</strong> clusters · <strong>{formatBytes(clusterPage.summary.actionableManagedBytes)}</strong> reclaimable{#if staged.length>0} · {staged.length} staged{/if}</span>
        {/if}
      </div>
      <div class="sim-toolbar-right">
        <div class="settings-presets" role="group" aria-label="Cluster bucket" style="margin:0">
          <button type="button" class="quiet" aria-pressed={clusterKind===''} onclick={()=>{clusterKind='';void loadClusters(0,false)}}>All{#if clusterPage} ({clusterPage.summary.totalClusters.toLocaleString()}){/if}</button>
          <button type="button" class="quiet" aria-pressed={clusterKind==='resized_recompressed'} onclick={()=>{clusterKind='resized_recompressed';void loadClusters(0,false)}}>Resized / re-encoded{#if clusterPage} ({clusterPage.summary.resizedClusters.toLocaleString()}){/if}</button>
          <button type="button" class="quiet" aria-pressed={clusterKind==='near_identical'} onclick={()=>{clusterKind='near_identical';void loadClusters(0,false)}}>Near-identical{#if clusterPage} ({clusterPage.summary.nearIdenticalClusters.toLocaleString()}){/if}</button>
        </div>
        <div class="settings-presets" role="group" aria-label="Review layout" style="margin:0">
          <button type="button" class="quiet" data-triage-mode="focus" aria-pressed={triageMode==='focus'} onclick={()=>{triageMode='focus'}}>Focus</button>
          <button type="button" class="quiet" data-triage-mode="list" aria-pressed={triageMode==='list'} onclick={()=>{triageMode='list'}}>List</button>
        </div>
      </div>
    </div>
    {#if jobState}
      <div class="sim-job-bar" data-similarity-job-status role="status">
        <p style="margin:0">Scan: <strong>{jobState.state}</strong> · {jobState.attempted.toLocaleString()}{#if jobState.total>0} / {jobState.total.toLocaleString()} ({Math.min(100,Math.round((jobState.attempted/jobState.total)*100))}%){/if} analyzed · {jobState.stored.toLocaleString()} stored · {jobState.clusters.toLocaleString()} clusters{#if jobState.failures} · {jobState.failures.toLocaleString()} skipped{#if jobState.lastFailure} ({jobState.lastFailure}){/if}{/if}{#if jobState.error} · {jobState.error}{/if}</p>
        {#if jobState.running}
          {#if jobState.total>0}
            <progress class="job-progress-bar" value={jobState.attempted} max={jobState.total} aria-label="Background similarity scan progress"></progress>
          {:else}
            <progress class="job-progress-bar" aria-label="Background similarity scan running"></progress>
          {/if}
        {/if}
      </div>
    {/if}
    <details class="sim-filter-disclosure">
      <summary>More filters &amp; rebuild</summary>
      <fieldset class="sim-filters" disabled={busy}>
        <legend class="sr-only">Filter near-duplicate clusters</legend>
        <label class="sim-check"><input type="checkbox" bind:checked={clusterManagedOnly} onchange={()=>void loadClusters(0,false)}/> Managed actionable only</label>
        <label>Folder prefix <input type="text" bind:value={clusterPathPrefix} placeholder="e.g. 2024/2024-06" onkeydown={e=>{if(e.key==='Enter'){e.preventDefault();void loadClusters(0,false)}}}/></label>
        <div class="settings-presets" role="group" aria-label="Minimum savings" style="margin:0">
          {#each [{label:'Any size',val:''},{label:'≥1 MiB',val:1},{label:'≥5 MiB',val:5}] as preset}
            <button type="button" class="quiet" aria-pressed={String(clusterMinMB??'')===String(preset.val)} onclick={()=>{clusterMinMB=preset.val;void loadClusters(0,false)}}>{preset.label}</button>
          {/each}
        </div>
        {#if client.canEdit}<button class="quiet" disabled={busy} onclick={()=>void loadClusters(0,true)}>Rebuild &amp; load clusters</button>{/if}
      </fieldset>
    </details>
    {#if client.isOwner && staged.length > 0}
      <section class="sim-staged-tray" data-similarity-staged-tray aria-label="Staged near-duplicate retirements">
        <div class="sim-staged-head">
          <div>
            <strong>Staged visual duplicate batch — {staged.length.toLocaleString()} {staged.length===1?'copy':'copies'} ({formatBytes(String(stagedTotalBytes))})</strong>
            <p class="settings-hint" style="margin:.15rem 0 0">Nothing has been moved yet. Approve below to queue one reversible recovery batch.</p>
          </div>
          <div class="settings-presets" style="margin:0">
            {#if stageUndoStack.length>0}<button type="button" class="quiet" disabled={busy} onclick={undoLastStage}>Undo last (Z)</button>{/if}
            <button type="button" class="quiet" disabled={busy} onclick={()=>{stageUndoStack=[...stageUndoStack.slice(-49),staged];staged=[];clearStagedApproval()}}>Clear tray</button>
          </div>
        </div>
        <details class="settings-disclosure" style="margin:.45rem 0">
          <summary>Inspect {staged.length} staged {staged.length===1?'file':'files'}</summary>
          <ul class="settings-list">
            {#each staged as item(item.removeId)}
              <li class="settings-row">
                <div class="settings-row-main">
                  <span class="settings-badge warn">Retire</span> <strong>{item.removePath}</strong> ({formatBytes(String(item.bytes))}) · <span class="settings-badge ok">Keep</span> {item.keeperPath}
                </div>
                <button type="button" class="quiet" disabled={busy} onclick={()=>unstageItem(item.removeId)}>Remove</button>
              </li>
            {/each}
          </ul>
        </details>
        <label class="sim-check"><input type="checkbox" bind:checked={stageConsolidate} disabled={busy} onchange={clearStagedApproval}/> Consolidate non-conflicting metadata, tags, and album memberships onto each keeper before retiring</label>
        <label class="sim-check"><input type="checkbox" bind:checked={stageApproved} disabled={busy}/> I visually compared these {staged.length} near-duplicate pairs and approve moving the staged managed copies to root-local recovery</label>
        <label class="sim-check"><input type="checkbox" bind:checked={stageVersionApproved} disabled={busy}/> Separately approve retirement even for accepted version files</label>
        <div class="settings-actions" style="margin-top:.45rem">
          <button type="button" class="dup-big-btn confirm-delete" disabled={busy||!stageApproved||!stageVersionApproved} onclick={()=>void runStagedBatch()}>Confirm, delete {staged.length} staged {staged.length===1?'duplicate':'duplicates'} (to recovery)</button>
        </div>
      </section>
    {/if}
    {#if clusterPage}
      {#if !clusterPage.clusters.length}<p>No near-duplicate or lower-resolution clusters found for the current filters and analysis recipe.</p>{/if}
      {#if triageMode==='focus' && focusedCluster && focusedKeeper}
        {@const actionable=actionableClusterOthers(focusedCluster,focusedKeeper.fileId)}
        <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
        <!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
        <div class="sim-focus-stage" role="region" aria-label="Near-duplicate focus triage" data-similarity-focus-stage tabindex="0" onkeydown={onFocusKeydown}>
          <div class="sim-focus-bar">
            <strong>Cluster {(clusterOffset+focusIndex+1).toLocaleString()} / {clusterPage.total.toLocaleString()}</strong>
            <span class="settings-badge ok">{formatBytes(focusedCluster.reclaimableBytes)} reclaimable</span>
            {#if focusedReason}
              <div class="dup-match-reason" class:warn={focusedReason.tone==='warn'} data-similarity-match-reason>
                <span class="dup-match-pill">{focusedReason.badge}</span>
                <span class="dup-match-text">{focusedReason.details}</span>
              </div>
            {/if}
            <div class="settings-presets" style="margin:0 0 0 auto">
              <button type="button" class="quiet" aria-pressed={blinkMode} onclick={()=>{blinkMode=!blinkMode;blinkShowingOther=false}}>{blinkMode?'Show all variants':'Blink compare (Space)'}</button>
              <button type="button" class="primary" onclick={()=>void openFullscreen()}>Fullscreen compare</button>
              <button type="button" class="quiet" disabled={busy||(focusIndex===0&&clusterOffset===0)} onclick={()=>advanceFocus(-1)}>← Prev</button>
              <button type="button" class="quiet" disabled={busy||(focusIndex>=clusterPage.clusters.length-1&&!clusterPage.more)} onclick={()=>advanceFocus(1)}>Next (S) →</button>
            </div>
          </div>
          {#if blinkMode && focusedOther}
            {@const shown=blinkShowingOther?focusedOther:focusedKeeper}
            {@const shownDelta=captureDeltaLabel(focusedKeeper.captureDate,focusedOther.captureDate)}
            <div class="sim-blink-box" data-similarity-blink>
              <div class="sim-blink-head">
                <span class="settings-badge" class:ok={!blinkShowingOther} class:warn={blinkShowingOther}>{blinkShowingOther?'Extra copy':'Keeping'}</span>
                <strong>{shown.path}</strong> · {formatMegapixels(shown.width,shown.height)} ({shown.width}×{shown.height}) · {formatBytes(shown.bytes)}
                <span class="settings-badge" class:warn={shownDelta.likelyBurst}>{shownDelta.label}</span>
                {#if focusedOthers.length>1}
                  <div class="settings-presets" style="margin:0">
                    {#each focusedOthers as cand, ci(cand.fileId)}
                      <button type="button" class="quiet" aria-pressed={ci===focusCandidateIndex} onclick={()=>{focusCandidateIndex=ci;blinkShowingOther=true}}>Copy {ci+1}</button>
                    {/each}
                  </div>
                {/if}
                <button type="button" class="primary" style="margin-left:auto" onclick={()=>{blinkShowingOther=!blinkShowingOther}}>Flip image (Space)</button>
              </div>
              <img class="sim-blink-img" src={media(shown.fileId,shown.sourceRevision)} alt={shown.path}/>
            </div>
          {:else}
            <div class="sim-all-variants">
              {#each focusedCluster.members as member(member.fileId)}
                {@const isKeeper=member.fileId===focusedKeeper.fileId}
                {@const isStaged=stagedRemoveSet.has(member.fileId)}
                {@const delta=isKeeper?null:captureDeltaLabel(focusedKeeper.captureDate,member.captureDate)}
                {@const resDelta=isKeeper?'':resolutionDeltaLabel(focusedKeeper,member)}
                {@const badges=metadataBadges(member)}
                {@const title=extractMeaningfulPhotoName(member.description,member.path)}
                {@const dateInfo=focusedDates?.byFileId[member.fileId]}
                <figure class="sim-member-card" class:keeper={isKeeper} class:candidate={!isKeeper&&member.rootKind==='managed'}>
                  <div class="sim-card-top">
                    {#if isKeeper}
                      <span class="dup-tag-keep">✓ KEEP</span>
                    {:else if isStaged}
                      <span class="dup-tag-delete">✕ STAGED</span>
                      <button type="button" class="dup-pill-keep" disabled={busy} onclick={()=>swapKeeper(focusedCluster.clusterId,member.fileId)}>Keep this instead</button>
                    {:else if member.rootKind==='managed'}
                      <span class="dup-tag-delete">✕ DELETE</span>
                      <button type="button" class="dup-pill-keep" disabled={busy} onclick={()=>swapKeeper(focusedCluster.clusterId,member.fileId)}>Keep this instead</button>
                    {:else}
                      <span class="settings-badge">Read-only ({member.rootKind})</span>
                      <button type="button" class="dup-pill-keep" disabled={busy} onclick={()=>swapKeeper(focusedCluster.clusterId,member.fileId)}>Keep this instead</button>
                    {/if}
                  </div>
                  {#if isKeeper && focusedMergeDetails.incomingName}
                    <div class="dup-name-banner" style="margin-top:.35rem" data-sim-keeper-incoming-name>
                      ✓ Name preserved: “{focusedMergeDetails.incomingName}” (merged from deleted copy)
                    </div>
                  {:else if !isKeeper && member.rootKind==='managed' && focusedMergeDetails.incomingName && member.fileId===focusedMergeDetails.incomingNameFromFileId}
                    <div class="dup-name-banner transfer" style="margin-top:.35rem" data-sim-delete-transfer-name>
                      ↪ Name “{focusedMergeDetails.incomingName}” will be copied to keeper before deleting
                    </div>
                  {:else if isKeeper && focusedMergeDetails.keeperRetainedName && actionable.some(e=>photoNameTier(e.description,e.path).tier<photoNameTier(member.description,member.path).tier)}
                    <div class="dup-name-banner" style="margin-top:.35rem">
                      ✓ Survivor keeps name: “{focusedMergeDetails.keeperRetainedName}”
                    </div>
                  {/if}
                  {#if focusedDates?.datesDiffer && dateInfo}
                    <div class="dup-date-banner" class:earlier={dateInfo.tag==='earlier'} class:implausible={dateInfo.tag==='implausible'} style="margin-top:.35rem">
                      Date: {dateInfo.label}
                    </div>
                  {/if}
                  <img class="sim-variant-img" src={media(member.fileId,member.sourceRevision)} alt={`${isKeeper?'Keeper':'Variant'}: ${member.path}`}/>
                  <figcaption>
                    {#if title}<span class="dup-card-title">{title}</span>{/if}
                    <strong class="sim-path">{member.path}</strong>
                    <div class="sim-meta-row">
                      <span>{member.rootName} · {member.format.toUpperCase()} · {formatMegapixels(member.width,member.height)} ({member.width}×{member.height}) · {formatBytes(member.bytes)}</span>
                      {#if !isKeeper && member.matchPercent>0}<span class="settings-badge ok">{member.matchPercent}% match</span>{/if}
                      {#if resDelta}<span class="settings-badge">{resDelta}</span>{/if}
                      {#if delta}<span class="settings-badge" class:warn={delta.likelyBurst}>{delta.label}</span>{/if}
                    </div>
                    {#if badges.length}<div class="sim-badge-row">{#each badges as b}<span class="settings-badge">{b}</span>{/each}</div>{/if}
                  </figcaption>
                </figure>
              {/each}
            </div>
          {/if}
          <div class="sim-action-bar">
            {#if client.isOwner && actionable.length>0}
              <button type="button" class="dup-big-btn confirm-delete" data-similarity-yes-delete disabled={busy} onclick={()=>void retireClusterNow(focusedCluster,focusedKeeper,actionable)}>
                YES — Delete {actionable.length===1?'duplicate':`${actionable.length} duplicates`}
              </button>
            {:else if focusedOthers.some(o=>o.rootKind!=='managed')}
              <span class="settings-hint">Unmanaged copy (read-only; cannot be retired).</span>
            {/if}
            {#if client.canEdit && focusedOthers.length}
              <button type="button" class="dup-big-btn keep-btn" data-similarity-no-keep disabled={busy} onclick={()=>void rejectWholeCluster(focusedKeeper,focusedOthers)}>
                NO — Keep all (N)
              </button>
            {/if}
            <button type="button" class="dup-big-btn skip-btn" disabled={busy||(focusIndex>=clusterPage.clusters.length-1&&!clusterPage.more)} onclick={()=>advanceFocus(1)}>
              Skip (S) →
            </button>
            {#if client.isOwner && actionable.length>0}
              <button type="button" class="quiet" disabled={busy} onclick={()=>stageClusterOthers(focusedCluster,focusedKeeper,actionable,true)}>
                Stage for batch (K)
              </button>
            {/if}
            {#if focusedMergePreview}
              <span class="dup-merge-pill" data-similarity-merge-preview>✓ Survives on keeper (merged before deleting): <strong>{focusedMergePreview}</strong></span>
            {:else}
              <span class="settings-hint" style="margin-left:auto">Moves to File recovery (undoable) · <code>Space</code> blink</span>
            {/if}
          </div>
        </div>
      {:else}
        {#each clusterPage.clusters as cluster(cluster.clusterId)}
          {@const keeper=defaultClusterKeeper(cluster,keeperOverrides[cluster.clusterId])}
          {#if keeper}
            {@const keeperBadges=metadataBadges(keeper)}
            <article class="cluster-card">
              <h4>{cluster.kind.replaceAll('_',' ')} · {cluster.memberCount} files · {formatBytes(cluster.reclaimableBytes)} potential savings</h4>
              <div class="similarity-comparison">
                <figure>
                  <figcaption>
                    <span class="settings-badge ok">Keeper</span> <strong>{keeper.path}</strong> ({keeper.rootName})<br/>
                    {keeper.format.toUpperCase()} · {formatMegapixels(keeper.width,keeper.height)} ({keeper.width}×{keeper.height}) · {formatBytes(keeper.bytes)}
                    {#if keeperBadges.length}<div class="sim-badge-row">{#each keeperBadges as b}<span class="settings-badge">{b}</span>{/each}</div>{/if}
                  </figcaption>
                  <img loading="lazy" src={media(keeper.fileId,keeper.sourceRevision)} alt={`Keeper: ${keeper.path}`}/>
                </figure>
                <div>
                  {#each cluster.members.filter(m=>m.fileId!==keeper.fileId) as other(other.fileId)}
                    {@const delta=captureDeltaLabel(keeper.captureDate,other.captureDate)}
                    {@const resDelta=resolutionDeltaLabel(keeper,other)}
                    {@const otherBadges=metadataBadges(other)}
                    {@const isStaged=stagedRemoveSet.has(other.fileId)}
                    <article>
                      <p>
                        <strong>{other.path}</strong> ({other.rootName} · {other.rootKind})<br/>
                        {other.format.toUpperCase()} · {formatMegapixels(other.width,other.height)} ({other.width}×{other.height}) · {formatBytes(other.bytes)}
                        {#if resDelta} · <span class="settings-badge">{resDelta}</span>{/if}
                        · <span class="settings-badge" class:warn={delta.likelyBurst}>{delta.label}</span>
                      </p>
                      {#if otherBadges.length}<div class="sim-badge-row" style="margin-bottom:.35rem">{#each otherBadges as b}<span class="settings-badge">{b}</span>{/each}</div>{/if}
                      <img loading="lazy" src={media(other.fileId,other.sourceRevision)} alt={`Near-duplicate: ${other.path}`}/>
                      <div class="settings-actions" style="margin-top:.45rem">
                        <button type="button" class="quiet" disabled={busy} onclick={()=>swapKeeper(cluster.clusterId,other.fileId)}>Make keeper</button>
                        {#if client.canEdit}<button type="button" class="quiet" disabled={busy} onclick={()=>void rejectClusterPair(keeper,other)}>Not a duplicate (reject)</button>{/if}
                        {#if client.isOwner && other.rootKind==='managed'}
                          {#if isStaged}
                            <button type="button" class="quiet" disabled={busy} onclick={()=>unstageItem(other.fileId)}>Unstage</button>
                          {:else}
                            <button type="button" class="primary" disabled={busy} onclick={()=>stageClusterOthers(cluster,keeper,[other],false)}>Stage to retire</button>
                          {/if}
                        {/if}
                      </div>
                      {#if client.isOwner && other.rootKind==='managed'}
                        <details class="settings-disclosure" style="margin-top:.35rem"><summary>Single-file immediate retirement</summary>
                          <label><input type="checkbox" checked={!!clusterConfirm[other.fileId]} onchange={e=>{clusterConfirm={...clusterConfirm,[other.fileId]:e.currentTarget.checked}}} disabled={busy}/> Approve retiring this lower-resolution copy to recovery (keep {keeper.path})</label>
                          <button disabled={busy||!clusterConfirm[other.fileId]} onclick={()=>void retireLowerRes(keeper,other)}>Retire lower-res copy to recovery</button>
                        </details>
                      {:else if other.rootKind!=='managed'}
                        <p><small>Unmanaged copy (read-only; cannot be retired).</small></p>
                      {/if}
                    </article>
                  {/each}
                </div>
              </div>
            </article>
          {/if}
        {/each}
      {/if}
      <div class="settings-actions" style="margin-top:.5rem">
        {#if clusterOffset>0}<button class="quiet" disabled={busy} onclick={()=>void loadClusters(Math.max(0,clusterOffset-clusterLimit),false)}>Previous clusters</button>{/if}
        {#if clusterPage.more}<button class="quiet" disabled={busy} onclick={()=>void loadClusters(clusterOffset+clusterLimit,false)}>Next clusters</button>{/if}
      </div>
    {/if}
  </details>
  <details data-similarity-analysis open={!page&&!clusterPage} class="sim-analysis-disclosure"><summary>Analyze files &amp; choose a comparison source</summary>
  <p>Analysis is local, explicit and bounded. Scores are suggestions, not identity, capture proof or permission to remove anything. Bursts can resemble recompressed pictures; compare originals and metadata.</p>
  {#if client.canEdit}<button disabled={busy} onclick={()=>void analyze(true)}>Start / recheck similarity analysis</button>
  <button disabled={busy||!more} onclick={()=>void analyze()}>Analyze next bounded page</button>
  <button disabled={busy} onclick={()=>void controlJob('status')}>Refresh scan status</button>
  {/if}
  <p>{attempted} attempted · {stored} descriptors stored. One page at a time; stop by not requesting another page.</p>
  <details><summary>Analysis method &amp; recipe</summary><p>Versioned orientation-normalized pixels, a perceptual hash and RGB/aspect evidence. {recipe}</p></details>
  {#if failures.length}<p role="alert">Analysis failures (latest 128; restart to retry):</p><ul data-analysis-failures>{#each failures as f,i(i)}<li>File {f.fileId}: {f.error}</li>{/each}</ul>{/if}
  <p>Select a picture in the library grid to inspect indexed candidates. Candidate pages use stable file-ID cursors, not global score order; empty pages can still have more.</p>
  {#if selected[0]}<p data-similarity-anchor-choice>Selected anchor: {selected[0].path} · file {selected[0].fileId}</p>{/if}
  <button disabled={busy||!selected[0]?.fileId} onclick={()=>void candidates()}>Inspect selected picture's candidates</button>
  </details>
  <dialog class="dup-fullscreen-dialog" data-similarity-fullscreen-dialog aria-label="Fullscreen near-duplicate comparison" bind:this={fsDialog} oncancel={e=>{e.preventDefault();closeFullscreen()}} onkeydown={onFocusKeydown}>
    {#if fsOpen && clusterPage && focusedCluster && focusedKeeper}
      {@const actionable=actionableClusterOthers(focusedCluster,focusedKeeper.fileId)}
      <header class="dup-fs-header">
        <div class="dup-fs-title">
          <h3>Cluster {(clusterOffset+focusIndex+1).toLocaleString()} of {clusterPage.total.toLocaleString()}</h3>
          <span class="settings-badge ok">{formatBytes(focusedCluster.reclaimableBytes)} reclaimable</span>
          {#if focusedReason}
            <div class="dup-match-reason" class:warn={focusedReason.tone==='warn'}>
              <span class="dup-match-pill">{focusedReason.badge}</span>
              <span class="dup-match-text">{focusedReason.details}</span>
            </div>
          {/if}
          {#if staged.length>0}<span class="settings-badge warn">{staged.length} staged</span>{/if}
        </div>
        <div class="dup-fs-actions">
          <button type="button" class="quiet" aria-pressed={blinkMode} onclick={()=>{blinkMode=!blinkMode;blinkShowingOther=false}}>{blinkMode?'Show all variants':'Blink compare (Space)'}</button>
          <button type="button" class="quiet" disabled={busy||(focusIndex===0&&clusterOffset===0)} onclick={()=>advanceFocus(-1)}>← Prev</button>
          <button type="button" class="quiet" disabled={busy||(focusIndex>=clusterPage.clusters.length-1&&!clusterPage.more)} onclick={()=>advanceFocus(1)}>Next →</button>
          <button type="button" class="quiet" onclick={closeFullscreen}>Close (Esc)</button>
        </div>
      </header>
      <div class="dup-fs-body">
        {#if blinkMode && focusedOther}
          {@const shown=blinkShowingOther?focusedOther:focusedKeeper}
          {@const shownDelta=captureDeltaLabel(focusedKeeper.captureDate,focusedOther.captureDate)}
          <div class="sim-blink-box" data-similarity-blink>
            <div class="sim-blink-head">
              <span class="settings-badge" class:ok={!blinkShowingOther} class:warn={blinkShowingOther}>{blinkShowingOther?'Extra copy':'Keeping'}</span>
              <strong>{shown.path}</strong> · {formatMegapixels(shown.width,shown.height)} ({shown.width}×{shown.height}) · {formatBytes(shown.bytes)}
              <span class="settings-badge" class:warn={shownDelta.likelyBurst}>{shownDelta.label}</span>
              <button type="button" class="primary" style="margin-left:auto" onclick={()=>{blinkShowingOther=!blinkShowingOther}}>Flip image (Space)</button>
            </div>
            <img class="sim-fs-blink-img" src={media(shown.fileId,shown.sourceRevision)} alt={shown.path}/>
          </div>
        {:else}
          <div class="dup-fs-variants">
            {#each focusedCluster.members as member(member.fileId)}
              {@const isKeeper=member.fileId===focusedKeeper.fileId}
              {@const isStaged=stagedRemoveSet.has(member.fileId)}
              {@const delta=isKeeper?null:captureDeltaLabel(focusedKeeper.captureDate,member.captureDate)}
              {@const resDelta=isKeeper?'':resolutionDeltaLabel(focusedKeeper,member)}
              {@const badges=metadataBadges(member)}
              {@const fsDateInfo=focusedDates?.byFileId[member.fileId]}
              <article class="dup-fs-card" class:is-keeper={isKeeper} class:is-delete={!isKeeper&&member.rootKind==='managed'}>
                <div class="dup-fs-card-head">
                  {#if isKeeper}
                    <span class="dup-tag-keep">✓ KEEP</span>
                  {:else if isStaged}
                    <span class="dup-tag-delete">✕ STAGED</span>
                    <button type="button" class="dup-pill-keep" disabled={busy} onclick={()=>swapKeeper(focusedCluster.clusterId,member.fileId)}>Keep this instead</button>
                  {:else if member.rootKind==='managed'}
                    <span class="dup-tag-delete">✕ DELETE</span>
                    <button type="button" class="dup-pill-keep" disabled={busy} onclick={()=>swapKeeper(focusedCluster.clusterId,member.fileId)}>Keep this instead</button>
                  {:else}
                    <span class="settings-badge">Read-only ({member.rootKind})</span>
                    <button type="button" class="dup-pill-keep" disabled={busy} onclick={()=>swapKeeper(focusedCluster.clusterId,member.fileId)}>Keep this instead</button>
                  {/if}
                </div>
                {#if isKeeper && focusedMergeDetails.incomingName}
                  <div class="dup-name-banner">✓ Name preserved: “{focusedMergeDetails.incomingName}” (merged from deleted copy)</div>
                {:else if !isKeeper && member.rootKind==='managed' && focusedMergeDetails.incomingName && member.fileId===focusedMergeDetails.incomingNameFromFileId}
                  <div class="dup-name-banner transfer">↪ Name “{focusedMergeDetails.incomingName}” will be copied to keeper before deleting</div>
                {:else if isKeeper && focusedMergeDetails.keeperRetainedName && actionable.some(e=>photoNameTier(e.description,e.path).tier<photoNameTier(member.description,member.path).tier)}
                  <div class="dup-name-banner">✓ Survivor keeps name: “{focusedMergeDetails.keeperRetainedName}”</div>
                {/if}
                {#if focusedDates?.datesDiffer && fsDateInfo}
                  <div class="dup-date-banner" class:earlier={fsDateInfo.tag==='earlier'} class:implausible={fsDateInfo.tag==='implausible'}>
                    Date: {fsDateInfo.label}
                  </div>
                {/if}
                <div class="dup-fs-img-wrap">
                  <img src={media(member.fileId,member.sourceRevision)} alt={`${isKeeper?'Keeper':'Variant'}: ${member.path}`}/>
                </div>
                <div class="dup-fs-meta">
                  <div class="dup-fs-path">{member.path}</div>
                  <div class="dup-fs-sub">
                    <span>{member.rootName} · {member.format.toUpperCase()} · {formatMegapixels(member.width,member.height)} ({member.width}×{member.height}) · {formatBytes(member.bytes)}</span>
                    {#if !isKeeper && member.matchPercent>0}<span class="settings-badge ok">{member.matchPercent}% match</span>{/if}
                    {#if resDelta}<span class="settings-badge">{resDelta}</span>{/if}
                    {#if delta}<span class="settings-badge" class:warn={delta.likelyBurst}>{delta.label}</span>{/if}
                  </div>
                  {#if badges.length}<div class="sim-badge-row">{#each badges as b}<span class="settings-badge">{b}</span>{/each}</div>{/if}
                </div>
              </article>
            {/each}
          </div>
        {/if}
      </div>
      <footer class="dup-fs-footer">
        <div class="dup-fs-actions">
          {#if client.isOwner && actionable.length>0}
            <button type="button" class="dup-big-btn confirm-delete" data-similarity-fs-confirm disabled={busy} onclick={()=>void retireClusterNow(focusedCluster,focusedKeeper,actionable)}>
              YES — Delete {actionable.length===1?'duplicate':`${actionable.length} duplicates`}
            </button>
          {/if}
          {#if client.canEdit && focusedOthers.length}
            <button type="button" class="dup-big-btn keep-btn" disabled={busy} onclick={()=>void rejectWholeCluster(focusedKeeper,focusedOthers)}>
              NO — Keep all (N)
            </button>
          {/if}
          <button type="button" class="dup-big-btn skip-btn" disabled={busy||(focusIndex>=clusterPage.clusters.length-1&&!clusterPage.more)} onclick={()=>advanceFocus(1)}>
            Skip (S) →
          </button>
          {#if client.isOwner && actionable.length>0}
            <button type="button" class="quiet" disabled={busy} onclick={()=>stageClusterOthers(focusedCluster,focusedKeeper,actionable,true)}>
              Stage for batch (K)
            </button>
          {/if}
        </div>
        {#if focusedMergePreview}
          <span class="dup-merge-pill">✓ Survives on keeper (merged before deleting): <strong>{focusedMergePreview}</strong></span>
        {:else}
          <span class="settings-hint">Moves to File recovery (undoable)</span>
        {/if}
      </footer>
    {/if}
  </dialog>
  {#if previewErrors.length}<p role="alert" data-similarity-preview-error>Unavailable or changed previews: {previewErrors.join(', ')}. Recheck source authorization and rescan/reanalyze; do not accept stale evidence. <button disabled={busy} onclick={()=>void retryPreviews()}>Retry comparison previews</button></p>{/if}
  {#if page}
    {@const anchor=page}
    <h4>Comparing against {anchorPath}</h4>
    <p>Acceptance records only this pair. It does not merge versions, discard a burst frame, authorize cleanup, or infer relationships with other candidates. Use explicit version grouping separately.</p>
    <details><summary>Analysis coverage &amp; recipe</summary><p>Anchor file {page.fileId} · {page.examined} indexed IDs examined / {page.reranked} reranked in this page · recipe {page.recipe}</p></details>
    {#key page.fileId+':'+previewAttempt}
    {@const attempt=previewAttempt}
    <div class="similarity-comparison">
    <figure><figcaption>Comparison source · {anchorPath}</figcaption>
    {#if previewErrors.includes(anchor.fileId)}<p>Source preview unavailable.</p>{:else}<img class="anchor-preview" src={media(anchor.fileId,anchor.mediaRevision)} alt="Selected source for visual comparison" onload={()=>previewResult(anchor.fileId,attempt,true)} onerror={()=>previewResult(anchor.fileId,attempt,false)}/>{/if}</figure>
    <div>
    {#each page.candidates as c(c.fileId)}
      <article>
        <h4>{c.path} · {c.kind.replaceAll('_',' ')}</h4>
        <p>{c.format.toUpperCase()} · {c.width}×{c.height} · v{c.versionNumber}</p>
        {#if previewErrors.includes(c.fileId)}<p>Candidate preview unavailable.</p>{:else}<img loading="lazy" src={media(c.fileId,c.mediaRevision)} alt={c.path} onload={()=>previewResult(c.fileId,attempt,true)} onerror={()=>previewResult(c.fileId,attempt,false)}/>{/if}
        <p>Review: {c.reviewState.replaceAll('_',' ')}{c.reviewState==='stale'?` (historical decision: ${c.decision})`:''}.</p>
        <details><summary>Source identity &amp; similarity evidence</summary><p>Photo {c.photoId} / version {c.versionId} / representation {c.representationId} · root {c.rootId} · {c.role}</p><p>Hash distance {c.hashDistance}; normalized RGB distance {c.pixelDistance.toFixed(5)}; relative aspect distance {c.aspectDistance.toFixed(5)}</p><p>Evidence: {c.evidence.join(', ')}.</p></details>
        {#if client.canEdit}<button disabled={busy||!readyPreviews.includes(c.fileId)||!readyPreviews.includes(page.fileId)||previewErrors.includes(c.fileId)||previewErrors.includes(page.fileId)} onclick={()=>void review(c,'accepted')}>Accept relationship suggestion</button>
        <button disabled={busy} onclick={()=>void review(c,'rejected')}>Reject relationship suggestion</button>{/if}
      </article>
    {/each}
    </div></div>
    {/key}
    {#if page.more}<button disabled={busy} onclick={()=>void candidates(true)}>Next indexed candidate page</button>{/if}
    {#if !page.candidates.length}<p>No matches in this bounded page. This is not a whole-library exhaustive similarity result.</p>{/if}
  {/if}
  {#if message}<p role="status">{message}</p>{/if}
  {#if error}<p role="alert" data-similarity-request-error>{error} Progress is retained when the server reports an interrupted page; continue or restart explicitly.</p>{/if}
</section>
<style>
  .sim-root{display:flex;flex-direction:column;gap:.55rem}
  .sim-clusters-section{display:flex;flex-direction:column;gap:.5rem}
  .sim-toolbar{display:flex;flex-wrap:wrap;align-items:center;justify-content:space-between;gap:.5rem}
  .sim-toolbar-left,.sim-toolbar-right{display:flex;flex-wrap:wrap;align-items:center;gap:.4rem}
  .sim-summary-pill{font-size:.85rem;padding:.28rem .65rem;border-radius:999px;background:var(--accent-soft);color:var(--text)}
  .sim-filter-disclosure,.sim-analysis-disclosure{border:1px solid var(--line);border-radius:8px;padding:.3rem .65rem;background:var(--background);font-size:.84rem}
  .sim-filter-disclosure > summary,.sim-analysis-disclosure > summary{cursor:pointer;font-weight:600;color:var(--muted)}
  .similarity-comparison{display:grid;grid-template-columns:minmax(0,1fr) minmax(0,1fr);gap:1rem}
  .sim-all-variants{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,340px),1fr));gap:.85rem;margin-top:.55rem}
  figure{margin:0;align-self:start;overflow-wrap:anywhere}
  img{display:block;width:100%;height:clamp(260px,38vh,460px);object-fit:contain;background:#0f141a;border-radius:8px}
  .sim-variant-img{height:clamp(290px,50vh,620px);margin:.4rem 0}
  article{border:1px solid var(--line);border-radius:12px;padding:.85rem;margin:0 0 .85rem;overflow-wrap:anywhere}
  .sim-job-bar{display:grid;gap:.3rem;padding:.5rem .75rem;border:1px solid var(--line);border-radius:8px;background:var(--surface);font-size:.86rem}
  .sim-filters{display:flex;flex-wrap:wrap;gap:.65rem;align-items:center;border:0;padding:.5rem 0 0;margin:0}
  .sim-check{display:flex;align-items:center;gap:.4rem;font-size:.86rem;margin:.2rem 0}
  .sim-staged-tray{border:2px solid var(--accent,#477767);border-radius:10px;padding:.75rem .95rem;background:var(--surface)}
  .sim-staged-head{display:flex;flex-wrap:wrap;gap:.5rem;align-items:center;justify-content:space-between}
  .sim-focus-stage{border:1px solid var(--line);border-radius:12px;padding:.75rem;background:var(--background);outline:none}
  .sim-focus-stage:focus-visible{border-color:var(--accent,#477767);box-shadow:0 0 0 2px color-mix(in srgb,var(--accent,#477767) 25%,transparent)}
  .sim-focus-bar{display:flex;flex-wrap:wrap;gap:.45rem;align-items:center}
  .sim-member-card{border:3px solid var(--line);border-radius:12px;padding:.65rem;background:var(--surface);display:flex;flex-direction:column}
  .sim-member-card.keeper{border-color:#16a34a;box-shadow:0 0 0 2px color-mix(in srgb,#16a34a 20%,transparent)}
  .sim-member-card.candidate{border-color:#dc2626;box-shadow:0 0 0 2px color-mix(in srgb,#dc2626 16%,transparent)}
  .sim-card-top{display:flex;align-items:center;justify-content:space-between;gap:.45rem;flex-wrap:wrap}
  .sim-path{display:block;font-size:.86rem;word-break:break-word;margin-bottom:.15rem}
  .sim-meta-row{display:flex;flex-wrap:wrap;gap:.35rem;align-items:center;font-size:.8rem;color:var(--muted);margin:.15rem 0}
  .sim-badge-row{display:flex;flex-wrap:wrap;gap:.3rem;margin:.25rem 0 0}
  .sim-action-bar{display:flex;flex-wrap:wrap;align-items:center;gap:.75rem;margin-top:.75rem;padding:.75rem .85rem;border-radius:10px;background:var(--surface);border:1px solid var(--line)}
  .sim-blink-box{border:1px solid var(--line);border-radius:10px;padding:.65rem;background:var(--surface);margin-top:.55rem}
  .sim-blink-head{display:flex;flex-wrap:wrap;gap:.45rem;align-items:center;margin-bottom:.5rem}
  .sim-blink-img{height:clamp(320px,56vh,660px)}
  .sim-fs-blink-img{height:clamp(380px,68vh,780px)}
  @media(max-width:720px){.similarity-comparison{grid-template-columns:minmax(0,1fr)}}
</style>
