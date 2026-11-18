<script lang="ts">
  import {onMount,untrack} from 'svelte';
  import type {Client} from './api';
  import type {MapProviderDTO} from './contracts';
  import type {NearbyLocation} from './browseFilters';
  import {mapPoint,mapLocation,radiusPath,searchWorld,validCenter,type PlaceChoice,type WorldPlace} from './worldMap';
  import Icon from './Icon.svelte';
  let {client,value,onchange,onservices,onfailure}:{
    client:Client;value:NearbyLocation|null;onchange:(value:NearbyLocation|null)=>void;onservices:()=>void;onfailure:(cause:unknown)=>void;
  }=$props();
  let opened=$state(false),dialog:HTMLDialogElement;
  let world=$state<{land:string;places:WorldPlace[]}|null>(null),provider=$state<MapProviderDTO|null>(null);
  let query=$state(''),latitude=$state(''),longitude=$state(''),radius=$state('25'),label=$state('');
  let saved=$state<PlaceChoice[]>([]),online=$state<PlaceChoice[]>([]),attribution=$state('');
  let busy=$state(false),error=$state(''),loadError=$state(''),onlineConsent=$state(false),showResults=$state(false);
  let zoom=$state(1),mapX=$state(360),mapY=$state(180);
  let mounted=false,epoch=0,suppressClick=false,lastValue='';
  let timer:ReturnType<typeof setTimeout>,loading:Promise<void>|null=null;
  let drag:{x:number;y:number;mapX:number;mapY:number}|null=null;
  const center=$derived(latitude.trim()!==''&&longitude.trim()!==''&&validCenter(Number(latitude),Number(longitude))?{latitude:Number(latitude),longitude:Number(longitude)}:null);
  const draft=$derived(center&&Number.isFinite(Number(radius))&&Number(radius)>=.1&&Number(radius)<=20015?{...center,radiusKm:Number(radius),label}:null);
  const point=$derived(center?mapPoint(center.latitude,center.longitude):null);
  const cities=$derived(world?searchWorld(world.places,query):[]);
  const viewBox=$derived(`${mapX-360/zoom} ${mapY-180/zoom} ${720/zoom} ${360/zoom}`);
  const results=$derived([...saved.map(place=>({...place,kind:'saved'})),...cities.map(place=>({...place,kind:'world'})),...online.map(place=>({...place,kind:'online'}))]);
  $effect(()=>{const signature=JSON.stringify(value);if(signature!==lastValue){lastValue=signature;untrack(()=>{latitude=value?String(value.latitude):'';longitude=value?String(value.longitude):'';radius=String(value?.radiusKm??25);label=value?.label??''})}});
  function fail(cause:unknown):string{const message=cause instanceof Error?cause.message:String(cause);if(mounted)onfailure(cause);return message}
  async function load():Promise<void>{
    if(loading)return loading;
    const active=client;loadError='';
    loading=Promise.all([
      import('./worldData.json').then(({default:data})=>{if(mounted&&client===active)world=data}),
      active.library.mapProvider().then(data=>{if(mounted&&client===active)provider=data}),
    ]).then(()=>{},cause=>{if(mounted&&client===active)loadError=fail(cause)}).finally(()=>{loading=null});
    return loading;
  }
  function publish():void{
    if(!draft)return;
    if(value&&draft.latitude===value.latitude&&draft.longitude===value.longitude&&draft.radiusKm===value.radiusKm&&draft.label===value.label)return;
    lastValue=JSON.stringify(draft);onchange(draft);
  }
  function show():void{opened=true;void load()}
  function openDialog(node:HTMLDialogElement):void{dialog=node;node.showModal()}
  function closeDialog(node:HTMLDialogElement):void{node.close();if(node===dialog)opened=false}
  function clampMap():void{
    mapX=Math.max(360/zoom,Math.min(720-360/zoom,mapX));mapY=Math.max(180/zoom,Math.min(360-180/zoom,mapY));
  }
  function magnify(factor:number):void{zoom=Math.max(1,Math.min(64,zoom*factor));clampMap()}
  function choose(place:PlaceChoice):void{
    latitude=place.latitude.toFixed(5);longitude=place.longitude.toFixed(5);label=place.label;
    const point=mapPoint(place.latitude,place.longitude);mapX=point.x;mapY=point.y;zoom=Math.max(zoom,8);clampMap();
    showResults=false;publish();
  }
  function pin(event:MouseEvent):void{
    if(suppressClick){suppressClick=false;return}
    if(!(event.currentTarget instanceof SVGSVGElement))return;
    const matrix=event.currentTarget.getScreenCTM();
    if(!matrix){error='The map is not ready. Close it and try again.';return}
    const position=new DOMPoint(event.clientX,event.clientY).matrixTransform(matrix.inverse()),location=mapLocation(position.x,position.y);
    latitude=location.latitude.toFixed(5);longitude=location.longitude.toFixed(5);label='';publish();
  }
  function keyboard(event:KeyboardEvent):void{
    const step=(event.shiftKey?10:1)/zoom;
    if(!['ArrowUp','ArrowDown','ArrowLeft','ArrowRight','Enter',' '].includes(event.key))return;
    event.preventDefault();
    const location=center??mapLocation(mapX,mapY);
    latitude=Math.max(-90,Math.min(90,location.latitude+(event.key==='ArrowUp'?step:event.key==='ArrowDown'?-step:0))).toFixed(5);
    longitude=(((location.longitude+(event.key==='ArrowRight'?step:event.key==='ArrowLeft'?-step:0)+540)%360)-180).toFixed(5);label='';publish();
  }
  function startDrag(event:PointerEvent):void{
    if(event.button!==0)return;drag={x:event.clientX,y:event.clientY,mapX,mapY};suppressClick=false;
    if(event.currentTarget instanceof SVGSVGElement)event.currentTarget.setPointerCapture(event.pointerId);
  }
  function moveDrag(event:PointerEvent):void{
    if(!drag||!(event.currentTarget instanceof SVGSVGElement))return;
    if(Math.hypot(event.clientX-drag.x,event.clientY-drag.y)<4&&!suppressClick)return;
    suppressClick=true;
    const rect=event.currentTarget.getBoundingClientRect();
    mapX=drag.mapX-(event.clientX-drag.x)/rect.width*720/zoom;mapY=drag.mapY-(event.clientY-drag.y)/rect.height*360/zoom;clampMap();
  }
  function queryChanged(text:string):void{
    query=text;epoch++;clearTimeout(timer);onlineConsent=false;online=[];saved=[];attribution='';showResults=true;busy=false;error='';
    if(text.trim()){if(!world||!provider)void load();busy=true;timer=setTimeout(()=>void searchPlaces(),250)}
  }
  async function searchPlaces(remote=false):Promise<void>{
    const text=query.trim();if(!text||remote&&!onlineConsent)return;
    const current=++epoch,active=client;busy=true;error='';
    try{
      const result=remote?await active.library.geocodeSearch({query:text,confirmed:true,revision:provider?.revision??''}):await active.library.searchPlaces(text);
      if(!mounted||current!==epoch||active!==client)return;
      if(remote){online=result.results;attribution=result.attribution;onlineConsent=false}else saved=result.results;
    }catch(cause){if(mounted&&current===epoch)error=fail(cause)}
    finally{if(mounted&&current===epoch)busy=false}
  }
  onMount(()=>{mounted=true;return()=>{mounted=false;epoch++;clearTimeout(timer)}});
</script>
<div class="location-filter">
  <p class="filter-explanation">Find a major place or a location from your photos, then choose a radius.</p>
  <label>Find a place<input data-location-search type="search" value={query} oninput={event=>queryChanged(event.currentTarget.value)} maxlength="256" placeholder="City, country or saved place"/></label>
  {#if showResults&&query.trim()}
    <div class="place-results" aria-label="Place results">
      {#each results as place(place.kind+place.label+place.latitude+','+place.longitude)}
        <button data-world-place={place.kind==='world'?'':undefined} data-saved-place={place.kind==='saved'?'':undefined} data-online-place={place.kind==='online'?'':undefined} onclick={()=>choose(place)}>{place.label}<small>{place.kind==='saved'?'From your photos':place.kind==='online'?'Online result':'Offline place'}</small></button>
      {/each}
      {#if busy}<p role="status">Finding places…</p>{:else if !results.length}<p>No matching places. Try another name, place a pin on the map, or use online search.</p>{/if}
    </div>
  {/if}
  {#if value}<p class="chosen-place">Near {value.label||`${value.latitude.toFixed(3)}, ${value.longitude.toFixed(3)}`}</p>{/if}
  <label>Within (km)<input data-location-radius type="number" min=".1" max="20015" step="any" value={radius} oninput={event=>{radius=event.currentTarget.value;publish()}}/></label>
  {#if !Number.isFinite(Number(radius))||Number(radius)<.1||Number(radius)>20015}<p role="alert">Enter a radius from 0.1 to 20,015 km. {value?'The last valid location is still applied.':'No location filter is applied.'}</p>{/if}
  <button data-open-location onclick={show}><Icon name="map"/>Choose on world map</button>
  {#if value}<button class="quiet" aria-label="Clear location filter" onclick={()=>{lastValue='null';latitude='';longitude='';label='';radius='25';onchange(null)}}>Clear location</button>{/if}
  <details class="online-places" ontoggle={event=>{if(event.currentTarget.open&&!provider)void load()}}><summary>Search online · optional</summary><p>Your search text and the server's IP address are sent to the configured map service. No photos or people data are sent.</p>
    {#if provider?.geocoderEnabled}<label><input type="checkbox" bind:checked={onlineConsent}/> Allow this search to be sent online</label><button data-online-search disabled={busy||!onlineConsent||!query.trim()} onclick={()=>{showResults=true;void searchPlaces(true)}}>Search online</button>{:else}<p>Online search is not enabled. Offline places and your saved locations still work.</p>{/if}
    <button onclick={onservices}>{client.isOwner?'Map service settings':'Map service status'}</button>
  </details>
  {#if attribution}<p>{attribution}</p>{/if}
  {#if error}<p role="alert">{error} <button onclick={()=>void searchPlaces()}>Retry search</button></p>{/if}
  {#if loadError}<p role="alert">{loadError} <button onclick={()=>void load()}>Reload map</button></p>{/if}
</div>
{#if opened}
<dialog use:openDialog class="location-picker" aria-labelledby="location-heading" oncancel={event=>{event.preventDefault();closeDialog(event.currentTarget)}} onclose={event=>{if(event.currentTarget===dialog)opened=false}} onkeydown={event=>{if(event.key==='Escape'){event.preventDefault();event.stopPropagation();closeDialog(event.currentTarget)}}}>
  <header><div><h2 id="location-heading">Choose a location</h2><p>Click to place a pin. Changes update your photos automatically.</p></div><button class="quiet icon-button" data-close-location aria-label="Close location picker" title="Close location picker" onclick={()=>closeDialog(dialog)}><Icon name="close"/></button></header>
  <div class="map-controls"><button aria-label="Zoom out world map" disabled={zoom===1} onclick={()=>magnify(.5)}>−</button><span>{zoom}×</span><button aria-label="Zoom in world map" disabled={zoom===64} onclick={()=>magnify(2)}>+</button><button onclick={()=>{zoom=1;mapX=360;mapY=180}}>Whole world</button><span>Drag to pan · arrow keys move the pin</span></div>
  <svg class="world-map" viewBox={viewBox} role="button" tabindex="0" aria-label="Choose a location on the world map" onclick={pin} onkeydown={keyboard} onpointerdown={startDrag} onpointermove={moveDrag} onpointerup={()=>drag=null} onpointercancel={()=>{drag=null;suppressClick=true}}>
    <rect width="720" height="360" fill="#16293d"/>
    {#each [-180,-120,-60,0,60,120,180] as longitude}<path d={`M${(longitude+180)*2} 0V360`} stroke="#30455b" vector-effect="non-scaling-stroke"/>{/each}
    {#each [-90,-60,-30,0,30,60,90] as latitude}<path d={`M0 ${(90-latitude)*2}H720`} stroke="#30455b" vector-effect="non-scaling-stroke"/>{/each}
    {#if world}<path d={world.land} fill="#527064" stroke="#8fa99b" stroke-width=".6" vector-effect="non-scaling-stroke" fill-rule="evenodd"/>{/if}
    {#if draft}<path data-radius-boundary d={radiusPath(draft)} fill="none" stroke="#ffd277" stroke-width="2" vector-effect="non-scaling-stroke"/>{/if}
    {#if point}<circle data-location-pin cx={point.x} cy={point.y} r={5/zoom} fill="#ffd277" stroke="#152434" stroke-width="2" vector-effect="non-scaling-stroke"/>{/if}
  </svg>
  <p class="map-credit">Offline map: Natural Earth (public domain). Drag to explore; use search for place names.</p>
  <label>Within (km)<input data-map-radius type="number" min=".1" max="20015" step="any" value={radius} oninput={event=>{radius=event.currentTarget.value;publish()}}/></label>
  <details data-location-coordinates><summary>Enter coordinates</summary><div class="coordinates">
    <label>Latitude<input data-location-lat type="number" min="-90" max="90" step="any" value={latitude} oninput={event=>{latitude=event.currentTarget.value;label='';publish()}}/></label>
    <label>Longitude<input data-location-lon type="number" min="-180" max="180" step="any" value={longitude} oninput={event=>{longitude=event.currentTarget.value;label='';publish()}}/></label>
  </div></details>
  {#if loadError}<p role="alert">{loadError} <button onclick={()=>void load()}>Reload map</button></p>{/if}
  {#if error}<p role="alert">{error}</p>{/if}
  {#if !draft}<p role="status">{latitude||longitude?'Enter a valid pin and radius (0.1–20,015 km). '+(value?'Your last valid location remains applied.':'No location filter is applied.'):'Click the map to choose a location.'}</p>{/if}
  <footer><span>{draft?`${draft.radiusKm} km around ${draft.label||draft.latitude.toFixed(4)+', '+draft.longitude.toFixed(4)}`:'No valid location chosen'}</span><button class="primary" data-location-done onclick={()=>closeDialog(dialog)}>Done</button></footer>
</dialog>
{/if}
<style>
  .location-filter{display:flex;flex-direction:column;align-items:stretch;gap:.5rem}.location-filter>button{text-align:left}.location-filter input[type=search]{width:100%;box-sizing:border-box}.chosen-place{margin:0;font-size:.85rem}.place-results button{display:block;width:100%;margin:.25rem 0;text-align:left}.place-results small{display:block;color:var(--muted);font-size:.75rem}.location-picker{width:min(900px,94vw);max-height:92dvh;box-sizing:border-box;padding:1.25rem;overflow:auto;border:1px solid #526477;border-radius:.9rem;background:var(--surface,#202731);color:var(--text,#edf1f7)}.location-picker::backdrop{background:#0009}.location-picker header,.location-picker footer,.map-controls,.coordinates{display:flex;gap:.75rem;align-items:center;justify-content:space-between}.location-picker h2{margin:0}.location-picker header p{margin:.35rem 0}.world-map{display:block;width:100%;aspect-ratio:2;touch-action:none;cursor:crosshair;border:1px solid #526477;border-radius:.5rem}.map-controls{justify-content:flex-start;flex-wrap:wrap;margin:.6rem 0;font-size:.8rem}.map-controls>span:last-child{margin-left:auto}.map-credit{font-size:.75rem;color:var(--muted,#aab8c5)}.coordinates{align-items:flex-start}.coordinates label{min-width:0;flex:1}.coordinates input{width:100%;box-sizing:border-box}.online-places{margin:.5rem 0}.online-places p{font-size:.85rem}.online-places label{display:flex;gap:.4rem;align-items:center}.location-picker footer{margin-top:1rem;font-size:.85rem;flex-wrap:wrap}.location-picker footer button{margin-left:auto}
</style>
