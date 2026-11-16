<script lang="ts">
  import {onMount,untrack} from 'svelte';
  import type {Client} from './api';
  import type {ThumbnailSettingsDTO} from './contracts';
  let {client,active=true,onfailure}:{client:Client;active?:boolean;onfailure:(cause:unknown)=>void}=$props();
  let mounted=$state(false),busy=$state(false);
  let data=$state<ThumbnailSettingsDTO|null>(null),fetchWorkers=$state<number|undefined>(),generateWorkers=$state<number|undefined>();
  let error=$state(''),status=$state('');
  let generation=0;
  const valid=$derived([fetchWorkers,generateWorkers].every(value=>value!==undefined&&Number.isInteger(value)&&value>=1&&value<=(data?.maxWorkers??0)));
  function fail(cause:unknown){error=cause instanceof Error?cause.message:String(cause);onfailure(cause)}
  function apply(result:ThumbnailSettingsDTO){data=result;fetchWorkers=result.fetchWorkers;generateWorkers=result.generateWorkers}
  async function load(){
    if(busy||!client.isOwner)return;
    const epoch=++generation;busy=true;error='';status='';
    try{
      const result=await client.library.thumbnailSettings();
      if(mounted&&epoch===generation)apply(result);
    }catch(cause){if(mounted&&epoch===generation)fail(cause)}
    finally{if(mounted&&epoch===generation)busy=false}
  }
  async function save(){
    if(busy||!data||!valid||fetchWorkers===undefined||generateWorkers===undefined||!client.isOwner)return;
    const epoch=++generation;busy=true;error='';status='';
    try{
      const result=await client.library.saveThumbnailSettings({fetchWorkers,generateWorkers,expectedRevision:data.revision});
      if(mounted&&epoch===generation){
        apply(result);
        status=`Saved ${result.fetchWorkers} concurrent fetches and ${result.generateWorkers} generation workers. New work uses the updated limits; active work finishes normally.`;
      }
    }catch(cause){if(mounted&&epoch===generation)fail(cause)}
    finally{if(mounted&&epoch===generation)busy=false}
  }
  onMount(()=>{mounted=true;return()=>{mounted=false;generation++}});
  $effect(()=>{if(mounted&&active)untrack(()=>void load())});
</script>

{#if client.isOwner}
<section data-thumbnail-settings aria-label="Thumbnail performance settings">
  <h3>Thumbnail performance</h3>
  <p>Fetch more thumbnails at once and generate missing thumbnails in parallel. Cached thumbnails do not wait for generation workers.</p>
  <details><summary>Memory and shared limits</summary>
    <p>Fetches are per browsing window. Generation workers are shared by all windows and users, including viewer previews. Large images wait for a shared 1 GiB pixel-working reservation budget; RAW processing retains its separate 256 MiB budget and serialized extraction/sensor stage. These are working budgets, not a process memory limit. Browsers may impose a lower connection limit on HTTP/1 servers.</p>
  </details>
  {#if error}<p role="alert">{error} Refresh the settings before retrying if another session changed them.</p>{/if}
  {#if status}<p role="status">{status}</p>{/if}
  {#if !data}<p role="status">{error?'Thumbnail settings are unavailable.':'Loading thumbnail settings...'}</p>{/if}
  <button data-refresh-thumbnail-settings disabled={busy} onclick={()=>void load()}>Refresh thumbnail settings</button>
  {#if data}
    <form onsubmit={event=>{event.preventDefault();void save()}}>
      <label>Concurrent thumbnail fetches
        <input data-thumbnail-fetch-workers type="number" min="1" max={data.maxWorkers} step="1" required bind:value={fetchWorkers} disabled={busy}/>
      </label>
      <label>Concurrent thumbnail generation workers
        <input data-thumbnail-generate-workers type="number" min="1" max={data.maxWorkers} step="1" required bind:value={generateWorkers} disabled={busy}/>
      </label>
      <p>Defaults: {data.defaultFetchWorkers} fetches and {data.defaultGenerateWorkers} generation workers; range: 1-{data.maxWorkers} each. Actual generation may be lower for large images to protect memory. More workers use more CPU and disk bandwidth.</p>
      <button data-save-thumbnail-settings disabled={busy||!valid||fetchWorkers===data.fetchWorkers&&generateWorkers===data.generateWorkers}>Save thumbnail performance</button>
    </form>
  {/if}
</section>
{:else}
<p class="settings-restricted">Only the owner can change thumbnail performance.</p>
{/if}
