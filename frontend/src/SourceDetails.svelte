<script lang="ts">
  import { onMount } from 'svelte';
  import type { Client } from './api';
  import type { FileDTO } from './contracts';
  let {client,photo,revision,onfailure}:{client:Client;photo:string;revision:number;onfailure:(cause:unknown)=>void}=$props();
  let files=$state<FileDTO[]>([]),error=$state(''),open=$state(false);
  let mounted=false,loading=false;
  async function load():Promise<void>{
    if(!mounted||!open||loading)return;loading=true;
    const active=client,id=photo;
    try{const data=await active.library.files(id);if(mounted&&active===client&&id===photo){files=data.files;error=''}}
    catch(cause){if(mounted){error=cause instanceof Error?cause.message:String(cause);onfailure(cause)}}finally{loading=false}
  }
  $effect(()=>{revision;open;void load()});
  $effect(()=>{photo;files=[];error=''});
  onMount(()=>{mounted=true;void load();const timer=setInterval(()=>{void load()},1000);return()=>{mounted=false;clearInterval(timer)}});
</script>
<details bind:open>
  <summary>Source details and thumbnail for photo {photo}</summary>
  {#if error}<p role="alert">{error}</p>{/if}
  {#each files as file(file.id)}
    <section aria-label={`Source file ${file.id}`}>
      <p>File <code>{file.id}</code> · revision {file.revision} · {file.path} · {file.status} · {file.format} · {file.width} x {file.height}</p>
      <img width="160" loading="lazy" alt={`Read-only thumbnail of ${file.path}`} src={`/api/v1/media/files/${encodeURIComponent(file.id)}/thumbnail?revision=${encodeURIComponent(file.sourceRevision)}`} onerror={()=>{error='Thumbnail unavailable or source changed; refresh after rescanning. Catalog and source details are retained.'}}/>
      <p>SHA-256 <code>{file.sha256}</code></p>
      {#each file.warnings as warning}<p>{warning}</p>{/each}
      <details><summary>Preserved extraction (EXIF-only coverage)</summary><pre>{file.metadata}</pre></details>
    </section>
  {/each}
</details>
