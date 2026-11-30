<script lang="ts">
  import {onMount,untrack} from 'svelte';
  import type {Client} from './api';
  import type {EditionDTO,EditionList,GroupResultDTO} from './contracts';
  import Icon from './Icon.svelte';
  let {client,photo,onfailure,onchanged=()=>{},ondirty=()=>{},revision=0}:{client:Client;photo:string;onfailure:(cause:unknown)=>void;onchanged?:(id:string)=>void;ondirty?:(dirty:boolean)=>void;revision?:number}=$props();
  let view=$state<EditionList|null>(null),titles=$state<Record<string,string>>({}),compare=$state<string[]>([]);
  let error=$state(''),message=$state(''),busy=$state(false),undo=$state<GroupResultDTO|null>(null);
  let detaching=$state<EditionDTO|null>(null);
  let mounted=false,request=0,loadedRevision:number|undefined;
  const dirty=$derived(!!view?.editions.some(v=>(titles[v.id]??v.title)!==v.title));
  const comparisons=$derived(view?.editions.filter(v=>compare.includes(v.id))??[]);
  function fail(cause:unknown){error=String(cause);onfailure(cause)}
  async function load(){
    const epoch=++request;
    try{
      const result=await client.library.editions(photo);
      if(!mounted||epoch!==request)return null;
      const previous=new Map(view?.editions.map(v=>[v.id,v.title]));
      titles=Object.fromEntries(result.editions.map(v=>{
        const draft=titles[v.id];
        return [v.id,draft!==undefined&&draft!==previous.get(v.id)?draft:v.title];
      }));
      view=result;error='';return result;
    }catch(cause){if(mounted&&epoch===request)fail(cause);return null}
  }
  async function save(v:EditionDTO,preferred=false,offset=0){
    if(!view)return;busy=true;error='';
    const order=view.editions.map(v=>v.id),index=order.indexOf(v.id);
    if(offset&&index+offset>=0&&index+offset<order.length){[order[index],order[index+offset]]=[order[index+offset]!,order[index]!]}
    try{await client.library.editEdition({photoId:photo,versionId:v.id,expectedRevision:view.photo.revision,title:titles[v.id]??v.title,preferred,order:offset?order:[]});message='Version saved; stable IDs and existing labels preserved.';const refreshed=await load(),saved=refreshed?.editions.find(row=>row.id===v.id);if(saved)titles[v.id]=saved.title;if(mounted)onchanged(photo)}catch(cause){fail(cause)}finally{busy=false}
  }
  async function detach(v:EditionDTO){
    if(!view)return;
    busy=true;try{undo=await client.library.detachEdition({photoId:photo,versionId:v.id,expectedRevision:view.catalogRevision,title:'',preferred:false,order:[]});detaching=null;message='Version detached. Undo is available only while the catalog is unchanged.';await load();onchanged(photo)}catch(cause){fail(cause)}finally{busy=false}
  }
  async function reverse(){if(!undo)return;busy=true;try{await client.library.undoGroup(undo.id);undo=null;message='Detach undone.';await load();onchanged(photo)}catch(cause){fail(cause)}finally{busy=false}}
  async function undoHistory(id:string){busy=true;try{await client.library.undoGroup(id);message='Original identity and annotations restored.';await load();onchanged(photo)}catch(cause){fail(cause)}finally{busy=false}}
  function toggle(id:string){if(compare.includes(id))compare=compare.filter(v=>v!==id);else if(compare.length<2)compare=[...compare,id];else message='Choose at most two versions to compare.'}
  $effect(()=>ondirty(dirty||busy));
  $effect(()=>{
    if(busy||revision===loadedRevision)return;
    loadedRevision=revision;
    if(mounted)untrack(()=>void load());
  });
  onMount(()=>{mounted=true;loadedRevision=revision;void load();return()=>{mounted=false;request++;ondirty(false)}});
</script>
<details class="versions-panel">
  <summary><Icon name="compare"/>Versions, preferred edition and compare</summary>
  <p>Grouping creates editions from already cataloged resources; it is not RAW/JPEG format pairing. No files are changed. Labels vN are never reused; presentation order is separate.</p>
  <button data-refresh-versions onclick={()=>void load()} disabled={busy}><Icon name="refresh"/>Refresh versions (keep title drafts)</button>
  {#if client.canEdit}<button data-discard-version-titles disabled={busy||!dirty} onclick={()=>{if(view&&confirm('Discard unsaved version title drafts?'))titles=Object.fromEntries(view.editions.map(v=>[v.id,v.title]))}}>Discard version title drafts</button>{/if}
  {#if error}<p role="alert">{error} Refresh before explicitly retrying a conflict.</p>{/if}
  {#if message}<p role="status">{message}</p>{/if}
  {#if detaching}
    <div role="group" aria-label="Confirm version detach">
      <p>Detach v{detaching.number} into an independent photo? A recoverable single-edition origin regains its original identity and annotations; otherwise a new photo is allocated. Version comments follow; other photo-level comments remain. Album memberships are copied. Source files are unchanged.</p>
      <button disabled={busy} onclick={()=>void detach(detaching!)}>Confirm catalog detach</button>
      <button disabled={busy} onclick={()=>detaching=null}>Cancel detach</button>
    </div>
  {/if}
  {#if client.isOwner && undo}<button disabled={busy} onclick={()=>void reverse()}><Icon name="undo"/>Undo last detach</button>{/if}
  {#if view}
    <details><summary>Recent grouping/detach history (survives restart)</summary>
      <p>Undo is deliberately conservative: any catalog change after an operation requires review instead of overwriting later edits.</p>
      <ul>{#each view.history as h(h.id)}<li>{h.kind} {h.id} · {h.createdAt} {h.undone?'(undone)':''}{#if client.isOwner}<button disabled={busy||h.undone||h.afterRevision!==view.catalogRevision} onclick={()=>void undoHistory(h.id)}>Undo catalog operation {h.id}</button>{/if}</li>{/each}</ul>
    </details>
    <ul>{#each view.editions as v,i(v.id)}
      <li><strong>v{v.number} · {v.id} {view.photo.preferredVersion===v.id?'(preferred)':''}</strong>
        {#if client.canEdit}<label>Version title<input data-version-title={v.id} disabled={busy} bind:value={titles[v.id]} maxlength="512"/></label>
        <button data-save-version={v.id} disabled={busy} onclick={()=>void save(v)}><Icon name="save"/>Save version title</button>
        <button disabled={busy||view.photo.preferredVersion===v.id} onclick={()=>void save(v,true)}>Prefer this version</button>
        <button disabled={busy||i===0} onclick={()=>void save(v,false,-1)}><Icon name="previous"/>Earlier edition</button><button disabled={busy||i===view.editions.length-1} onclick={()=>void save(v,false,1)}><Icon name="next"/>Later edition</button>
        <button disabled={busy||view.editions.length<2} onclick={()=>detaching=v}>Detach version</button>{:else}<p>{v.title}</p>{/if}
        <label><input type="checkbox" checked={compare.includes(v.id)} onchange={()=>toggle(v.id)}/> Compare v{v.number}</label>
      </li>
    {/each}</ul>
    {#if comparisons.length}
      <section class="version-comparison" aria-label="Version comparison">{#each comparisons as v(v.id)}
        <figure><figcaption>v{v.number} {v.title} · {v.id}</figcaption>
          {#if v.fileId}<img src={`/api/v1/media/files/${encodeURIComponent(v.fileId)}/preview?revision=${encodeURIComponent(v.sourceRevision)}`} alt={`Version ${v.number} ${v.title}`} onerror={()=>error=`Preview unavailable for v${v.number}; refresh or check its source.`}/>{:else}<p>No observed source for this edition.</p>{/if}
        </figure>
      {/each}</section>
    {/if}
  {/if}
</details>
