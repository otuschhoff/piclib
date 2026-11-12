<script lang="ts">
  import { onMount } from 'svelte';
  import type { Client } from './api';
  import type { RootDTO, ScanDTO, DiscoveryPage, DiscoveryDTO } from './contracts';
  let {client,revision,onfailure}:{client:Client;revision:number;onfailure:(cause:unknown)=>void}=$props();
  let roots=$state<RootDTO[]>([]),runs=$state<ScanDTO[]>([]);
  let rootID=$state(''),selected=$state(''),after=$state(''),target=$state('');
  let page=$state<DiscoveryPage|null>(null);
  let force=$state(false),busy=$state(false),error=$state('');
  let mounted=false,loading=false;
  let pending:{intent:string;key:string}|null=null;
  async function load():Promise<void>{
    if(!mounted||loading)return;loading=true;
    const active=client,id=selected,cursor=after;
    try{
      const [sources,history,entries]=await Promise.all([active.library.roots(),active.library.scans(),id?active.library.discoveries(id,cursor):Promise.resolve(null)]);
      if(!mounted||client!==active)return;
      roots=sources.roots;runs=history.scans;
      if(selected===id&&after===cursor)page=entries;
      if(!rootID)rootID=roots.find(x=>x.active)?.id??'';
    }catch(cause){fail(cause)}finally{loading=false}
  }
  function fail(cause:unknown):void{if(!mounted)return;error=cause instanceof Error?cause.message:String(cause);onfailure(cause)}
  async function act(work:()=>Promise<void>):Promise<void>{busy=true;error='';try{await work();await load()}catch(cause){fail(cause);await load()}finally{busy=false}}
  async function start():Promise<void>{
    const intent=JSON.stringify([rootID,force]);if(pending?.intent!==intent)pending={intent,key:crypto.randomUUID()};
    const key=pending.key;
    await act(async()=>{const job=await client.library.scan({rootId:rootID,forceHash:force,requestKey:key});selected=job.id;after='';page=null;pending=null});
  }
  function resolve(entry:DiscoveryDTO,asNew:boolean):void{
    const targetFile=target;
    void act(async()=>{await client.library.resolve(entry.id,{expectedRevision:entry.revision,targetFileId:asNew?'':targetFile,asNew})});
  }
  $effect(()=>{revision;void load()});
  onMount(()=>{mounted=true;void load();const timer=setInterval(()=>void load(),1000);return()=>{mounted=false;clearInterval(timer)}});
</script>

<section aria-labelledby="scan-center-heading">
  <h3 id="scan-center-heading">Reference-only scans</h3>
  <p>Inventory, hash and catalog JPEG, PNG, TIFF and Olympus ORF files in place. No source bytes or names are changed. Apple packages are detected and excluded; unsupported formats and sidecars remain explicit inventory outcomes.</p>
  {#if error}<p role="alert">{error}</p>{/if}
  <form onsubmit={event=>{event.preventDefault();void start()}}>
    <label>Source to scan<select bind:value={rootID}>{#each roots.filter(x=>x.active) as root(root.id)}<option value={root.id}>{root.name} ({root.availability})</option>{/each}</select></label>
    <label><input type="checkbox" bind:checked={force}/> Rehash unchanged files (otherwise reuse matching source/pipeline revisions)</label>
    <button disabled={busy||!roots.some(x=>x.id===rootID&&x.active&&x.availability==='available')||runs.some(x=>x.rootId===rootID&&['queued','inventory','processing','reconciling','interrupted'].includes(x.state))}>Scan reference source</button>
  </form>
  <p>Only a complete available-root inventory can mark absent files missing. An offline drive or incomplete traversal never triggers missing-file cleanup. Existing annotations stay with confirmed identities; path replacements and ambiguous missing-hash matches require review.</p>
  <ul aria-label="Reference scan history">
    {#each runs as run(run.id)}
      <li><button onclick={()=>{selected=run.id;page=null;after='';void load()}}>Scan {run.id}</button> · {run.state} · discovered {run.discovered} · cataloged {run.cataloged} · unchanged {run.unchanged} · pending {run.pending} · ready {run.ready} · review {run.review} · failed {run.failed} · excluded {run.ignored}
        {#if run.error}<strong>{run.error}</strong>{/if}
      </li>
    {/each}
  </ul>
  {#if selected}
    <h4>Scan {selected} inventory</h4>
    <p>For manual relinking, enter the existing missing file-instance ID shown in that photo's source details. Relinking is an explicit identity decision, even if content has changed. “Keep as new” allocates new picture IDs and preserves old annotations separately.</p>
    <label>Existing file-instance ID for manual relink<input bind:value={target}/></label>
    <ul aria-label="Scan inventory outcomes">
      {#each page?.items??[] as item(item.id)}
        <li><code>{item.path}</code> · {item.kind} · {item.state} · attempts {item.attempts}/3
          {#if item.fileId} · file <code>{item.fileId}</code>{/if}
          {#if item.error}<strong>{item.error}</strong>{/if}
          {#if item.state==='review'}
            <button disabled={busy||!target} onclick={()=>resolve(item,false)}>Relink {item.path}</button>
            <button disabled={busy} onclick={()=>resolve(item,true)}>Keep {item.path} as new</button>
          {/if}
        </li>
      {/each}
    </ul>
    <button disabled={!after||busy} onclick={()=>{after='';void load()}}>First inventory page</button>
    <button disabled={!page?.nextAfter||busy} onclick={()=>{if(page){after=page.nextAfter;void load()}}}>Next inventory page</button>
  {/if}
</section>
