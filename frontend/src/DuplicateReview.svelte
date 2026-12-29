<script lang="ts">
  import Icon from './Icon.svelte';
  import {APIError,type Client} from './api';
  import {formatBytes,parseMinMiBToBytes} from './format';
  import type {ExactGroupDTO,ExactSummaryDTO,ExactMemberDTO,DuplicateComparison,DuplicateCleanupCommand,BatchCleanupPreviewDTO,BatchDuplicateCleanupCommand,BrowseItem,RootDTO} from './contracts';
  import {groupBatchItemsByFolderPair} from './duplicateTriage';
  import SimilarityReview from './SimilarityReview.svelte';
  let {client,active=false,onfailure,onchanged,onrecovery=()=>{},onversions=()=>{},selected=[]}:{client:Client;active?:boolean;onfailure:(cause:unknown)=>void;onchanged:()=>void;onrecovery?:()=>void;onversions?:()=>void;selected?:BrowseItem[]}=$props();
  let mode=$state('exact'),loaded=$state(false),previewErrors=$state<string[]>([]);
  let detailsEl=$state<HTMLDetailsElement|null>(null),batchDetailsEl=$state<HTMLDetailsElement|null>(null);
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
    busy=true;error='';changed();clearBatch();members=[];hash='';keeper='';remove='';kept=null;previewErrors=[];
    try{
      void loadRoots();
      const useAfter=sort==='sha256_asc'?after:'';
      const reqOffset=sort==='sha256_asc'?0:nextOffset;
      const p=await client.library.exactCopies({after:useAfter,sha256:'',offset:reqOffset,expectedRevision:(useAfter||reqOffset>0)?revision:'',sort,managedOnly,rootId,pathPrefix:pathPrefix.trim(),minBytes:minBytesValue()});
      groups=p.groups;summary=p.summary;revision=p.revision;groupMore=p.more;groupOffset=reqOffset;loaded=true;
      if(batchDetailsEl&&p.summary.totalGroups>0&&Number(p.summary.actionableManagedBytes)>0){
        batchDetailsEl.open=true;
      }
    }
    catch(cause){fail(cause)}finally{busy=false}
  }
  async function inspect(selected:string,at=0):Promise<void>{
    busy=true;error='';changed();previewErrors=[];
    try{const p=await client.library.exactCopies({after:'',sha256:selected,offset:at,expectedRevision:revision,sort:'',managedOnly:false,rootId:'',pathPrefix:'',minBytes:''});hash=selected;offset=at;members=p.members;revision=p.revision;more=p.more;remove='';if(at===0){kept=p.members.find(m=>m.status==='present'&&m.rootStatus==='available')??null;keeper=kept?.fileId??''}}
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
  <summary class="dup-root-summary">Duplicates and related editions</summary>
  <nav class="settings-presets review-choices" aria-label="Related photo review">
    <button type="button" class="quiet" data-review-mode="exact" aria-pressed={mode==='exact'} onclick={()=>mode='exact'}>Exact copies{#if summary&&loaded} ({summary.totalGroups}){/if}</button>
    <button type="button" class="quiet" data-review-mode="similar" aria-pressed={mode==='similar'} onclick={()=>mode='similar'}>Similar photos</button>
    <button type="button" class="quiet" data-review-mode="versions" disabled={!client.canEdit&&!selected.length} onclick={onversions}>Versions</button>
  </nav>
  <details class="settings-disclosure"><summary>Exact copies, similar photos or versions?</summary><p class="settings-hint">Exact copies have identical file content. Similar photos are suggestions to compare. Versions are editions you deliberately group; none of these decisions grants filesystem write access.</p></details>
  <div hidden={mode!=='exact'} data-exact-review class="settings-stack" style="margin-top:.75rem">
  <section class="settings-card">
    <div class="settings-card-header">
      <div>
        <h3>Exact content copies</h3>
        <p>Equal size and full SHA-256 group files, not photos. RAW/JPEG representations and v1/v2 remain distinct. A suggested keeper is not removal permission.</p>
      </div>
      <button class="quiet" disabled={busy} onclick={()=>void load()}><Icon name="refresh"/>Refresh exact-copy groups</button>
    </div>
    {#if summary && loaded}
      <div class="dup-kpi-grid" data-exact-summary>
        <div class="dup-kpi"><span>Duplicate groups</span><strong>{summary.totalGroups.toLocaleString()}</strong></div>
        <div class="dup-kpi"><span>Extra copies</span><strong>{summary.totalExtraCopies.toLocaleString()}</strong></div>
        <div class="dup-kpi"><span>Total duplicate size</span><strong>{formatBytes(summary.totalReclaimableBytes)}</strong></div>
        <div class="dup-kpi accent"><span>Actionable (managed)</span><strong>{formatBytes(summary.actionableManagedBytes)}</strong></div>
      </div>
    {/if}
    <fieldset class="exact-filters" disabled={busy}>
      <legend>Rank and filter exact-copy groups</legend>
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
  </section>
  {#if client.isOwner}
    <details class="settings-disclosure" data-batch-cleanup-planner bind:this={batchDetailsEl}>
      <summary>Batch cleanup planner (preview before queuing)</summary>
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
  {#if busy}<p role="status" class="settings-row-actions"><span class="settings-spinner" aria-hidden="true"></span><span>Reading the current review…</span></p>{/if}
  {#if loaded&&!busy&&!error&&!groups.length}<p class="settings-hint">No exact-copy groups on this catalog page. Similar photos and RAW/JPEG pairs are reviewed separately.</p>{/if}
  {#if groups.length}
    <div class="dup-master-detail">
      <div class="dup-group-pane">
        <div class="settings-list dup-group-list" role="list" aria-label="Exact duplicate groups">
          {#each groups as g(g.sha256)}
            <button class="exact-group settings-row" class:active={hash===g.sha256} disabled={busy} aria-pressed={hash===g.sha256} onclick={()=>void inspect(g.sha256)}>
              <div class="settings-row-main" style="text-align:left">
                <strong>{g.copies} identical file locations</strong> · {formatBytes(g.bytes)} per file · <strong>{formatBytes(g.reclaimableBytes)}</strong> duplicate bytes
                <p class="settings-row-meta">{g.actionableCopies > 0 ? `${g.actionableCopies} actionable managed copy(s)` : 'Read-only / unavailable copies'} · Same file content. No automatic removal.</p>
                <span class="sr-only">SHA-256 {g.sha256}</span>
              </div>
              <div class="settings-row-actions">
                <span class="settings-badge" class:ok={g.actionableCopies>0}>{g.actionableCopies>0?`${g.actionableCopies} actionable`:'read-only'}</span>
              </div>
            </button>
          {/each}
        </div>
        {#if (sort!=='sha256_asc' && groupOffset>0) || groupMore}
          <div class="settings-actions">
            {#if sort!=='sha256_asc' && groupOffset>0}<button class="quiet" disabled={busy} onclick={()=>void load('',Math.max(0,groupOffset-50))}><Icon name="previous"/>Previous exact groups</button>{/if}
            {#if groupMore}<button class="quiet" disabled={busy} onclick={()=>void load(sort==='sha256_asc'?(groups.at(-1)?.sha256??''):'',groupOffset+50)}><Icon name="next"/>Next exact groups</button>{/if}
          </div>
        {/if}
      </div>
      <div class="dup-detail-pane">
        {#if !hash}
          <section class="settings-card dup-empty-detail">
            <h4>Select a duplicate group to inspect</h4>
            <p class="settings-hint">Click any group on the left to compare copies side by side, or use the <strong>Batch cleanup planner</strong> above to deduplicate many groups at once.</p>
          </section>
        {:else}
    <section class="settings-card">
      <div class="settings-card-header">
        <div>
          <h4>Inspecting duplicate group{#if activeGroupIndex>=0} ({activeGroupIndex+1} of {groups.length}){/if}</h4>
          <p>Locations {offset+1}–{offset+members.length}.{#if kept}{' '}Chosen keeper: <strong>{kept.path}</strong>.{/if}</p>
        </div>
        {#if activeGroupIndex>=0 && groups.length>1}
          <div class="settings-row-actions">
            <button type="button" class="quiet" disabled={busy||activeGroupIndex<=0} onclick={()=>inspectNeighbor(-1)}>← Previous group</button>
            <button type="button" class="quiet" disabled={busy||activeGroupIndex>=groups.length-1} onclick={()=>inspectNeighbor(1)}>Next group →</button>
          </div>
        {/if}
      </div>
      <details class="settings-disclosure"><summary>Exact-group identity &amp; keeper strategy</summary><p class="settings-hint">SHA-256 {hash}. Keeper order: present, no extraction warnings, user preference, RAW availability, preserved metadata. Identical bytes have equal resolution; extraction warnings require review. Presence is revalidated at execution.</p>{#if kept}<p class="settings-hint">Chosen keeper across location pages: {kept.path} · file {kept.fileId}</p>{/if}</details>
      <div class="duplicate-members" style="margin-top:.75rem">
        {#each members as m(m.fileId)}
          <article class:dup-keeper={keeper===m.fileId} class:dup-remove={remove===m.fileId}>
            <div class="settings-card-header" style="margin-bottom:.4rem">
              <strong style="font-size:.9rem">{m.path}</strong>
              {#if keeper===m.fileId}<span class="settings-badge ok">Keeper</span>{:else if remove===m.fileId}<span class="settings-badge warn">Retire</span>{/if}
            </div>
            {#if m.status!=='present'||m.rootStatus!=='available'}<p role="status">Preview unavailable: {m.status} · source {m.rootStatus}. Reconnect or rescan this source before proceeding.</p>
            {:else if previewErrors.includes(m.fileId)}<p role="alert">Preview unavailable or changed. Reopen this exact group to retry; no substitute image is shown.</p>
            {:else}<img class="dup-member-img" loading="lazy" src={`/api/v1/media/files/${encodeURIComponent(m.fileId)}/preview?revision=${encodeURIComponent(m.sourceRevision)}`} alt={`Exact copy: ${m.path}`} onerror={()=>previewErrors=[...new Set([...previewErrors,m.fileId])]}/>{/if}
            <p class="settings-row-meta">{m.rootName} ({m.rootKind}) · {m.rootStatus} · {m.status}<br/>{m.format.toUpperCase()} · {m.width}×{m.height} · v{m.version}</p>
            <details class="settings-disclosure"><summary>File identity &amp; keeper evidence</summary><p class="settings-hint">Photo {m.photoId} / version {m.versionId} / {m.role} · root {m.rootId} · file {m.fileId}</p>{#each m.reasons as reason}<p class="settings-hint">{reason}</p>{/each}</details>
            <label class="dup-check"><input type="radio" name="duplicate-keeper" value={m.fileId} bind:group={keeper} disabled={busy||m.status!=='present'||m.rootStatus!=='available'} onchange={()=>{changed();kept=m;keeper=m.fileId}}/> {client.isOwner?'Keep this file':'Comparison target'}</label>
            <label class="dup-check"><input type="radio" name="duplicate-remove" value={m.fileId} bind:group={remove} disabled={busy||m.status!=='present'||m.rootStatus!=='available'||m.fileId===keeper} onchange={changed}/> {client.isOwner?'Review this exact copy for recovery-area retirement':'Comparison source'}</label>
          </article>
        {/each}
      </div>
      {#if offset>0||more}
        <div class="settings-actions">
          {#if offset>0}<button class="quiet" disabled={busy} onclick={()=>void inspect(hash,Math.max(0,offset-100))}><Icon name="previous"/>Previous locations</button>{/if}
          {#if more}<button class="quiet" disabled={busy} onclick={()=>void inspect(hash,offset+100)}><Icon name="next"/>Next locations</button>{/if}
        </div>
      {/if}
      <div class="settings-actions">
        <button class="quiet" disabled={busy||!keeper||!remove||keeper===remove} onclick={()=>void compare()}>{client.isOwner?'Compare metadata before cleanup':'Compare metadata'}</button>
      </div>
      {#if comparison}
        <div class="settings-card" style="margin-top:.75rem">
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
        <div style="margin-top:.75rem;padding-top:.75rem;border-top:1px solid var(--line)">
          <p class="settings-hint">Cleanup requires current write approval for the removed file's root in the recovery panel, and current read access to the keeper. Both current files are fully hashed again. No permanent deletion or space reclamation occurs. Sidecars, comments, albums and metadata remain attached to their original photo; compare/export unique information first.</p>
          <label class="dup-check"><input type="checkbox" bind:checked={byteCompare} onchange={()=>pending=null} disabled={busy}/> Also compare current files byte-for-byte</label>
          <label class="dup-check"><input type="checkbox" bind:checked={approved} disabled={busy}/> Approve moving only the selected exact file into its source root's recovery area</label>
          <label class="dup-check"><input type="checkbox" bind:checked={versionApproved} disabled={busy}/> Separately approve this file removal even if it belongs to an accepted version; version grouping alone never makes it disposable</label>
          <p class="settings-hint">Unmanaged copies can be compared and organized in the catalog, but never retired. Import selected discoveries into managed storage first.</p>
          <div class="settings-actions">
            <button class="primary" disabled={busy||!keeper||!remove||keeper===remove||!approved||!versionApproved||previewErrors.includes(keeper)||previewErrors.includes(remove)||members.find(x=>x.fileId===remove)?.rootKind!=='managed'} onclick={()=>void cleanup()}>Retire approved exact copy to recovery</button>
          </div>
        </div>
      {/if}
    </section>
        {/if}
      </div>
    </div>
  {/if}
  </div>
  <div hidden={mode!=='similar'}><SimilarityReview {client} {selected} {onfailure} {onchanged}/></div>
  {#if client.isOwner}<div class="settings-actions"><button class="quiet" data-duplicate-recovery onclick={onrecovery}>Open File recovery</button></div>{/if}
  {#if message}<p role="status">{message}</p>{/if}
  {#if error}<p role="alert">{error} Refresh the review after a catalog/source conflict; never force a stale plan.</p>{/if}
</details>
<style>
  .dup-root-summary{cursor:pointer;font-weight:600;margin-bottom:.25rem}
  .review-choices{margin-block:.65rem}
  .dup-kpi-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(130px,1fr));gap:.5rem;margin-bottom:.75rem}
  .dup-kpi{padding:.6rem .75rem;border:1px solid var(--line);border-radius:var(--radius);background:var(--surface);display:flex;flex-direction:column;gap:.15rem}
  .dup-kpi span{font-size:.78rem;color:var(--muted)}
  .dup-kpi strong{font-size:1.05rem}
  .dup-kpi.accent{border-color:color-mix(in srgb,var(--accent) 45%,var(--line));background:color-mix(in srgb,var(--accent-soft) 45%,var(--surface))}
  .exact-filters{display:flex;flex-wrap:wrap;gap:.65rem;align-items:end;margin:0;padding:.65rem .75rem;border:1px solid var(--line);border-radius:var(--radius);background:var(--surface)}
  .exact-filters legend{font-size:.82rem;color:var(--muted);padding:0 .25rem}
  .exact-filters label{display:flex;flex-direction:column;gap:.2rem;font-size:.86rem}
  .exact-filters label.dup-check{flex-direction:row;align-items:center;gap:.4rem;padding-bottom:.35rem}
  .dup-check{display:flex;align-items:flex-start;gap:.45rem;margin:.35rem 0;font-size:.88rem;cursor:pointer}
  .dup-check input{margin-top:.15rem;flex-shrink:0}
  .batch-items{max-height:18rem;overflow:auto;margin:.5rem 0 0}
  .dup-batch-toolbar{display:flex;flex-wrap:wrap;gap:.5rem;align-items:center;justify-content:space-between;margin:.5rem 0}
  .dup-batch-toolbar input[type="search"]{flex:1 1 220px;min-width:0}
  .dup-batch-row{align-items:center}
  .dup-batch-row.dup-excluded{opacity:.5}
  .dup-batch-thumb{width:48px;height:48px;object-fit:cover;border-radius:6px;border:1px solid var(--line);flex-shrink:0;background:var(--sidebar)}
  .dup-master-detail{display:grid;grid-template-columns:minmax(260px,.9fr) minmax(320px,1.3fr);gap:1rem;align-items:start}
  .dup-group-list{max-height:70vh;overflow:auto;padding-right:.2rem}
  .dup-detail-pane{position:sticky;top:.5rem;min-width:0}
  .dup-empty-detail{text-align:center;padding:2rem 1.25rem}
  @media(max-width:920px){.dup-master-detail{grid-template-columns:minmax(0,1fr)}.dup-group-list{max-height:22rem}.dup-detail-pane{position:static}}
  .dup-mode-cards{display:grid;grid-template-columns:repeat(auto-fit,minmax(220px,1fr));gap:.5rem;margin-bottom:.5rem}
  .dup-mode-card{display:flex;flex-direction:column;gap:.2rem;text-align:left;padding:.65rem .75rem;border:1px solid var(--line);border-radius:var(--radius);background:var(--surface);cursor:pointer;transition:border-color .15s,background .15s}
  .dup-mode-card span{font-size:.82rem;color:var(--muted)}
  .dup-mode-card[aria-pressed="true"]{border-color:var(--accent);background:var(--accent-soft)}
  .exact-group{width:100%;cursor:pointer;text-align:left;transition:border-color .15s,background .15s}
  .exact-group.active{border-color:var(--accent);background:var(--accent-soft)}
  .duplicate-members{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,260px),1fr));gap:1rem}
  .dup-member-img{width:100%;max-height:220px;object-fit:contain;border-radius:8px;background:var(--sidebar);margin-bottom:.4rem}
  article{border:1px solid var(--line);border-radius:var(--radius);padding:.85rem;background:var(--surface);overflow-wrap:anywhere}
  article.dup-keeper{border-color:color-mix(in srgb,#24653e 60%,var(--line))}
  article.dup-remove{border-color:color-mix(in srgb,#bc804e 65%,var(--line))}
</style>
