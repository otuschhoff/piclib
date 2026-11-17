<script lang="ts">
  import {onMount} from 'svelte';
  import type {Client} from './api';
  import type {FileDTO,MetadataSyncDTO} from './contracts';
  let {client,photo,initialFile,onfailure}:{client:Client;photo:string;initialFile:string;onfailure:(cause:unknown)=>void}=$props();
  let file=$state(''),files=$state<FileDTO[]>([]),jpeg=$state(false),description=$state(true),rating=$state(true),tags=$state(true),date=$state(false),location=$state(false),provenance=$state(true),newFullFilename=$state(false);
  onMount(()=>{file=initialFile});
  let busy=$state(false),error=$state(''),status=$state(''),plan=$state<MetadataSyncDTO|null>(null),stale=$state(false),confirmed=$state(false),conflictsConfirmed=$state(false),jpegConsent=$state(false);
  function stamp():string{return JSON.stringify({file,jpeg,description,rating,tags,date,location,provenance,newFullFilename})}
  function changed():void{stale=true;confirmed=false;conflictsConfirmed=false;jpegConsent=false}
  function fail(cause:unknown):void{error=cause instanceof Error?cause.message:String(cause);onfailure(cause)}
  async function loadFiles():Promise<void>{
    if(busy)return;busy=true;error='';
    try{files=(await client.library.files(photo)).files}catch(cause){fail(cause)}finally{busy=false}
  }
  async function preview():Promise<void>{
    if(busy||!file)return;busy=true;error='';status='';confirmed=false;conflictsConfirmed=false;jpegConsent=false;
    const snapshot=stamp();
    try{
      const result=await client.library.metadataSyncPreview({requestId:crypto.randomUUID(),file,jpeg,description,rating,tags,date,location,provenance,newFullFilename,orientation:false});
      plan=result;stale=snapshot!==stamp();
      status=stale?'Inputs changed during inspection. Generate a fresh preview.':'Read-only conflict preview ready. No files have been created or changed.';
    }catch(cause){fail(cause)}finally{busy=false}
  }
  async function apply():Promise<void>{
    if(!plan||stale||!confirmed||!conflictsConfirmed||plan.jpeg&&!jpegConsent)return;
    busy=true;error='';
    try{
      const op=await client.library.metadataSyncApply({id:plan.id,token:plan.token,confirmed,conflictsConfirmed,jpegConsent,orientationConsent:false});
      status=`Verified metadata operation ${op.id}: ${op.state}. Inspect recovery checkpoints or request conditional undo under verified file recovery.`;
      stale=true;confirmed=false;conflictsConfirmed=false;jpegConsent=false;
    }catch(cause){fail(cause)}finally{busy=false}
  }
</script>
<details data-metadata-sync>
  <summary>Conflict-aware XMP / JPEG metadata synchronization</summary>
  <p>Photo {photo}. Scans never write sidecars. Preview effective metadata for the chosen file/version, then choose which catalog fields may replace corresponding XMP properties. Unknown namespaces and fields remain preserved. Comments, albums, face names/regions and vectors are not automatically embedded.</p>
  {#if error}<p role="alert">{error}</p>{/if}
  {#if status}<p role="status">{status}</p>{/if}
  <fieldset disabled={busy} onchange={changed}>
    <legend>Read-only synchronization preview</legend>
    <label>File ID<input bind:value={file} oninput={changed}/></label>
    <button onclick={()=>void loadFiles()}>Load this photo's physical versions</button>
    {#if files.length}
      <label>Physical file<select bind:value={file}>{#each files as item}<option value={item.id}>{item.id}: {item.path} · {item.format} · {item.status}</option>{/each}</select></label>
    {/if}
    <label><input type="checkbox" bind:checked={jpeg}/> Optional JPEG container XMP update (ORF is never writable)</label>
    <label><input type="checkbox" bind:checked={description}/> Caption / description</label>
    <label><input type="checkbox" bind:checked={rating}/> Rating</label>
    <label><input type="checkbox" bind:checked={tags}/> Tags</label>
    <label><input type="checkbox" bind:checked={date}/> Capture date (preserving known precision, without inventing timezone)</label>
    <label><input type="checkbox" bind:checked={location}/> Explicitly include latitude / longitude</label>
    <label><input type="checkbox" bind:checked={provenance}/> Piclib library/photo/version/representation identifiers</label>
    <label><input type="checkbox" bind:checked={newFullFilename}/> If a conventional stem sidecar is ambiguous, explicitly use a distinct full-filename sidecar and leave the conventional file untouched. Ambiguous equivalent full-filename files still block execution.</label>
    <p>Unchecked or unset catalog fields leave corresponding XMP values untouched. To keep an external value, uncheck its field and generate a new preview. To change catalog values, use the metadata editor before generating the preview.</p>
    <button disabled={!file} onclick={()=>void preview()}>Preview metadata conflicts without writing</button>
  </fieldset>
  {#if plan}
    <section aria-label="Metadata synchronization conflict preview">
      <p>Target {plan.target}, root {plan.root}. {stale?'STALE / NOT CURRENT':''} Expires {plan.expires}.</p>
      <p>Original image SHA-256 {plan.originalHash}; current target {plan.existingHash||'new sidecar'}; proposed {plan.newHash} ({plan.newBytes} bytes).</p>
      <p>External baseline changed: {plan.externalChanged?'yes':'no / no previous baseline'}. Selected catalog fields changed: {plan.catalogChanged?'yes':'no / no previous baseline'}.</p>
      <h4>Current known XMP values</h4><pre>{plan.current}</pre>
      <h4>Proposed known XMP values</h4><pre>{plan.proposed}</pre>
      {#if plan.jpeg}<h4>Preserved legacy EXIF values (not rewritten)</h4><pre>{plan.legacy}</pre>{/if}
      {#each plan.warnings as warning}<p>{warning}</p>{/each}
      {#if !plan.writeApproved}<p>File writes require an explicitly managed root and separate write consent under verified file recovery, followed by a fresh preview. Unmanaged discoveries stay read-only; import a managed copy first.</p>{/if}
      <label><input type="checkbox" bind:checked={confirmed}/> I approve this exact target and the listed selected-field changes, including retaining the original/replaced sidecar in root-local recovery.</label>
      <label><input type="checkbox" bind:checked={conflictsConfirmed}/> I reviewed current/proposed values, external-baseline changes and competing legacy EXIF. The selected catalog fields win; unchecked fields remain external.</label>
      {#if plan.jpeg}<label><input type="checkbox" bind:checked={jpegConsent}/> I separately approve backed-up JPEG replacement. EXIF/MakerNotes, ICC and compressed image data stay unchanged; user fields are written to XMP only.</label>{/if}
      <button disabled={busy||stale||!plan.writeApproved||!confirmed||!conflictsConfirmed||plan.jpeg&&!jpegConsent} onclick={()=>void apply()}>Approve recoverable metadata synchronization</button>
    </section>
  {/if}
</details>
