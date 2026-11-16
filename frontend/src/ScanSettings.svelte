<script lang="ts">
  import {onMount,untrack} from 'svelte';
  import type {Client} from './api';
  import type {ScanSettingsDTO} from './contracts';
  let {client,active=true,onfailure}:{client:Client;active?:boolean;onfailure:(cause:unknown)=>void}=$props();
  let mounted=$state(false),busy=$state(false);
  let data=$state<ScanSettingsDTO|null>(null),workers=$state<number|undefined>();
  let error=$state(''),status=$state('');
  let generation=0;
  const valid=$derived(workers!==undefined&&Number.isInteger(workers)&&workers>=1&&workers<=(data?.maxWorkers??0));
  function fail(cause:unknown){error=cause instanceof Error?cause.message:String(cause);onfailure(cause)}
  async function load(){
    if(busy||!client.isOwner)return;
    const epoch=++generation;busy=true;error='';status='';
    try{
      const result=await client.library.scanSettings();
      if(mounted&&epoch===generation){data=result;workers=result.workers}
    }catch(cause){if(mounted&&epoch===generation)fail(cause)}
    finally{if(mounted&&epoch===generation)busy=false}
  }
  async function save(){
    if(busy||!data||!valid||workers===undefined||!client.isOwner)return;
    const epoch=++generation;busy=true;error='';status='';
    try{
      const result=await client.library.saveScanSettings({workers,expectedRevision:data.revision});
      if(mounted&&epoch===generation){
        data=result;workers=result.workers;
        status=`Saved ${result.workers} scan workers. Applies when the next scan starts; running scans retain their current limit.`;
      }
    }catch(cause){if(mounted&&epoch===generation)fail(cause)}
    finally{if(mounted&&epoch===generation)busy=false}
  }
  onMount(()=>{mounted=true;return()=>{mounted=false;generation++}});
  $effect(()=>{if(mounted&&active)untrack(()=>void load())});
</script>

{#if client.isOwner}
<section data-scan-settings aria-label="Scan performance settings">
  <h3>Scan performance</h3>
  <p>Directory walking, full-file hashing and EXIF/metadata discovery use bounded concurrency. Scans never change your source files.</p>
  <p>Each scan snapshots its limit when it starts. Identity reconciliation and catalog writes stay ordered; full image rendering keeps its separate memory budget.</p>
  {#if error}<p role="alert">{error} Refresh the settings before retrying if another session changed them.</p>{/if}
  {#if status}<p role="status">{status}</p>{/if}
  {#if !data}<p role="status">{error?'Scan settings are unavailable.':'Loading scan settings...'}</p>{/if}
  <button data-refresh-scan-settings disabled={busy} onclick={()=>void load()}>Refresh scan settings</button>
  {#if data}
    <form onsubmit={event=>{event.preventDefault();void save()}}>
      <label>Concurrent scan workers
        <input data-scan-workers type="number" min="1" max={data.maxWorkers} step="1" required bind:value={workers} disabled={busy}/>
      </label>
      <p>Default: {data.defaultWorkers}; range: 1-{data.maxWorkers}. More workers use more CPU, memory and disk bandwidth. Use a smaller pool for slow or shared drives.</p>
      <button data-save-scan-settings disabled={busy||!valid||workers===data.workers}>Save scan performance</button>
    </form>
  {/if}
</section>
{:else}
<p class="settings-restricted">Only the owner can change scan performance.</p>
{/if}
