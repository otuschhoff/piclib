<script lang="ts">
  import {onMount} from 'svelte';
  import type {Client} from './api';
  import type {AlbumDTO,AlbumCommand} from './contracts';
  import Icon from './Icon.svelte';
  let {client,selected,active,filterAlbums=[],revision=0,onselect,onfailure,onname}:{client:Client;selected:string[];active:string;filterAlbums?:string[];revision?:number;onselect:(id:string,manual:boolean,name?:string)=>void;onfailure:(cause:unknown)=>void;onname?:(name:string)=>void}=$props();
  let albums=$state<AlbumDTO[]>([]),editing=$state<AlbumDTO|null>(null);
  let name=$state(''),description=$state(''),parent=$state(''),kind=$state('manual'),position=$state(0);
  let search=$state(''),format=$state(''),year=$state(''),rating=$state('');
  let error=$state(''),message=$state(''),busy=$state(false),formOpen=$state(false);
  let collapsed=$state(new Set<string>());
  const current=$derived(albums.find(a=>a.id===active));
  const tree=$derived.by(()=>{
    const result:AlbumDTO[]=[];
    function visit(parent:string){for(const a of albums)if(a.parentId===parent){result.push(a);if(!collapsed.has(a.id))visit(a.id)}}
    visit('');return result;
  });
  function fail(cause:unknown){error=String(cause);onfailure(cause)}
  let mounted=false,loading=false,reload=false;
  async function load(){
    if(!mounted)return;
    if(loading){reload=true;return}
    loading=true;const activeClient=client;
    try{const result=await activeClient.library.albums();if(mounted&&client===activeClient){albums=result.albums;error=''}}
    catch(cause){if(mounted&&client===activeClient)fail(cause)}
    finally{loading=false;if(mounted&&reload){reload=false;void load()}}
  }
  function command(a:AlbumDTO,action:string,photos:string[]=[]):AlbumCommand{return {id:a.id,parentId:a.parentId,kind:a.kind,name:a.name,description:a.description,rule:a.rule,position:a.position,action,photos,expectedRevision:a.revision}}
  function edit(a:AlbumDTO|null){if(a)formOpen=true;editing=a;name=a?.name??'';description=a?.description??'';parent=a?.parentId??'';kind=a?.kind??'manual';position=a?.position??0;search=a?.rule.search??'';format=a?.rule.format??'';year=a?.rule.year??'';rating=a?.rule.minRating===null||a?.rule.minRating===undefined?'':String(a.rule.minRating)}
  async function save(){
    busy=true;try{
      const result=await client.library.saveAlbum({id:editing?.id??'',parentId:parent,kind,name,description,position,expectedRevision:editing?.revision??'',action:'save',photos:[],rule:{search:kind==='smart'?search:'',format:kind==='smart'?format:'',year:kind==='smart'?year:'',minRating:kind==='smart'&&rating!==''?Number(rating):null}});
      editing=result;message='Album saved to catalog.';await load();
    }catch(cause){fail(cause)}finally{busy=false}
  }
  async function members(a:AlbumDTO,action:'add'|'remove',ids=selected){
    if(!ids.length)return;
    if(ids.length>1000){fail(Error('Change album membership for up to 1,000 selected photos at a time.'));return}
    busy=true;
    try{await client.library.albumAction(command(a,action,ids));message=`Album membership ${action==='add'?'added':'removed'}; files unchanged.`;await load();onselect(a.id,true,a.name)}catch(cause){fail(cause)}finally{busy=false}
  }
  async function remove(a:AlbumDTO){
    if(!confirm(`Remove album "${a.name}" from navigation? This never deletes photos. Nonempty folders must be emptied first.`))return;
    try{await client.library.albumAction(command(a,'delete'));if(active===a.id)onselect('',false);edit(null);await load()}catch(cause){fail(cause)}
  }
  async function reorder(delta:number){
    if(!current||selected.length!==1)return;
    try{
      const ids=(await client.library.albumMembers(current.id)).photos,i=ids.indexOf(selected[0]!),j=i+delta;
      if(i<0||j<0||j>=ids.length){message='Selected photo cannot move in that direction.';return}
      [ids[i],ids[j]]=[ids[j]!,ids[i]!];await client.library.albumAction(command(current,'order',ids));await load();onselect(current.id,true,current.name);
    }catch(cause){fail(cause)}
  }
  function drop(event:DragEvent,a:AlbumDTO){
    if(!client.canEdit||a.kind!=='manual'||!event.dataTransfer?.types.includes('application/x-piclib-photo-ids'))return;
    event.preventDefault();event.stopPropagation();
    try{
      const payload=event.dataTransfer.getData('application/x-piclib-photo-ids');if(payload.length>32768)throw Error('Membership drop is too large');
      const ids:unknown=JSON.parse(payload);
      if(!Array.isArray(ids)||ids.length<1||ids.length>1000||!ids.every((id:unknown)=>typeof id==='string'&&/^[1-9a-hjkmnp-tv-z][0-9a-hjkmnp-tv-z]*$/.test(id)))throw Error('Invalid internal photo membership drop');
      void members(a,'add',ids);
    }catch(cause){fail(cause)}
  }
  function depth(a:AlbumDTO){let n=0,id=a.parentId;while(id&&n<64){n++;id=albums.find(a=>a.id===id)?.parentId??''}return n}
  $effect(()=>{revision;if(mounted)void load()});
  $effect(()=>{if(current)onname?.(current.name)});
  onMount(()=>{mounted=true;void load();return()=>{mounted=false}});
</script>
<section class="albums-panel" aria-label="Album organization">
  <h2>Albums</h2>
  <button onclick={()=>{onselect('',false)}} aria-pressed={!active&&!filterAlbums.length}><Icon name="image"/>All photos</button>
  {#if error}<p role="alert">{error} Refresh current albums before explicitly retrying; form drafts are retained.</p>{/if}
  {#if message}<p role="status">{message}</p>{/if}
  <ul>{#each tree as a(a.id)}
    <li style:margin-left={`${depth(a)*10}px`}>
      <button data-album-id={a.id} data-album-folder={a.kind==='folder'?a.id:undefined} aria-pressed={a.kind==='folder'?undefined:a.id===active||filterAlbums.includes(a.id)} aria-expanded={a.kind==='folder'?!collapsed.has(a.id):undefined} onclick={()=>{if(a.kind==='folder'){const next=new Set(collapsed);if(next.has(a.id))next.delete(a.id);else next.add(a.id);collapsed=next}else onselect(a.id,a.kind==='manual',a.name)}} ondragover={event=>{if(a.kind==='manual'&&event.dataTransfer?.types.includes('application/x-piclib-photo-ids'))event.preventDefault()}} ondrop={event=>drop(event,a)}><Icon name={a.kind==='folder'?'folder':a.kind==='smart'?'filter':'album'}/>{a.kind==='folder'?'Folder: ':a.kind==='smart'?'Smart: ':''}{a.name}</button>
      {#if client.canEdit}<details class="album-actions"><summary aria-label={'Actions for '+a.name}>Actions</summary><button aria-label={`Edit album ${a.name}`} onclick={()=>edit(a)}>Edit</button><button aria-label={`Remove album ${a.name}`} onclick={()=>void remove(a)}>Remove</button></details>{/if}
    </li>
  {/each}</ul>
  {#if client.canEdit && current?.kind==='manual'}
    <button disabled={busy||!selected.length} onclick={()=>void members(current!,'add')}>Add selected to album</button>
    <button disabled={busy||!selected.length} onclick={()=>void members(current!,'remove')}>Remove selected from album</button>
    <button disabled={busy||selected.length!==1} onclick={()=>void reorder(-1)}>Earlier in album</button><button disabled={busy||selected.length!==1} onclick={()=>void reorder(1)}>Later in album</button>
  {/if}
  {#if client.canEdit}<details bind:open={formOpen}><summary>Create or edit album/folder</summary>
    <button onclick={()=>edit(null)}><Icon name="add"/>New album or folder</button>
    <form onsubmit={event=>{event.preventDefault();void save()}}>
      <label>Name<input bind:value={name} maxlength="256" required/></label>
      <label>Description<textarea bind:value={description} maxlength="4096"></textarea></label>
      <label>Kind<select bind:value={kind} disabled={!!editing}><option value="manual">Manual album</option><option value="smart">Smart album</option><option value="folder">Folder</option></select></label>
      <label>Parent folder<select bind:value={parent}><option value="">Top level</option>{#each albums.filter(a=>a.kind==='folder'&&a.id!==editing?.id) as a}<option value={a.id}>{a.name}</option>{/each}</select></label>
      <label>Album order<input type="number" min="0" max="1000000" bind:value={position}/></label>
      {#if kind==='smart'}
        <label>Search/camera<input bind:value={search} maxlength="256"/></label>
        <label>Format<select bind:value={format}><option value="">All</option>{#each ['jpeg','orf','png','tiff'] as f}<option value={f}>{f}</option>{/each}</select></label>
        <label>Source-local capture year<input bind:value={year} maxlength="4" placeholder="2024"/></label>
        <label>Minimum catalog override rating<select bind:value={rating}><option value="">Any / unset</option>{#each [0,1,2,3,4,5] as r}<option value={String(r)}>{r}</option>{/each}</select></label>
      {/if}
      <button type="submit" disabled={busy||!name.trim()}><Icon name="save"/>Save album</button>
    </form>
  </details>{/if}
  <details class="album-help"><summary>About albums</summary><p>{client.canEdit?'Drop library photos onto an album to add them without moving files. Disk file drops never grant paths or add membership. ':''}Smart albums use saved filters. Albums are shared.</p><button onclick={()=>void load()}><Icon name="refresh"/>Refresh albums</button></details>
</section>
