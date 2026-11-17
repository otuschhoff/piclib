<script lang="ts">
  import {onMount} from 'svelte';
  import type {Client} from './api';
  import type {BrowseItem,MapProviderDTO,GeocodeDTO} from './contracts';
  let {client,photo,ontiles,onchanged,onfailure}:{client:Client;photo:BrowseItem|undefined;ontiles:(provider:MapProviderDTO|null)=>void;onchanged:()=>void;onfailure:(cause:unknown)=>void}=$props();
  let provider=$state<MapProviderDTO|null>(null),tiles=$state(''),geocoder=$state(''),attribution=$state(''),tileConsent=$state(false),geocodeConsent=$state(false),confirmed=$state(false),busy=$state(false),error=$state(''),result=$state<GeocodeDTO|null>(null),resultPhoto=$state(''),resultLat=0,resultLon=0,message=$state('');
  let mounted=false;
  let previewTiles=$state(false);
  async function load():Promise<void>{const data=await client.library.mapProvider();if(!mounted)return;provider=data;tiles=data.tiles;geocoder=data.geocoder;attribution=data.attribution;tileConsent=data.tilesEnabled;geocodeConsent=data.geocoderEnabled}
  async function run(action:()=>Promise<void>):Promise<void>{if(busy)return;busy=true;error='';message='';try{await action()}catch(cause){if(mounted){error=String(cause);onfailure(cause)}}finally{busy=false}}
  async function save():Promise<void>{
    if(!provider)return;
    const data=await client.library.configureMaps({revision:provider.revision,tiles,geocoder,attribution,tilesEnabled:tileConsent,geocoderEnabled:geocodeConsent,confirmed});
    if(!mounted)return;provider=data;ontiles(null);previewTiles=false;result=null;confirmed=false;message='Provider settings saved. No provider request was made. Preview tiles or request a place name explicitly.';
  }
  async function reverse():Promise<void>{
    if(!photo||!provider||!confirm('Send these selected coordinates to your configured geocoder? No photo or identity data is sent.'))return;
    const p=photo;
    const response=await client.library.reverseGeocode({latitude:p.latitude,longitude:p.longitude,confirmed:true,revision:provider.revision});
    if(!mounted)return;result=response;resultPhoto=p.id;resultLat=p.latitude;resultLon=p.longitude;
  }
  async function apply():Promise<void>{
    if(!result||!photo||photo.id!==resultPhoto)throw Error('Select the same picture before applying this place name.');
    const current=await client.library.metadata(photo.id);
    if(!current.location||current.location.latitude!==resultLat||current.location.longitude!==resultLon)throw Error('Coordinates changed; request the place name again.');
    await client.library.editMetadata(photo.id,{expectedRevision:current.revision,expectedPolicyRevision:current.policyRevision,description:null,date:null,tags:null,rating:null,location:{...current.location,place:result.label,placeProvider:result.provider,placeAttribution:result.attribution},clear:[]});
    if(mounted){message='Chosen place name and provider attribution saved with catalog history; original bytes unchanged.';onchanged()}
  }
  onMount(()=>{mounted=true;void run(load);return()=>{mounted=false;ontiles(null)}});
</script>
<details aria-label="Optional map services">
  <summary>Optional tiles / geocoding — explicit privacy settings</summary>
  <p>Default is offline. The location filter has its own offline world map and city index. Online tiles reveal the viewed area and server IP; reverse geocoding discloses selected coordinates, and online place search discloses the typed place name. No photos, face data, cookies or application credentials are sent. Configure a provider you trust, honor its terms/rate limits and attribution, then opt into each service separately. Cached responses work offline while that provider remains enabled.</p>
  {#if error}<p role="alert">{error}</p>{/if}{#if message}<p role="status">{message}</p>{/if}
  {#if client.isOwner}<label>XYZ PNG/JPEG tile URL template<input bind:value={tiles} maxlength="2048" placeholder={'https://your-provider/{z}/{x}/{y}.png'}/></label>
  <label>Reverse geocoder URL template (JSON display_name)<input bind:value={geocoder} maxlength="2048" placeholder={'https://your-provider/reverse?format=json&lat={lat}&lon={lon}'}/></label>
  <p>For online place search, configure a Nominatim-compatible endpoint ending in /reverse. An explicitly confirmed search uses its sibling /search endpoint on the same configured host; no default public provider is contacted.</p>
  <label>Required provider attribution<textarea bind:value={attribution} maxlength="1024"></textarea></label>
  <label><input type="checkbox" bind:checked={tileConsent}/> Allow requests to this tile provider</label>
  <label><input type="checkbox" bind:checked={geocodeConsent}/> Allow requests to this geocoder</label>
  <label><input type="checkbox" bind:checked={confirmed}/> I understand the area / coordinate disclosure and have permission to use this provider</label>
  <button disabled={busy||!provider||((tileConsent||geocodeConsent)&&!confirmed)} onclick={()=>void run(save)}>Save map provider settings</button>
  {/if}
  <button disabled={busy||!provider?.tilesEnabled} onclick={()=>{if(provider){previewTiles=true;ontiles({...provider})}}}>Preview configured world tiles</button><button onclick={()=>{previewTiles=false;ontiles(null)}}>Hide online tiles</button>
  {#if previewTiles&&provider?.tilesEnabled}<svg viewBox="0 0 512 512" role="img" aria-label="Configured online world tiles" style="width:100%;max-width:512px">{#each [0,1] as x}{#each [0,1] as y}<image href={`/api/v1/maps/tile?z=1&x=${x}&y=${y}&revision=${encodeURIComponent(provider.revision)}`} x={x*256} y={y*256} width="256" height="256" onerror={()=>{error='Configured tiles unavailable. The offline location filter remains usable.'}}/>{/each}{/each}</svg>{/if}
  <p>{provider?.attribution}</p>
  {#if client.canEdit}<button disabled={busy||!provider?.geocoderEnabled||photo?.locationState!=='located'} onclick={()=>void run(reverse)}>Request selected coordinates' place name</button>
  {#if result}<p>{result.label} — {result.provider}; {result.attribution}; {result.cached?'cached response':'provider response'}</p><button disabled={busy||photo?.id!==resultPhoto} onclick={()=>void run(apply)}>Use this place name for selected picture</button>{/if}{/if}
</details>
