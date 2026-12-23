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
<section class="settings-card" data-thumbnail-settings aria-label="Thumbnail performance settings">
  <div class="settings-card-header">
    <div>
      <h3>Thumbnail performance</h3>
      <p>Fetch more thumbnails at once and generate missing thumbnails in parallel. Cached thumbnails do not wait for generation workers.</p>
    </div>
    <button class="quiet" data-refresh-thumbnail-settings disabled={busy} onclick={()=>void load()}>Refresh thumbnail settings</button>
  </div>
  {#if error}<p role="alert">{error} Refresh the settings before retrying if another session changed them.</p>{/if}
  {#if status}<p role="status">{status}</p>{/if}
  {#if !data}<p role="status" class="settings-hint">{error?'Thumbnail settings are unavailable.':'Loading thumbnail settings...'}</p>{/if}
  {#if data}
    <form onsubmit={event=>{event.preventDefault();void save()}}>
      <div class="settings-form-grid">
        <label>Concurrent thumbnail fetches
          <input data-thumbnail-fetch-workers type="number" min="1" max={data.maxWorkers} step="1" required bind:value={fetchWorkers} disabled={busy}/>
        </label>
        <label>Concurrent thumbnail generation workers
          <input data-thumbnail-generate-workers type="number" min="1" max={data.maxWorkers} step="1" required bind:value={generateWorkers} disabled={busy}/>
        </label>
      </div>
      <p class="settings-hint">Defaults: {data.defaultFetchWorkers} fetches and {data.defaultGenerateWorkers} generation workers (range: 1–{data.maxWorkers}). Actual generation may be lower for large images to protect memory.</p>
      <div class="settings-actions">
        <button class="primary" data-save-thumbnail-settings disabled={busy||!valid||fetchWorkers===data.fetchWorkers&&generateWorkers===data.generateWorkers}>Save thumbnail performance</button>
        <button type="button" class="quiet" disabled={busy||(fetchWorkers===data.defaultFetchWorkers&&generateWorkers===data.defaultGenerateWorkers)} onclick={()=>{fetchWorkers=data!.defaultFetchWorkers;generateWorkers=data!.defaultGenerateWorkers}}>Reset to defaults</button>
      </div>
    </form>
  {/if}
  <details class="settings-disclosure"><summary>Memory and shared limits</summary>
    <p class="settings-hint">Fetches are per browsing window. Generation workers are shared by all windows and users, including viewer previews. Large images wait for a shared 1 GiB pixel-working reservation budget; RAW processing retains its separate 256 MiB budget and serialized extraction/sensor stage.</p>
  </details>
</section>
{:else}
<p class="settings-restricted">Only the owner can change thumbnail performance.</p>
{/if}
