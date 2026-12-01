<script lang="ts">
  import {onMount,tick} from 'svelte';
  import type {Client} from './api';
  import type {AlbumDTO,AlbumCommand} from './contracts';
  import Icon from './Icon.svelte';
  import SidebarSection from './SidebarSection.svelte';
  import RemovalConfirmation from './RemovalConfirmation.svelte';
  let {client,selected,active,filterAlbums=[],revision=0,onselect,onfailure,onname,onchanged}:{client:Client;selected:string[];active:string;filterAlbums?:string[];revision?:number;onselect:(id:string,manual:boolean,name?:string)=>void;onfailure:(cause:unknown)=>void;onname?:(name:string)=>void;onchanged:()=>void}=$props();
  let albums=$state<AlbumDTO[]>([]),editing=$state<AlbumDTO|null>(null);
  let name=$state(''),description=$state(''),parent=$state(''),kind=$state('manual'),position=$state(0);
  let search=$state(''),format=$state(''),year=$state(''),rating=$state('');
  let error=$state(''),message=$state(''),busy=$state(false);
  let panel=$state<'create'|'options'|'edit'|null>(null),targetId=$state('');
  let removing=$state<AlbumDTO|null>(null);
  let dialog:HTMLDialogElement;
  let opener:HTMLElement|null=null;
  let photoCount=$state<number>(),countError=$state('');
  let collapsed=$state(new Set<string>());
  let sidebarExpanded=$state(true);
  const current=$derived(albums.find(a=>a.id===active)),target=$derived(albums.find(a=>a.id===targetId));
  const selectedRow=$derived(active||(filterAlbums.length===1?filterAlbums[0]:''));
  const parentChoices=$derived(albums.filter(a=>a.kind==='folder'&&!within(a,editing?.id??'')));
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
  function within(a:AlbumDTO,id:string){
    if(!id)return false;
    for(let node:AlbumDTO|undefined=a,visited=new Set<string>();node&&!visited.has(node.id);node=albums.find(item=>item.id===node?.parentId)){
      if(node.id===id)return true;
      visited.add(node.id);
    }
    return false;
  }
  function edit(a:AlbumDTO|null){
    if(!panel)opener=document.activeElement instanceof HTMLElement?document.activeElement:null;
    removing=null;
    editing=a;name=a?.name??'';description=a?.description??'';parent=a?.parentId??'';kind=a?.kind??'manual';position=a?.position??0;search=a?.rule.search??'';format=a?.rule.format??'';year=a?.rule.year??'';rating=a?.rule.minRating===null||a?.rule.minRating===undefined?'':String(a.rule.minRating);
    error='';message='';panel=a?'edit':'create';
    void tick().then(()=>dialog.querySelector<HTMLInputElement>('[data-album-name]')?.focus());
  }
  export function openOptions(id:string){
    if(!panel)opener=document.activeElement instanceof HTMLElement?document.activeElement:null;
    removing=null;
    targetId=id;error='';message='';panel='options';
    void tick().then(()=>dialog.querySelector<HTMLButtonElement>('[data-close-album-options]')?.focus());
  }
  function toggleFolder(id:string){
    const next=new Set(collapsed);
    if(next.has(id))next.delete(id);else next.add(id);
    collapsed=next;
  }
  function dismiss(){
    panel=null;editing=null;removing=null;
    dialog.close();
    opener?.focus();
    opener=null;
  }
  function close(){if(!busy)dismiss()}
  function cancelRemoval(){
    removing=null;
    void tick().then(()=>dialog.querySelector<HTMLButtonElement>('[data-remove-album]')?.focus());
  }
  async function save(){
    if(!client.canEdit||busy)return;
    busy=true;error='';try{
      const result=await client.library.saveAlbum({id:editing?.id??'',parentId:parent,kind,name,description,position,expectedRevision:editing?.revision??'',action:'save',photos:[],rule:{search:kind==='smart'?search:'',format:kind==='smart'?format:'',year:kind==='smart'?year:'',minRating:kind==='smart'&&rating!==''?Number(rating):null}});
      albums=editing?albums.map(a=>a.id===result.id?result:a):[...albums,result];onchanged();
      if(result.parentId&&editing?.parentId!==result.parentId&&collapsed.has(result.parentId)){
        collapsed=new Set([...collapsed].filter(id=>id!==result.parentId));
      }
      message='Album saved.';
      if(panel==='create'){dismiss();return}
      panel='options';
    }catch(cause){fail(cause)}finally{busy=false}
  }
  async function members(a:AlbumDTO,action:'add'|'remove',ids=selected){
    if(!client.canEdit||busy||!ids.length)return;
    if(ids.length>1000){fail(Error('Change album membership for up to 1,000 selected photos at a time.'));return}
    busy=true;
    try{await client.library.albumAction(command(a,action,ids));message=`Album membership ${action==='add'?'added':'removed'}; files unchanged.`;onchanged();await load();if(!panel)onselect(a.id,true,a.name)}catch(cause){fail(cause)}finally{busy=false}
  }
  async function remove(){
    const a=removing;
    if(!a||!client.canEdit||busy)return;
    busy=true;error='';
    try{
      await client.library.albumAction(command(a,'delete'));
      if(active===a.id)onselect('',false);
      dismiss();onchanged();await load();message='Album removed. Photos were not deleted.';
    }catch(cause){cancelRemoval();fail(cause)}finally{busy=false}
  }
  async function reorder(delta:number){
    const a=target;
    if(!client.canEdit||busy||a?.kind!=='manual'||selected.length!==1)return;
    busy=true;error='';
    try{
      const ids=(await client.library.albumMembers(a.id)).photos,i=ids.indexOf(selected[0]!),j=i+delta;
      if(i<0||j<0||j>=ids.length){message='Selected photo cannot move in that direction.';return}
      [ids[i],ids[j]]=[ids[j]!,ids[i]!];await client.library.albumAction(command(a,'order',ids));onchanged();await load();
      message='Album photo order updated.';
    }catch(cause){fail(cause)}finally{busy=false}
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
  $effect(()=>{if(panel&&!dialog.open)dialog.showModal()});
  $effect(()=>{
    void revision;
    const a=target;
    if(panel!=='options'||!a||a.kind==='folder')return;
    let active=true;
    photoCount=undefined;countError='';
    void client.library.browse(new URLSearchParams({album:a.id,limit:'1'})).then(result=>{
      if(active)photoCount=result.total;
    }).catch(cause=>{
      if(active)countError=cause instanceof Error?cause.message:String(cause);
    });
    return ()=>{active=false};
  });
  onMount(()=>{mounted=true;void load();return()=>{mounted=false}});
</script>
<section class="albums-panel" aria-label="Album organization">
  <button class="sidebar-nav-row" onclick={()=>onselect('',false)} aria-pressed={!active&&!filterAlbums.length}><Icon name="image"/><span>All photos</span></button>
  <SidebarSection title="Albums" icon="album" bind:open={sidebarExpanded}>
  {#snippet actions()}
    {#if client.canEdit}<button class="quiet icon-button" data-create-album aria-label="Create album or folder" title="Create album or folder" onclick={()=>edit(null)}><Icon name="add"/></button>{/if}
  {/snippet}
  {#if !panel&&error}<p role="alert">{error} <button type="button" class="quiet" onclick={()=>void load()}>Refresh albums</button></p>{/if}
  {#if !panel&&message}<p role="status">{message}</p>{/if}
  <ul class="album-list">{#each tree as a(a.id)}
    <li style:margin-inline-start={`${Math.min(depth(a),4)*5}px`}>
      {#if a.kind==='folder'}
        <button class="quiet icon-button folder-chevron" data-album-folder={a.id} aria-expanded={!collapsed.has(a.id)}
          aria-label={`${collapsed.has(a.id)?'Expand':'Collapse'} ${a.name}`}
          title={`${collapsed.has(a.id)?'Expand':'Collapse'} ${a.name}`} onclick={()=>toggleFolder(a.id)}><Icon name="chevronRight"/></button>
      {/if}
      <button class="sidebar-nav-row album-link" title={a.name} data-album-id={a.id} data-album-revision={a.revision} aria-haspopup={a.kind==='folder'?'dialog':undefined}
        aria-pressed={a.kind==='folder'?undefined:a.id===active||filterAlbums.includes(a.id)}
        onclick={()=>a.kind==='folder'?openOptions(a.id):onselect(a.id,a.kind==='manual',a.name)}
        ondragover={event=>{if(client.canEdit&&a.kind==='manual'&&event.dataTransfer?.types.includes('application/x-piclib-photo-ids'))event.preventDefault()}}
        ondrop={event=>drop(event,a)}><Icon name={a.kind==='folder'?'folder':a.kind==='smart'?'filter':'album'}/><span>{a.name}</span></button>
      {#if a.id===selectedRow}<button class="quiet icon-button" data-album-options={a.id} aria-haspopup="dialog" aria-label={`Options for ${a.name}`} title={`Options for ${a.name}`} onclick={()=>openOptions(a.id)}><Icon name="settings"/></button>{/if}
    </li>
  {/each}</ul>
  </SidebarSection>

  <dialog class="album-dialog" aria-labelledby="album-dialog-heading" bind:this={dialog} oncancel={event=>{event.preventDefault();if(!busy){if(removing)cancelRemoval();else close()}}}>
    <header>
      <h2 id="album-dialog-heading">{panel==='create'?'Create album or folder':panel==='edit'?'Edit '+(editing?.name??'album'):target?.name??'Album options'}</h2>
      <button class="quiet icon-button" data-close-album-options aria-label="Close album options" title="Close" disabled={busy} onclick={close}><Icon name="close"/></button>
    </header>
    {#if error}<p role="alert">{error} <button type="button" disabled={busy} onclick={()=>void load()}>Refresh albums</button></p>{/if}
    {#if message}<p role="status">{message}</p>{/if}
    {#if panel==='options'&&target}
      <section aria-labelledby="album-details-heading">
      <h3 id="album-details-heading">Details</h3>
      <dl>
        <dt>Type</dt><dd>{target.kind==='folder'?'Folder':target.kind==='smart'?'Smart album':'Manual album'}</dd>
        <dt>Parent</dt><dd>{albums.find(a=>a.id===target?.parentId)?.name??'Top level'}</dd>
        <dt>Description</dt><dd>{target.description||'No description'}</dd>
        <dt>Order</dt><dd>{target.position}</dd>
        {#if target.kind==='folder'}<dt>Direct items</dt><dd>{albums.filter(a=>a.parentId===target?.id).length}</dd>
        {:else}<dt>{target.kind==='smart'?'Matching photos':'Photos'} </dt><dd data-album-photo-count>{countError?'Count unavailable: '+countError:photoCount?.toLocaleString()??'Counting…'}</dd>{/if}
        {#if target.kind==='smart'}
          <dt>Saved rules</dt><dd>{[target.rule.search&&`Search: ${target.rule.search}`,target.rule.format&&`Format: ${target.rule.format}`,target.rule.year&&`Year: ${target.rule.year}`,target.rule.minRating!==null&&`Minimum rating: ${target.rule.minRating}`].filter(Boolean).join(' · ')||'No restrictions'}</dd>
        {/if}
      </dl>
      {#if client.canEdit}<button data-edit-album disabled={busy} onclick={()=>target&&edit(target)}><Icon name="edit"/>Edit details</button>{/if}
      </section>
      {#if client.canEdit}
        {#if target.kind==='manual'}
          <section aria-labelledby="album-photos-heading">
          <h3 id="album-photos-heading">Selected photos{selected.length?` (${selected.length})`:''}</h3>
          {#if !selected.length}<p>Select photos in the grid to manage their album membership.</p>{/if}
          <div class="album-controls">
            <button disabled={busy||!selected.length} onclick={()=>target&&void members(target,'add')}>Add selected photos</button>
            <button disabled={busy||!selected.length} onclick={()=>target&&void members(target,'remove')}>Remove selected photos</button>
            <button disabled={busy||selected.length!==1} onclick={()=>void reorder(-1)}>Move selected photo earlier</button>
            <button disabled={busy||selected.length!==1} onclick={()=>void reorder(1)}>Move selected photo later</button>
          </div>
          </section>
        {/if}
        <section class="album-removal" aria-labelledby="album-remove-heading">
          <h3 id="album-remove-heading">Remove {target.kind==='folder'?'folder':'album'}</h3>
          <p>Removes it from the library navigation. Your photos are not deleted.</p>
          {#if removing}
            <RemovalConfirmation label={removing.kind==='folder'?'Remove folder':'Remove album'}
              detail={`Remove "${removing.name}"? ${removing.kind==='folder'?'Move its albums out first if it is not empty.':'Its photos will stay in the library.'}`}
              {busy} onconfirm={()=>void remove()} oncancel={cancelRemoval}/>
          {:else}
            <button type="button" data-remove-album disabled={busy} onclick={()=>{removing=target??null}}><Icon name="trash"/>Remove {target.kind==='folder'?'folder':'album'}</button>
          {/if}
        </section>
      {/if}
    {:else if panel==='options'}
      <p role="status">This album is no longer available.</p>
    {:else if (panel==='create'||panel==='edit')&&client.canEdit}
    <form onsubmit={event=>{event.preventDefault();void save()}}>
      <label>Name<input data-album-name bind:value={name} maxlength="256" required/></label>
      <label>Description<textarea data-album-description bind:value={description} maxlength="4096"></textarea></label>
      <label>Kind<select bind:value={kind} disabled={!!editing}><option value="manual">Manual album</option><option value="smart">Smart album</option><option value="folder">Folder</option></select></label>
      <label>Parent folder<select data-album-parent bind:value={parent}><option value="">Top level</option>{#each parentChoices as a}<option value={a.id}>{a.name}</option>{/each}</select></label>
      <label>Album order<input type="number" min="0" max="1000000" bind:value={position}/></label>
      {#if kind==='smart'}
        <label>Search/camera<input bind:value={search} maxlength="256"/></label>
        <label>Format<select bind:value={format}><option value="">All</option>{#each ['jpeg','orf','png','tiff'] as f}<option value={f}>{f}</option>{/each}</select></label>
        <label>Source-local capture year<input bind:value={year} maxlength="4" placeholder="2024"/></label>
        <label>Minimum catalog override rating<select bind:value={rating}><option value="">Any / unset</option>{#each [0,1,2,3,4,5] as r}<option value={String(r)}>{r}</option>{/each}</select></label>
      {/if}
      <div class="album-controls">
        <button type="button" disabled={busy} onclick={()=>{if(panel==='edit'&&target)openOptions(target.id);else close()}}>Cancel</button>
        <button type="submit" data-save-album disabled={busy||!name.trim()}><Icon name="save"/>{panel==='create'?'Create':'Save changes'}</button>
      </div>
    </form>
    {/if}
  </dialog>
</section>

<style>
  .album-list li,.album-dialog header,.album-controls { display:flex;align-items:center;gap:6px }
  .album-dialog header { justify-content:space-between }
  .album-list .album-link { flex:1;min-width:0 }
  .folder-chevron[aria-expanded=true] :global(.icon) { transform:rotate(90deg) }
  .album-dialog { width:min(34rem,calc(100vw - 24px));max-height:calc(100vh - 24px);overflow:auto }
  .album-dialog header h2 { margin:0;font-size:1.2rem;text-transform:none;letter-spacing:normal;color:inherit }
  .album-dialog dl { display:grid;grid-template-columns:max-content minmax(0,1fr);gap:8px 12px }
  .album-dialog dt { color:var(--muted) }
  .album-dialog dd { margin:0;white-space:pre-wrap }
  .album-controls { flex-wrap:wrap }
  .album-dialog section + section { margin-top:16px;padding-top:12px;border-top:1px solid var(--line) }
  .album-dialog section h3 { margin:0 0 8px;font-size:1rem }
  .album-removal button :global(.icon) { color:var(--privacy-private-icon) }
  .album-dialog form label { display:grid;gap:4px;margin:8px 0 }
</style>
