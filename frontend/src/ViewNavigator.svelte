<script lang="ts">
  import {onMount} from 'svelte';
  import type {Client} from './api';
  import type {ViewGroupsDTO,ViewGroupDTO,MapProviderDTO} from './contracts';
  import Icon from './Icon.svelte';
  let {client,view,filters,revision=0,provider=null,onbucket,onbounds,onfailure}:{client:Client;view:string;filters:string;revision?:number;provider?:MapProviderDTO|null;onbucket:(key:string)=>void;onbounds:(bounds:string,noLocation:boolean,cell?:string)=>void;onfailure:(cause:unknown)=>void}=$props();
  let groups=$state<ViewGroupsDTO|null>(null),level=$state('month'),error=$state(''),busy=$state(false),after=$state('');
  let south=$state('-90'),west=$state('-180'),north=$state('90'),east=$state('180');
  let mounted=false,generation=0;
  function latitudeY(latitude:number):number{const clamped=Math.max(-85.05112878,Math.min(85.05112878,latitude))*Math.PI/180;return (1-Math.asinh(Math.tan(clamped))/Math.PI)*180}
  async function load(filter:string,grouping:string,cursor:string):Promise<void>{
    const epoch=++generation;busy=true;error='';
    try{
      const p=new URLSearchParams(filter);p.delete('revision');p.delete('at');
      if(view==='Timeline')p.delete('bucket');
      else {p.delete('bounds');p.delete('noLocation');p.delete('cell')}
      p.set('groups',view==='Map'?'places':'timeline');p.set('level',grouping);p.set('after',cursor);
      const result=await client.library.viewGroups(p);
      if(mounted&&epoch===generation)groups=result;
    }catch(cause){if(mounted&&epoch===generation){error=String(cause);onfailure(cause)}}
    finally{if(mounted&&epoch===generation)busy=false}
  }
  function choose(group:ViewGroupDTO):void{
    if(!group.key.includes(':')){onbounds('',true);return}
    const [row,column]=group.key.split(':').map(Number);
    if(row===undefined||column===undefined||!Number.isFinite(row)||!Number.isFinite(column)){error='Invalid spatial group';return}
    onbounds('',false,group.key);
  }
  function applyBounds():void{
    const values=[south,west,north,east].map(value=>value.trim()===''?NaN:Number(value));
    if(values.some(value=>!Number.isFinite(value))){error='Enter four finite geographic coordinates';return}
    onbounds(values.join(','),false);
  }
  $effect(()=>{filters;level;after=''});
  $effect(()=>{revision;const filter=filters,grouping=level,cursor=after;if(mounted)void load(filter,grouping,cursor)});
  onMount(()=>{mounted=true;void load(filters,level,after);return()=>{mounted=false;generation++}});
</script>
<section aria-label={view==='Map'?'Offline places':'UTC timeline navigation'} class="view-navigation">
  {#if view==='Timeline'}
    <h2>UTC timeline</h2>
    <p>Resolved instants group in UTC. Partial dates keep their known precision; unknown, conflicting and unresolved DST dates have separate groups. Missing offsets use the explicit library policy, never the computer timezone.</p>
    <label>Group by<select bind:value={level} onchange={()=>{after=''}}><option value="year">Year</option><option value="month">Month</option><option value="day">Day</option></select></label>
    <button onclick={()=>onbucket('')}>All dates</button>
    {#each groups?.groups??[] as group(group.key)}<button onclick={()=>onbucket(group.key)}>{group.key.startsWith('partial:')?`${group.key.slice(8)} (${group.key.length===12?'year':'month'} only)`:group.key} ({group.count.toLocaleString()})</button>{/each}
  {:else}
    <h2>Places — offline coordinate atlas</h2>
    <p>Catalog browsing is offline. Online tiles load only through the separate opt-in controls below. Select a 10-degree cluster to link the grid, search a saved place name, or enter bounds. West greater than east crosses the date line. The atlas uses Mercator projection; polar points are clamped at 85.05 degrees for display, never in the stored coordinates.</p>
    <svg viewBox="0 0 720 360" role="img" aria-label="Offline longitude latitude atlas" class="atlas">
      <rect width="720" height="360" fill="#16293d"/>
      {#if provider?.tilesEnabled}{#key provider}{#each [0,1] as x}{#each [0,1] as y}<image href={`/api/v1/maps/tile?z=1&x=${x}&y=${y}&revision=${encodeURIComponent(provider.revision)}`} x={x*360} y={y*180} width="360" height="180" preserveAspectRatio="none" onerror={()=>{error='Configured tiles unavailable. Offline coordinates and the linked grid remain usable.'}}/>{/each}{/each}{/key}{/if}
      {#each Array.from({length:13},(_,i)=>i*60) as x}<path d={`M${x} 0V360`} stroke="#526477" stroke-width="1"/>{/each}
      {#each [-80,-60,-30,0,30,60,80] as latitude}<path d={`M0 ${latitudeY(latitude)}H720`} stroke="#526477" stroke-width="1"/>{/each}
      <text x="4" y="18" fill="white">90° N</text><text x="4" y="352" fill="white">90° S</text><text x="300" y="180" fill="white">0° / 0°</text>
      {#each groups?.groups.filter(g=>g.key.includes(':'))??[] as group(group.key)}
        <a href="#photo-library-grid" aria-label={`Filter ${group.count} photos near ${group.latitude.toFixed(2)}, ${group.longitude.toFixed(2)}`} onclick={event=>{event.preventDefault();choose(group)}}><circle cx={(group.longitude+180)*2} cy={latitudeY(group.latitude)} r={Math.min(18,5+Math.log2(group.count+1))} fill="#f3c568"><title>{group.count} photos near {group.latitude.toFixed(2)}, {group.longitude.toFixed(2)}</title></circle></a>
      {/each}
    </svg>
    {#if provider}<p>{provider.attribution}</p>{/if}
    <div><button onclick={()=>onbounds('',false)}>All locations</button><button onclick={()=>onbounds('',true)}>No location / needs review</button></div>
    <div class="grid-toolbar">
      <label>South<input bind:value={south}/></label><label>West<input bind:value={west}/></label><label>North<input bind:value={north}/></label><label>East<input bind:value={east}/></label><button onclick={applyBounds}>Apply geographic bounds</button>
    </div>
    {#each groups?.groups??[] as group(group.key)}<button onclick={()=>choose(group)}>{group.key.includes(':')?`${group.latitude.toFixed(2)}, ${group.longitude.toFixed(2)}`:group.key} ({group.count.toLocaleString()})</button>{/each}
  {/if}
  {#if error}<p role="alert">{error}</p>{/if}
  {#if busy}<p role="status">Loading catalog groups…</p>{/if}
  <button disabled={busy||!after} onclick={()=>{after=''}}><Icon name="first"/>First groups</button>
  <button disabled={busy||!groups?.more} onclick={()=>{const last=groups?.groups.at(-1);if(last)after=last.key}}><Icon name="next"/>Next groups</button>
  <button disabled={busy} onclick={()=>void load(filters,level,after)}><Icon name="refresh"/>Refresh groups</button>
</section>
<style>
  .view-navigation{padding:1rem;border:1px solid #526477;border-radius:.5rem}.atlas{display:block;width:100%;max-width:900px;margin:1rem 0}button{margin:.2rem}input{max-width:7rem}
</style>
