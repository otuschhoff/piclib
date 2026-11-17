<script lang="ts">
  import {onMount} from 'svelte';
  import type {Client} from './api';
  import type {MapProviderDTO} from './contracts';
  import type {NearbyLocation} from './browseFilters';
  import {mapPoint,mapLocation,radiusPath,searchWorld,validCenter,type PlaceChoice,type WorldPlace} from './worldMap';
  import Icon from './Icon.svelte';
  let {client,value,onchange,onservices,onfailure}:{
    client:Client;value:NearbyLocation|null;onchange:(value:NearbyLocation|null)=>void;onservices:()=>void;onfailure:(cause:unknown)=>void;
  }=$props();
  let opened=$state(false),dialog:HTMLDialogElement;
  let world=$state<{land:string;places:WorldPlace[]}|null>(null);
  let provider=$state<MapProviderDTO|null>(null),query=$state(''),latitude=$state(''),longitude=$state(''),radius=$state('25'),label=$state('');
  let saved=$state<PlaceChoice[]>([]),online=$state<PlaceChoice[]>([]),attribution=$state('');
  let busy=$state(false),error=$state(''),onlineConsent=$state(false),searched=$state(false);
  let zoom=$state(1),mapX=$state(360),mapY=$state(180);
  let mounted=false,epoch=0,opening=0,suppressClick=false;
  let drag:{x:number;y:number;mapX:number;mapY:number}|null=null;
  const center=$derived(latitude.trim()!==''&&longitude.trim()!==''&&validCenter(Number(latitude),Number(longitude))?{latitude:Number(latitude),longitude:Number(longitude)}:null);
  const draft=$derived(center&&Number.isFinite(Number(radius))&&Number(radius)>=.1&&Number(radius)<=20015?{...center,radiusKm:Number(radius),label}:null);
  const point=$derived(center?mapPoint(center.latitude,center.longitude):null);
  const cities=$derived(world?searchWorld(world.places,query):[]);
  const viewBox=$derived(`${mapX-360/zoom} ${mapY-180/zoom} ${720/zoom} ${360/zoom}`);
  function fail(cause:unknown):void{if(mounted){error=cause instanceof Error?cause.message:String(cause);onfailure(cause)}}
  async function load():Promise<void>{
    const current=opening,active=client;error='';
    try{
      await Promise.all([
        import('./worldData.json').then(({default:data})=>{if(mounted&&opened&&current===opening)world=data}),
        active.library.mapProvider().then(data=>{if(mounted&&opened&&current===opening&&client===active)provider=data}),
      ]);
    }catch(cause){if(mounted&&opened&&current===opening)fail(cause)}
  }
  function show():void{
    latitude=value?String(value.latitude):'';longitude=value?String(value.longitude):'';radius=String(value?.radiusKm??25);label=value?.label??'';
    zoom=1;mapX=360;mapY=180;query='';saved=[];online=[];searched=false;onlineConsent=false;opened=true;opening++;
    void load();
  }
  function close():void{epoch++;opening++;opened=false;busy=false}
  function openDialog(node:HTMLDialogElement):void{dialog=node;node.showModal()}
  function clampMap():void{
    mapX=Math.max(360/zoom,Math.min(720-360/zoom,mapX));
    mapY=Math.max(180/zoom,Math.min(360-180/zoom,mapY));
  }
  function magnify(factor:number):void{zoom=Math.max(1,Math.min(64,zoom*factor));clampMap()}
  function choose(place:PlaceChoice):void{
    latitude=place.latitude.toFixed(5);longitude=place.longitude.toFixed(5);label=place.label;
    const point=mapPoint(place.latitude,place.longitude);mapX=point.x;mapY=point.y;zoom=Math.max(zoom,8);clampMap();
  }
  function pin(event:MouseEvent):void{
    if(suppressClick){suppressClick=false;return}
    const svg=event.currentTarget;
    if(!(svg instanceof SVGSVGElement))return;
    const matrix=svg.getScreenCTM();
    if(!matrix){error='The map is not ready. Retry after opening the location picker.';return}
    const position=new DOMPoint(event.clientX,event.clientY).matrixTransform(matrix.inverse());
    const location=mapLocation(position.x,position.y);
    latitude=location.latitude.toFixed(5);longitude=location.longitude.toFixed(5);label='';
  }
  function keyboard(event:KeyboardEvent):void{
    const step=(event.shiftKey?10:1)/zoom;
    if(!['ArrowUp','ArrowDown','ArrowLeft','ArrowRight','Enter',' '].includes(event.key))return;
    event.preventDefault();
    const location=center??mapLocation(mapX,mapY);
    const lat=location.latitude+(event.key==='ArrowUp'?step:event.key==='ArrowDown'?-step:0);
    const lon=location.longitude+(event.key==='ArrowRight'?step:event.key==='ArrowLeft'?-step:0);
    latitude=Math.max(-90,Math.min(90,lat)).toFixed(5);longitude=(((lon+540)%360)-180).toFixed(5);label='';
  }
  function startDrag(event:PointerEvent):void{
    if(event.button!==0)return;
    drag={x:event.clientX,y:event.clientY,mapX,mapY};suppressClick=false;
    if(event.currentTarget instanceof SVGSVGElement)event.currentTarget.setPointerCapture(event.pointerId);
  }
  function moveDrag(event:PointerEvent):void{
    if(!drag)return;
    if(!(event.currentTarget instanceof SVGSVGElement))return;
    const rect=event.currentTarget.getBoundingClientRect();
    if(Math.hypot(event.clientX-drag.x,event.clientY-drag.y)<4&&!suppressClick)return;
    suppressClick=true;
    mapX=drag.mapX-(event.clientX-drag.x)/rect.width*720/zoom;
    mapY=drag.mapY-(event.clientY-drag.y)/rect.height*360/zoom;clampMap();
  }
  function queryChanged():void{epoch++;onlineConsent=false;online=[];saved=[];attribution='';searched=false;busy=false;error=''}
  async function searchPlaces(remote=false):Promise<void>{
    const text=query.trim();if(!text||busy||remote&&!onlineConsent)return;
    const current=++epoch;busy=true;error='';
    try{
      const result=remote
        ?await client.library.geocodeSearch({query:text,confirmed:true,revision:provider?.revision??''})
        :await client.library.searchPlaces(text);
      if(!mounted||current!==epoch||!opened)return;
      if(remote){online=result.results;attribution=result.attribution;onlineConsent=false}
      else {saved=result.results;searched=true}
    }catch(cause){if(current===epoch)fail(cause)}
    finally{if(mounted&&current===epoch)busy=false}
  }
  function apply():void{if(draft){onchange(draft);dialog.close();close()}}
  onMount(()=>{mounted=true;return()=>{mounted=false;epoch++}});
</script>
<div class="location-filter">
  <span>Location</span>
  <button data-open-location onclick={show}><Icon name="map"/>{value?`${value.label||value.latitude.toFixed(3)+', '+value.longitude.toFixed(3)} · ${value.radiusKm} km`:'Choose on world map'}</button>
  {#if value}<button class="quiet" aria-label="Clear location filter" onclick={()=>onchange(null)}>Clear location</button>{/if}
</div>
{#if opened}
<dialog use:openDialog class="location-picker" aria-labelledby="location-heading" oncancel={()=>close()} onclose={()=>close()}>
  <header><div><h2 id="location-heading">Choose a location</h2><p>Place a pin or find a place, then set the radius.</p></div><button class="quiet icon-button" data-close-location aria-label="Close location picker" title="Close location picker" onclick={()=>{dialog.close();close()}}><Icon name="close"/></button></header>
  <form class="place-search" onsubmit={event=>{event.preventDefault();void searchPlaces()}}>
    <label>Find a location<input data-location-search type="search" bind:value={query} oninput={queryChanged} maxlength="256" placeholder="City, country or a saved place"/></label>
    <button disabled={busy||!query.trim()}>Search saved places</button>
  </form>
  <div class="place-results">
    {#if cities.length}<section aria-label="Offline world places"><h3>World places · offline</h3>{#each cities as place(place.label)}<button data-world-place onclick={()=>choose(place)}>{place.label}</button>{/each}</section>{/if}
    {#if saved.length}<section aria-label="Saved photo locations"><h3>Saved photo locations</h3>{#each saved as place(place.label+place.latitude+','+place.longitude)}<button data-saved-place onclick={()=>choose(place)}>{place.label}</button>{/each}</section>{:else if searched}<p>No matching saved locations.</p>{/if}
    {#if online.length}<section aria-label="Online places"><h3>Online results</h3>{#each online as place(place.label+place.latitude+','+place.longitude)}<button data-online-place onclick={()=>choose(place)}>{place.label}</button>{/each}<p>{attribution}</p></section>{/if}
  </div>
  <div class="map-controls"><button aria-label="Zoom out world map" disabled={zoom===1} onclick={()=>magnify(.5)}>−</button><span>{zoom}×</span><button aria-label="Zoom in world map" disabled={zoom===64} onclick={()=>magnify(2)}>+</button><button onclick={()=>{zoom=1;mapX=360;mapY=180}}>Whole world</button><span>Click to pin · drag to pan · arrow keys move the pin</span></div>
  <svg class="world-map" viewBox={viewBox} role="button" tabindex="0" aria-label="Choose a location on the world map" onclick={pin} onkeydown={keyboard} onpointerdown={startDrag} onpointermove={moveDrag} onpointerup={()=>drag=null} onpointercancel={()=>{drag=null;suppressClick=true}}>
    <rect width="720" height="360" fill="#16293d"/>
    {#each [-180,-120,-60,0,60,120,180] as longitude}<path d={`M${(longitude+180)*2} 0V360`} stroke="#30455b" vector-effect="non-scaling-stroke"/>{/each}
    {#each [-90,-60,-30,0,30,60,90] as latitude}<path d={`M0 ${(90-latitude)*2}H720`} stroke="#30455b" vector-effect="non-scaling-stroke"/>{/each}
    {#if world}<path d={world.land} fill="#527064" stroke="#8fa99b" stroke-width=".6" vector-effect="non-scaling-stroke" fill-rule="evenodd"/>{/if}
    {#if draft}<path data-radius-boundary d={radiusPath(draft)} fill="none" stroke="#ffd277" stroke-width="2" vector-effect="non-scaling-stroke"/>{/if}
    {#if point}<circle data-location-pin cx={point.x} cy={point.y} r={5/zoom} fill="#ffd277" stroke="#152434" stroke-width="2" vector-effect="non-scaling-stroke"/>{/if}
  </svg>
  <p class="map-credit">Offline world map and 1,251 major places: Natural Earth (public domain). Not every town is included; use a pin, coordinates or opt-in online search.</p>
  <div class="coordinates">
    <label>Latitude<input data-location-lat type="number" min="-90" max="90" step="any" value={latitude} oninput={event=>{latitude=event.currentTarget.value;label=''}}/></label>
    <label>Longitude<input data-location-lon type="number" min="-180" max="180" step="any" value={longitude} oninput={event=>{longitude=event.currentTarget.value;label=''}}/></label>
    <label>Radius (km)<input data-location-radius type="number" min=".1" max="20015" step="any" value={radius} oninput={event=>radius=event.currentTarget.value}/></label>
  </div>
  <details class="online-places"><summary>Online place search · optional</summary><p>Uses the owner's configured Nominatim-compatible geocoder. Only this search text and the server's IP are disclosed; no photos or people data are sent.</p>
    {#if provider?.geocoderEnabled}<label><input type="checkbox" bind:checked={onlineConsent}/> Send this search to the configured geocoder</label><button data-online-search disabled={busy||!onlineConsent||!query.trim()} onclick={()=>void searchPlaces(true)}>Search online</button>{:else}<p>Online geocoding is not enabled. The offline map, world index and saved places still work.</p>{/if}
    <button onclick={()=>{dialog.close();close();onservices()}}>{client.isOwner?'Configure map services':'Map service status'}</button>
  </details>
  {#if busy}<p role="status">Finding places…</p>{/if}
  {#if error}<p role="alert">{error} <button onclick={()=>void load()}>Reload map settings</button></p>{/if}
  <footer><span>{draft?`${draft.radiusKm} km around ${draft.label||draft.latitude.toFixed(4)+', '+draft.longitude.toFixed(4)}`:'Choose a valid pin and radius (0.1–20,015 km).'}</span><button data-apply-location class="primary" disabled={!draft} onclick={apply}>Apply location filter</button></footer>
</dialog>
{/if}
<style>
  .location-filter{display:flex;flex-direction:column;align-items:flex-start;gap:.4rem}.location-filter>button{max-width:100%;text-align:left}.location-picker{width:min(900px,94vw);max-height:92dvh;box-sizing:border-box;padding:1.25rem;overflow:auto;border:1px solid #526477;border-radius:.9rem;background:var(--surface,#202731);color:var(--text,#edf1f7)}.location-picker::backdrop{background:#0009}.location-picker header,.location-picker footer,.map-controls,.place-search,.coordinates{display:flex;gap:.75rem;align-items:center;justify-content:space-between}.location-picker h2{margin:0}.location-picker header p{margin:.35rem 0}.place-search{margin:1rem 0;align-items:flex-end}.place-search label{flex:1;min-width:0}.place-search input{width:100%;box-sizing:border-box}.place-results{display:grid;grid-template-columns:repeat(auto-fit,minmax(230px,1fr));gap:.5rem}.place-results section{max-height:12rem;overflow:auto}.place-results h3{margin:.2rem 0;font-size:.85rem}.place-results button{display:block;width:100%;margin:.25rem 0;text-align:left}.world-map{display:block;width:100%;aspect-ratio:2;touch-action:none;cursor:crosshair;border:1px solid #526477;border-radius:.5rem}.map-controls{justify-content:flex-start;flex-wrap:wrap;margin:.6rem 0;font-size:.8rem}.map-controls>span:last-child{margin-left:auto}.map-credit{font-size:.75rem;color:var(--muted,#aab8c5)}.coordinates{align-items:flex-start}.coordinates label{min-width:0;flex:1}.coordinates input{width:100%;box-sizing:border-box}.online-places{margin:1rem 0}.online-places p{font-size:.85rem}.online-places label{display:flex;gap:.4rem;align-items:center}.location-picker footer{margin-top:1rem;font-size:.85rem;flex-wrap:wrap}.location-picker footer button{margin-left:auto}@media(max-width:600px){.place-search{align-items:stretch;flex-direction:column}.coordinates{flex-wrap:wrap}.coordinates label{flex-basis:40%}}
</style>
