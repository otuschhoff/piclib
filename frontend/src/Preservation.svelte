<script lang="ts">
  import type {Client} from './api';
  import type {PreservationDTO,PortableExportDTO,BackupVerificationDTO,SourceVerificationsDTO,PreservationArtifactsDTO} from './contracts';
  let {client,photos,onfailure}:{client:Client;photos:string[];onfailure:(cause:unknown)=>void}=$props();
  let consent=$state(false),biometrics=$state(false),busy=$state(false),error=$state(''),backup=$state<PreservationDTO|null>(null);
  let scope=$state('preferred'),versions=$state(''),comments=$state(false),history=$state(false),tags=$state(true),location=$state(false),people=$state(false),albums=$state(false),relationships=$state(false),sidecars=$state(false),originalMetadataConsent=$state(false);
  let exportBusy=$state(false),exportResult=$state<PortableExportDTO|null>(null),requestID=$state(''),verification=$state<BackupVerificationDTO|null>(null),samples=$state<SourceVerificationsDTO|null>(null);
  let selectionStamp='';
  let artifacts=$state<PreservationArtifactsDTO|null>(null),artifactConfirmed=$state(false);
  function fail(cause:unknown):void{error=cause instanceof Error?cause.message:String(cause);onfailure(cause)}
  function newSnapshot():void{requestID=''}
  async function loadArtifacts():Promise<void>{
    error='';
    try{artifacts=await client.library.preservationArtifacts()}catch(cause){fail(cause)}
  }
  async function deleteArtifact(kind:string,id:string):Promise<void>{
    if(!artifactConfirmed||busy||exportBusy)return;busy=true;error='';
    try{
      await client.library.deletePreservationArtifact({kind,id,confirmed:artifactConfirmed});
      if(kind==='backup'&&backup?.id===id){backup=null;verification=null}
      if(kind==='export'&&exportResult?.id===id){exportResult=null;requestID=''}
      artifactConfirmed=false;await loadArtifacts();
    }catch(cause){fail(cause)}finally{busy=false}
  }
  async function inspectExport(id:string):Promise<void>{
    if(exportBusy)return;exportBusy=true;error='';
    try{exportResult=await client.library.portableExport(id)}catch(cause){fail(cause)}finally{exportBusy=false}
  }
  async function resumeExport():Promise<void>{
    if(!exportResult||exportBusy||!originalMetadataConsent)return;exportBusy=true;error='';
    try{exportResult=await client.library.resumePortableExport(exportResult.id,{originalMetadataConsent})}catch(cause){fail(cause)}finally{exportBusy=false}
  }
  async function startExport():Promise<void>{
    if(exportBusy)return;exportBusy=true;error='';
    const next=photos.join(',');if(next!==selectionStamp){selectionStamp=next;newSnapshot()}
    if(!requestID)requestID=crypto.randomUUID();
    try{exportResult=await client.library.exportPortable({requestId:requestID,photos:[...photos],scope,versions:scope==='selected'?versions.split(/[\s,]+/).filter(Boolean):[],comments,history,tags,location,people,albums,relationships,sidecars,originalMetadataConsent})}
    catch(cause){fail(cause)}finally{exportBusy=false}
  }
  async function refreshExport():Promise<void>{
    const id=requestID||exportResult?.id;
    if(!id||exportBusy)return;exportBusy=true;error='';
    try{exportResult=await client.library.portableExport(id)}catch(cause){fail(cause)}finally{exportBusy=false}
  }
  async function verifyBackup():Promise<void>{
    if(!backup||busy)return;busy=true;error='';
    try{verification=await client.library.verifyBackup({id:backup.id})}catch(cause){fail(cause)}finally{busy=false}
  }
  async function verifySources():Promise<void>{
    if(busy)return;busy=true;error='';
    try{
      const roots=(await client.library.roots()).roots.filter(root=>root.active).map(root=>root.id);
      if(!roots.length)throw new Error('Freshly authorize source roots before reading sample bytes.');
      if(roots.length>16)throw new Error('Sample verification supports at most 16 active roots; revoke unused grants first.');
      samples=await client.library.verifySources({roots});
    }catch(cause){fail(cause)}finally{busy=false}
  }
  async function createBackup():Promise<void>{
    if(busy||!consent)return;
    busy=true;error='';
    try{backup=await client.library.backup({consent,biometrics})}
    catch(cause){fail(cause)}
    finally{busy=false}
  }
</script>
<details data-preservation>
  <summary>Portable export, metadata synchronization and private backup</summary>
  {#if error}<p role="alert">{error}</p>{/if}
  <section aria-label="Saved preservation artifacts">
    <button onclick={()=>void loadArtifacts()}>Refresh saved exports and private backups</button>
    <p>Runs and archives survive restart. At most 16 of each are retained in application state. Download what you need before explicitly discarding an artifact. This never deletes photo sources, external recovery files or previously downloaded copies.</p>
    {#if artifacts}
      <label><input type="checkbox" bind:checked={artifactConfirmed}/> I separately approve permanent deletion of the selected application-owned archive/staging artifact.</label>
      {#each artifacts.exports as id}<p>Export {id} <button onclick={()=>void inspectExport(id)}>Inspect saved export</button> <a href={'/api/v1/preservation/exports/'+encodeURIComponent(id)+'/download'} download="piclib-portable.tar.gz">Download completed export</a> <button disabled={!artifactConfirmed||busy||exportBusy} onclick={()=>void deleteArtifact('export',id)}>Discard settled export artifact</button></p>{/each}
      {#each artifacts.backups as id}<p>Private backup {id} <a href={'/api/v1/preservation/backups/'+encodeURIComponent(id)} download="piclib-private-backup.tar.gz">Download saved private backup</a> <button disabled={!artifactConfirmed||busy||exportBusy} onclick={()=>void deleteArtifact('backup',id)}>Discard private backup artifact</button></p>{/each}
    {/if}
  </section>
  <section aria-label="Portable export">
    <h3>Portable originals and catalog ({photos.length} selected photos)</h3>
    <p>Exports unchanged originals and physical rendered versions with stable library/photo/version/representation/file IDs, checksums and a portable catalog manifest. Preferred/selected/all controls which version bytes are included; omitted versions remain explicit missing descriptors. Never substitutes thumbnails or previews. Import requires a fresh library and a separate fresh originals directory.</p>
    <fieldset disabled={exportBusy} onchange={newSnapshot}>
      <legend>Portable export contents</legend>
      <label>Version payloads<select bind:value={scope}><option value="preferred">Preferred versions</option><option value="selected">Selected version IDs</option><option value="all">All versions</option></select></label>
      {#if scope==='selected'}<label>Version IDs (spaces or commas)<input bind:value={versions} oninput={newSnapshot}/></label>{/if}
      <label><input type="checkbox" bind:checked={comments}/> Include comments</label>
      <label><input type="checkbox" bind:checked={history}/> Include supported metadata/comment history</label>
      <label><input type="checkbox" bind:checked={tags}/> Include logical tag identities and assignments (tag recovery history follows the history option)</label>
      <label><input type="checkbox" bind:checked={location}/> Include catalog location data</label>
      <label><input type="checkbox" bind:checked={people}/> Include manual people/face annotations (never biometric vectors)</label>
      <label><input type="checkbox" bind:checked={albums}/> Include albums and memberships</label>
      <label><input type="checkbox" bind:checked={relationships}/> Include native RAW/JPEG source relationships</label>
      <label><input type="checkbox" bind:checked={sidecars}/> Include unchanged, unambiguously associated full-filename XMP sidecars</label>
      <p>Privacy options filter only the manifest. Original files, selected sidecars and free-form catalog text can still reveal locations, people or other private information. This is not a sanitized sharing export.</p>
      <label><input type="checkbox" bind:checked={originalMetadataConsent}/> I explicitly approve disclosure of unchanged original/sidecar bytes and their embedded private metadata.</label>
      <button disabled={!originalMetadataConsent||!photos.length||photos.length>200} onclick={()=>void startExport()}>Queue portable export</button>
    </fieldset>
    <button disabled={exportBusy||(!requestID&&!exportResult)} onclick={()=>void refreshExport()}>Refresh export progress</button>
    {#if exportResult}<button disabled={exportBusy||!originalMetadataConsent} onclick={()=>void resumeExport()}>Resume frozen export / retry unfinished copies</button>{/if}
    <button disabled={exportBusy} onclick={newSnapshot}>Use a new catalog snapshot</button>
    {#if exportResult}
      <p role="status">Export {exportResult.id}: {exportResult.state}. Cancel or retry individual durable file-copy jobs in Background work. A published archive is complete even if a final worker acknowledgement was interrupted.</p>
      {#each exportResult.jobs as job}<p>Job {job.id}: {job.state}; {job.completed}/{job.total} copied, {job.failed} failed.</p>{/each}
      {#each exportResult.warnings as warning}<p>{warning}</p>{/each}
      {#if exportResult.state==='completed'}<a href={'/api/v1/preservation/exports/'+encodeURIComponent(exportResult.id)+'/download'} download="piclib-portable.tar.gz">Download portable archive</a>{/if}
    {/if}
    <p><code>piclib --restore-portable portable.tar.gz --library /new/private-library --restore-originals /new/originals</code>. Imported roots use separate root-ID folders; authorize and rescan them explicitly. External Apple-adapter round-trip acceptance remains blocked pending consented complete fixtures.</p>
  </section>
  <section aria-label="Private catalog backup">
    <h3>Private catalog backup</h3>
    <p>Stop or finish active jobs and receiving uploads first. The verified snapshot includes the database, recovery journals, completed staged uploads, owner credential hash, comments, histories and source artifacts. It does not include originals, external recovery files, browser sessions, image caches or optional AI models. Back up originals and recovery files separately; unsettled restored journals remain fenced for review.</p>
    <p>This archive is not encrypted. Store it privately. It can contain locations, people and opaque source metadata even when biometric embeddings are excluded.</p>
    <fieldset disabled={busy}>
      <legend>Explicit private backup consent</legend>
      <label><input type="checkbox" bind:checked={consent}/> I approve copying private catalog data and will protect the downloaded archive.</label>
      <label><input type="checkbox" bind:checked={biometrics}/> Separately include encrypted biometric embeddings and their decryption key.</label>
      <button disabled={!consent} onclick={()=>void createBackup()}>Create verified private backup</button>
    </fieldset>
    {#if busy}<p role="status">Creating a consistent, checksummed snapshot…</p>{/if}
    {#if backup}
      <p role="status">Private snapshot ready.</p>
      <a href={'/api/v1/preservation/backups/'+encodeURIComponent(backup.id)} download="piclib-private-backup.tar.gz">Download private backup</a>
      <button disabled={busy} onclick={()=>void verifyBackup()}>Verify archive and isolated restore</button>
      {#each backup.warnings as warning}<p>{warning}</p>{/each}
      <details><summary>Retain this high-water manifest with newer backups</summary><pre>{backup.manifest}</pre></details>
    {/if}
    {#if verification}
      <p role="status">Verified library {verification.library}, schema {verification.schema}, {verification.members} archived components, {verification.roots} disabled source grants and {verification.journals} recovery journals ({verification.unsettled} need review).</p>
      {#each verification.warnings as warning}<p>{warning}</p>{/each}
    {/if}
    <button disabled={busy} onclick={()=>void verifySources()}>Explicitly verify sample hashes under currently authorized roots</button>
    {#if samples}
      <p>Read-only sample verification: at most three files per active root. This is not a complete originals backup verification or a scan; it never changes missing/offline state.</p>
      {#each samples.samples as sample}<p>Root {sample.root}, file {sample.file} ({sample.path}): {sample.state}. Expected {sample.expected}; observed {sample.actual||'not available'}.</p>{/each}
    {/if}
    <p>Restore offline with the same binary: <code>piclib --restore-backup backup.tar.gz --library /new/private-library</code>. The destination must not exist. Source permissions, writes and AI remain disabled until fresh approval. Reauthorize and rescan originals explicitly; restore never reads old source paths. An older backup cannot know about IDs allocated later: supply a newer retained manifest using <code>--restore-watermark newer-manifest.json</code> before allocating IDs.</p>
  </section>
</details>
