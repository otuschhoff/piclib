<script lang="ts">
  import {onMount} from 'svelte';
  import type {Client} from './api';
  import {createRefresh} from './refresh';
  import type {BrowseItem,PairDTO} from './contracts';
  let {client,photo,revision,candidates,onopen,onfailure}:{client:Client;photo:string;revision:number;candidates:BrowseItem[];onopen:(photo:string,file:string)=>void;onfailure:(cause:unknown)=>void}=$props();
  let pairs=$state<PairDTO[]>([]),raw=$state(''),jpeg=$state(''),rawRevision=$state(''),jpegRevision=$state(''),error=$state(''),busy=$state(false);
  let mounted=false,loading=false;
  let observedPhoto='';
  let observedClient:Client|undefined;
  const refresh=createRefresh(loadSnapshot,fail);
  function load():Promise<void>{return refresh.request()}
  async function loadSnapshot():Promise<void>{
    if(!mounted||loading)return;loading=true;
    const id=photo,active=client;
    try{const data=await active.library.pairs(id);if(mounted&&id===photo&&active===client)pairs=data.pairs}
    catch(cause){if(id===photo&&active===client)fail(cause)}finally{loading=false;if(mounted&&(id!==photo||active!==client))void load()}
  }
  function fail(cause:unknown):void{if(!mounted)return;error=cause instanceof Error?cause.message:String(cause);onfailure(cause)}
  function useSelection():void{
    const rawFile=candidates.find(x=>x.format==='orf'),jpegFile=candidates.find(x=>x.format==='jpeg');
    if(rawFile){raw=rawFile.fileId;rawRevision=rawFile.fileRevision}
    if(jpegFile){jpeg=jpegFile.fileId;jpegRevision=jpegFile.fileRevision}
  }
  async function save():Promise<void>{
    busy=true;error='';
    try{await client.library.pair({rawFileId:raw,jpegFileId:jpeg,expectedRawRevision:rawRevision,expectedJpegRevision:jpegRevision});await load()}catch(cause){fail(cause)}finally{busy=false}
  }
  async function remove(pair:PairDTO):Promise<void>{
    busy=true;error='';
    try{await client.library.unpair(pair.id,pair.revision);await load()}catch(cause){fail(cause)}finally{busy=false}
  }
  $effect(()=>{photo;revision;void load()});
  $effect(()=>{const id=photo,active=client;if(observedPhoto!==id||observedClient!==active){observedPhoto=id;observedClient=active;pairs=[];error=''}});
  onMount(()=>{mounted=true;void load();return()=>{mounted=false;refresh.dispose()}});
</script>
<details>
  <summary>Expand RAW/JPEG pair and pairing controls ({pairs.length})</summary>
  <p>Pairs link independent pictures, not merged identities or versions. All source IDs and annotations remain separate. Automatic pairs require unique filename, camera/capture evidence and compatible dimensions. An explicit unpair suppresses automatic re-pairing.</p>
  {#if error}<p role="alert">{error}</p>{/if}
  {#each pairs as pair(pair.id)}
    <p>{pair.source} pair {pair.id} · revision {pair.revision}</p>
    <button onclick={()=>onopen(pair.raw.photoId,pair.raw.fileId)}>Open RAW: {pair.raw.path}</button>
    <button onclick={()=>onopen(pair.jpeg.photoId,pair.jpeg.fileId)}>Open JPEG: {pair.jpeg.path}</button>
    {#if client.canEdit}<button disabled={busy} onclick={()=>void remove(pair)}>Unpair without changing either picture</button>{/if}
  {/each}
  {#if client.canEdit}<form onsubmit={event=>{event.preventDefault();void save()}}>
    <h3>Explicit manual pairing</h3>
    <button type="button" onclick={useSelection}>Use selected RAW and JPEG</button>
    <label>RAW file-instance ID<input bind:value={raw} required/></label>
    <label>RAW expected file revision<input bind:value={rawRevision} required/></label>
    <label>JPEG file-instance ID<input bind:value={jpeg} required/></label>
    <label>JPEG expected file revision<input bind:value={jpegRevision} required/></label>
    <p>File-instance IDs and revisions are shown in source details. Pairing never overwrites existing pair decisions.</p>
    <button disabled={busy}>Pair these independent pictures</button>
  </form>{/if}
</details>
