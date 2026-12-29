<script lang="ts">
  import {onMount,untrack} from 'svelte';
  import {APIError,type Client} from './api';
  import {formatBytes} from './format';
  import type {OperationDTO,OrganizationCommand,OrganizationResult,RootDTO} from './contracts';
  let {client,photos,onfailure,onrecovery,oncompleted}:{client:Client;photos:string[];onfailure:(cause:unknown)=>void;onrecovery?:()=>void;oncompleted?:()=>void}=$props();
  let roots=$state<RootDTO[]>([]),root=$state(''),prefix=$state(''),labelOriginal=$state(false),busy=$state(false),error=$state(''),status=$state(''),plan=$state<OrganizationResult|null>(null),stale=$state(false);
  let saved:OrganizationCommand|null=null,mounted=false,selectionStamp='';
  let mode=$state<'move'|'copy'>('move'),approved=$state(false),requestID='',filterText=$state('');
  let activeOp=$state<OperationDTO|null>(null),opStartedAt=$state(0),opMode=$state<'move'|'copy'>('move'),nowMs=$state(0);
  const opRunning=$derived(!!activeOp&&(activeOp.state==='queued'||activeOp.state==='running'));
  const opPercent=$derived(activeOp&&activeOp.total>0?Math.min(100,Math.round((activeOp.processed/activeOp.total)*100)):0);
  const opEta=$derived.by(()=>{
    if(!opRunning||!activeOp||activeOp.processed<=0||activeOp.total<=activeOp.processed||!opStartedAt)return '';
    const elapsedSec=(Math.max(nowMs,Date.now())-opStartedAt)/1000;
    if(elapsedSec<1.5)return '';
    const remainingSec=Math.ceil((elapsedSec/activeOp.processed)*(activeOp.total-activeOp.processed));
    if(remainingSec<60)return `~${remainingSec}s remaining`;
    const mins=Math.floor(remainingSec/60),secs=remainingSec%60;
    return secs>0?`~${mins}m ${secs}s remaining`:`~${mins}m remaining`;
  });
  const filteredItems=$derived.by(()=>{
    const items=plan?.items??[];
    const q=filterText.trim().toLowerCase();
    if(!q)return items;
    return items.filter(it=>it.source.toLowerCase().includes(q)||it.destination.toLowerCase().includes(q)||it.fileId.toLowerCase().includes(q));
  });
  const blockingCount=$derived((plan?.errors.length??0)+(plan?.items.reduce((n,it)=>n+it.errors.length,0)??0));
  const inPlaceCount=$derived(plan?.items.filter(it=>it.alreadyInPlace).length??0);
  const toChangeCount=$derived((plan?.items.length??0)-inPlaceCount);
  const hasUnmanagedSource=$derived.by(()=>{
    if(!plan)return false;
    const managedIds=new Set(roots.map(r=>r.id));
    return plan.items.some(it=>!it.alreadyInPlace&&!managedIds.has(it.rootId));
  });
  const canMove=$derived(client.isOwner&&!hasUnmanagedSource);
  const statusLabel=$derived.by(()=>{
    if(activeOp){
      if(opRunning)return opMode==='move'?'Moving…':'Copying…';
      if(activeOp.state==='completed')return 'Done ✓';
      if(activeOp.state==='needs_review')return 'Needs review';
    }
    if(stale)return 'Stale';
    if(blockingCount>0)return `${blockingCount} issues`;
    if(toChangeCount===0)return 'All in place';
    return 'Ready';
  });
  function fail(cause:unknown):void{if(!mounted)return;error=cause instanceof Error?cause.message:String(cause);onfailure(cause)}
  function changed():void{approved=false;requestID='';if(plan&&!activeOp){stale=true;status='Inputs changed. Generate a new preview; the previous preview is not current.'}}
  async function refreshRoots():Promise<void>{try{const result=await client.library.roots();if(mounted){roots=result.roots.filter(x=>x.active&&x.kind==='managed');if(!root)root=roots.find(x=>x.default)?.id??roots[0]?.id??''}}catch(cause){fail(cause)}}
  async function preview(recheck=false):Promise<void>{
    if(busy||opRunning)return;busy=true;error='';status='';approved=false;requestID='';activeOp=null;
    const input=recheck&&saved&&plan?{...saved,token:plan.token}:{photos:[...photos],files:[],rootId:root,prefix,labelOriginal,token:''};
    try{
      const result=await client.library.organization(input,recheck);
      if(mounted){
        plan=result;saved={...input,token:''};stale=photos.join(',')!==input.photos.join(',');
        const managedIds=new Set(roots.map(r=>r.id));
        const allManaged=result.items.every(it=>it.alreadyInPlace||managedIds.has(it.rootId));
        mode=client.isOwner&&allManaged?'move':'copy';
        status=stale?'Selection changed during inspection; generate a new preview.':recheck?'Preview rechecked: snapshot and observed constraints still match. No files were changed.':'Read-only preview generated. Recheck before relying on it; it expires in 10 minutes.';
      }
    }catch(cause){fail(cause);if(cause instanceof APIError&&cause.status===409){stale=true;status='Preview is stale or no longer inspectable. Generate a new preview.'}}
    finally{busy=false}
  }
  async function apply():Promise<void>{
    if(!saved||!plan||!approved||stale||opRunning)return;
    const effectiveMode=canMove?mode:'copy';
    busy=true;error='';if(!requestID)requestID=crypto.randomUUID();
    try{
      const op=await client.library.applyOrganization({preview:{...saved,token:plan.token},requestId:requestID,mode:effectiveMode,confirmed:true,retireUnmanaged:false});
      activeOp=op;opMode=effectiveMode;opStartedAt=Date.now();nowMs=opStartedAt;
      approved=false;stale=false;
      status='';
    }catch(cause){fail(cause)}finally{busy=false}
  }
  // Calmly poll operation progress every 1.2s while a move/copy is active.
  $effect(()=>{
    const id=activeOp?.id;
    if(!mounted||!id||!opRunning)return;
    const timer=setInterval(()=>{
      nowMs=Date.now();
      void client.library.operations().then(list=>{
        if(!mounted||activeOp?.id!==id)return;
        const found=list.operations.find(o=>o.id===id);
        if(!found)return;
        activeOp=found;
        if(found.state==='completed'){
          status=`Verified ${opMode} completed (${found.processed} / ${found.total} files).`;
          oncompleted?.();
        }else if(found.state==='needs_review'){
          error=found.error||`Verified ${opMode} paused and needs review in File recovery.`;
        }
      }).catch(()=>{});
    },1200);
    return()=>clearInterval(timer);
  });
  $effect(()=>{const stamp=photos.join(',');untrack(()=>{if(stamp!==selectionStamp){selectionStamp=stamp;if(mounted&&!opRunning)changed()}})});
  onMount(()=>{mounted=true;void refreshRoots();return()=>{mounted=false}});
</script>
<details open class="org-root">
  <summary class="org-summary">Organization and naming preview ({photos.length} selected photos)</summary>
  <p class="settings-hint org-lead">Read-only preview (up to 100 photos / 500 files). Root write consent and explicit approval are required before any copy or move.</p>
  {#if error}<p role="alert" class="org-alert">{error}</p>{/if}
  {#if status}<p role="status" class="org-status">{status}</p>{/if}
  <form class="org-card" onsubmit={event=>{event.preventDefault();void preview()}}>
    <fieldset disabled={busy} class="org-fieldset"><legend class="sr-only">Read-only destination inspection</legend>
      <div class="org-grid">
        <label>Destination root
          <select bind:value={root} onchange={changed} required>
            <option value="" disabled>Select an authorized root</option>
            {#each roots as item}<option value={item.id}>{item.name} ({item.id})</option>{/each}
          </select>
        </label>
        <label>Relative destination folder
          <input bind:value={prefix} oninput={changed} placeholder="Blank = base folder (YYYY/YYYY-MM/)"/>
        </label>
      </div>
      <div class="org-presets" role="group" aria-label="Destination folder presets">
        <span class="settings-hint">Folder:</span>
        <button type="button" class="quiet" aria-pressed={prefix===''} onclick={()=>{prefix='';changed()}}>Base folder (YYYY/YYYY-MM)</button>
        <button type="button" class="quiet" aria-pressed={prefix==='Organized'} onclick={()=>{prefix='Organized';changed()}}>Organized/</button>
        <label class="org-check" style="margin-left:auto"><input type="checkbox" bind:checked={labelOriginal} onchange={changed}/> Label original v1</label>
      </div>
      <div class="org-actions">
        <button class="primary" disabled={!root||photos.length===0||photos.length>100}>Generate organization preview</button>
        <button type="button" class="quiet" onclick={()=>void refreshRoots()}>Refresh authorized destinations</button>
      </div>
    </fieldset>
  </form>
  {#if plan}
    <section class="org-card org-plan" aria-label="Organization preview results">
      <div class="org-kpi-row">
        <div class="org-kpi"><span>To organize</span><strong>{toChangeCount}{#if inPlaceCount>0} <small class="settings-hint">({inPlaceCount} in place)</small>{/if}</strong></div>
        <div class="org-kpi"><span>Total size</span><strong>{formatBytes(plan.requiredBytes)}</strong></div>
        <div class="org-kpi"><span>Free space</span><strong>{formatBytes(plan.availableBytes)}</strong></div>
        <div class="org-kpi" class:ok={(activeOp?.state==='completed')||(!activeOp&&blockingCount===0&&!stale&&toChangeCount>0)} class:warn={(!activeOp&&(blockingCount>0||stale))||activeOp?.state==='needs_review'}>
          <span>Status</span><strong>{statusLabel}</strong>
        </div>
      </div>
      {#if activeOp}
        <div class="org-progress-card" class:done={activeOp.state==='completed'} class:failed={activeOp.state==='needs_review'} role="status" data-org-progress>
          <div class="org-progress-head">
            {#if opRunning}
              <span class="settings-spinner" aria-hidden="true"></span>
              <strong>{opMode==='move'?'Moving files':'Copying files'}… {activeOp.processed} / {activeOp.total} ({opPercent}%){#if opEta} · {opEta}{/if}</strong>
            {:else if activeOp.state==='completed'}
              <strong>{opMode==='move'?'Move complete':'Copy complete'} — {activeOp.processed} / {activeOp.total} files verified</strong>
            {:else}
              <strong>{opMode==='move'?'Move needs review':'Copy needs review'} ({activeOp.processed} / {activeOp.total})</strong>
            {/if}
            {#if onrecovery}
              <button type="button" class="quiet" style="margin-left:auto" onclick={onrecovery}>Open File recovery</button>
            {/if}
          </div>
          {#if opRunning}
            {#if activeOp.total>0}
              <progress class="job-progress-bar" value={activeOp.processed} max={activeOp.total} aria-label="Organization operation progress"></progress>
            {:else}
              <progress class="job-progress-bar" aria-label="Organization operation running"></progress>
            {/if}
          {/if}
        </div>
      {/if}
      {#if plan.errors.length}
        <div class="org-alert">{#each plan.errors as issue}<p style="margin:.15rem 0">{issue}</p>{/each}</div>
      {/if}
      {#if plan.warnings.length}
        <details class="org-notes">
          <summary>Notes ({plan.warnings.length})</summary>
          {#each plan.warnings as warning}<p class="settings-hint" style="margin:.2rem 0">{warning}</p>{/each}
        </details>
      {/if}
      {#if client.canEdit && !activeOp}
        <div class="org-execute">
          <div class="org-mode-row">
            <div class="org-mode-group" role="group" aria-label="Move or copy mode">
              {#if canMove}
                <button type="button" class="org-mode-btn" aria-pressed={mode==='move'} onclick={()=>{mode='move';approved=false;requestID=''}}>
                  <strong>Move files</strong>
                  <span>Removes old path &amp; empty folders (undoable)</span>
                </button>
              {/if}
              <button type="button" class="org-mode-btn" aria-pressed={!canMove||mode==='copy'} onclick={()=>{mode='copy';approved=false;requestID=''}}>
                <strong>Copy files</strong>
                <span>Keeps old path in place</span>
              </button>
            </div>
            <button type="button" class="quiet" disabled={busy||stale} onclick={()=>void preview(true)}>Recheck preview without changing files</button>
          </div>
          <label class="org-check">
            <input type="checkbox" bind:checked={approved}/>
            {#if canMove && mode==='move'}
              I approve moving {toChangeCount} {toChangeCount===1?'file':'files'} to the listed paths (old source paths removed; originals kept in File recovery for undo).
            {:else}
              I approve copying {toChangeCount} {toChangeCount===1?'file':'files'} to the listed paths.
            {/if}
          </label>
          {#if !plan.canApply}
            <p class="settings-hint" style="margin:.2rem 0">{toChangeCount===0?'All selected files are already at their exact destination paths.':'Blocked until destination write consent is enabled in File recovery (then click Recheck).'}</p>
          {/if}
          <div class="org-actions">
            <button class="primary org-submit" disabled={busy||stale||!plan.canApply||!approved} onclick={()=>void apply()}>Approve verified {canMove?mode:'copy'}</button>
            {#if onrecovery}
              <button type="button" class="quiet" onclick={onrecovery}>Open File recovery</button>
            {/if}
          </div>
        </div>
      {/if}
      <div class="org-list-head">
        <strong>Planned file paths ({filteredItems.length} / {plan.items.length})</strong>
        {#if plan.items.length > 5}
          <input type="search" bind:value={filterText} placeholder="Filter paths…" aria-label="Filter planned file paths"/>
        {/if}
      </div>
      <div class="org-list">
        {#each filteredItems as item(item.fileId)}
          <details class="org-item" class:has-error={item.errors.length>0} class:in-place={item.alreadyInPlace}>
            <summary>
              <div class="org-paths">
                <span class="org-from" title={item.source}>{item.source}</span>
                <span class="org-to" title={item.destination}>{item.alreadyInPlace?'Already at destination':`→ ${item.destination||'No safe destination'}`}</span>
              </div>
              <span class="settings-badge" class:ok={item.errors.length===0} class:warn={item.errors.length>0}>
                {item.errors.length>0?`${item.errors.length} ${item.errors.length===1?'issue':'issues'}`:item.alreadyInPlace?'In place':formatBytes(item.bytes)}
              </span>
            </summary>
            <div class="org-item-detail">
              <p class="settings-hint">File {item.fileId} · Photo {item.photoId} / v{item.versionId} · root {item.rootId} · precision {item.precision}</p>
              <p class="settings-hint">SHA-256 <code>{item.sha256}</code> ({formatBytes(item.bytes)})</p>
              {#if item.sidecarSource}<p class="settings-hint">XMP: {item.sidecarSource} → {item.sidecarDestination} ({formatBytes(item.sidecarBytes)})</p>{/if}
              {#each item.errors as issue}<p role="alert" style="margin:.2rem 0">{issue}</p>{/each}
              {#each item.warnings as warning}<p class="settings-hint" style="margin:.2rem 0">{warning}</p>{/each}
            </div>
          </details>
        {/each}
      </div>
    </section>
  {/if}
</details>
<style>
  .org-root{display:flex;flex-direction:column;gap:.65rem}
  .org-summary{font-weight:600;cursor:pointer}
  .org-lead{margin:0}
  .org-card{border:1px solid var(--line);border-radius:10px;padding:.85rem;background:var(--background);display:flex;flex-direction:column;gap:.65rem}
  .org-fieldset{border:0;padding:0;margin:0;display:flex;flex-direction:column;gap:.6rem}
  .org-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(200px,1fr));gap:.65rem}
  .org-grid label{display:flex;flex-direction:column;gap:.25rem;font-size:.86rem}
  .org-presets{display:flex;flex-wrap:wrap;align-items:center;gap:.35rem}
  .org-check{display:flex;align-items:flex-start;gap:.45rem;font-size:.86rem;cursor:pointer}
  .org-check input{margin-top:.15rem;flex-shrink:0}
  .org-actions{display:flex;flex-wrap:wrap;gap:.5rem;align-items:center}
  .org-submit{min-height:42px;padding:9px 18px;font-weight:700}
  .org-kpi-row{display:grid;grid-template-columns:repeat(auto-fit,minmax(110px,1fr));gap:.5rem}
  .org-kpi{padding:.5rem .65rem;border:1px solid var(--line);border-radius:8px;background:var(--surface);display:flex;flex-direction:column;gap:2px}
  .org-kpi span{font-size:.76rem;color:var(--muted)}
  .org-kpi strong{font-size:.98rem}
  .org-kpi.ok{border-color:#16a34a}
  .org-kpi.warn{border-color:#d97706}
  .org-progress-card{display:flex;flex-direction:column;gap:.45rem;padding:.7rem .85rem;border:1.5px solid var(--accent);border-radius:10px;background:var(--surface)}
  .org-progress-card.done{border-color:#16a34a;background:color-mix(in srgb,#16a34a 10%,var(--surface))}
  .org-progress-card.failed{border-color:#dc2626;background:color-mix(in srgb,#dc2626 10%,var(--surface))}
  .org-progress-head{display:flex;align-items:center;gap:.55rem;flex-wrap:wrap;font-size:.9rem}
  .org-execute{border-top:1px solid var(--line);padding-top:.65rem;display:flex;flex-direction:column;gap:.55rem}
  .org-mode-row{display:flex;flex-wrap:wrap;gap:.5rem;align-items:center;justify-content:space-between}
  .org-mode-group{display:flex;flex-wrap:wrap;gap:.5rem;flex:1 1 280px}
  .org-mode-btn{margin:0;flex:1 1 150px;display:flex;flex-direction:column;align-items:flex-start;gap:2px;padding:.55rem .75rem;border:2px solid var(--line);border-radius:10px;background:var(--surface);text-align:left;cursor:pointer}
  .org-mode-btn span{font-size:.78rem;color:var(--muted);font-weight:400}
  .org-mode-btn[aria-pressed="true"]{border-color:var(--accent);background:var(--accent-soft)}
  .org-notes{font-size:.84rem;color:var(--muted)}
  .org-notes > summary{cursor:pointer;font-weight:600}
  .org-list-head{display:flex;flex-wrap:wrap;align-items:center;justify-content:space-between;gap:.5rem;border-top:1px solid var(--line);padding-top:.65rem;font-size:.88rem}
  .org-list-head input[type="search"]{flex:0 1 210px;padding:5px 8px;font-size:.84rem}
  .org-list{max-height:22rem;overflow:auto;display:flex;flex-direction:column;gap:.35rem;padding-right:.2rem}
  .org-item{border:1px solid var(--line);border-radius:8px;padding:.45rem .65rem;background:var(--surface)}
  .org-item.has-error{border-color:#dc2626}
  .org-item.in-place{opacity:.72}
  .org-item > summary{display:flex;align-items:center;justify-content:space-between;gap:.5rem;cursor:pointer;list-style:none}
  .org-item > summary::-webkit-details-marker{display:none}
  .org-paths{display:flex;flex-direction:column;gap:2px;min-width:0;flex:1 1 auto;font-size:.82rem}
  .org-from{color:var(--muted);overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
  .org-to{font-weight:600;word-break:break-word}
  .org-item-detail{margin-top:.45rem;padding-top:.45rem;border-top:1px solid var(--line);font-size:.8rem}
  .org-status{margin:0;padding:.45rem .7rem;border-radius:8px;background:var(--accent-soft);font-size:.85rem}
  .org-alert{margin:0;padding:.45rem .7rem;border-radius:8px;border:1px solid #dc2626;background:color-mix(in srgb,#dc2626 10%,var(--surface));font-size:.85rem}
</style>
