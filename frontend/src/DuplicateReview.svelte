<script lang="ts">
  import Icon from './Icon.svelte';
  import {APIError,type Client} from './api';
  import {formatBytes,parseMinMiBToBytes} from './format';
  import type {ExactGroupDTO,ExactSummaryDTO,ExactMemberDTO,DuplicateComparison,DuplicateCleanupCommand,BatchCleanupPreviewDTO,BatchDuplicateCleanupCommand,BrowseItem,RootDTO} from './contracts';
  import {analyzeGroupDates,exactGroupStillMatches,exactMatchReason,extractMeaningfulPhotoName,groupBatchItemsByFolderPair,mergePreviewDetails,photoNameTier} from './duplicateTriage';
  import SimilarityReview from './SimilarityReview.svelte';
  let {client,active=false,onfailure,onchanged,onrecovery=()=>{},onversions=()=>{},selected=[]}:{client:Client;active?:boolean;onfailure:(cause:unknown)=>void;onchanged:()=>void;onrecovery?:()=>void;onversions?:()=>void;selected?:BrowseItem[]}=$props();
  let mode=$state('exact'),loaded=$state(false),previewErrors=$state<string[]>([]);
  let detailsEl=$state<HTMLDetailsElement|null>(null);
  let fsDialog=$state<HTMLDialogElement|null>(null),fsOpen=$state(false);
  let groups=$state<ExactGroupDTO[]>([]),summary=$state<ExactSummaryDTO|null>(null),members=$state<ExactMemberDTO[]>([]),revision=$state(''),hash=$state(''),offset=$state(0),groupOffset=$state(0),more=$state(false),groupMore=$state(false);
  let sort=$state<'reclaimable_desc'|'copies_desc'|'sha256_asc'>('reclaimable_desc'),managedOnly=$state(false),rootId=$state(''),pathPrefix=$state(''),minMB=$state<string|number|null>('');
  let roots=$state<RootDTO[]>([]);
  let busy=$state(false),error=$state(''),message=$state(''),keeper=$state(''),remove=$state(''),approved=$state(false),versionApproved=$state(false),byteCompare=$state(true);
  let comparison=$state<DuplicateComparison|null>(null),values=$state<string[]>([]),mergeApproved=$state(false);
  let kept=$state<ExactMemberDTO|null>(null);
  let pending:DuplicateCleanupCommand|null=null;
  let batchStrategy=$state<'score'|'prefer_root'|'prefer_prefix'|'shortest_path'>('score'),batchPreferredRoot=$state(''),batchPreferredPrefix=$state(''),batchAllowVersions=$state(false),batchConsolidate=$state(true),batchMode=$state<'retire'|'clone'>('retire');
  let batchPreview=$state<BatchCleanupPreviewDTO|null>(null),batchApproved=$state(false),batchVersionApproved=$state(false),batchByteCompare=$state(true);
  let batchExcluded=$state<string[]>([]),batchSearch=$state(''),batchVisible=$state(30),batchView=$state<'folders'|'files'>('folders'),skippedReasonFilter=$state('');
  let batchPending:BatchDuplicateCleanupCommand|null=null;
  const hasActiveFilters=$derived(managedOnly||!!rootId||!!pathPrefix.trim()||minBytesValue()!=='');
  const activeGroupIndex=$derived(hash?groups.findIndex(g=>g.sha256===hash):-1);
  const activeGroup=$derived(activeGroupIndex>=0?groups[activeGroupIndex]:null);
  const matchReason=$derived(hash?exactMatchReason(hash,activeGroup?.bytes??members[0]?.bytes??'',members):null);
  const groupDates=$derived(analyzeGroupDates(members));
  const actionableExtras=$derived(members.filter(m=>m.fileId!==keeper&&m.status==='present'&&m.rootStatus==='available'&&m.rootKind==='managed'&&!previewErrors.includes(m.fileId)));
  const mergeDetails=$derived(mergePreviewDetails(kept,actionableExtras));
  const mergePreview=$derived(mergeDetails.summary);
  const batchExcludedSet=$derived(new Set(batchExcluded));
  const batchSelectedItems=$derived((batchPreview?.items??[]).filter(item=>!batchExcludedSet.has(item.remove)));
  const batchSelectedBytes=$derived(batchSelectedItems.reduce((sum,item)=>sum+(Number(item.bytes)||0),0));
  const batchFilteredItems=$derived.by(()=>{
    const items=batchPreview?.items??[];
    const q=batchSearch.trim().toLowerCase();
    if(!q)return items;
    return items.filter(it=>it.removePath.toLowerCase().includes(q)||it.keeperPath.toLowerCase().includes(q)||it.removeRootName.toLowerCase().includes(q)||it.keeperRootName.toLowerCase().includes(q));
  });
  const batchFolderGroups=$derived(groupBatchItemsByFolderPair(batchFilteredItems));
  const batchFilteredSkipped=$derived.by(()=>{
    const list=batchPreview?.skipped??[];
    return skippedReasonFilter?list.filter(s=>s.reason===skippedReasonFilter):list;
  });
  function toggleBatchItem(removeID:string,included:boolean):void{
    batchPending=null;
    batchExcluded=included?batchExcluded.filter(id=>id!==removeID):[...new Set([...batchExcluded,removeID])];
  }
  function toggleBatchFolderGroup(removeIDs:string[],included:boolean):void{
    batchPending=null;
    const set=new Set(removeIDs);
    batchExcluded=included?batchExcluded.filter(id=>!set.has(id)):[...new Set([...batchExcluded,...removeIDs])];
  }
  const skippedSummary=$derived.by(()=>{
    if(!batchPreview?.skipped.length)return [] as [string,number][];
    const counts=new Map<string,number>();
    for(const s of batchPreview.skipped)counts.set(s.reason,(counts.get(s.reason)??0)+1);
    return [...counts.entries()].sort((a,b)=>b[1]-a[1]);
  });
  function clearFilters():void{
    managedOnly=false;rootId='';pathPrefix='';minMB='';
    void load();
  }
  function inspectNeighbor(delta:number):void{
    const next=groups[activeGroupIndex+delta];
    if(next)void inspect(next.sha256);
  }
  async function openFullscreen(targetHash?:string):Promise<void>{
    const target=targetHash||hash||groups[0]?.sha256||'';
    if(!target)return;
    if(target!==hash||!members.length)await inspect(target);
    fsOpen=true;
    if(fsDialog&&!fsDialog.open&&typeof fsDialog.showModal==='function'){
      fsDialog.showModal();
    }
  }
  function closeFullscreen():void{
    fsOpen=false;
    if(fsDialog?.open)fsDialog.close();
  }
  function onFsKeydown(event:KeyboardEvent):void{
    if(event.key==='Escape'){
      event.preventDefault();
      event.stopPropagation();
      closeFullscreen();
      return;
    }
    const target=event.target as HTMLElement|null;
    if(target&&(target.tagName==='INPUT'||target.tagName==='TEXTAREA'||target.tagName==='SELECT'))return;
    if(event.metaKey||event.ctrlKey||event.altKey||busy)return;
    const key=event.key.toLowerCase();
    if(key==='arrowright'||key==='s'){event.preventDefault();inspectNeighbor(1)}
    else if(key==='arrowleft'){event.preventDefault();inspectNeighbor(-1)}
  }
  async function retireAllExtrasInGroup():Promise<void>{
    const k=kept;
    const extras=actionableExtras;
    if(!k||!extras.length||previewErrors.includes(k.fileId))return;
    busy=true;error='';
    const submit=async (expectedRev:string)=>{
      const op=await client.library.batchCleanupDuplicates({
        requestId:crypto.randomUUID(),
        expectedRevision:expectedRev,
        items:extras.map(item=>({keeper:k.fileId,keeperRevision:k.sourceRevision,remove:item.fileId,removeRevision:item.sourceRevision})),
        consolidateNonConflicting:true,
        smartMerge:true,
        confirmed:true,
        versionRemovalConfirmed:true,
        byteCompare
      });
      const mergedNote=mergePreview?` Retained ${mergePreview} on keeper.`:'';
      return `Queued retirement of ${extras.length} exact ${extras.length===1?'duplicate':'duplicates'} to recovery (${op.id}).${mergedNote}`;
    };
    const refreshAndVerify=async ():Promise<string|null>=>{
      const fresh=await client.library.exactCopies({after:'',sha256:hash,offset:0,expectedRevision:'',sort:'',managedOnly:false,rootId:'',pathPrefix:'',minBytes:''});
      revision=fresh.revision;
      if(!exactGroupStillMatches(fresh.members,k,extras)){
        members=fresh.members;
        kept=fresh.members.find(m=>m.status==='present'&&m.rootStatus==='available')??null;
        keeper=kept?.fileId??'';
        remove='';
        error='This duplicate group changed; review the updated files before deleting.';
        return null;
      }
      return fresh.revision;
    };
    try{
      // Refresh catalog revision first (previous background retirement jobs bump
      // catalog_clock.revision) while strictly verifying every file's sourceRevision.
      const rev1=await refreshAndVerify();
      if(!rev1)return;
      try{
        message=await submit(rev1);
      }catch(cause){
        if(cause instanceof APIError&&cause.status===409){
          const rev2=await refreshAndVerify();
          if(!rev2)return;
          if(rev2!==rev1){
            message=await submit(rev2);
          }else{
            throw cause;
          }
        }else{
          throw cause;
        }
      }
      changed();onchanged();
      const nextHash=groups[activeGroupIndex+1]?.sha256??groups[activeGroupIndex-1]?.sha256??'';
      const remaining=groups.filter(g=>g.sha256!==hash);
      groups=remaining;
      if(nextHash){
        await inspect(nextHash);
      }else{
        hash='';members=[];kept=null;keeper='';remove='';
        closeFullscreen();
      }
    }catch(cause){fail(cause)}finally{busy=false}
  }
  $effect(()=>{
    if(active&&!loaded&&!busy){
      if(detailsEl)detailsEl.open=true;
      void load();
    }
  });
  function fail(cause:unknown):void{if(cause instanceof APIError&&[403,409,410].includes(cause.status)){changed();clearBatch()}error=cause instanceof Error?cause.message:String(cause);onfailure(cause)}
  function changed():void{approved=false;versionApproved=false;comparison=null;values=[];mergeApproved=false;pending=null}
  function clearBatch():void{batchPreview=null;batchApproved=false;batchVersionApproved=false;batchPending=null;batchExcluded=[];batchSearch='';batchVisible=30;skippedReasonFilter=''}
  function minBytesValue():string{return parseMinMiBToBytes(minMB)}
  async function loadRoots():Promise<void>{
    if(roots.length)return;
    try{roots=(await client.library.roots()).roots}catch{}
  }
  async function load(after='',nextOffset=0):Promise<void>{
    busy=true;error='';changed();clearBatch();groups=[];members=[];hash='';keeper='';remove='';kept=null;previewErrors=[];
    try{
      void loadRoots();
      const useAfter=sort==='sha256_asc'?after:'';
      const reqOffset=sort==='sha256_asc'?0:nextOffset;
      const p=await client.library.exactCopies({after:useAfter,sha256:'',offset:reqOffset,expectedRevision:(useAfter||reqOffset>0)?revision:'',sort,managedOnly,rootId,pathPrefix:pathPrefix.trim(),minBytes:minBytesValue()});
      groups=p.groups;summary=p.summary;revision=p.revision;groupMore=p.more;groupOffset=reqOffset;loaded=true;
    }
    catch(cause){fail(cause)}finally{busy=false}
  }
  async function inspect(selected:string,at=0):Promise<void>{
    busy=true;error='';changed();previewErrors=[];
    try{const p=await client.library.exactCopies({after:'',sha256:selected,offset:at,expectedRevision:at>0?revision:'',sort:'',managedOnly:false,rootId:'',pathPrefix:'',minBytes:''});hash=selected;offset=at;members=p.members;revision=p.revision;more=p.more;remove='';if(at===0){kept=p.members.find(m=>m.status==='present'&&m.rootStatus==='available')??null;keeper=kept?.fileId??''}}
    catch(cause){fail(cause)}finally{busy=false}
  }
  async function compare():Promise<void>{
    busy=true;error='';values=[];mergeApproved=false;comparison=null;
    try{comparison=await client.library.compareDuplicates({sourceFile:remove,targetFile:keeper})}
    catch(cause){fail(cause)}finally{busy=false}
  }
  async function merge():Promise<void>{
    if(!comparison||!mergeApproved||!values.length)return;busy=true;error='';
    try{await client.library.mergeDuplicateMetadata({source:comparison.source.photoId,target:comparison.target.photoId,sourceRevision:comparison.source.revision,targetRevision:comparison.target.revision,values,confirmed:true});message='Selected metadata copied as explicit catalog overrides. Both histories remain; embedded bytes and comments were not modified.';changed();onchanged();const p=await client.library.exactCopies({after:'',sha256:hash,offset,expectedRevision:'',sort:'',managedOnly:false,rootId:'',pathPrefix:'',minBytes:''});revision=p.revision;members=p.members;kept=p.members.find(m=>m.fileId===keeper)??kept}
    catch(cause){fail(cause)}finally{busy=false}
  }
  async function cleanup():Promise<void>{
    const k=kept,f=members.find(x=>x.fileId===remove);
    if(!k||!f||!approved||!versionApproved)return;
    busy=true;error='';
    try{
      pending??={requestId:crypto.randomUUID(),keeper,remove,keeperRevision:k.sourceRevision,removeRevision:f.sourceRevision,expectedRevision:revision,confirmed:true,versionRemovalConfirmed:true,byteCompare};
      const op=await client.library.cleanupDuplicate(pending);
      message=`Exact-file retirement queued: ${op.id}. Originals are retained in source-local recovery. Open File recovery for progress, manifests and conditional undo. No space has been reclaimed.`;
      changed();onchanged();
    }catch(cause){fail(cause)}finally{busy=false}
  }
  async function previewBatch():Promise<void>{
    busy=true;error='';message='';clearBatch();
    try{
      void loadRoots();
      batchPreview=await client.library.previewBatchCleanup({
        strategy:batchStrategy,
        preferredRootId:batchStrategy==='prefer_root'?batchPreferredRoot:'',
        preferredPrefix:batchStrategy==='prefer_prefix'?batchPreferredPrefix.trim():'',
        allowVersionRemoval:batchAllowVersions,
        consolidateNonConflicting:batchConsolidate,
        hashes:[],
        sort,
        managedOnly,
        rootId,
        pathPrefix:pathPrefix.trim(),
        minBytes:minBytesValue(),
        maxGroups:200,
        maxFiles:500
      });
      revision=batchPreview.revision;
    }catch(cause){fail(cause)}finally{busy=false}
  }
  async function runBatchCleanup():Promise<void>{
    if(!batchPreview||!batchSelectedItems.length||!batchApproved)return;
    if(batchMode==='retire'&&!batchVersionApproved)return;
    busy=true;error='';
    try{
      batchPending??={
        requestId:crypto.randomUUID(),
        expectedRevision:batchPreview.revision,
        items:batchSelectedItems.map(item=>({keeper:item.keeper,keeperRevision:item.keeperRevision,remove:item.remove,removeRevision:item.removeRevision})),
        consolidateNonConflicting:batchMode==='retire'&&batchConsolidate,
        smartMerge:false,
        confirmed:true,
        versionRemovalConfirmed:batchMode==='retire'?batchVersionApproved:true,
        byteCompare:batchByteCompare
      };
      if(batchMode==='clone'){
        const res=await client.library.cloneDeduplicate(batchPending);
        message=`APFS clone deduplication complete (${res.id}): ${res.clonedCount} cloned in place (${formatBytes(res.reclaimedBytes)} freed immediately while keeping all paths), ${res.failedCount} skipped/failed.`;
        clearBatch();onchanged();
        await load();
      }else{
        const op=await client.library.batchCleanupDuplicates(batchPending);
        message=`Batch exact-file retirement queued (${batchSelectedItems.length} files): ${op.id}. Originals are retained in source-local recovery. Open File recovery for progress, manifests and conditional undo. No space has been reclaimed yet.`;
        clearBatch();onchanged();
      }
    }catch(cause){fail(cause)}finally{busy=false}
  }
</script>
<details data-duplicate-review open bind:this={detailsEl} class="dup-root">
  <summary class="dup-root-summary sr-only">Duplicates and related editions</summary>
  <div class="dup-topbar">
    <nav class="settings-presets review-choices" aria-label="Related photo review">
      <button type="button" class="quiet" data-review-mode="exact" aria-pressed={mode==='exact'} onclick={()=>mode='exact'}>Exact copies{#if summary&&loaded} ({summary.totalGroups}){/if}</button>
      <button type="button" class="quiet" data-review-mode="similar" aria-pressed={mode==='similar'} onclick={()=>mode='similar'}>Similar photos</button>
      <button type="button" class="quiet" data-review-mode="versions" disabled={!client.canEdit&&!selected.length} onclick={onversions}>Versions</button>
    </nav>
    {#if mode==='exact'}
      <div class="dup-topbar-right">
        {#if summary && loaded}
          <span class="dup-summary-pill" data-exact-summary><strong>{summary.totalGroups.toLocaleString()}</strong> groups · <strong>{formatBytes(summary.actionableManagedBytes)}</strong> reclaimable</span>
        {/if}
        {#if groups.length}
          <button type="button" class="primary" data-exact-open-fullscreen disabled={busy} onclick={()=>void openFullscreen()}>Fullscreen</button>
        {/if}
        <button class="quiet" disabled={busy} onclick={()=>void load()}><Icon name="refresh"/>Refresh exact-copy groups</button>
        {#if client.isOwner}
          <button class="quiet" data-duplicate-recovery onclick={onrecovery}>Open File recovery</button>
        {/if}
      </div>
    {:else if client.isOwner}
      <div class="dup-topbar-right">
        <button class="quiet" data-duplicate-recovery onclick={onrecovery}>Open File recovery</button>
      </div>
    {/if}
  </div>
  <div hidden={mode!=='exact'} data-exact-review class="dup-exact-shell">
  <div class="dup-collapsible-strip">
    <details class="dup-inline-disclosure">
      <summary>Filters{#if hasActiveFilters} (active){/if}</summary>
      <fieldset class="exact-filters" disabled={busy}>
        <legend class="sr-only">Rank and filter exact-copy groups</legend>
        <label>Sort by
          <select bind:value={sort} onchange={()=>void load()}>
            <option value="reclaimable_desc">Largest space savings</option>
            <option value="copies_desc">Most copies</option>
            <option value="sha256_asc">Hash order</option>
          </select>
        </label>
        <label class="dup-check"><input type="checkbox" bind:checked={managedOnly} onchange={()=>void load()}/> Managed actionable only</label>
        {#if roots.length}
          <label>Root
            <select bind:value={rootId} onchange={()=>void load()}>
              <option value="">All roots</option>
              {#each roots as r(r.id)}<option value={r.id}>{r.name} ({r.kind})</option>{/each}
            </select>
          </label>
        {/if}
        <label>Folder prefix <input type="text" bind:value={pathPrefix} placeholder="e.g. Imports/2024" onkeydown={e=>{if(e.key==='Enter'){e.preventDefault();void load()}}}/></label>
        <label>Min file size (MiB) <input type="number" min="0" step="0.5" bind:value={minMB} placeholder="0" onkeydown={e=>{if(e.key==='Enter'){e.preventDefault();void load()}}}/></label>
        <div class="settings-presets" style="margin:0;padding-bottom:.15rem" role="group" aria-label="Minimum file size presets">
          {#each [{label:'Any',val:''},{label:'≥1 MiB',val:1},{label:'≥5 MiB',val:5}] as preset}
            <button type="button" class="quiet" aria-pressed={String(minMB??'')===String(preset.val)} disabled={busy} onclick={()=>{minMB=preset.val;void load()}}>{preset.label}</button>
          {/each}
          {#if hasActiveFilters}
            <button type="button" class="quiet" disabled={busy} onclick={clearFilters}>Clear filters</button>
          {/if}
        </div>
      </fieldset>
    </details>
    {#if client.isOwner}
    <details class="dup-inline-disclosure" data-batch-cleanup-planner>
      <summary>Batch cleanup planner</summary>
      <p class="settings-hint">Build a verified multi-file deduplication plan using the current filters. Copies with differing metadata, extraction warnings, unmanaged roots, or hard-linked inodes are automatically skipped for manual inspection.</p>
      <fieldset disabled={busy} style="border:0;padding:0;margin:.5rem 0 0">
        <legend class="sr-only">Keeper selection rule</legend>
        <div class="settings-form-grid">
          <label>Keeper selection rule
            <select bind:value={batchStrategy} onchange={clearBatch}>
              <option value="score">Highest keeper score</option>
              <option value="prefer_root">Prefer specific root</option>
              <option value="prefer_prefix">Prefer folder prefix</option>
              <option value="shortest_path">Shortest relative path</option>
            </select>
          </label>
          {#if batchStrategy==='prefer_root'}
            <label>Preferred root
              <select bind:value={batchPreferredRoot} onchange={clearBatch}>
                <option value="">Select root…</option>
                {#each roots as r(r.id)}<option value={r.id}>{r.name} ({r.kind})</option>{/each}
              </select>
            </label>
          {/if}
          {#if batchStrategy==='prefer_prefix'}
            <label>Preferred folder prefix <input type="text" bind:value={batchPreferredPrefix} oninput={clearBatch} placeholder="e.g. Archive"/></label>
          {/if}
        </div>
        <label class="dup-check"><input type="checkbox" bind:checked={batchConsolidate} onchange={clearBatch}/> Automatically copy missing metadata, tags, and album memberships to the keeper when there are no conflicts (conflicting groups stay skipped for manual review)</label>
        <label class="dup-check"><input type="checkbox" bind:checked={batchAllowVersions} onchange={clearBatch}/> Include copies belonging to multi-version photos (requires separate version-removal approval)</label>
        <div class="settings-actions">
          <button class="primary" disabled={busy||(batchStrategy==='prefer_root'&&!batchPreferredRoot)||(batchStrategy==='prefer_prefix'&&!batchPreferredPrefix.trim())} onclick={()=>void previewBatch()}>Preview batch retirement plan</button>
        </div>
      </fieldset>
      {#if batchPreview}
        <div data-batch-cleanup-preview class="settings-card" style="margin-top:.75rem">
          <div class="settings-card-header">
            <div>
              <h4>Batch plan ready</h4>
              <p><strong>{batchSelectedItems.length}</strong> of {batchPreview.items.length} files selected ({formatBytes(String(batchSelectedBytes))}) across {batchPreview.totalGroupsExamined} groups · <strong>{batchPreview.skipped.length}</strong> skipped.{#if batchPreview.truncated}{' '}Preview reached the per-batch limit; run additional batches after this one completes.{/if}</p>
            </div>
            <span class="settings-badge ok">{formatBytes(String(batchSelectedBytes))}</span>
          </div>
          {#if batchPreview.items.length}
            <div class="dup-batch-toolbar">
              <input type="search" bind:value={batchSearch} placeholder="Filter planned files by path or folder…" disabled={busy} oninput={()=>{batchVisible=30}}/>
              <div class="settings-presets" role="group" aria-label="Batch preview layout" style="margin:0">
                <button type="button" class="quiet" aria-pressed={batchView==='folders'} disabled={busy} onclick={()=>{batchView='folders'}}>By folder pair ({batchFolderGroups.length})</button>
                <button type="button" class="quiet" aria-pressed={batchView==='files'} disabled={busy} onclick={()=>{batchView='files'}}>Flat list ({batchFilteredItems.length})</button>
                <button type="button" class="quiet" disabled={busy||batchExcluded.length===0} onclick={()=>{batchPending=null;batchExcluded=[]}}>Select all ({batchPreview.items.length})</button>
                <button type="button" class="quiet" disabled={busy||batchSelectedItems.length===0} onclick={()=>{batchPending=null;batchExcluded=batchPreview!.items.map(i=>i.remove)}}>Deselect all</button>
              </div>
            </div>
            {#if batchView==='folders'}
              <ul class="settings-list batch-items" data-batch-folder-groups>
                {#each batchFolderGroups as fg(fg.id)}
                  {@const selectedInGroup=fg.items.filter(it=>!batchExcludedSet.has(it.remove)).length}
                  {@const allSelected=selectedInGroup===fg.items.length}
                  <li class="settings-row dup-batch-row" class:dup-excluded={selectedInGroup===0}>
                    <input type="checkbox" aria-label={`Include folder pair ${fg.removeFolder} to ${fg.keeperFolder}`} checked={allSelected} indeterminate={selectedInGroup>0&&!allSelected} disabled={busy} onchange={e=>toggleBatchFolderGroup(fg.items.map(it=>it.remove),e.currentTarget.checked)}/>
                    <div class="settings-row-main">
                      <div><span class="settings-badge warn">Retire</span> <strong>{fg.removeFolder}</strong> <small class="settings-hint">({fg.removeRootName})</small> → <span class="settings-badge ok">Keep</span> <strong>{fg.keeperFolder}</strong> <small class="settings-hint">({fg.keeperRootName})</small></div>
                      <p class="settings-row-meta">{selectedInGroup.toLocaleString()} / {fg.items.length.toLocaleString()} files selected · {formatBytes(String(fg.totalBytes))}</p>
                    </div>
                  </li>
                {/each}
              </ul>
            {:else}
              <ul class="settings-list batch-items">
                {#each batchFilteredItems.slice(0,batchVisible) as item(item.remove)}
                  {@const included=!batchExcludedSet.has(item.remove)}
                  <li class="settings-row dup-batch-row" class:dup-excluded={!included}>
                    <input type="checkbox" aria-label={`Include ${item.removePath}`} checked={included} disabled={busy} onchange={e=>toggleBatchItem(item.remove,e.currentTarget.checked)}/>
                    <img class="dup-batch-thumb" loading="lazy" src={`/api/v1/media/files/${encodeURIComponent(item.keeper)}/thumbnail?revision=${encodeURIComponent(item.keeperRevision)}`} alt={item.keeperPath}/>
                    <div class="settings-row-main">
                      <div><span class="settings-badge warn">Retire</span> <strong>{item.removePath}</strong> <small class="settings-hint">({item.removeRootName})</small></div>
                      <div style="margin-top:.2rem"><span class="settings-badge ok">Keep</span> <span>{item.keeperPath}</span> <small class="settings-hint">({item.keeperRootName}) · {formatBytes(item.bytes)}</small></div>
                      {#if item.consolidationSummary}<p class="settings-row-meta">Consolidate: {item.consolidationSummary}</p>{/if}
                    </div>
                  </li>
                {/each}
              </ul>
              {#if batchFilteredItems.length>batchVisible}
                <div class="settings-actions" style="margin-top:.45rem">
                  <button type="button" class="quiet" onclick={()=>{batchVisible+=50}}>Show {Math.min(50,batchFilteredItems.length-batchVisible)} more ({batchFilteredItems.length-batchVisible} remaining)</button>
                </div>
              {/if}
            {/if}
            <div style="margin-top:.75rem">
              <span class="settings-hint" style="display:block;margin-bottom:.35rem">Action mode</span>
              <div class="dup-mode-cards" role="group" aria-label="Batch deduplication mode">
                <button type="button" class="dup-mode-card" aria-pressed={batchMode==='retire'} disabled={busy} onclick={()=>{batchMode='retire';batchPending=null;batchApproved=false}}>
                  <strong>Retire to recovery</strong>
                  <span>Moves {batchSelectedItems.length} extra copies to <code>.piclib-recovery/</code> (100% undoable; purge later to free space).</span>
                </button>
                <button type="button" class="dup-mode-card" aria-pressed={batchMode==='clone'} disabled={busy} onclick={()=>{batchMode='clone';batchPending=null;batchApproved=false}}>
                  <strong>APFS clone in place</strong>
                  <span>Keeps all file paths intact while freeing {formatBytes(String(batchSelectedBytes))} immediately on APFS.</span>
                </button>
              </div>
            </div>
            <label class="dup-check"><input type="checkbox" bind:checked={batchByteCompare} onchange={()=>batchPending=null} disabled={busy}/> Compare each keeper and retired copy byte-for-byte in a single streaming pass</label>
            {#if batchMode==='clone'}
              <label class="dup-check"><input type="checkbox" bind:checked={batchApproved} disabled={busy}/> Approve replacing these {batchSelectedItems.length} same-volume managed copies with verified APFS copy-on-write clones (all file paths remain intact)</label>
              <div class="settings-actions">
                <button class="primary" disabled={busy||!batchSelectedItems.length||!batchApproved} onclick={()=>void runBatchCleanup()}>Deduplicate in place (APFS clone)</button>
              </div>
            {:else}
              <label class="dup-check"><input type="checkbox" bind:checked={batchApproved} disabled={busy}/> Approve moving these {batchSelectedItems.length} verified exact files into their managed roots' recovery areas</label>
              <label class="dup-check"><input type="checkbox" bind:checked={batchVersionApproved} disabled={busy}/> Separately approve retirement even for accepted version files</label>
              <div class="settings-actions">
                <button class="primary" disabled={busy||!batchSelectedItems.length||!batchApproved||!batchVersionApproved} onclick={()=>void runBatchCleanup()}>Queue batch retirement to recovery</button>
              </div>
            {/if}
          {:else}
            <p class="settings-hint">No managed exact copies qualify under the current rule and safety checks.</p>
          {/if}
          {#if batchPreview.skipped.length}
            <details class="settings-disclosure" data-batch-cleanup-skipped>
              <summary>Skipped copies ({batchPreview.skipped.length}){#if skippedSummary.length} — {skippedSummary.map(([r,n])=>`${n} ${r.replaceAll('_',' ')}`).join(' · ')}{/if}</summary>
              {#if skippedSummary.length > 1}
                <div class="settings-presets" role="group" aria-label="Filter skipped copies by reason" style="margin:.45rem 0">
                  <button type="button" class="quiet" aria-pressed={skippedReasonFilter===''} onclick={()=>{skippedReasonFilter=''}}>All ({batchPreview.skipped.length})</button>
                  {#each skippedSummary as [reason,cnt]}
                    <button type="button" class="quiet" aria-pressed={skippedReasonFilter===reason} onclick={()=>{skippedReasonFilter=reason}}>{reason.replaceAll('_',' ')} ({cnt})</button>
                  {/each}
                </div>
              {/if}
              <ul class="settings-list">
                {#each batchFilteredSkipped as s(s.fileId+':'+s.reason)}
                  <li class="settings-row">
                    <div class="settings-row-main"><strong>{s.path}</strong> <span class="settings-hint">({s.rootName})</span> — <code>{s.reason}</code>: {s.detail}</div>
                    {#if s.sha256}
                      <button type="button" class="quiet" disabled={busy} onclick={()=>void inspect(s.sha256)}>Inspect group →</button>
                    {/if}
                  </li>
                {/each}
              </ul>
            </details>
          {/if}
        </div>
      {/if}
    </details>
  {/if}
    <details class="dup-inline-disclosure">
      <summary>How exact matching works</summary>
      <p class="settings-hint"><strong>Exact content copies:</strong> Equal size and full SHA-256 group files, not photos. RAW/JPEG representations and v1/v2 remain distinct. A suggested keeper is not removal permission. Versions are editions you deliberately group; none of these decisions grants filesystem write access.</p>
    </details>
  </div>
  {#if busy}<p role="status" class="settings-row-actions"><span class="settings-spinner" aria-hidden="true"></span><span>Loading…</span></p>{/if}
  {#if loaded&&!busy&&!error&&!groups.length}<p class="settings-hint">No exact-copy groups on this catalog page. Similar photos and RAW/JPEG pairs are reviewed separately.</p>{/if}
  {#if groups.length}
    <div class="dup-master-detail">
      <div class="dup-group-pane">
        <div class="dup-group-list" role="list" aria-label="Exact duplicate groups">
          {#each groups as g, gi(g.sha256)}
            <button class="exact-group" class:active={hash===g.sha256} disabled={busy} aria-pressed={hash===g.sha256} onclick={()=>void inspect(g.sha256)}>
              <span class="dup-row-idx">{gi+1}.</span>
              <span class="dup-row-main"><strong>{g.copies}×</strong> · {formatBytes(g.reclaimableBytes)}</span>
              <span class="dup-row-pill" class:actionable={g.actionableCopies>0}>{g.actionableCopies>0?`−${g.actionableCopies}`:'view'}</span>
              <span class="sr-only">SHA-256 {g.sha256}</span>
            </button>
          {/each}
        </div>
        {#if (sort!=='sha256_asc' && groupOffset>0) || groupMore}
          <div class="settings-actions" style="margin-top:.35rem">
            {#if sort!=='sha256_asc' && groupOffset>0}<button class="quiet" disabled={busy} onclick={()=>void load('',Math.max(0,groupOffset-50))}><Icon name="previous"/>Prev</button>{/if}
            {#if groupMore}<button class="quiet" disabled={busy} onclick={()=>void load(sort==='sha256_asc'?(groups.at(-1)?.sha256??''):'',groupOffset+50)}><Icon name="next"/>More</button>{/if}
          </div>
        {/if}
      </div>
      <div class="dup-detail-pane">
        {#if !hash}
          <section class="settings-card dup-empty-detail">
            <h4>Pick a duplicate group on the left — or start fullscreen review</h4>
            <div class="settings-actions" style="justify-content:center;margin-top:.75rem">
              <button type="button" class="dup-big-btn keep-btn" disabled={busy} onclick={()=>void openFullscreen(groups[0]?.sha256)}>Start fullscreen review</button>
              <button type="button" class="dup-big-btn skip-btn" disabled={busy} onclick={()=>{if(groups[0])void inspect(groups[0].sha256)}}>Inspect #1 here</button>
            </div>
          </section>
        {:else}
    <section class="dup-stage-card">
      <div class="dup-stage-head">
        <div class="dup-stage-title">
          <strong>Group {#if activeGroupIndex>=0}{activeGroupIndex+1} / {groups.length}{/if}</strong>
          <span>{members.length} copies{#if activeGroup} · {formatBytes(activeGroup.reclaimableBytes)} reclaimable{/if}</span>
          {#if matchReason}
            <div class="dup-match-reason" class:warn={matchReason.tone==='warn'} data-exact-match-reason>
              <span class="dup-match-pill">{matchReason.badge}</span>
              <span class="dup-match-text">{matchReason.details}</span>
            </div>
          {/if}
        </div>
        <div class="settings-row-actions">
          <button type="button" class="quiet" disabled={busy||!members.length} onclick={()=>void openFullscreen(hash)}>Fullscreen</button>
          {#if activeGroupIndex>=0 && groups.length>1}
            <button type="button" class="quiet" disabled={busy||activeGroupIndex<=0} onclick={()=>inspectNeighbor(-1)}>←</button>
            <button type="button" class="quiet" disabled={busy||activeGroupIndex>=groups.length-1} onclick={()=>inspectNeighbor(1)}>→</button>
          {/if}
        </div>
      </div>
      <div class="duplicate-members">
        {#each members as m(m.fileId)}
          {@const isKeeper=keeper===m.fileId}
          {@const willDelete=!isKeeper&&m.status==='present'&&m.rootStatus==='available'&&m.rootKind==='managed'}
          {@const title=extractMeaningfulPhotoName(m.description,m.path)}
          {@const dateInfo=groupDates.byFileId[m.fileId]}
          <article class:dup-keeper={isKeeper} class:dup-remove={willDelete||remove===m.fileId}>
            <div class="dup-card-bar">
              {#if isKeeper}
                <span class="dup-tag-keep">✓ KEEP</span>
              {:else if willDelete}
                <span class="dup-tag-delete">✕ DELETE</span>
                <button type="button" class="dup-pill-keep" disabled={busy} onclick={()=>{changed();kept=m;keeper=m.fileId;if(remove===m.fileId)remove=''}}>Keep this instead</button>
              {:else}
                <span class="settings-badge">Read-only ({m.rootKind})</span>
                {#if m.status==='present'&&m.rootStatus==='available'}
                  <button type="button" class="dup-pill-keep" disabled={busy} onclick={()=>{changed();kept=m;keeper=m.fileId;if(remove===m.fileId)remove=''}}>Keep this instead</button>
                {/if}
              {/if}
            </div>
            {#if isKeeper && mergeDetails.incomingName}
              <div class="dup-name-banner" data-keeper-incoming-name>
                ✓ Name preserved: “{mergeDetails.incomingName}” (merged from deleted copy)
              </div>
            {:else if !isKeeper && willDelete && mergeDetails.incomingName && m.fileId===mergeDetails.incomingNameFromFileId}
              <div class="dup-name-banner transfer" data-delete-transfer-name>
                ↪ Name “{mergeDetails.incomingName}” will be copied to keeper before deleting
              </div>
            {:else if isKeeper && mergeDetails.keeperRetainedName && actionableExtras.some(e=>photoNameTier(e.description,e.path).tier<photoNameTier(m.description,m.path).tier)}
              <div class="dup-name-banner" data-keeper-retained-name>
                ✓ Survivor keeps name: “{mergeDetails.keeperRetainedName}”
              </div>
            {/if}
            {#if groupDates.datesDiffer && dateInfo}
              <div class="dup-date-banner" class:earlier={dateInfo.tag==='earlier'} class:implausible={dateInfo.tag==='implausible'} data-member-date-diff>
                Date: {dateInfo.label}
              </div>
            {/if}
            {#if m.status!=='present'||m.rootStatus!=='available'}<p role="status">Preview unavailable ({m.status} · {m.rootStatus})</p>
            {:else if previewErrors.includes(m.fileId)}<p role="alert">Preview unavailable or changed.</p>
            {:else}<img class="dup-member-img" loading="lazy" src={`/api/v1/media/files/${encodeURIComponent(m.fileId)}/preview?revision=${encodeURIComponent(m.sourceRevision)}`} alt={`Exact copy: ${m.path}`} onerror={()=>previewErrors=[...new Set([...previewErrors,m.fileId])]}/>{/if}
            <div class="dup-card-caption">
              {#if title}<span class="dup-card-title">{title}</span>{/if}
              <strong title={m.path}>{m.path}</strong>
              <span>{m.rootName} ({m.rootKind}) · {m.format.toUpperCase()} · {m.width}×{m.height} · v{m.version}{#if m.tagCount>0} · {m.tagCount} {m.tagCount===1?'label':'labels'}{/if}{#if m.albumCount>0} · {m.albumCount} {m.albumCount===1?'album':'albums'}{/if}{#if m.hasLocation} · GPS{/if}{#if m.commentCount>0} · {m.commentCount} {m.commentCount===1?'comment':'comments'}{/if}</span>
            </div>
            <details class="dup-card-details">
              <summary>Details &amp; manual pick</summary>
              <p class="settings-hint">Photo {m.photoId} / version {m.versionId} / {m.role} · root {m.rootId} · file {m.fileId}</p>
              {#each m.reasons as reason}<p class="settings-hint">{reason}</p>{/each}
              <label class="dup-check"><input type="radio" name="duplicate-keeper" value={m.fileId} bind:group={keeper} disabled={busy||m.status!=='present'||m.rootStatus!=='available'} onchange={()=>{changed();kept=m;keeper=m.fileId}}/> {client.isOwner?'Keep this file':'Comparison target'}</label>
              <label class="dup-check"><input type="radio" name="duplicate-remove" value={m.fileId} bind:group={remove} disabled={busy||m.status!=='present'||m.rootStatus!=='available'||m.fileId===keeper} onchange={changed}/> {client.isOwner?'Review this exact copy for recovery-area retirement':'Comparison source'}</label>
            </details>
          </article>
        {/each}
      </div>
      <div class="dup-decision-bar">
        {#if client.isOwner}
          <button type="button" class="dup-big-btn confirm-delete" data-exact-yes-delete disabled={busy||!kept||!actionableExtras.length||previewErrors.includes(keeper)} onclick={()=>void retireAllExtrasInGroup()}>
            YES — Delete {actionableExtras.length===1?'duplicate':`${actionableExtras.length} duplicates`}
          </button>
        {/if}
        <button type="button" class="dup-big-btn keep-btn" data-exact-no-keep disabled={busy} onclick={()=>{if(activeGroupIndex>=0&&activeGroupIndex<groups.length-1)inspectNeighbor(1)}}>
          NO — Keep all
        </button>
        <button type="button" class="dup-big-btn skip-btn" disabled={busy||(activeGroupIndex<0||activeGroupIndex>=groups.length-1)} onclick={()=>inspectNeighbor(1)}>
          Skip →
        </button>
        {#if mergePreview}
          <span class="dup-merge-pill" data-exact-merge-preview>✓ Survives on keeper (merged before deleting): <strong>{mergePreview}</strong></span>
        {:else}
          <span class="settings-hint" style="margin-left:auto">Moves to File recovery (undoable) · retains unique metadata.</span>
        {/if}
      </div>
      {#if offset>0||more}
        <div class="settings-actions" style="margin-top:.5rem">
          {#if offset>0}<button class="quiet" disabled={busy} onclick={()=>void inspect(hash,Math.max(0,offset-100))}><Icon name="previous"/>Previous locations</button>{/if}
          {#if more}<button class="quiet" disabled={busy} onclick={()=>void inspect(hash,offset+100)}><Icon name="next"/>Next locations</button>{/if}
        </div>
      {/if}
      <details class="dup-advanced-details">
        <summary>Manual single-file options &amp; metadata compare</summary>
        <p class="settings-hint">SHA-256 {hash}.{#if kept}{' '}Keeper: {kept.path} (file {kept.fileId}).{/if}</p>
        <div class="settings-actions">
          <button class="quiet" disabled={busy||!keeper||!remove||keeper===remove} onclick={()=>void compare()}>{client.isOwner?'Compare metadata before cleanup':'Compare metadata'}</button>
        </div>
        {#if comparison}
          <div class="settings-card" style="margin-top:.65rem">
            <h4>Photo-preferred metadata comparison (selected files retain their version/representation identities)</h4>
            <p class="settings-hint">Source photo {comparison.source.photoId}: {comparison.source.description} → keeper photo {comparison.target.photoId}: {comparison.target.description}</p>
            {#if comparison.source.photoId===comparison.target.photoId}<p class="settings-hint">These locations already share one photo's metadata. No merge is needed.</p>
            {:else}
              {#each comparison.source.fields as field(field.name)}
                {@const candidate=field.history.find(v=>v.accepted&&v.value===field.value)}
                <p><strong>{field.name}</strong>: source {field.value||field.issue||'unset'} → keeper {comparison.target.fields.find(f=>f.name===field.name)?.value||'unset'}</p>
                {#if client.canEdit && candidate}<label class="dup-check"><input type="checkbox" value={candidate.id} bind:group={values} disabled={busy}/> Copy this source value, overriding keeper's effective {field.name}</label>{/if}
                {#if field.conflicts.length}<p class="settings-hint">Conflicting source values: resolve them in Metadata before merging.</p>{/if}
              {/each}
              {#if client.canEdit}<label class="dup-check"><input type="checkbox" bind:checked={mergeApproved} disabled={busy}/> Approve only selected metadata overrides; preserve both histories</label>
              <div class="settings-actions"><button class="primary" disabled={busy||!mergeApproved||!values.length} onclick={()=>void merge()}>Merge selected metadata</button></div>{/if}
            {/if}
          </div>
        {/if}
        {#if client.isOwner}
          <div style="margin-top:.65rem;padding-top:.65rem;border-top:1px solid var(--line)">
            <p class="settings-hint">Both current files are re-hashed before moving into source-local recovery. Unmanaged copies are read-only and never retired.</p>
            <label class="dup-check"><input type="checkbox" bind:checked={byteCompare} onchange={()=>pending=null} disabled={busy}/> Also compare current files byte-for-byte</label>
            <label class="dup-check"><input type="checkbox" bind:checked={approved} disabled={busy}/> Approve moving only the selected exact file into its source root's recovery area</label>
            <label class="dup-check"><input type="checkbox" bind:checked={versionApproved} disabled={busy}/> Separately approve this file removal even if it belongs to an accepted version; version grouping alone never makes it disposable</label>
            <div class="settings-actions">
              <button class="primary" disabled={busy||!keeper||!remove||keeper===remove||!approved||!versionApproved||previewErrors.includes(keeper)||previewErrors.includes(remove)||members.find(x=>x.fileId===remove)?.rootKind!=='managed'} onclick={()=>void cleanup()}>Retire approved exact copy to recovery</button>
            </div>
          </div>
        {/if}
      </details>
    </section>
        {/if}
      </div>
    </div>
  {/if}
  </div>
  <div hidden={mode!=='similar'}><SimilarityReview {client} {selected} {onfailure} {onchanged}/></div>
  {#if message}<p role="status" class="dup-toast">{message}</p>{/if}
  {#if error}<p role="alert">{error} Refresh the review after a catalog/source conflict; never force a stale plan.</p>{/if}
  <dialog class="dup-fullscreen-dialog" data-exact-fullscreen-dialog aria-label="Fullscreen exact duplicate comparison" bind:this={fsDialog} oncancel={e=>{e.preventDefault();closeFullscreen()}} onkeydown={onFsKeydown}>
    {#if fsOpen && hash}
      <header class="dup-fs-header">
        <div class="dup-fs-title">
          <h3>Exact duplicate {#if activeGroupIndex>=0}{activeGroupIndex+1} of {groups.length}{/if}</h3>
          {#if activeGroup}<span class="settings-badge ok">{formatBytes(activeGroup.reclaimableBytes)} reclaimable</span>{/if}
          {#if matchReason}
            <div class="dup-match-reason" class:warn={matchReason.tone==='warn'}>
              <span class="dup-match-pill">{matchReason.badge}</span>
              <span class="dup-match-text">{matchReason.details}</span>
            </div>
          {/if}
          {#if message}<span class="settings-hint">{message}</span>{/if}
        </div>
        <div class="dup-fs-actions">
          {#if activeGroupIndex>=0 && groups.length>1}
            <button type="button" class="quiet" disabled={busy||activeGroupIndex<=0} onclick={()=>inspectNeighbor(-1)}>← Prev</button>
            <button type="button" class="quiet" disabled={busy||activeGroupIndex>=groups.length-1} onclick={()=>inspectNeighbor(1)}>Next →</button>
          {/if}
          <button type="button" class="quiet" onclick={closeFullscreen}>Close (Esc)</button>
        </div>
      </header>
      <div class="dup-fs-body">
        <div class="dup-fs-variants">
          {#each members as m(m.fileId)}
            {@const isKeeper=keeper===m.fileId}
            {@const canRetire=!isKeeper&&m.status==='present'&&m.rootStatus==='available'&&m.rootKind==='managed'}
            {@const fsDateInfo=groupDates.byFileId[m.fileId]}
            <article class="dup-fs-card" class:is-keeper={isKeeper} class:is-delete={canRetire}>
              <div class="dup-fs-card-head">
                {#if isKeeper}
                  <span class="dup-tag-keep">✓ KEEP</span>
                {:else if canRetire}
                  <span class="dup-tag-delete">✕ DELETE</span>
                  <button type="button" class="dup-pill-keep" disabled={busy} onclick={()=>{changed();kept=m;keeper=m.fileId}}>Keep this instead</button>
                {:else}
                  <span class="settings-badge">Read-only ({m.rootKind})</span>
                  {#if m.status==='present'&&m.rootStatus==='available'}
                    <button type="button" class="dup-pill-keep" disabled={busy} onclick={()=>{changed();kept=m;keeper=m.fileId}}>Keep this instead</button>
                  {/if}
                {/if}
              </div>
              {#if isKeeper && mergeDetails.incomingName}
                <div class="dup-name-banner">✓ Name preserved: “{mergeDetails.incomingName}” (merged from deleted copy)</div>
              {:else if !isKeeper && canRetire && mergeDetails.incomingName && m.fileId===mergeDetails.incomingNameFromFileId}
                <div class="dup-name-banner transfer">↪ Name “{mergeDetails.incomingName}” will be copied to keeper before deleting</div>
              {:else if isKeeper && mergeDetails.keeperRetainedName && actionableExtras.some(e=>photoNameTier(e.description,e.path).tier<photoNameTier(m.description,m.path).tier)}
                <div class="dup-name-banner">✓ Survivor keeps name: “{mergeDetails.keeperRetainedName}”</div>
              {/if}
              {#if groupDates.datesDiffer && fsDateInfo}
                <div class="dup-date-banner" class:earlier={fsDateInfo.tag==='earlier'} class:implausible={fsDateInfo.tag==='implausible'}>
                  Date: {fsDateInfo.label}
                </div>
              {/if}
              <div class="dup-fs-img-wrap">
                {#if m.status!=='present'||m.rootStatus!=='available'}
                  <p role="status" style="padding:1rem;color:#ddd">Preview unavailable: {m.status} · {m.rootStatus}</p>
                {:else if previewErrors.includes(m.fileId)}
                  <p role="alert" style="padding:1rem;color:#f5b5b5">Preview unavailable or changed.</p>
                {:else}
                  <img src={`/api/v1/media/files/${encodeURIComponent(m.fileId)}/preview?revision=${encodeURIComponent(m.sourceRevision)}`} alt={`Exact copy: ${m.path}`} onerror={()=>previewErrors=[...new Set([...previewErrors,m.fileId])]}/>
                {/if}
              </div>
              <div class="dup-fs-meta">
                <div class="dup-fs-path">{m.path}</div>
                <div class="dup-fs-sub">
                  <span>{m.rootName} ({m.rootKind}) · {m.format.toUpperCase()} · {m.width}×{m.height} · v{m.version}</span>
                </div>
              </div>
            </article>
          {/each}
        </div>
      </div>
      <footer class="dup-fs-footer">
        <div class="dup-fs-actions">
          {#if client.isOwner}
            <button type="button" class="dup-big-btn confirm-delete" data-exact-fs-confirm disabled={busy||!kept||!actionableExtras.length||previewErrors.includes(keeper)} onclick={()=>void retireAllExtrasInGroup()}>
              YES — Delete {actionableExtras.length===1?'duplicate':`${actionableExtras.length} duplicates`}
            </button>
          {/if}
          <button type="button" class="dup-big-btn keep-btn" disabled={busy} onclick={()=>{if(activeGroupIndex>=0&&activeGroupIndex<groups.length-1)inspectNeighbor(1);else closeFullscreen()}}>NO — Keep all</button>
          <button type="button" class="dup-big-btn skip-btn" disabled={busy||(activeGroupIndex<0||activeGroupIndex>=groups.length-1)} onclick={()=>inspectNeighbor(1)}>Skip →</button>
        </div>
        {#if mergePreview}
          <span class="dup-merge-pill">✓ Survives on keeper (merged before deleting): <strong>{mergePreview}</strong></span>
        {:else}
          <span class="settings-hint">Moves to File recovery (undoable) · retains unique metadata.</span>
        {/if}
      </footer>
    {/if}
  </dialog>
</details>
<style>
  .dup-root{display:flex;flex-direction:column;gap:.5rem}
  .dup-topbar{display:flex;flex-wrap:wrap;align-items:center;justify-content:space-between;gap:.5rem;padding-bottom:.4rem;border-bottom:1px solid var(--line)}
  .dup-topbar-right{display:flex;flex-wrap:wrap;align-items:center;gap:.4rem}
  .dup-summary-pill{font-size:.86rem;padding:.3rem .65rem;border-radius:999px;background:var(--accent-soft);color:var(--text)}
  .review-choices{margin:0}
  .dup-exact-shell{display:flex;flex-direction:column;gap:.5rem}
  .dup-collapsible-strip{display:flex;flex-wrap:wrap;gap:.5rem;align-items:flex-start}
  .dup-inline-disclosure{border:1px solid var(--line);border-radius:8px;padding:.3rem .65rem;background:var(--background);font-size:.84rem}
  .dup-inline-disclosure[open]{width:100%;padding:.65rem .85rem}
  .dup-inline-disclosure > summary{cursor:pointer;font-weight:600;color:var(--muted)}
  .exact-filters{display:flex;flex-wrap:wrap;gap:.65rem;align-items:end;margin:.5rem 0 0;padding:.65rem .75rem;border:1px solid var(--line);border-radius:var(--radius);background:var(--surface)}
  .exact-filters label{display:flex;flex-direction:column;gap:.2rem;font-size:.84rem}
  .exact-filters label.dup-check{flex-direction:row;align-items:center;gap:.4rem;padding-bottom:.35rem}
  .dup-check{display:flex;align-items:flex-start;gap:.45rem;margin:.3rem 0;font-size:.86rem;cursor:pointer}
  .dup-check input{margin-top:.15rem;flex-shrink:0}
  .batch-items{max-height:18rem;overflow:auto;margin:.5rem 0 0}
  .dup-batch-toolbar{display:flex;flex-wrap:wrap;gap:.5rem;align-items:center;justify-content:space-between;margin:.5rem 0}
  .dup-batch-toolbar input[type="search"]{flex:1 1 220px;min-width:0}
  .dup-batch-row{align-items:center}
  .dup-batch-row.dup-excluded{opacity:.5}
  .dup-batch-thumb{width:48px;height:48px;object-fit:cover;border-radius:6px;border:1px solid var(--line);flex-shrink:0;background:var(--sidebar)}
  .dup-master-detail{display:grid;grid-template-columns:220px minmax(0,1fr);gap:.85rem;align-items:start}
  .dup-group-list{display:flex;flex-direction:column;gap:.3rem;max-height:calc(100dvh - 155px);overflow:auto;padding-right:.2rem}
  .exact-group{width:100%;margin:0;padding:.45rem .55rem;min-height:36px;display:flex;align-items:center;gap:.4rem;cursor:pointer;text-align:left;font-size:.84rem;border:1px solid var(--line);border-radius:8px;background:var(--surface);transition:border-color .12s,background .12s}
  .exact-group.active{border-color:var(--accent);background:var(--accent-soft)}
  .dup-row-idx{color:var(--muted);font-variant-numeric:tabular-nums;min-width:1.6rem}
  .dup-row-main{flex:1 1 auto;min-width:0;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
  .dup-row-pill{font-size:.74rem;font-weight:700;padding:2px 6px;border-radius:999px;background:var(--background);color:var(--muted)}
  .dup-row-pill.actionable{background:#dc2626;color:#fff}
  .dup-detail-pane{position:sticky;top:.35rem;min-width:0}
  .dup-stage-card{display:flex;flex-direction:column;gap:.65rem;padding:.75rem;border:1px solid var(--line);border-radius:12px;background:var(--background)}
  .dup-stage-head{display:flex;flex-wrap:wrap;align-items:center;justify-content:space-between;gap:.5rem}
  .dup-stage-title{display:flex;align-items:center;gap:.6rem;flex-wrap:wrap;font-size:.94rem}
  .dup-stage-title span{color:var(--muted);font-size:.86rem}
  .dup-empty-detail{text-align:center;padding:3rem 1.5rem}
  @media(max-width:860px){.dup-master-detail{grid-template-columns:minmax(0,1fr)}.dup-group-list{max-height:11rem}.dup-detail-pane{position:static}}
  .dup-mode-cards{display:grid;grid-template-columns:repeat(auto-fit,minmax(220px,1fr));gap:.5rem;margin-bottom:.5rem}
  .dup-mode-card{display:flex;flex-direction:column;gap:.2rem;text-align:left;padding:.65rem .75rem;border:1px solid var(--line);border-radius:var(--radius);background:var(--surface);cursor:pointer;transition:border-color .15s,background .15s}
  .dup-mode-card span{font-size:.82rem;color:var(--muted)}
  .dup-mode-card[aria-pressed="true"]{border-color:var(--accent);background:var(--accent-soft)}
  .duplicate-members{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,340px),1fr));gap:.85rem}
  article{border:3px solid var(--line);border-radius:12px;padding:.65rem;background:var(--surface);display:flex;flex-direction:column;gap:.45rem;overflow-wrap:anywhere}
  article.dup-keeper{border-color:#16a34a;box-shadow:0 0 0 2px color-mix(in srgb,#16a34a 20%,transparent)}
  article.dup-remove{border-color:#dc2626;box-shadow:0 0 0 2px color-mix(in srgb,#dc2626 16%,transparent)}
  .dup-card-bar{display:flex;align-items:center;justify-content:space-between;gap:.45rem;flex-wrap:wrap}
  .dup-member-img{width:100%;height:clamp(290px,50vh,620px);object-fit:contain;border-radius:8px;background:#0f141a;display:block}
  .dup-card-caption{display:flex;flex-direction:column;gap:2px;font-size:.82rem}
  .dup-card-caption strong{font-size:.86rem;word-break:break-word}
  .dup-card-caption span{color:var(--muted)}
  .dup-card-details{font-size:.8rem;color:var(--muted)}
  .dup-card-details > summary{cursor:pointer}
  .dup-decision-bar{display:flex;flex-wrap:wrap;align-items:center;gap:.75rem;padding:.75rem .85rem;border-radius:10px;background:var(--surface);border:1px solid var(--line)}
  .dup-advanced-details{font-size:.84rem;color:var(--muted);padding:.25rem .4rem}
  .dup-advanced-details > summary{cursor:pointer;font-weight:600}
  .dup-toast{margin:0;padding:.45rem .75rem;border-radius:8px;background:var(--accent-soft);font-size:.86rem}
</style>
