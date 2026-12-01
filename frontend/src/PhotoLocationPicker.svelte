<script lang="ts">
  import {onDestroy} from 'svelte';
  import {APIError, type Client} from './api';
  import type {MapProviderDTO, MetadataResult, PlaceSearchDTO} from './contracts';
  import {searchWorld, type PlaceChoice, type WorldPlace, validCenter} from './worldMap';
  import {
    locationCoordinates, locationEdit, maxZoom, mercatorLimit, normalizeCamera, panCamera,
    parseCoordinates, project, projectWorldOutline, tileSize, unproject, visibleTiles,
    worldCopies, worldSize, zoomCamera, type Camera, type Coordinates, type PlaceName, type Point,
  } from './photoLocationMap';

  let {client, photo, metadata, disabled, onchanged, onfailure}:{
    client:Client;
    photo:string;
    metadata:MetadataResult|null;
    disabled:boolean;
    onchanged:()=>void;
    onfailure:(cause:unknown)=>void;
  } = $props();

  const componentId = $props.id();
  const titleId = `${componentId}-location`;
  const home:Camera = {x:.5, y:.5, zoom:1};
  type DraftSession = {client:Client; photo:string; principal:string};
  let session = $state.raw<DraftSession|null>(null);
  let saved = $state.raw<{session:DraftSession; result:MetadataResult}|null>(null);
  let base = $state.raw<MetadataResult|null>(null);
  let metadataError = $state('');
  let pinEdited = false, destroyed = false;
  let dialog:HTMLDialogElement|undefined;
  let outline = $state(''), places = $state.raw<WorldPlace[]>([]);
  let offlineFailed = $state(false);
  let provider = $state.raw<MapProviderDTO|null>(null);
  let providerLoading = $state(false), providerError = $state('');
  let tilesOn = $state(false), tileError = $state(false);
  let query = $state(''), online = $state.raw<PlaceSearchDTO|null>(null);
  let searching = $state(false), searchError = $state('');
  let latitude = $state(''), longitude = $state('');
  let name = $state.raw<PlaceName|null>(null);
  let saving = $state(false), conflict = $state(false), saveError = $state('');
  let camera = $state.raw<Camera>(home), preview = $state.raw<Camera|null>(null);
  let width = $state(0), height = $state(0);
  let gesture:{id:number; start:Point; moved:boolean}|null = null;

  const current = $derived(metadata?.photoId === photo ? metadata : null);
  const currentLocation = $derived((saved?.session.client === client && saved.session.principal === client.principalId
    && saved.session.photo === photo && (!current || newer(saved.result.revision,current.revision)) ? saved.result : current)?.location);
  const currentPoint = $derived(locationCoordinates(currentLocation));
  const mayEdit = $derived(client.canEdit && !disabled);
  const stale = $derived(base !== null && current !== null && (newer(current.revision, base.revision)
    || newer(current.policyRevision, base.policyRevision)));
  const draft = $derived(parseCoordinates(latitude, longitude));
  const offlineMatches = $derived(searchWorld(places, query));
  const view = $derived(preview ?? camera);
  const size = $derived(worldSize(view.zoom));
  const left = $derived(width / 2 - view.x * size);
  const top = $derived(height / 2 - view.y * size);
  const copies = $derived(worldCopies(view, width));
  const tiles = $derived(tilesOn && provider?.tilesEnabled ? visibleTiles(camera, width, height) : []);
  const pin = $derived(draft ? normalizeCamera({...project(draft),zoom:0}) : null);
  const queryOK = $derived(query.trim() !== '' && !/[\u0000\r\n]/.test(query) && new TextEncoder().encode(query.trim()).length <= 256);
  const changed = $derived(base && draft && (
    draft.latitude !== base.location?.latitude || draft.longitude !== base.location?.longitude
    || (name !== null && (name.label !== base.location?.place || name.provider !== base.location?.placeProvider
      || name.attribution !== base.location?.placeAttribution))));

  function newer(a:string, b:string):boolean {
    return /^\d+$/.test(a) && /^\d+$/.test(b) && BigInt(a) > BigInt(b);
  }
  const message = (cause:unknown) => cause instanceof Error ? cause.message : String(cause);
  const isActive = (active:DraftSession) => !destroyed && session === active && client === active.client
    && photo === active.photo && client.principalId === active.principal;
  const coordinatesLabel = (point:Coordinates) => `${point.latitude.toFixed(5)}, ${point.longitude.toFixed(5)}`;
  const tileURL = (z:number, x:number, y:number, revision:string) =>
    `/api/v1/maps/tile?z=${z}&x=${x}&y=${y}&revision=${encodeURIComponent(revision)}`;

  $effect(() => {
    if (session && (!isActive(session) || !client.canEdit)) close();
  });
  onDestroy(() => {destroyed = true});

  function show():void {
    if (!mayEdit || session) return;
    const active = {client, photo, principal:client.principalId};
    session = active;
    base = null; metadataError = ''; pinEdited = false;
    query = ''; online = null; searching = false; searchError = '';
    provider = null; providerError = ''; tilesOn = false; tileError = false;
    saving = false; conflict = false; saveError = ''; name = null;
    preview = null; gesture = null;
    seedPoint(currentPoint);
    void loadMetadata(active);
    void loadOffline(active);
    void loadProvider(active);
  }

  function seedPoint(point:Coordinates|null):void {
    latitude = point ? String(point.latitude) : '';
    longitude = point ? String(point.longitude) : '';
    camera = point ? normalizeCamera({...project(point), zoom:14}) : home;
  }

  async function loadMetadata(active:DraftSession):Promise<void> {
    metadataError = '';
    try {
      // Do not share an in-flight metadata read started by the inspector before opening.
      active.client.invalidateReads();
      const latest = await active.client.library.metadata(active.photo);
      if (!isActive(active)) return;
      if (latest.photoId !== active.photo) throw new Error('Metadata returned for a different photo.');
      base = latest;
      if (!pinEdited) seedPoint(locationCoordinates(latest.location));
    } catch (cause) {
      if (!isActive(active)) return;
      metadataError = message(cause);
      onfailure(cause);
    }
  }

  async function loadOffline(active:DraftSession):Promise<void> {
    if (outline) return;
    offlineFailed = false;
    try {
      const {default:data} = await import('./worldData.json');
      if (!isActive(active)) return;
      outline = projectWorldOutline(data.land);
      places = data.places;
    } catch (cause) {
      if (!isActive(active)) return;
      offlineFailed = true;
      onfailure(cause);
    }
  }

  async function loadProvider(active:DraftSession):Promise<void> {
    providerLoading = true; providerError = '';
    try {
      const result = await active.client.library.mapProvider();
      if (isActive(active)) provider = result;
    } catch (cause) {
      if (!isActive(active)) return;
      providerError = message(cause);
      onfailure(cause);
    } finally {
      if (isActive(active)) providerLoading = false;
    }
  }

  async function searchOnline():Promise<void> {
    const active = session;
    if (!active || !isActive(active) || !provider?.geocoderEnabled || !queryOK || searching || !mayEdit) return;
    const text = query.trim();
    searching = true; searchError = ''; online = null;
    try {
      const result = await active.client.library.geocodeSearch({query:text, confirmed:true, revision:provider.revision});
      if (isActive(active) && query.trim() === text) online = result;
    } catch (cause) {
      if (!isActive(active) || query.trim() !== text) return;
      searchError = message(cause);
      onfailure(cause);
    } finally {
      if (isActive(active)) searching = false;
    }
  }

  function setPoint(point:Coordinates, place:PlaceName|null = null):void {
    pinEdited = true;
    latitude = String(point.latitude); longitude = String(point.longitude); name = place;
  }

  function choose(place:PlaceChoice, result?:PlaceSearchDTO):void {
    setPoint(place, {label:place.label, provider:result?.provider ?? '', attribution:result?.attribution ?? ''});
    camera = normalizeCamera({...project(place), zoom:14});
  }

  function pointAt(offset:Point):void {
    const point = unproject(panCamera(view, offset.x, offset.y));
    setPoint({latitude:Number(point.latitude.toFixed(7)), longitude:Number(point.longitude.toFixed(7))});
  }

  function adjustZoom(step:number, offset:Point = {x:0, y:0}):void {
    if (!gesture) camera = zoomCamera(camera, step, offset);
  }

  function mapKey(event:KeyboardEvent):void {
    if (saving || !mayEdit || event.altKey || event.ctrlKey || event.metaKey || gesture) return;
    const step = event.shiftKey ? 160 : 48;
    switch (event.key) {
      case 'ArrowLeft': camera = normalizeCamera(panCamera(camera, -step, 0)); break;
      case 'ArrowRight': camera = normalizeCamera(panCamera(camera, step, 0)); break;
      case 'ArrowUp': camera = normalizeCamera(panCamera(camera, 0, -step)); break;
      case 'ArrowDown': camera = normalizeCamera(panCamera(camera, 0, step)); break;
      case '+': case '=': adjustZoom(1); break;
      case '-': adjustZoom(-1); break;
      case 'Enter': case ' ': pointAt({x:0,y:0}); break;
      default: return;
    }
    event.preventDefault();
  }

  function startDrag(event:PointerEvent):void {
    if (event.button !== 0 || gesture) return;
    event.currentTarget instanceof SVGElement && event.currentTarget.setPointerCapture(event.pointerId);
    gesture = {id:event.pointerId, start:{x:event.clientX,y:event.clientY}, moved:false};
  }

  function moveDrag(event:PointerEvent):void {
    if (gesture?.id !== event.pointerId) return;
    const dx = gesture.start.x - event.clientX, dy = gesture.start.y - event.clientY;
    if (!gesture.moved && Math.hypot(dx, dy) < 5) return;
    gesture.moved = true;
    // Keep the committed tile set while dragging; fetch new tiles only when the pan ends.
    preview = panCamera(camera, dx, dy);
  }

  function endDrag(event:PointerEvent):void {
    if (gesture?.id !== event.pointerId) return;
    if (event.type === 'pointerup') {
      if (gesture.moved) camera = normalizeCamera(panCamera(camera, gesture.start.x - event.clientX, gesture.start.y - event.clientY));
      else if (event.currentTarget instanceof SVGElement) {
        const bounds = event.currentTarget.getBoundingClientRect();
        const y = event.clientY - bounds.top - height / 2;
        const worldY = camera.y + y / size;
        if (worldY >= 0 && worldY <= 1) pointAt({x:event.clientX - bounds.left - width / 2, y});
      }
    }
    gesture = null; preview = null;
  }

  function modal(node:HTMLDialogElement) {
    dialog = node;
    node.showModal();
    return {destroy() {
      if (node.open) node.close();
      if (dialog === node) dialog = undefined;
    }};
  }

  function close():void {
    dialog?.close();
    session = null;
  }

  function dialogKeys(event:KeyboardEvent):void {
    event.stopPropagation();
    if (event.key === 'Escape') {
      event.preventDefault();
      if (!saving) close();
    }
  }

  async function save():Promise<void> {
    const active = session;
    if (!active || !isActive(active) || !base || !mayEdit || !draft || !changed || stale || conflict || saving) return;
    const command = locationEdit(base, draft, name);
    saving = true; saveError = '';
    try {
      const result = await active.client.library.editMetadata(active.photo, command);
      if (isActive(active)) {
        saved = {session:active, result};
        saving = false;
        close();
      }
    } catch (cause) {
      if (isActive(active)) {
        saving = false;
        conflict = cause instanceof APIError && (cause.status === 409 || cause.status === 412);
        saveError = message(cause);
      }
      onfailure(cause);
      return;
    }
    onchanged();
  }
</script>

<div class="location-value">
  <div>
    <span class="caption">Location</span>
    {#if currentLocation?.place || currentLocation?.city || currentLocation?.country}
      <strong>{currentLocation.place || [currentLocation.city, currentLocation.country].filter(Boolean).join(', ')}</strong>
    {/if}
    <span>{currentPoint ? coordinatesLabel(currentPoint) : current ? 'No coordinates' : 'Location unavailable'}</span>
    {#if currentLocation?.placeAttribution}<small>{currentLocation.placeAttribution}</small>{/if}
  </div>
  {#if client.canEdit}
    <button type="button" disabled={!mayEdit} onclick={show} data-photo-location-edit>
      {currentPoint ? 'Edit location' : 'Set location'}
    </button>
  {/if}
</div>

{#if session}
  <dialog use:modal aria-labelledby={titleId} data-photo-location onkeydown={dialogKeys}
    onkeyup={event=>event.stopPropagation()} onkeypress={event=>event.stopPropagation()}
    oncancel={event=>{event.preventDefault();event.stopPropagation();if (!saving) close()}}>
    <h2 id={titleId}>Photo location</h2>
    <p>Changes are saved to the catalog, not the original photo.</p>
    <fieldset disabled={saving || !mayEdit}>
      <label>Find a place
        <input type="search" data-photo-location-search value={query} maxlength="256" placeholder="City or place name"
          oninput={event=>{query=event.currentTarget.value;online=null;searchError=''}}>
      </label>
      {#if offlineMatches.length}
        <ul class="results" aria-label="Offline places">
          {#each offlineMatches as place}
            <li><button type="button" data-photo-location-result onclick={()=>choose(place)}>{place.label} <small>Offline</small></button></li>
          {/each}
        </ul>
      {:else if query.trim() && outline}
        <p>No matching places in the offline index.</p>
      {/if}
      <div class="online-options">
        {#if provider?.geocoderEnabled}
          <button type="button" disabled={!queryOK || searching} onclick={()=>void searchOnline()}>
            {searching ? 'Searching online…' : 'Send query to configured geocoder'}
          </button>
          {#if query.trim() && !queryOK}<small>Online search queries must be at most 256 bytes.</small>{/if}
        {/if}
        {#if provider?.tilesEnabled}
          <button type="button" aria-pressed={tilesOn} onclick={()=>{tilesOn=!tilesOn;tileError=false}}>
            {tilesOn ? 'Hide online tiles' : 'Load configured hybrid tiles'}
          </button>
        {/if}
      </div>
      {#if provider?.tilesEnabled || provider?.geocoderEnabled}
        <small>Online tiles disclose the viewed area. Online search sends only the typed query.</small>
      {:else if provider && !providerLoading}
        <small>Offline mode. Online services can be enabled in Optional map services.</small>
      {/if}
      {#if providerError}
        <p role="status">Online settings unavailable. <button type="button" onclick={()=>session && void loadProvider(session)}>Retry</button></p>
      {/if}
      {#if searchError}<p role="alert">Online search failed: {searchError}</p>{/if}
      {#if online}
        {#if online.results.length}
          <ul class="results" aria-label="Online places">
            {#each online.results as place}
              {#if validCenter(place.latitude, place.longitude)}
                <li><button type="button" data-photo-location-result onclick={()=>online && choose(place, online)}>{place.label} <small>Online</small></button></li>
              {/if}
            {/each}
          </ul>
          <small>{[online.provider, online.attribution].filter(Boolean).join(' · ')}</small>
        {:else}
          <p role="status">No online places found.</p>
        {/if}
      {/if}
      <div class="map" bind:clientWidth={width} bind:clientHeight={height}>
        <svg viewBox={`0 0 ${Math.max(1,width)} ${Math.max(1,height)}`} role="button" tabindex={saving || !mayEdit ? -1 : 0}
          aria-label="Location map. Use arrows to pan, plus and minus to zoom, and Enter to set the pin at the center."
          onkeydown={mapKey} onpointerdown={startDrag} onpointermove={moveDrag} onpointerup={endDrag}
          onpointercancel={endDrag} onlostpointercapture={endDrag}>
          <rect width={width} height={height} fill="#111b27"/>
          {#each copies as copy (copy)}
            <g transform={`translate(${left + copy * size},${top}) scale(${size})`}>
              <rect width="1" height="1" fill="#22364c" stroke="#71839a" stroke-width="1" vector-effect="non-scaling-stroke"/>
              {#if outline}
                <path d={outline} fill="#587662" fill-rule="evenodd" vector-effect="non-scaling-stroke" stroke="#a1b6a8" stroke-width=".7"/>
              {/if}
            </g>
          {/each}
          {#if provider && tilesOn}
            {#each tiles as tile (`${provider.revision}/${tile.z}/${tile.column}/${tile.y}`)}
              <image href={tileURL(tile.z,tile.x,tile.y,provider.revision)} width={tileSize} height={tileSize}
                x={left + tile.column * tileSize} y={top + tile.y * tileSize} onerror={()=>tileError=true}/>
            {/each}
          {/if}
          <path d={`M${width/2-7} ${height/2}h14m-7 -7v14`} stroke="#fff" stroke-width="2" opacity=".8"/>
          {#if pin}
            {#each copies as copy (copy)}
              <circle cx={left + (copy + pin.x) * size} cy={top + pin.y * size} r="7" fill="#ffd277" stroke="#20252f" stroke-width="2"/>
            {/each}
          {/if}
        </svg>
      </div>
      <div class="map-controls">
        <button type="button" aria-label="Zoom out" disabled={camera.zoom===0} onclick={()=>adjustZoom(-1)}>−</button>
        <button type="button" aria-label="Zoom in" disabled={camera.zoom===maxZoom} onclick={()=>adjustZoom(1)}>+</button>
        <button type="button" onclick={()=>pointAt({x:0,y:0})}>Set pin at center</button>
        <button type="button" disabled={!draft} onclick={()=>{if (draft) camera=normalizeCamera({...project(draft),zoom:camera.zoom})}}>Center on pin</button>
      </div>
      <small>Drag to pan; click or tap to drop a pin. Offline outline: Natural Earth (public domain).</small>
      {#if tilesOn && provider?.attribution}<small class="credit">{provider.attribution}</small>{/if}
      {#if tileError && tilesOn}<p role="status">Some configured tiles are unavailable. The offline map remains usable.</p>{/if}
      {#if offlineFailed}<p role="status">Offline outline and places unavailable. You can still enter coordinates.</p>{/if}
      <div class="coordinates">
        <label>Latitude <input type="number" step="any" min="-90" max="90" value={latitude}
          oninput={event=>{pinEdited=true;latitude=event.currentTarget.value;name=null}}></label>
        <label>Longitude <input type="number" step="any" min="-180" max="180" value={longitude}
          oninput={event=>{pinEdited=true;longitude=event.currentTarget.value;name=null}}></label>
      </div>
      {#if draft && Math.abs(draft.latitude)>mercatorLimit}
        <small>The map shows this pin at the Web Mercator limit; the entered latitude is saved exactly.</small>
      {/if}
      {#if name}<p>Selected place: {name.label}</p>{/if}
    </fieldset>
    {#if metadataError}
      <p role="alert">Could not load current metadata: {metadataError}
        <button type="button" onclick={()=>session && void loadMetadata(session)}>Retry</button>
      </p>
    {:else if !base}<p role="status">Loading current metadata…</p>
    {:else if stale || conflict}
      <p role="alert">Metadata changed. Cancel and reopen with refreshed metadata before saving.</p>
    {:else if saveError}<p role="alert">{saveError}</p>{/if}
    <footer>
      <button type="button" disabled={saving} onclick={close}>Cancel</button>
      <button type="button" class="primary" data-photo-location-save disabled={!mayEdit || !changed || stale || conflict || saving} onclick={()=>void save()}>
        {saving ? 'Saving…' : 'Save location'}
      </button>
    </footer>
  </dialog>
{/if}

<style>
  .location-value, .online-options, .map-controls, .coordinates, footer {display:flex;align-items:center;gap:.5rem;flex-wrap:wrap}
  .location-value, footer {justify-content:space-between}
  .location-value div {display:grid;min-width:0;overflow-wrap:anywhere;gap:.15rem}
  .caption, small {color:var(--muted,#aab8c5);font-size:.82rem}
  dialog {width:min(46rem,94vw);max-height:90dvh;box-sizing:border-box;overflow:auto;padding:1rem;
    border:1px solid #526477;border-radius:.9rem;background:var(--surface,#202731);color:var(--text,#edf1f7)}
  dialog::backdrop {background:#0009}
  h2 {margin:0}
  p {margin:.5rem 0}
  fieldset {border:0;margin:0;padding:0;min-width:0;display:grid;gap:.5rem}
  fieldset:disabled .map {pointer-events:none}
  label {display:grid;gap:.25rem}
  input {min-width:0;width:100%;box-sizing:border-box}
  .results {list-style:none;padding:0;margin:0;max-height:9rem;overflow:auto}
  .results button {width:100%;text-align:left;margin:.1rem 0}
  .map {height:clamp(12rem,40dvh,26rem);overflow:hidden;border:1px solid #526477;border-radius:.5rem}
  svg {width:100%;height:100%;display:block;touch-action:none;cursor:crosshair;user-select:none}
  svg:focus-visible {outline:2px solid #ffd277;outline-offset:-3px}
  .coordinates label {flex:1 1 9rem}
  .credit {overflow-wrap:anywhere}
  footer {justify-content:flex-end;margin-top:1rem}
</style>
