<script lang="ts">
  import {onMount,untrack} from 'svelte';
  import {APIError,type Client} from './api';
  import type {OrganizationCommand,OrganizationResult,RootDTO} from './contracts';
  let {client,photos,onfailure}:{client:Client;photos:string[];onfailure:(cause:unknown)=>void}=$props();
  let roots=$state<RootDTO[]>([]),root=$state(''),prefix=$state('Organized'),labelOriginal=$state(false),busy=$state(false),error=$state(''),status=$state(''),plan=$state<OrganizationResult|null>(null),stale=$state(false);
  let saved:OrganizationCommand|null=null,mounted=false,selectionStamp='';
  let mode=$state('copy'),approved=$state(false),moveApproved=$state(false),requestID='';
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
<details>
  <summary>Organization and naming preview ({photos.length} selected photos)</summary>
  <p>Preview is read-only. All non-retired files across every selected photo version and representation are included, up to 100 photos / 500 files. Execution needs separate write consent under verified imports/recovery, a current preview and explicit approval. Sources are not overwritten or permanently deleted.</p>
  {#if error}<p role="alert">{error}</p>{/if}
  {#if status}<p role="status">{status}</p>{/if}
  <form onsubmit={event=>{event.preventDefault();void preview()}}>
    <fieldset disabled={busy}><legend>Read-only destination inspection</legend>
      <label>Destination root<select bind:value={root} onchange={changed} required><option value="" disabled>Select an authorized root</option>{#each roots as item}<option value={item.id}>{item.name} ({item.id})</option>{/each}</select></label>
      <label>Relative destination folder<input bind:value={prefix} oninput={changed} placeholder="Organized (no directories will be created)"/></label>
      <label><input type="checkbox" bind:checked={labelOriginal} onchange={changed}/> Explicitly label the original version v1</label>
      <button disabled={!root||photos.length===0||photos.length>100}>Generate organization preview</button>
      <button type="button" onclick={()=>void refreshRoots()}>Refresh authorized destinations</button>
    </fieldset>
  </form>
  {#if plan}
    <section aria-label="Organization preview results">
      <p>Catalog snapshot {plan.revision}; destination root {plan.destinationRoot}; expires {plan.expires}. Full-copy requirement {plan.requiredBytes} bytes; currently available {plan.availableBytes} bytes. {stale?'STALE / NOT CURRENT':''}</p>
      {#each plan.errors as issue}<p role="alert">{issue}</p>{/each}
      {#each plan.warnings as warning}<p>{warning}</p>{/each}
      <button disabled={busy||stale} onclick={()=>void preview(true)}>Recheck preview without changing files</button>
      {#if client.canEdit}
      <label>Operation<select bind:value={mode} onchange={()=>{approved=false;moveApproved=false;requestID=''}}><option value="copy">Verified copy (keep source in place)</option>{#if client.isOwner}<option value="move">Verified move (retain source in root-local recovery)</option>{/if}</select></label>
      <label><input type="checkbox" bind:checked={approved}/> I approve the exact listed source, destination and sidecar bytes.</label>
      {#if mode==='move'}<label><input type="checkbox" bind:checked={moveApproved}/> I separately approve source retirement after every destination verifies, with originals retained for conditional restore.</label>{/if}
      <button disabled={busy||stale||!plan.canApply||!approved||mode==='move'&&!moveApproved} onclick={()=>void apply()}>Approve verified {mode}</button>
      {#if !plan.canApply}<p>Execution blocked until destination write consent and all planning checks pass; recheck after approving root writes.</p>{/if}
      {/if}
      {#each plan.items as item(item.fileId)}
        <details><summary>File {item.fileId}: {item.source} → {item.destination||'No safe destination'} ({item.errors.length} blocking issues)</summary>
          <p>Photo {item.photoId}, version {item.versionId}, representation {item.representationId}, source root {item.rootId}; precision {item.precision}. Destination: {item.destination}.</p>
          <p>Observed SHA-256: {item.sha256}. {item.bytes} bytes. Source signature: <code>{item.signature}</code></p>
          {#if item.sidecarSource}<p>Unchanged XMP: {item.sidecarSource} → {item.sidecarDestination}; {item.sidecarBytes} bytes; signature <code>{item.sidecarSignature}</code></p>{/if}
          {#each item.errors as issue}<p role="alert">{issue}</p>{/each}
          {#each item.warnings as warning}<p>{warning}</p>{/each}
        </details>
      {/each}
    </section>
  {/if}
</details>
