<script lang="ts">
  import {onMount,untrack} from 'svelte';
  import {APIError,type Client} from './api';
  import {formatBytes} from './format';
  import type {CollectionDTO,TakeoutPreviewDTO,TakeoutFileDTO,TakeoutChoiceDTO,MigrationDTO,MigrationDetailDTO,OperationRootDTO} from './contracts';
  export interface DetectTypes {
    ordinary: boolean;
    takeoutExtracted: boolean;
    takeoutZip: boolean;
    apple: boolean;
  }
  const allDetectTypes: DetectTypes = {ordinary:true,takeoutExtracted:true,takeoutZip:true,apple:true};
  let {client,onfailure,defaultOpen=false,refreshTrigger=0,detectTypes=allDetectTypes,onchanged}:{client:Client;onfailure:(cause:unknown)=>void;defaultOpen?:boolean;refreshTrigger?:number;detectTypes?:DetectTypes;onchanged?:()=>void|Promise<void>}=$props();
  // svelte-ignore state_referenced_locally
  let open=$state(defaultOpen),busy=$state(false),loadingCollections=$state(false),hasLoadedOnce=$state(false),error=$state(''),status=$state('');
  let scopes=$state<CollectionDTO[]>([]),roots=$state<OperationRootDTO[]>([]),selected=$state('');
  let files=$state<TakeoutFileDTO[]>([]),selection=$state<string[]>([]),choices=$state<TakeoutChoiceDTO[]>([]),next=$state(''),total=$state(0);
  // svelte-ignore state_referenced_locally
  let media=$state(''),sidecar=$state(''),mode=$state(defaultOpen?'managed':'reference'),destination=$state('');
  let defaultTagsInput=$state(''),defaultAlbum=$state('');
  let reviewApproved=$state(false),importApproved=$state(false),writeApproved=$state(false),applyApproved=$state(false),quickApproved=$state(false);
  let quickRunning=$state(false),quickStop=$state(false);
  let quickSelected=$state<string[]>([]),quickSelectionTouched=$state(false);
  let zipExtractStage=$state('');
  let lowSpaceWarning=$state<{message:string;targets:CollectionDTO[]}|null>(null);
  let quickProgress=$state<{folder:string;folderIndex:number;folderTotal:number;batch:number;batchTotal:number;imported:number;reused:number;totalPhotos:number;skippedBatches:number;done?:boolean;stopped?:boolean}|null>(null);
  function formatImportedWhen(iso:string):string{
    if(!iso)return '';
    const d=new Date(iso);
    if(Number.isNaN(d.getTime()))return iso;
    return new Intl.DateTimeFormat(undefined,{dateStyle:'medium',timeStyle:'short'}).format(d);
  }
  let preview=$state<TakeoutPreviewDTO|null>(null),prepared=$state<MigrationDTO|null>(null),result=$state<MigrationDetailDTO|null>(null);
  let mounted=false,generation=0,lastRefreshTrigger=0;
  let detailsEl=$state<HTMLDetailsElement|null>(null);
  function typeEnabled(kind:string):boolean{
    if(kind==='ordinary')return detectTypes.ordinary;
    if(kind==='google_photos_takeout'||kind==='ambiguous')return detectTypes.takeoutExtracted;
    if(kind==='google_photos_takeout_zip')return detectTypes.takeoutZip;
    if(kind==='apple'||kind==='photos'||kind==='iphoto'||kind==='aperture')return detectTypes.apple;
    return true;
  }
  const rootNames=$derived(new Map(roots.map(item=>[item.root.id,item.root.name])));
  function scopeRank(item:CollectionDTO):number{
    return (item.importedAt?4:0)+(item.state==='reviewed'?2:0)+(item.staged?0:1);
  }
  function dedupeTakeoutScopes(items:CollectionDTO[]):CollectionDTO[]{
    const byKey=new Map<string,CollectionDTO>();
    for(const item of items){
      let key:string;
      if(item.type==='google_photos_takeout_zip'){
        const base=item.path.split('/').pop()?.toLowerCase()??item.path.toLowerCase();
        key=`zip::${base}::${item.fingerprint||item.path}`;
      }else if(item.staged){
        // Collapse repeated private ZIP staging copies of the same Takeout path
        // (e.g. multiple aborted extractions) so the user doesn't see duplicate
        // "Takeout/Google Fotos" entries.
        key=`staged::${item.path.toLowerCase()}`;
      }else{
        key=`dir::${item.rootId}::${item.path.toLowerCase()}`;
      }
      const prev=byKey.get(key);
      if(!prev){
        byKey.set(key,item);
      }else{
        const nextBetter=scopeRank(item)>scopeRank(prev)||(scopeRank(item)===scopeRank(prev)&&(item.staged?Number(item.rootId)>Number(prev.rootId):item.path.length<prev.path.length));
        if(nextBetter)byKey.set(key,item);
      }
    }
    return [...byKey.values()];
  }
  const visibleScopes=$derived(scopes.filter(item=>typeEnabled(item.type)));
  const hiddenScopeCount=$derived(scopes.length-visibleScopes.length);
  const rawTakeoutScopes=$derived(visibleScopes.filter(item=>item.type==='google_photos_takeout'||item.type==='google_photos_takeout_zip'));
  const extractedTakeoutScopes=$derived(dedupeTakeoutScopes(visibleScopes.filter(item=>item.type==='google_photos_takeout'&&item.state!=='missing')));
  const zipTakeoutScopes=$derived(dedupeTakeoutScopes(visibleScopes.filter(item=>item.type==='google_photos_takeout_zip'&&item.state!=='missing')));
  const importableTakeoutScopes=$derived([...extractedTakeoutScopes,...zipTakeoutScopes]);
  const takeoutScopes=$derived(importableTakeoutScopes.length?importableTakeoutScopes:rawTakeoutScopes);
  const quickSelectedSet=$derived(new Set(quickSelected));
  const quickSelectedScopes=$derived(importableTakeoutScopes.filter(item=>quickSelectedSet.has(item.id)));
  const hasTrashTakeout=$derived(importableTakeoutScopes.some(item=>/(?:^|\/)(papierkorb|trash|bin)(?:\/|$)/i.test(item.path)));
  const alreadyImportedCount=$derived(importableTakeoutScopes.filter(item=>!!item.importedAt).length);
  function toggleQuickScope(id:string,checked:boolean):void{
    quickSelectionTouched=true;
    lowSpaceWarning=null;
    quickSelected=checked?[...new Set([...quickSelected,id])]:quickSelected.filter(item=>item!==id);
  }
  $effect(()=>{
    const ids=importableTakeoutScopes.map(item=>item.id);
    if(!quickSelectionTouched){
      // Uncheck already-imported ZIPs (SHA-256 verified) and already-imported
      // Takeout directories by default so users don't re-process completed sources.
      quickSelected=importableTakeoutScopes.filter(item=>!item.importedAt).map(item=>item.id);
    }else{
      const valid=new Set(ids);
      const pruned=quickSelected.filter(id=>valid.has(id));
      if(pruned.length!==quickSelected.length)quickSelected=pruned;
    }
  });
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
  async function refresh(silent=false){
    const epoch=generation;
    if(!silent)loadingCollections=true;
    try{
      const [collections,available]=await Promise.all([client.library.collections(),client.library.operationRoots()]);
      if(!mounted||epoch!==generation)return;
      scopes=collections.collections;roots=available.roots;hasLoadedOnce=true;
      if(!roots.some(item=>item.root.id===destination&&item.root.kind==='managed'&&item.root.active)){
        destination=roots.find(item=>item.root.default&&item.root.active)?.root.id??roots.find(item=>item.root.kind==='managed'&&item.root.active&&!item.root.forgotten)?.root.id??'';
      }
      if(!selected&&scopes.length===1)selected=scopes[0]!.id;
      const current=scopes.find(item=>item.id===selected);
      if(preview&&(!current||current.fingerprint!==preview.collection.fingerprint||current.state!=='reviewed'))invalidate();
    }finally{
      if(!silent)loadingCollections=false;
    }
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
    if(mounted&&epoch===generation&&open){result=value;applyApproved=false;status='Import accepted. Copy jobs and reports are available under recovery.';void onchanged?.()}
  }
  async function waitForMigration(runID:string):Promise<void>{
    const deadline=Date.now()+30*60*1000;
    while(mounted&&Date.now()<deadline){
      const detail=await client.library.migration(runID);
      const st=detail.run.state;
      if(st==='completed'||st==='completed_with_gaps')return;
      if(st==='needs_review'||st==='copying: needs_review'||st==='copying: failed'||st==='copying: cancelled'){
        throw Error(detail.run.detail||'Takeout import batch failed and needs review.');
      }
      await new Promise(resolve=>setTimeout(resolve,400));
    }
    if(mounted)throw Error('Current Takeout import batch is still running in the background. Wait for it to finish in Activity, then click Import again to resume.');
  }
  async function settlePendingMigration(namespace:string):Promise<void>{
    const existing=(await client.library.migrations()).runs.find(r=>r.library===namespace&&(r.state==='approved'||r.state==='needs_review'||r.state.startsWith('copying:')));
    if(!existing)return;
    if(existing.state==='needs_review'||existing.state==='copying: needs_review'){
      const ops=(await client.library.operations()).operations;
      const op=ops.find(o=>o.id===existing.id);
      if(op?.jobId){
        const jobDetail=await client.library.job(op.jobId);
        if(jobDetail.job.state==='failed'||jobDetail.job.state==='cancelled'){
          await client.library.controlJob(jobDetail.job.id,'retry',jobDetail.job.revision);
        }
      }
    }
    await waitForMigration(existing.id);
  }
  async function extractZipGroup(rootId:string,zipPaths:string[],ignoreSpaceWarning=false):Promise<CollectionDTO[]>{
    zipExtractStage=`Extracting & merging ${zipPaths.length} Takeout ZIP${zipPaths.length===1?'':'s'}…`;
    const res=await client.library.extractLocalTakeout({rootId,zipPaths,confirmed:true,ignoreSpaceWarning});
    zipExtractStage='Scanning merged Takeout for Google Photos collections…';
    const deadline=Date.now()+180000;
    while(mounted&&Date.now()<deadline){
      const jd=await client.library.job(res.job.id);
      if(!['queued','running','cancel_requested'].includes(jd.job.state))break;
      await new Promise(resolve=>setTimeout(resolve,400));
    }
    const latest=(await client.library.collections()).collections;
    scopes=latest;
    const stagedRootId=res.archive.rootId;
    return latest.filter(item=>item.rootId===stagedRootId&&item.type==='google_photos_takeout'&&item.state!=='missing');
  }
  async function quickImport(selectedTargets:CollectionDTO[],ignoreSpaceWarning=false):Promise<void>{
    if(!selectedTargets.length||!destination||!destinationApproved||(!quickApproved&&!ignoreSpaceWarning)||busy||quickRunning)return;
    quickRunning=true;quickStop=false;busy=true;error='';zipExtractStage='';lowSpaceWarning=null;
    let imported=0,reused=0,skippedBatches=0;
    const batchSize=50;
    try{
      // 1. If any selected items are local takeout-*.zip files, extract & merge
      //    each directory's ZIP parts into unified Takeout collections first.
      const targets:CollectionDTO[]=selectedTargets.filter(item=>item.type==='google_photos_takeout');
      const selectedZips=selectedTargets.filter(item=>item.type==='google_photos_takeout_zip');
      if(selectedZips.length){
        const byRoot=new Map<string,string[]>();
        for(const item of selectedZips){
          const list=byRoot.get(item.rootId)??[];
          list.push(item.path);
          byRoot.set(item.rootId,list);
        }
        for(const [rootId,zipPaths] of byRoot.entries()){
          if(!mounted||quickStop)break;
          const merged=await extractZipGroup(rootId,zipPaths,ignoreSpaceWarning);
          targets.push(...merged);
        }
        zipExtractStage='';
      }
      if(!targets.length){
        status='Extraction finished, but no Google Photos / Google Fotos collection with JSON metadata was found inside the selected ZIP(s).';
        return;
      }
      // 2. Auto-batch import every extracted & merged Takeout collection.
      for(let fi=0;fi<targets.length;fi++){
        if(!mounted||quickStop)break;
        // Re-fetch latest collection revisions in case folders were modified or
        // forgotten since the dialog opened.
        const freshList=(await client.library.collections()).collections;
        scopes=freshList;
        const fresh=freshList.find(item=>item.id===targets[fi]!.id&&item.state!=='missing');
        if(!fresh)continue;
        let current=fresh;
        quickProgress={folder:current.path||'(root)',folderIndex:fi+1,folderTotal:targets.length,batch:0,batchTotal:1,imported,reused,totalPhotos:0,skippedBatches};
        await settlePendingMigration(current.namespace);
        if(current.state!=='reviewed'){
          current=await client.library.reviewCollection({id:current.id,revision:current.revision,fingerprint:current.fingerprint,confirmed:true});
          scopes=scopes.map(item=>item.id===current.id?current:item);
        }
        // Paginate all supported image files in this Takeout collection,
        // skipping files already recorded as live managed imports so resuming
        // an interrupted folder jumps directly to unimported photos.
        const imagePaths:string[]=[];
        let cursor='';
        for(let pageIdx=0;pageIdx<2000;pageIdx++){
          if(!mounted||quickStop)break;
          const page=await client.library.takeoutFiles({id:current.id,after:cursor});
          for(const f of page.files){
            if(f.kind==='image'){
              if(f.imported)reused++;
              else imagePaths.push(f.path);
            }
          }
          quickProgress={folder:current.path||'(root)',folderIndex:fi+1,folderTotal:targets.length,batch:0,batchTotal:1,imported,reused,totalPhotos:imagePaths.length,skippedBatches};
          if(!page.next)break;
          cursor=page.next;
        }
        if(!mounted||quickStop)break;
        if(!imagePaths.length)continue;
        const batchTotal=Math.max(1,Math.ceil(imagePaths.length/batchSize));
        quickProgress={folder:current.path||'(root)',folderIndex:fi+1,folderTotal:targets.length,batch:0,batchTotal,imported,reused,totalPhotos:imagePaths.length,skippedBatches};
        for(let b=0;b<imagePaths.length;b+=batchSize){
          if(!mounted||quickStop)break;
          const chunk=imagePaths.slice(b,b+batchSize);
          const batchNum=Math.floor(b/batchSize)+1;
          quickProgress={folder:current.path||'(root)',folderIndex:fi+1,folderTotal:targets.length,batch:batchNum,batchTotal,imported,reused,totalPhotos:imagePaths.length,skippedBatches};
          let batchDone=false;
          for(let attempt=0;attempt<2&&!batchDone;attempt++){
            try{
              const prev=await client.library.previewTakeout({id:current.id,mode:'managed',selection:chunk,choices:[]});
              if(!prev.ready){skippedBatches++;batchDone=true;break}
              let prep:MigrationDTO;
              try{
                prep=await client.library.prepareTakeout({
                  id:current.id,
                  snapshot:prev.snapshot,
                  requestId:crypto.randomUUID(),
                  destinationRoot:destination,
                  defaultTags:parsedDefaultTags,
                  defaultAlbum:defaultAlbum.trim(),
                  confirmed:true,
                });
              }catch(prepErr){
                if(prepErr instanceof APIError&&prepErr.status===503&&(prepErr.message.includes('active import batch')||prepErr.message.includes('pending migration'))){
                  await settlePendingMigration(current.namespace);
                  prep=await client.library.prepareTakeout({
                    id:current.id,
                    snapshot:prev.snapshot,
                    requestId:crypto.randomUUID(),
                    destinationRoot:destination,
                    defaultTags:parsedDefaultTags,
                    defaultAlbum:defaultAlbum.trim(),
                    confirmed:true,
                  });
                }else{
                  throw prepErr;
                }
              }
              const applied=await client.library.applyMigration({id:prep.id,token:prep.token,confirmed:true});
              await waitForMigration(applied.run.id);
              imported+=prep.copies;
              reused+=prev.reused;
              batchDone=true;
            }catch(batchErr){
              // Self-heal transient 409 revision conflicts (e.g. concurrent root
              // update or background job advancing catalog revision) by retrying once.
              if(attempt===0&&batchErr instanceof APIError&&batchErr.status===409){
                await settlePendingMigration(current.namespace);
                continue;
              }
              throw batchErr;
            }
          }
          quickProgress={folder:current.path||'(root)',folderIndex:fi+1,folderTotal:targets.length,batch:batchNum,batchTotal,imported,reused,totalPhotos:imagePaths.length,skippedBatches};
          void onchanged?.();
        }
      }
      if(quickProgress){
        quickProgress={...quickProgress,done:!quickStop,stopped:quickStop};
      }
      status=quickStop
        ? `Takeout import stopped after current batch. Imported ${imported} new photos (${reused} duplicates skipped/reused).`
        : `Takeout import complete: ${imported} new photos copied into managed storage (${reused} duplicates skipped/reused)${skippedBatches?`, ${skippedBatches} batch(es) skipped`:''}. Your photos are now available in the library grid.`;
      quickApproved=false;
      await refresh();
      await onchanged?.();
    }catch(cause){
      if(mounted){
        if(cause instanceof APIError&&(cause.code==='insufficient_disk_space'||cause.status===507)){
          lowSpaceWarning={message:cause.message,targets:selectedTargets};
        }else{
          quickProgress=null;
          fail(cause);
        }
      }
    }finally{busy=false;quickRunning=false;quickStop=false;zipExtractStage=''}
  }
  $effect(()=>{
    const trigger=refreshTrigger;
    if(trigger&&trigger!==lastRefreshTrigger&&mounted&&open){
      lastRefreshTrigger=trigger;
      untrack(()=>{void act(refresh)});
    }
  });
  // Multi-GB Takeout ZIPs warm their SHA-256 checksums asynchronously on the
  // server so the list renders immediately. Quietly re-check once checksums warm.
  $effect(()=>{
    if(!mounted||!open||busy||!hasLoadedOnce)return;
    const hasUncheckedZips=zipTakeoutScopes.some(item=>!item.importedAt);
    if(!hasUncheckedZips)return;
    const delays=[3000,8000,16000,30000];
    const timers=delays.map(ms=>setTimeout(()=>{if(mounted&&open&&!busy)void refresh(true).catch(()=>{})},ms));
    return()=>{for(const t of timers)clearTimeout(t)};
  });
  onMount(()=>{
    mounted=true;
    if(defaultOpen){
      if(detailsEl)detailsEl.open=true;
      void act(refresh);
    }
    return()=>{mounted=false;generation++};
  });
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
    {#if loadingCollections || (open && !hasLoadedOnce)}
      <p role="status" class="settings-row-actions" style="margin:.25rem 0"><span class="settings-spinner" aria-hidden="true"></span><span>Loading detected Google Takeout folders and ZIPs…</span></p>
    {/if}
    <section class="settings-card">
      {#if takeoutScopes.length}
        <div class="settings-card-header" style="margin-bottom:.5rem">
          <div>
            <strong>{takeoutScopes.length} Google Takeout {takeoutScopes.length===1?'source':'sources'} detected</strong>
            <p class="settings-hint" style="margin:.15rem 0 0">Select any combination of extracted folders and/or <code>takeout-*.zip</code> files below to import them in one batch into managed storage.</p>
          </div>
          <span class="settings-badge ok">{quickSelectedScopes.length}/{importableTakeoutScopes.length} selected</span>
        </div>
        {#if importableTakeoutScopes.length}
          <div style="margin:.75rem 0;padding:.85rem;border:1px solid var(--line);border-radius:var(--radius);background:var(--surface)">
            <strong style="display:block;margin-bottom:.25rem">Quick import into managed storage (auto-batched)</strong>
            <p class="settings-hint" style="margin:0 0 .7rem">Extracts &amp; merges selected <code>takeout-*.zip</code> files, pairs <code>.json</code> metadata, skips exact SHA-256 duplicates automatically, and copies only new photos into managed storage.</p>

            <div style="margin-bottom:.75rem">
              <div class="settings-row-actions" style="justify-content:space-between;margin-bottom:.35rem">
                <span class="settings-hint" style="margin:0"><strong>1. Choose sources</strong> — {quickSelectedScopes.length} of {importableTakeoutScopes.length} selected</span>
                {#if importableTakeoutScopes.length>1}
                  <div class="settings-presets" style="margin:0">
                    {#if alreadyImportedCount>0}
                      <button type="button" class="quiet" disabled={busy} onclick={()=>{quickSelectionTouched=true;lowSpaceWarning=null;quickSelected=importableTakeoutScopes.filter(i=>!i.importedAt).map(i=>i.id)}}>Select new only</button>
                    {/if}
                    <button type="button" class="quiet" disabled={busy||quickSelectedScopes.length===importableTakeoutScopes.length} onclick={()=>{quickSelectionTouched=true;lowSpaceWarning=null;quickSelected=importableTakeoutScopes.map(i=>i.id)}}>Select all</button>
                    <button type="button" class="quiet" disabled={busy||quickSelectedScopes.length===0} onclick={()=>{quickSelectionTouched=true;lowSpaceWarning=null;quickSelected=[]}}>None</button>
                    {#if hasTrashTakeout}
                      <button type="button" class="quiet" disabled={busy} onclick={()=>{quickSelectionTouched=true;lowSpaceWarning=null;quickSelected=importableTakeoutScopes.filter(i=>!/(?:^|\/)(papierkorb|trash|bin)(?:\/|$)/i.test(i.path)).map(i=>i.id)}}>Exclude Trash</button>
                    {/if}
                  </div>
                {/if}
              </div>
              <ul class="settings-list" aria-label="Takeout folders to import" style="max-height:13rem;overflow:auto;margin:0">
                {#each importableTakeoutScopes as item(item.id)}
                  {@const parentName=rootNames.get(item.rootId)}
                  <li class="settings-row" style="padding:.4rem .6rem">
                    <label style="display:flex;align-items:center;gap:.45rem;margin:0;width:100%;cursor:pointer;flex-wrap:wrap">
                      <input type="checkbox" checked={quickSelectedSet.has(item.id)} disabled={busy} onchange={event=>toggleQuickScope(item.id,event.currentTarget.checked)}/>
                      <span style="flex:1;min-width:10rem;word-break:break-word">
                        {#if parentName&&!item.staged}<span style="opacity:.65">{parentName} / </span>{/if}{item.path||'(root)'}
                      </span>
                      {#if item.importedAt}
                        <span class="settings-badge ok" title={item.type==='google_photos_takeout_zip'?`SHA-256 matched previously imported Takeout ZIP (${item.importedAt})`:`Previously imported Takeout folder (${item.importedAt})${item.totalCount>0?` — ${item.importedCount.toLocaleString()} / ${item.totalCount.toLocaleString()} photos`:''}`}>
                          Imported · {formatImportedWhen(item.importedAt)}{#if item.totalCount>0} ({item.importedCount.toLocaleString()}/{item.totalCount.toLocaleString()}){/if}
                        </span>
                      {:else if item.importedCount>0}
                        <span class="settings-badge warn" title={`Partially imported: ${item.importedCount.toLocaleString()} of ${item.totalCount.toLocaleString()} photos are in managed storage. Leave checked to resume remaining photos.`}>
                          Partial · {item.importedCount.toLocaleString()}{#if item.totalCount>0} / {item.totalCount.toLocaleString()}{/if} imported
                        </span>
                      {/if}
                      <span class="settings-badge" class:ok={item.type==='google_photos_takeout'}>{item.type==='google_photos_takeout_zip'?'ZIP':item.staged?'staged ZIP':'folder'}</span>
                    </label>
                  </li>
                {/each}
              </ul>
              {#if alreadyImportedCount>0}
                <p class="settings-hint" style="margin:.35rem 0 0">
                  {alreadyImportedCount} {alreadyImportedCount===1?'source was':'sources were'} already imported and {alreadyImportedCount===1?'is':'are'} unchecked by default. Check manually to re-import (exact duplicates are still skipped).
                </p>
              {/if}
            </div>

            <span class="settings-hint" style="display:block;margin:0 0 .35rem"><strong>2. Destination &amp; options</strong></span>
            <div class="settings-form-grid">
              <label>Managed destination
                <select bind:value={destination} disabled={busy}>
                  <option value="">Choose managed folder…</option>
                  {#each managedRoots as item}<option value={item.root.id}>{item.root.name} · {item.writeApproved?'writes approved':'needs write consent'}</option>{/each}
                </select>
              </label>
              <label>Default tags (optional, comma-separated)<input bind:value={defaultTagsInput} placeholder="e.g. google-takeout, sophie" disabled={busy}/></label>
              <label>Default album (optional)<input bind:value={defaultAlbum} placeholder="e.g. Google Photos Import" maxlength="160" disabled={busy}/></label>
            </div>
            {#if destination&&!destinationApproved}
              <label><input type="checkbox" bind:checked={writeApproved} disabled={busy}/> Approve writes to this managed folder</label>
              <div class="settings-actions" style="margin-bottom:.5rem">
                <button type="button" class="quiet" disabled={busy||!writeApproved} onclick={()=>void act(async()=>{const root=roots.find(item=>item.root.id===destination)?.root;if(!root)throw Error('Managed root unavailable');await client.library.approveWrites({rootId:root.id,expectedRevision:root.revision,approved:true});writeApproved=false;await refresh()})}>Approve destination writes</button>
              </div>
            {/if}
            <label><input type="checkbox" bind:checked={quickApproved} disabled={busy}/> Approve evidence{#if quickSelectedScopes.some(i=>i.type==='google_photos_takeout_zip')}, extract &amp; merge selected ZIPs,{/if} and copy new photos from <strong>{quickSelectedScopes.length} selected source{quickSelectedScopes.length===1?'':'s'}</strong> into managed storage (originals stay untouched).</label>
            <div class="settings-actions">
              <button type="button" class="primary" disabled={busy||!quickSelectedScopes.length||!destination||!destinationApproved||!quickApproved} onclick={()=>void quickImport(quickSelectedScopes)}>
                Import {quickSelectedScopes.length} selected Takeout{quickSelectedScopes.length===1?'':'s'}
              </button>
              {#if quickRunning}
                <button type="button" class="quiet" disabled={quickStop} onclick={()=>{quickStop=true}}>{quickStop?'Stopping…':'Stop after current batch'}</button>
              {/if}
            </div>
            {#if lowSpaceWarning}
              <div role="alert" style="margin-top:.7rem;padding:.7rem .8rem;border:1px solid var(--warn, #d97706);border-radius:var(--radius);background:var(--bg)">
                <strong style="display:block;margin-bottom:.25rem">Low free disk space</strong>
                <p style="margin:0 0 .45rem;font-size:.9rem">{lowSpaceWarning.message}</p>
                <p class="settings-hint" style="margin:0 0 .55rem">ZIP extraction stages files temporarily before importing. If most photos are already in your library, duplicates are skipped via SHA-256 and won't copy extra files into managed storage. If the disk fills up mid-extraction, Piclib cleanly discards the temporary stage.</p>
                <div class="settings-actions" style="margin:0">
                  <button type="button" class="primary" disabled={busy} onclick={()=>{const t=lowSpaceWarning?.targets??quickSelectedScopes;void quickImport(t,true)}}>Proceed anyway</button>
                  <button type="button" class="quiet" disabled={busy} onclick={()=>{lowSpaceWarning=null}}>Cancel</button>
                </div>
              </div>
            {/if}
            {#if zipExtractStage}
              <p role="status" class="settings-row-actions" style="margin:.55rem 0 0"><span class="settings-spinner" aria-hidden="true"></span><span>{zipExtractStage}</span></p>
            {/if}
            {#if quickProgress}
              {#if quickProgress.done || quickProgress.stopped}
                <div class="job-success-box" role="status" style="margin-top:.7rem">
                  <div class="settings-row-actions" style="justify-content:space-between;width:100%">
                    <strong>{quickProgress.stopped?'Takeout import stopped':'✓ Takeout import complete'}</strong>
                    <button type="button" class="quiet" style="padding:2px 8px;min-height:24px;font-size:.8rem" onclick={()=>{quickProgress=null}}>Dismiss</button>
                  </div>
                  <p style="margin:.25rem 0 0;font-size:.9rem">
                    <strong>{quickProgress.imported.toLocaleString()}</strong> new photo{quickProgress.imported===1?'':'s'} imported · <strong>{quickProgress.reused.toLocaleString()}</strong> duplicate{quickProgress.reused===1?'':'s'} skipped{#if quickProgress.skippedBatches} · {quickProgress.skippedBatches} batch(es) skipped{/if}.
                  </p>
                  <p class="settings-hint" style="margin:.2rem 0 0">
                    {quickProgress.stopped?'Stopped cleanly after the last finished batch. Click Import again anytime to continue.':'All selected batches are finished — your photos are ready in the library grid.'}
                  </p>
                </div>
              {:else}
                <div style="margin-top:.6rem">
                  <progress class="job-progress-bar" value={quickProgress.batch} max={quickProgress.batchTotal}></progress>
                  <p class="settings-row-meta settings-row-actions" role="status" style="margin-top:.3rem">
                    <span class="settings-spinner" aria-hidden="true"></span>
                    {#if quickProgress.batch===0}
                      <span>Scanning folder {quickProgress.folderIndex}/{quickProgress.folderTotal}: <strong>{quickProgress.folder}</strong> ({quickProgress.totalPhotos.toLocaleString()} photos found so far…)</span>
                    {:else}
                      <span>Importing folder {quickProgress.folderIndex}/{quickProgress.folderTotal}: <strong>{quickProgress.folder}</strong> · Batch {quickProgress.batch}/{quickProgress.batchTotal} ({quickProgress.totalPhotos.toLocaleString()} photos) · {quickProgress.imported.toLocaleString()} imported, {quickProgress.reused.toLocaleString()} duplicates skipped</span>
                    {/if}
                  </p>
                </div>
              {/if}
            {/if}
          </div>
        {/if}
      {/if}
      <div style={takeoutScopes.length?'margin-top:.75rem;padding-top:.75rem;border-top:1px solid var(--line)':''}>
        {#if takeoutScopes.length}
          <strong style="display:block;font-size:.88rem;margin-bottom:.2rem">Single-collection inspection &amp; manual review (optional)</strong>
          <p class="settings-hint" style="margin:0 0 .45rem">Inspect evidence or resolve ambiguous JSON sidecars for one folder at a time. Does not affect the Quick import selection above.</p>
        {/if}
        <label>Detected collection<select bind:value={selected} onchange={changedScope} disabled={busy}><option value="">Choose collection</option>{#each visibleScopes as item(item.id)}<option value={item.id}>{item.path||'(root)'} · {item.type.replaceAll('_',' ')} · {item.state}{#if item.importedAt} · imported {formatImportedWhen(item.importedAt)}{/if}</option>{/each}</select></label>
        {#if hiddenScopeCount>0}<p class="settings-hint">{hiddenScopeCount} detected item{hiddenScopeCount===1?'':'s'} hidden by your auto-detect filter above.</p>{/if}
        {#if hasLoadedOnce&&!loadingCollections&&!visibleScopes.length}<p class="settings-hint">No matching Takeout collections detected yet. Scan a folder above or stage a ZIP, then click Refresh.</p>{/if}
      </div>
    </section>
    {#if scope}
      <section class="settings-card">
        <div class="settings-card-header">
          <div>
            <h4>{scope.path||'(root collection)'}</h4>
            <p>{scope.type.replaceAll('_',' ')}{#if scope.staged} · Private ZIP stage{/if}{#if scope.importedAt} · Already imported {formatImportedWhen(scope.importedAt)}{/if}</p>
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
          <p class="settings-hint" style="margin-top:.5rem">Detected Google Takeout ZIP archive (<code>{scope.path}</code>). Select it (along with any sibling <code>takeout-*.zip</code> parts) in <strong>Quick import into managed storage</strong> above to extract, merge, and import automatically.</p>
        {:else if scope.type==='ambiguous'}
          <p class="settings-hint" style="margin-top:.5rem">No paired <code>.json</code> sidecars were found inside <code>{scope.path}</code>. In multi-part Google Takeouts, Google often splits <code>.jpg</code> files and their <code>.json</code> sidecars into different <code>Takeout N</code> folders — merge the <code>Google Fotos</code> / <code>Google Photos</code> folders into one directory and rescan to pair them.</p>
        {:else}
          <p class="settings-hint">Unsupported or changed collection boundary. Supported sibling folders remain independent.</p>
        {/if}
      </section>
    {/if}
  </div>
</details>
{/if}
