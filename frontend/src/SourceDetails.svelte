<script lang="ts">
  import { onMount, untrack } from 'svelte';
  import type { Client } from './api';
  import { createRefresh } from './refresh';
  import type { FileDTO } from './contracts';
  let {client,photo,revision,onfailure,activeFile='',onopen}:{client:Client;photo:string;revision:number;onfailure:(cause:unknown)=>void;activeFile?:string;onopen?:(photo:string,file:string)=>void}=$props();
  let files=$state<FileDTO[]>([]),error=$state(''),open=$state(false);
  let thumbnailError=$state(''),thumbnailAttempt=$state(0);
  let mounted=false,loading=$state(false);
  let observedPhoto='';
  let observedClient:Client|undefined;
  const refresh=createRefresh(loadSnapshot,cause=>{if(mounted)onfailure(cause)});
  function load():Promise<void>{return refresh.request()}
  async function loadSnapshot():Promise<void>{
    if(!mounted||!open||loading)return;loading=true;
    const active=client,id=photo;
    try{const data=await active.library.files(id);if(mounted&&active===client&&id===photo){files=data.files;error=''}}
    catch(cause){if(mounted&&active===client&&id===photo){error=cause instanceof Error?cause.message:String(cause);onfailure(cause)}}finally{loading=false;if(mounted&&(active!==client||id!==photo))void load()}
  }
  $effect(()=>{revision;open;untrack(()=>void load())});
  $effect(()=>{const id=photo,active=client;if(observedPhoto!==id||observedClient!==active){observedPhoto=id;observedClient=active;files=[];error='';thumbnailError='';untrack(()=>void load())}});
  onMount(()=>{mounted=true;void load();return()=>{mounted=false;refresh.dispose()}});
</script>
<details bind:open data-source-details>
  <summary>Source details &amp; original files</summary>
  {#if onopen}<p>Choose an exact cataloged source to inspect. Switching sources of this photo keeps photo-level drafts; it does not change the preferred version or any file. Source-specific write previews reset when the displayed file changes.</p>{/if}
  {#if loading&&!files.length}<p role="status">Reading original files…</p>{/if}
  {#if !loading&&!error&&!files.length}<p>No observed source files are available.</p>{/if}
  {#if error}<p role="alert">{error}</p>{/if}
  {#if thumbnailError}<p role="alert">{thumbnailError} <button onclick={()=>{thumbnailError='';thumbnailAttempt++}}>Retry source thumbnails</button></p>{/if}
  {#each files as file(file.id)}
    <section aria-label={`Source file ${file.id}`} data-source-file={file.id}>
      <p><strong>{file.path}</strong><br/>{file.format.toUpperCase()} · {file.width} × {file.height} · {file.status}{activeFile===file.id?' · Currently displayed':''}</p>
      {#if onopen}<button data-open-source={file.id} disabled={file.status==='retired'} aria-pressed={activeFile===file.id} onclick={()=>onopen?.(photo,file.id)}>View this source</button>{/if}
      {#key file.sourceRevision+'/'+thumbnailAttempt}<img width="160" loading="lazy" alt={`Read-only thumbnail of ${file.path}`} src={`/api/v1/media/files/${encodeURIComponent(file.id)}/thumbnail?revision=${encodeURIComponent(file.sourceRevision)}`} onerror={()=>{thumbnailError='A source thumbnail is unavailable or changed; refresh after rescanning. Catalog and source details are retained.'}}/>{/key}
      {#each file.warnings as warning}<p>{warning}</p>{/each}
      <details><summary>Preserved extraction (EXIF-only coverage)</summary><p>Photo <code>{photo}</code><br/>File <code>{file.id}</code> · revision {file.revision}<br/>SHA-256 <code>{file.sha256}</code></p><pre>{file.metadata}</pre></details>
    </section>
  {/each}
</details>
