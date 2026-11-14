<script lang="ts">
  import { onMount, tick } from 'svelte';
  import { APIError, type Client } from './api';
  import { parseBrowseResult, type BrowseItem, type BrowseResult, type RootDTO, type ImportIntent,type MapProviderDTO } from './contracts';
  import { ImagePool, layout, anchoredTop } from './grid';
  import SourceDetails from './SourceDetails.svelte';
  import Discovery from './Discovery.svelte';
  import PairPanel from './PairPanel.svelte';
  import MetadataEditor from './MetadataEditor.svelte';
  import OrganizationPreview from './OrganizationPreview.svelte';
  import FileOperations from './FileOperations.svelte';
  import Migrations from './Migrations.svelte';
  import Preservation from './Preservation.svelte';
  import MetadataSync from './MetadataSync.svelte';
  import DuplicateReview from './DuplicateReview.svelte';
  import Comments from './Comments.svelte';
  import Versions from './Versions.svelte';
  import GroupVersions from './GroupVersions.svelte';
  import Albums from './Albums.svelte';
  import ViewNavigator from './ViewNavigator.svelte';
  import PeopleView from './PeopleView.svelte';
  import MapServices from './MapServices.svelte';
  import { checkProductionLibrary } from './libraryCheck';
  import PhotoTags from './PhotoTags.svelte';
  import TagFiltersPanel from './TagFilters.svelte';
  import type {TagFilters} from './tagSelection';

  let {client,revision,desktop,onfailure,onsettings,requestedFile=null}:{
    client:Client;revision:number;desktop:boolean;onfailure:(cause:unknown)=>void;onsettings:()=>void;
    requestedFile?:{photoId:string;fileId:string;nonce:number}|null;
  }=$props();
  let query=$state(''),search=$state(''),sort=$state('added'),direction=$state('asc'),format=$state(''),status=$state(''),root=$state('');
  let view=$state('Grid'),size=$state(160),fit=$state(true);
  let tagFilters=$state<TagFilters>({any:[],all:[],exclude:[]});
  let bucket=$state(''),bounds=$state(''),noLocation=$state(false),person=$state(''),faceState=$state(''),place=$state(''),cell=$state('');
  let mapProvider=$state<MapProviderDTO|null>(null);
  let album=$state(''),manualAlbum=$state(false),commentDirty=$state(false);
  let width=$state(1000),height=$state(550),top=$state(0),total=$state(0);
  let pages=$state<Record<number,BrowseResult>>({}),failures=$state<Record<number,string>>({});
  let selected=$state(new Map<string,BrowseItem>()),focus=$state(-1);
  let roots=$state<RootDTO[]>([]),error=$state(''),message=$state(''),poolRevision=$state(0);
  let viewer=$state<BrowseItem|null>(null),previewError=$state(''),zoom=$state(1);
  let intent=$state<ImportIntent|null>(null),browserIntent=$state(false);
  let viewport:HTMLDivElement;
  let dialog=$state<HTMLDialogElement>();
  let importDialog=$state<HTMLDialogElement>();
  let awaiting=$state(true),previewNonce=$state(0);
  const active=new Map<number,AbortController>();
  const pool=new ImagePool(()=>{poolRevision++},fetch,key=>{
    const [file,revision]=key.split('/');
    return `/api/v1/media/files/${encodeURIComponent(file!)}/thumbnail?revision=${encodeURIComponent(revision!)}`;
  },45000);
  let mounted=false,generation=0,catalogRevision='',dirty=false,seenIntent='',anchor=-1;
  let refreshingRoots=false,grantStamp='';
  let debounce:ReturnType<typeof setTimeout>;
  const positions=new Map<string,{top:number;sort:string;direction:string}>();
  const geometry=$derived(layout(total,width,height,size,top,view==='List'||view==='Details'));
  const rows=$derived(Array.from({length:Math.max(0,geometry.last-geometry.first)},(_,i)=>geometry.first+i));
  const visible=$derived.by(()=>{
    const result:{index:number;photo:BrowseItem}[]=[];
    for(let i=geometry.start;i<geometry.end;i++){const photo=at(i);if(photo)result.push({index:i,photo})}
    return result;
  });
  const filmstrip=$derived.by(()=>{
    const items=[...selected.values()];
    if(viewer&&!items.some(x=>x.id===viewer?.id))items.unshift(viewer);
    for(const {photo} of visible)if(items.length<24&&!items.some(x=>x.id===photo.id))items.push(photo);
    return items.slice(0,24);
  });
  function at(index:number):BrowseItem|undefined{return pages[Math.floor(index/200)*200]?.items[index%200]}
  function key(photo:BrowseItem):string{return `${photo.fileId}/${photo.sourceRevision}`}
  function image(photo:BrowseItem){void poolRevision;return pool.get(key(photo))}
  function media(photo:BrowseItem,kind:'preview'|'original'):string{return `/api/v1/media/files/${encodeURIComponent(photo.fileId)}/${kind}?revision=${encodeURIComponent(photo.sourceRevision)}`}
  function timelineDate(photo:BrowseItem):string{
    if(!['utc','assumed_utc'].includes(photo.dateState))return photo.dateKey||photo.bucket;
    if(photo.precision==='minute')return photo.dateKey.slice(0,16)+'Z';
    if(photo.precision==='second')return photo.dateKey.slice(0,19)+'Z';
    return photo.dateKey.replace(/0+Z$/,'Z').replace(/\.Z$/,'Z');
  }
  function fail(cause:unknown):void{if(!mounted)return;error=cause instanceof Error?cause.message:String(cause);onfailure(cause)}
  function parameters(offset:number):URLSearchParams{
    const p=new URLSearchParams({q:search,sort,direction,format,status,root,at:String(offset),limit:'200'});
    if(catalogRevision)p.set('revision',catalogRevision);
    if(album)p.set('album',album);
    if(bucket)p.set('bucket',bucket);
    if(bounds)p.set('bounds',bounds);
    if(cell)p.set('cell',cell);
    if(noLocation)p.set('noLocation','true');
    if(person)p.set('person',person);
    if(faceState)p.set('faceState',faceState);
    if(place)p.set('place',place);
    for(const [kind,tags] of Object.entries(tagFilters))if(tags.length)p.set('tag'+kind[0]!.toUpperCase()+kind.slice(1),tags.map(tag=>tag.id).join(','));
    return p;
  }
  const viewFilters=$derived.by(()=>{const p=parameters(0);p.delete('revision');p.delete('at');return p.toString()});
  function chooseBucket(key:string):void{bucket=key;reset(true)}
  function chooseBounds(value:string,missing:boolean,nextCell=''):void{bounds=value;noLocation=missing;cell=nextCell;reset(true)}
  function choosePerson(value:string,state:string):void{person=value;faceState=state;reset(true)}
  function updatePages():void{
    if(!mounted)return;
    const needed=awaiting?[0]:Array.from(new Set([Math.floor(geometry.start/200)*200,Math.floor(Math.max(geometry.start,geometry.end-1)/200)*200]));
    for(const [offset,c]of active)if(!needed.includes(offset))c.abort();
    for(const offset of needed){
      if(active.size>=2||pages[offset]||failures[offset]||active.has(offset))continue;
      const controller=new AbortController(),epoch=generation;
      let timeout=false;
      const timer=setTimeout(()=>{timeout=true;controller.abort()},15000);
      active.set(offset,controller);
      void fetch('/api/v1/library/browse?'+parameters(offset),{signal:controller.signal,credentials:'same-origin'})
        .then(async response=>{
          const value:unknown=await response.json();
          if(!mounted||epoch!==generation||controller.signal.aborted)return;
          if(response.status===409){message='Library changed; refreshing the current window without clearing selection.';reset(false);return}
          if(!response.ok)throw new APIError(`Library HTTP ${response.status}: ${JSON.stringify(value)}`,response.status,response.headers.get('X-Piclib-Host')??'',response.status===401?'unauthenticated':'');
          const page=parseBrowseResult(value);
          if(page.offset!==offset||page.items.length>200||page.total<0)throw Error('Invalid browse window');
          catalogRevision=page.revision;total=page.total;awaiting=false;
          const next={...pages,[offset]:page};
          const offsets=Object.keys(next).map(Number).sort((a,b)=>Math.abs(a-geometry.start)-Math.abs(b-geometry.start));
          for(const stale of offsets.slice(6))delete next[stale];
          pages=next;
          if(viewer){const refreshed=page.items.find(x=>x.id===viewer?.id);if(refreshed)viewer=refreshed}
          for(const p of page.items)if(selected.has(p.id))selected.set(p.id,p);
          selected=new Map(selected);
          if(top>Math.max(0,geometry.height-height)){top=Math.max(0,geometry.height-height);viewport.scrollTop=top}
        })
        .catch((cause:unknown)=>{if(mounted&&epoch===generation&&(!controller.signal.aborted||timeout)){failures={...failures,[offset]:timeout?'Library request timed out':String(cause)};fail(cause)}})
        .finally(()=>{clearTimeout(timer);if(active.get(offset)===controller)active.delete(offset);updatePages()});
    }
  }
  function reset(toStart:boolean):void{
    generation++;catalogRevision='';awaiting=true;
    for(const controller of active.values())controller.abort();
    pages={};failures={};
    if(toStart){top=0;focus=-1;anchor=-1;if(viewport)viewport.scrollTop=0}
    updatePages();
  }
  function changeFilters():void{reset(true)}
  async function changeView(next:string):Promise<void>{
    if(next!==view&&!leaveDraft())return;
    positions.set(view,{top,sort,direction});
    const saved=positions.get(next);view=next;
    if(saved){sort=saved.sort==='album'&&!manualAlbum?'added':saved.sort;direction=saved.direction}
    else if(next==='Timeline'){sort='date';direction='desc'}
    reset(false);
    await tick();top=saved?.top??0;viewport.scrollTop=top;updatePages();
  }
  async function resize(nextWidth:number,nextHeight:number):Promise<void>{
    const index=Math.floor(top/geometry.rowHeight)*geometry.columns,fraction=top%geometry.rowHeight/geometry.rowHeight;
    width=Math.max(200,nextWidth);height=Math.max(200,nextHeight);
    await tick();top=anchoredTop(index,fraction,geometry.columns,geometry.rowHeight);viewport.scrollTop=top;
  }
  async function changeSize(value:number):Promise<void>{
    const index=Math.floor(top/geometry.rowHeight)*geometry.columns,fraction=top%geometry.rowHeight/geometry.rowHeight;
    size=value;await tick();top=anchoredTop(index,fraction,geometry.columns,geometry.rowHeight);viewport.scrollTop=top;
  }
  function select(index:number,event:{shiftKey:boolean;metaKey:boolean;ctrlKey:boolean}):void{
    const photo=at(index);if(!photo)return;
    if(view==='Details'&&!leaveDraft())return;
    const next=event.metaKey||event.ctrlKey||event.shiftKey?new Map(selected):new Map<string,BrowseItem>();
    if(event.shiftKey&&anchor>=0){
      if(Math.abs(index-anchor)>199){message='Range selection is limited to 200 loaded records; select a smaller range.';return}
      const range:BrowseItem[]=[];
      for(let i=Math.min(anchor,index);i<=Math.max(anchor,index);i++){const p=at(i);if(!p){message='Load this range before shift-selecting it.';return}range.push(p)}
      for(const p of range)next.set(p.id,p);
    }else if((event.metaKey||event.ctrlKey)&&next.has(photo.id))next.delete(photo.id);
    else next.set(photo.id,photo);
    if(next.size>1000){message='Selection is limited to 1,000 records.';return}
    selected=next;focus=index;if(!event.shiftKey)anchor=index;
  }
  function leaveDraft():boolean{if(commentDirty&&!confirm('Discard the unsaved comment draft before leaving this picture?'))return false;commentDirty=false;return true}
  let viewerRequest=0;
  function closeViewer(){if(leaveDraft()){viewerRequest++;viewer=null}}
  function open(photo:BrowseItem):void{if(viewer?.id!==photo.id&&!leaveDraft())return;viewerRequest++;viewer=photo;previewError='';zoom=1}
  function selectAlbum(id:string,manual:boolean){if(!leaveDraft())return;album=id;manualAlbum=manual;sort=manual?'album':'added';reset(true)}
  function grouped(id:string){const retained=selected.get(id);selected=retained?new Map([[id,retained]]):new Map();reset(false)}
  function dragPicture(event:DragEvent,photo:BrowseItem){
    const ids=selected.has(photo.id)?[...selected.keys()]:[photo.id];
    event.dataTransfer?.setData('application/x-piclib-photo-ids',JSON.stringify(ids));
    if(event.dataTransfer)event.dataTransfer.effectAllowed='copy';
  }
  function settings():void{
    const node=document.querySelector<HTMLDetailsElement>('[data-library-settings]');
    if(node){node.open=true;node.scrollIntoView()}
  }
  async function openPair(id:string,fileID:string):Promise<void>{
    const request=++viewerRequest,active=client;
    try{
      const [p,files]=await Promise.all([active.library.photo(id),active.library.files(id)]);
      if(!mounted||request!==viewerRequest||client!==active)return;
      const file=files.files.find(x=>x.id===fileID&&x.status!=='retired');if(!file)throw Error('Requested photo has no active source instance');
      open({id:p.id,description:p.description,revision:p.revision,fileId:file.id,fileRevision:file.revision,rootId:file.rootId,path:file.path,status:file.status,format:file.format,width:file.width,height:file.height,date:'',camera:'',sourceRevision:file.sourceRevision,dateKey:'',bucket:'unknown',precision:'',dateState:'unknown',latitude:0,longitude:0,locationState:'no_location',place:''});
    }catch(cause){if(mounted&&request===viewerRequest&&client===active)fail(cause)}
  }
  function moveViewer(delta:number):void{
    if(!viewer)return;
    const i=filmstrip.findIndex(x=>x.id===viewer?.id),next=filmstrip[i+delta];if(next)open(next);
  }
  function keyboard(event:KeyboardEvent):void{
    if(event.key==='Enter'){const p=at(focus);if(p){event.preventDefault();open(p)};return}
    if(event.key===' '){if(focus>=0){event.preventDefault();select(focus,{shiftKey:event.shiftKey,ctrlKey:true,metaKey:false})};return}
    let delta=0;
    if(event.key==='ArrowRight')delta=1;if(event.key==='ArrowLeft')delta=-1;
    if(event.key==='ArrowDown')delta=geometry.columns;if(event.key==='ArrowUp')delta=-geometry.columns;
    if(!delta)return;event.preventDefault();
    focus=Math.min(total-1,Math.max(0,(focus<0?0:focus)+delta));
    const target=Math.floor(focus/geometry.columns)*geometry.rowHeight;
    if(target<top||target+geometry.rowHeight>top+height){top=target;viewport.scrollTop=top}
    if(at(focus))select(focus,{shiftKey:event.shiftKey,ctrlKey:event.ctrlKey,metaKey:event.metaKey});
  }
  async function loadIntent():Promise<void>{
    if(!desktop||!client.canEdit||!mounted)return;
    try{const next=await client.library.importIntent();if(mounted&&next.revision&&next.revision!==seenIntent){seenIntent=next.revision;intent=next}}
    catch(cause){fail(cause)}
  }
  async function refreshRoots():Promise<void>{
    if(refreshingRoots)return;
    refreshingRoots=true;
    try{
      const data=await client.library.roots();
      if(!mounted)return;
      const stamp=data.roots.map(r=>`${r.id}/${r.revision}/${r.active}`).sort().join(',');
      if(grantStamp&&stamp!==grantStamp){
        pool.clear();viewer=null;selected=new Map();anchor=-1;
        message='Source authorization changed; cached pictures and selection were cleared.';
      }
      grantStamp=stamp;roots=data.roots.filter(r=>!r.forgotten);if(root&&!roots.some(r=>r.id===root))root='';reset(false);
    }catch(cause){fail(cause)}
    finally{refreshingRoots=false}
  }
  function drop(event:DragEvent):void{
    if(!event.dataTransfer?.types.includes('Files'))return;
    event.preventDefault();
    if(!client.canEdit)return;
    if(desktop){
      const files=Array.from(event.dataTransfer.files);
      if(files.length>200){error='An import intent is limited to 200 files. Nothing was imported.';return}
      if(files.length)intent={revision:'',names:files.map(file=>file.name),source:'native desktop drop'};
      else message='Native file drop opens an import intent. No files are read, authorized or imported.';
    }
    else browserIntent=true;
  }
  $effect(()=>{geometry.start;geometry.end;pages;updatePages()});
  $effect(()=>{pool.want([...visible.map(x=>x.photo),...(viewer?filmstrip:[])].filter(x=>x.fileId).map(key))});
  $effect(()=>{revision;if(mounted){dirty=true;void loadIntent()}});
  $effect(()=>{const request=requestedFile;if(mounted&&request)void openPair(request.photoId,request.fileId)});
  $effect(()=>{const value=query;clearTimeout(debounce);debounce=setTimeout(()=>{if(search!==value){search=value;reset(true)}},180)});
  $effect(()=>{if(viewer&&dialog&&!dialog.open)dialog.showModal()});
  $effect(()=>{if((intent||browserIntent)&&importDialog&&!importDialog.open)importDialog.showModal()});
  onMount(()=>{
    mounted=true;
    const observer=new ResizeObserver(entries=>{const box=entries[0]?.contentRect;if(box)void resize(box.width,box.height)});
    observer.observe(viewport);
    void refreshRoots();
    void loadIntent();reset(true);
    if(desktop&&client.session.smoke)void checkProductionLibrary(client).catch(cause=>{
      fail(cause);
      void client.command('desktop/library-check-failure',{error:String(cause).slice(0,600)}).catch(fail);
    });
    const timer=setInterval(()=>{if(dirty&&!refreshingRoots){dirty=false;void refreshRoots()}},1500);
    return()=>{mounted=false;observer.disconnect();clearInterval(timer);clearTimeout(debounce);for(const c of active.values())c.abort();pool.dispose()};
  });
</script>

<svelte:window ondragover={event=>{if(event.dataTransfer?.types.includes('Files'))event.preventDefault()}} ondrop={drop}/>
<header class="application-bar">
  <h1>Piclib</h1>
  <label><span>Global search</span><input type="search" bind:value={query} maxlength="256" placeholder="Descriptions, tags, filenames, camera, date or photo ID"/></label>
  <button onclick={onsettings} data-open-settings>Settings</button>
  <span>Reference-only library</span>
</header>
<nav aria-label="Library views">
  {#each ['Grid','Timeline','List','Details','Albums','Folders','Map','People','Compare'] as destination}
    <button aria-pressed={view===destination} onclick={()=>void changeView(destination)} title={destination}>{destination}</button>
  {/each}
</nav>
<div class="production-library">
  <aside aria-label="Library filters">
    <h2>Library</h2><p>{total.toLocaleString()} matching photos</p>
    <Albums {client} selected={[...selected.keys()]} active={album} onselect={selectAlbum} {onfailure}/>
    <button onclick={settings}>{client.canEdit?'Manage sources and scans':'Session settings'}</button>
    <button onclick={()=>{const panel=document.querySelector<HTMLDetailsElement>('[data-duplicate-review]');if(panel){panel.open=true;panel.scrollIntoView({block:'start'})}}}>Review duplicates and related editions</button>
    <label>Source folder<select bind:value={root} onchange={changeFilters}><option value="">All authorized sources</option>{#each roots as r(r.id)}<option value={r.id}>{r.name} ({r.kind==='managed'?'managed':'unmanaged'}, {r.availability})</option>{/each}</select></label>
    <label>Format<select bind:value={format} onchange={changeFilters}><option value="">All formats</option>{#each ['jpeg','orf','png','tiff'] as f}<option value={f}>{f.toUpperCase()}</option>{/each}</select></label>
    <label>Catalog source state<select bind:value={status} onchange={changeFilters}><option value="">All states</option>{#each ['present','missing','revoked','unbacked'] as s}<option value={s}>{s}</option>{/each}</select></label>
    <label>Saved place name<input bind:value={place} maxlength="256" onchange={changeFilters}/></label>
    <TagFiltersPanel {client} filters={tagFilters} onchange={filters=>{tagFilters=filters;reset(true)}} {onfailure}/>
    {#if bucket||bounds||cell||noLocation||person||faceState||place}<p>View filters: {bucket} {bounds} {cell} {noLocation?'No location / review':''} {person?'Selected identity':''} {faceState} {place}</p><button onclick={()=>{bucket='';bounds='';cell='';noLocation=false;person='';faceState='';place='';reset(true)}}>Clear date/place/people filters</button>{/if}
    <p class="grid-hint">State filters use catalog observations. Offline/changed originals remain visible with errors. Imports and organization require the separate verified preview and write-approval workflow below. Embedded JPEG XMP changes require separate conflict review, explicit consent and a recoverable metadata operation; ORF originals are never rewritten.</p>
    {#if client.canEdit}{#if desktop}<button onclick={()=>void client.library.chooseImportIntent().catch(fail)}>Choose files for import intent</button>{:else}<button onclick={()=>{browserIntent=true}}>About browser upload</button>{/if}{/if}
  </aside>
  <div class="photo-workspace">
    <div class="grid-toolbar">
      <label>Sort<select bind:value={sort} onchange={changeFilters}><option value="added">Added / stable ID</option><option value="name">Filename</option><option value="date">Capture date (UTC; partial precision retained)</option>{#if manualAlbum}<option value="album">Custom album order</option>{/if}</select></label>
      <label>Direction<select bind:value={direction} onchange={changeFilters}><option value="asc">Ascending</option><option value="desc">Descending</option></select></label>
      <label>Thumbnail size<input type="range" min="120" max="260" step="20" value={size} oninput={event=>void changeSize(Number(event.currentTarget.value))}/></label>
      <label><input type="checkbox" bind:checked={fit}/> Fit instead of fill</label>
      <button onclick={()=>reset(false)}>Refresh</button>
      <button disabled={!selected.size} onclick={()=>{const p=selected.values().next().value;if(p)open(p)}}>Open selected</button>
      <button data-clear-photo-selection onclick={()=>{if(leaveDraft()){selected=new Map();anchor=-1}}}>Clear {selected.size} selected</button>
    </div>
    {#if view==='Timeline'||view==='Map'}{#key view}<ViewNavigator {client} {view} {revision} filters={viewFilters} provider={mapProvider} onbucket={chooseBucket} onbounds={chooseBounds} {onfailure}/>{/key}{/if}
    {#if view==='Map'}<MapServices {client} photo={selected.values().next().value} ontiles={provider=>mapProvider=provider} onchanged={()=>reset(false)} {onfailure}/>{/if}
    {#if view==='People'}<PeopleView {client} {revision} selected={[...selected.values()]} photo={selected.values().next().value} onfilter={choosePerson} onchanged={()=>reset(false)} {onfailure}/>{/if}
    {#if view==='Map'&&selected.size}{@const photo=selected.values().next().value}{#if photo}{#key photo.id}<MetadataEditor {client} photo={photo.id} {onfailure}/>{/key}{/if}{/if}
    {#if client.canEdit}<Discovery {client} {revision} {desktop} photos={[...selected.keys()]} {onfailure} onchanged={refreshRoots}/>{/if}
    <OrganizationPreview {client} photos={[...selected.keys()]} {onfailure}/>
    {#if selected.size}<PhotoTags {client} photos={[...selected.values()].map(photo=>({id:photo.id,revision:photo.revision}))} {revision} bulk={true} {onfailure} onchanged={()=>reset(false)}/>{/if}
    {#if client.canEdit}<FileOperations {client} {onfailure}/>{/if}
    {#if client.isOwner}<Migrations {client} {onfailure}/>
    <Preservation {client} photos={[...selected.keys()]} {onfailure}/>{/if}
    {#if client.isOwner && selected.size}{@const syncPhoto=selected.values().next().value}{#if syncPhoto}{#key syncPhoto.id}<MetadataSync {client} photo={syncPhoto.id} initialFile={syncPhoto.fileId} {onfailure}/>{/key}{/if}{/if}
    <DuplicateReview {client} {onfailure} selected={[...selected.values()]} onchanged={()=>reset(false)}/>
    {#if client.canEdit}{#if !commentDirty}<GroupVersions {client} photos={[...selected.keys()]} {onfailure} onchanged={grouped}/>{:else}<p>Save or discard the comment draft before grouping pictures.</p>{/if}{/if}
    <p class="grid-hint">Click selects; Cmd/Ctrl-click toggles; Shift-click selects a loaded range. Arrow keys navigate; Space toggles; Enter opens. Double-click opens the viewer. Selection and filters survive view changes. Timeline uses UTC for resolved instants and retains partial precision and explicit unknown/review groups.</p>
    {#if error}<p role="alert">{error} <button onclick={()=>{error='';reset(false)}}>Retry library</button></p>{/if}
    {#if awaiting}<p role="status">Loading authoritative library window…</p>{/if}
    {#if message}<p role="status">{message}</p>{/if}
    <div id="photo-library-grid" class:list={view==='List'||view==='Details'} class="grid-viewport" bind:this={viewport} tabindex="0" role="grid" aria-label="Photo library" aria-rowcount={Math.ceil(total/geometry.columns)} onkeydown={keyboard} onscroll={()=>{top=viewport.scrollTop}}>
      <div class="grid-space" style:height={`${geometry.height}px`}>
        {#if total===0&&!awaiting}<p class="empty-grid">No matching photos. Authorize a source and run a reference scan, or change the search/filters.</p>{/if}
        {#each rows as row(row)}
          <div class="photo-row" role="row" style:top={`${row*geometry.rowHeight}px`} style:height={`${geometry.rowHeight}px`} style:grid-template-columns={`repeat(${geometry.columns},minmax(0,1fr))`}>
            {#each Array.from({length:Math.min(geometry.columns,total-row*geometry.columns)},(_,column)=>row*geometry.columns+column) as index(index)}
              {@const photo=at(index)}
              <div class="photo-cell" role="gridcell" aria-selected={photo?selected.has(photo.id):false}>
                {#if photo}
                  {@const thumbnail=image(photo)}
                  <button class="photo-button" data-photo-id={photo.id} draggable="true" ondragstart={event=>dragPicture(event,photo)} class:focused={focus===index} tabindex={focus===index?0:-1} onclick={event=>select(index,event)} ondblclick={()=>open(photo)} aria-label={`${photo.path||photo.description||'Photo '+photo.id}; ${photo.format}; ${photo.status}`}>
                    <span class="thumbnail" style:height={`${view==='List'||view==='Details'?80:size}px`}>
                      {#if thumbnail?.url}<img src={thumbnail.url} alt={photo.path||'Photo '+photo.id} style:object-fit={fit?'contain':'cover'}/>{:else}<span>{thumbnail?.error||(!photo.fileId?'No source': 'Loading thumbnail…')}</span>{/if}
                    </span>
                    <span class="photo-caption">{#if view==='Timeline'&&(index===0||at(index-1)?.bucket!==photo.bucket)}<strong>{photo.bucket}</strong>{/if}{photo.description||photo.path||'Untitled'}<small>{view==='Timeline'?`${timelineDate(photo)} · ${photo.precision||'unknown precision'} · ${photo.dateState}`:view==='Map'?`${photo.place||photo.locationState}${photo.locationState==='located'?` · ${photo.latitude}, ${photo.longitude}`:''}`:`${photo.format.toUpperCase()} · ${photo.status}`} · {photo.id}</small></span>
                  </button>
                  {#if thumbnail?.error}<button class="retry-image" onclick={()=>pool.retry(key(photo))}>Retry thumbnail</button>{/if}
                {:else}<span class="loading">{failures[Math.floor(index/200)*200]||'Loading library window…'}</span>{/if}
              </div>
            {/each}
          </div>
        {/each}
      </div>
    </div>
    {#if (view==='Details'||view==='Compare')&&selected.size&&!viewer}
      {@const photo=selected.values().next().value}
      {#if photo}{#key photo.id}<Versions {client} photo={photo.id} {onfailure} onchanged={()=>reset(false)}/>{#if view==='Details'}<Comments {client} photo={photo.id} {onfailure} ondirty={value=>commentDirty=value}/><MetadataEditor {client} photo={photo.id} {onfailure}/>{/if}{/key}<SourceDetails {client} photo={photo.id} {revision} onfailure={onfailure}/>{/if}
    {/if}
  </div>
</div>
{#if viewer}
  <dialog class="photo-viewer production-viewer" bind:this={dialog} onclose={()=>{viewer=null}} oncancel={event=>{if(!leaveDraft())event.preventDefault();else viewer=null}} onkeydown={event=>{if(event.target instanceof Element&&event.target.closest('input,textarea,select,button,a,[contenteditable]'))return;if(event.key==='ArrowLeft'){event.preventDefault();moveViewer(-1)}if(event.key==='ArrowRight'){event.preventDefault();moveViewer(1)}}} aria-label="Photo viewer">
    <h2>{viewer.description||viewer.path||'Photo '+viewer.id}</h2>
    <p>{viewer.format==='orf'?'RAW preview — embedded JPEG when available,     otherwise supported libraw-go ORF rendering; not the original RAW pixels.':'Oriented read-only preview'} · {viewer.width} x {viewer.height} · {viewer.status}</p>
    <p>Photo {viewer.id} · File {viewer.fileId||'none'} · {viewer.date||'Unknown capture date'} · {viewer.camera}</p>
    <div class="grid-toolbar">
      <button onclick={closeViewer} data-close-viewer>Close viewer</button><button onclick={()=>moveViewer(-1)}>Previous</button><button onclick={()=>moveViewer(1)}>Next</button>
      <button onclick={()=>{zoom=Math.max(0.25,zoom/1.5)}}>Zoom out</button><button onclick={()=>{zoom=Math.min(8,zoom*1.5)}}>Zoom in</button><button onclick={()=>{zoom=1}}>Fit preview</button>
      {#if viewer.fileId}<a href={media(viewer,'original')} download target="_blank" rel="noreferrer">Download unchanged original</a>{/if}
    </div>
    <p class="grid-hint">Zoom {Math.round(zoom*100)}% of the bounded 1280-pixel preview. Download preserves original bytes. Missing, changed or revoked originals are never substituted.</p>
    {#if previewError}<p role="alert">{previewError}</p><button onclick={()=>{previewError='';previewNonce++}}>Retry preview</button>{/if}
    {#if viewer.fileId}
      {#key viewer.id+viewer.sourceRevision+previewNonce}
        <div class="viewer-pan"><img class="viewer-image" src={media(viewer,'preview')} alt={`Oriented preview of ${viewer.path}`} style:width={`${zoom*100}%`} onerror={()=>{previewError='Preview unavailable: source may be missing, changed, revoked or metadata unreadable. Refresh or rescan; no substitute original is served.'}}/></div>
      {/key}
    {/if}
    <div class="filmstrip" aria-label="Viewer filmstrip">{#each filmstrip as photo(photo.id)}<button aria-pressed={viewer.id===photo.id} onclick={()=>open(photo)}>{#if image(photo)?.url}<img src={image(photo)?.url} alt={photo.path} width="100" height="70"/>{/if}{photo.path||photo.id}</button>{/each}</div>
    <SourceDetails {client} photo={viewer.id} {revision} onfailure={onfailure}/>
    {#key viewer.id}<Comments {client} photo={viewer.id} {onfailure} ondirty={value=>commentDirty=value}/><Versions {client} photo={viewer.id} {onfailure} onchanged={()=>reset(false)}/><MetadataEditor {client} photo={viewer.id} {onfailure}/>{#if client.isOwner}<MetadataSync {client} photo={viewer.id} initialFile={viewer.fileId} {onfailure}/>{/if}{/key}
    {#key viewer.id}<PhotoTags {client} photos={[{id:viewer.id,revision:viewer.revision}]} {revision} {onfailure} onchanged={()=>reset(false)}/>{/key}
    <PairPanel {client} photo={viewer.id} {revision} candidates={[...selected.values(),viewer]} onopen={(id,file)=>void openPair(id,file)} onfailure={onfailure}/>
  </dialog>
{/if}
{#if intent||browserIntent}
  <dialog class="import-intent" bind:this={importDialog} onclose={()=>{intent=null;browserIntent=false}} oncancel={()=>{intent=null;browserIntent=false}} aria-label="Import intent">
    <h2>{browserIntent?'Explicit browser upload':'Native import intent'}</h2>
    <p>{browserIntent?'Browser drops cannot read server paths and do not upload automatically. Use Private browser staging under Verified imports, then review and approve an import copy. Nothing was uploaded or imported by this drop.':'Files were named by the native chooser/drop only. No bytes were read, source grants created, scans started or files imported. Authorize the containing source root separately, then enter its relative file under Verified imports to inspect and approve a copy.'}</p>
    {#if intent}<p>{intent.source}</p><ul>{#each intent.names as name}<li>{name}</li>{/each}</ul>{/if}
    <button onclick={()=>{intent=null;browserIntent=false}}>Dismiss without importing</button>
  </dialog>
{/if}
