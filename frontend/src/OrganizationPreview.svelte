<script lang="ts">
  import {onMount,untrack} from 'svelte';
  import {APIError,type Client} from './api';
  import {formatBytes} from './format';
  import type {OrganizationCommand,OrganizationResult,RootDTO} from './contracts';
  let {client,photos,onfailure,onrecovery}:{client:Client;photos:string[];onfailure:(cause:unknown)=>void;onrecovery?:()=>void}=$props();
  let roots=$state<RootDTO[]>([]),root=$state(''),prefix=$state('Organized'),labelOriginal=$state(false),busy=$state(false),error=$state(''),status=$state(''),plan=$state<OrganizationResult|null>(null),stale=$state(false);
  let saved:OrganizationCommand|null=null,mounted=false,selectionStamp='';
  let mode=$state('copy'),approved=$state(false),moveApproved=$state(false),requestID='',filterText=$state('');
  const filteredItems=$derived.by(()=>{
    const items=plan?.items??[];
    const q=filterText.trim().toLowerCase();
    if(!q)return items;
    return items.filter(it=>it.source.toLowerCase().includes(q)||it.destination.toLowerCase().includes(q)||it.fileId.toLowerCase().includes(q));
  });
  const blockingCount=$derived((plan?.errors.length??0)+(plan?.items.reduce((n,it)=>n+it.errors.length,0)??0));
  function fail(cause:unknown):void{if(!mounted)return;error=cause instanceof Error?cause.message:String(cause);onfailure(cause)}
  function changed():void{approved=false;moveApproved=false;requestID='';if(plan){stale=true;status='Inputs changed. Generate a new preview; the previous preview is not current.'}}
  async function refreshRoots():Promise<void>{try{const result=await client.library.roots();if(mounted){roots=result.roots.filter(x=>x.active&&x.kind==='managed');if(!root)root=roots.find(x=>x.default)?.id??roots[0]?.id??''}}catch(cause){fail(cause)}}
  async function preview(recheck=false):Promise<void>{
    if(busy)return;busy=true;error='';status='';approved=false;moveApproved=false;requestID='';
    const input=recheck&&saved&&plan?{...saved,token:plan.token}:{photos:[...photos],files:[],rootId:root,prefix,labelOriginal,token:''};
    try{
      const result=await client.library.organization(input,recheck);
      if(mounted){plan=result;saved={...input,token:''};stale=photos.join(',')!==input.photos.join(',');status=stale?'Selection changed during inspection; generate a new preview.':recheck?'Preview rechecked: snapshot and observed constraints still match. No files were changed.':'Read-only preview generated. Recheck before relying on it; it expires in 10 minutes.'}
    }catch(cause){fail(cause);if(cause instanceof APIError&&cause.status===409){stale=true;status='Preview is stale or no longer inspectable. Generate a new preview.'}}
    finally{busy=false}
  }
  async function apply():Promise<void>{
    if(!saved||!plan||!approved||stale||mode==='move'&&!moveApproved)return;
    busy=true;error='';if(!requestID)requestID=crypto.randomUUID();
    try{const op=await client.library.applyOrganization({preview:{...saved,token:plan.token},requestId:requestID,mode,confirmed:true,retireUnmanaged:false});status=`Verified ${mode} queued: ${op.id}. Track or undo it under recovery.`;stale=true;approved=false;moveApproved=false}
    catch(cause){fail(cause)}finally{busy=false}
  }
  $effect(()=>{const stamp=photos.join(',');untrack(()=>{if(stamp!==selectionStamp){selectionStamp=stamp;if(mounted)changed()}})});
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
        <div class="org-kpi"><span>Files</span><strong>{plan.items.length}</strong></div>
        <div class="org-kpi"><span>Total size</span><strong>{formatBytes(plan.requiredBytes)}</strong></div>
        <div class="org-kpi"><span>Free space</span><strong>{formatBytes(plan.availableBytes)}</strong></div>
        <div class="org-kpi" class:ok={blockingCount===0&&!stale} class:warn={blockingCount>0||stale}>
          <span>Status</span><strong>{stale?'Stale':blockingCount===0?'Ready':`${blockingCount} issues`}</strong>
        </div>
      </div>
      {#if plan.errors.length}
        <div class="org-alert">{#each plan.errors as issue}<p style="margin:.15rem 0">{issue}</p>{/each}</div>
      {/if}
      {#if plan.warnings.length}
        <details class="org-notes">
          <summary>Notes ({plan.warnings.length})</summary>
          {#each plan.warnings as warning}<p class="settings-hint" style="margin:.2rem 0">{warning}</p>{/each}
        </details>
      {/if}
      {#if client.canEdit}
        <div class="org-execute">
          <div class="org-mode-row">
            <label style="flex:1 1 240px">Operation
              <select bind:value={mode} onchange={()=>{approved=false;moveApproved=false;requestID=''}}>
                <option value="copy">Verified copy (keep source in place)</option>
                {#if client.isOwner}<option value="move">Verified move (move to destination; old copy kept in recovery)</option>{/if}
              </select>
            </label>
            <button type="button" class="quiet" disabled={busy||stale} onclick={()=>void preview(true)}>Recheck preview without changing files</button>
          </div>
          <label class="org-check"><input type="checkbox" bind:checked={approved}/> I approve the listed source, destination, and sidecar files.</label>
          {#if mode==='move'}
            <label class="org-check"><input type="checkbox" bind:checked={moveApproved}/> I approve retiring the old source paths into root-local recovery after verification (undoable).</label>
          {/if}
          {#if !plan.canApply}
            <p class="settings-hint" style="margin:.2rem 0">Blocked until destination write consent is enabled in <strong>Sources → File recovery</strong> (then click Recheck).</p>
          {/if}
          <div class="org-actions">
            <button class="primary org-submit" disabled={busy||stale||!plan.canApply||!approved||mode==='move'&&!moveApproved} onclick={()=>void apply()}>Approve verified {mode}</button>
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
          <details class="org-item" class:has-error={item.errors.length>0}>
            <summary>
              <div class="org-paths">
                <span class="org-from" title={item.source}>{item.source}</span>
                <span class="org-to" title={item.destination}>→ {item.destination||'No safe destination'}</span>
              </div>
              <span class="settings-badge" class:ok={item.errors.length===0} class:warn={item.errors.length>0}>
                {item.errors.length===0?formatBytes(item.bytes):`${item.errors.length} ${item.errors.length===1?'issue':'issues'}`}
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
  .org-execute{border-top:1px solid var(--line);padding-top:.65rem;display:flex;flex-direction:column;gap:.45rem}
  .org-mode-row{display:flex;flex-wrap:wrap;gap:.5rem;align-items:flex-end}
  .org-mode-row label{display:flex;flex-direction:column;gap:.2rem;font-size:.86rem}
  .org-notes{font-size:.84rem;color:var(--muted)}
  .org-notes > summary{cursor:pointer;font-weight:600}
  .org-list-head{display:flex;flex-wrap:wrap;align-items:center;justify-content:space-between;gap:.5rem;border-top:1px solid var(--line);padding-top:.65rem;font-size:.88rem}
  .org-list-head input[type="search"]{flex:0 1 210px;padding:5px 8px;font-size:.84rem}
  .org-list{max-height:22rem;overflow:auto;display:flex;flex-direction:column;gap:.35rem;padding-right:.2rem}
  .org-item{border:1px solid var(--line);border-radius:8px;padding:.45rem .65rem;background:var(--surface)}
  .org-item.has-error{border-color:#dc2626}
  .org-item > summary{display:flex;align-items:center;justify-content:space-between;gap:.5rem;cursor:pointer;list-style:none}
  .org-item > summary::-webkit-details-marker{display:none}
  .org-paths{display:flex;flex-direction:column;gap:2px;min-width:0;flex:1 1 auto;font-size:.82rem}
  .org-from{color:var(--muted);overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
  .org-to{font-weight:600;word-break:break-word}
  .org-item-detail{margin-top:.45rem;padding-top:.45rem;border-top:1px solid var(--line);font-size:.8rem}
  .org-status{margin:0;padding:.45rem .7rem;border-radius:8px;background:var(--accent-soft);font-size:.85rem}
  .org-alert{margin:0;padding:.45rem .7rem;border-radius:8px;border:1px solid #dc2626;background:color-mix(in srgb,#dc2626 10%,var(--surface));font-size:.85rem}
</style>
