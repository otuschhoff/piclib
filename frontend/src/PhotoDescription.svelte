<script lang="ts">
  import {onMount} from 'svelte';
  import {APIError,type Client} from './api';
  import type {PhotoDescriptionDTO} from './contracts';
  import CommentEditor from './CommentEditor.svelte';

  let {client,photo,revision,blocked=false,onchange,oncurrent,onbusy,ondirty}:{
    client:Client;photo:string;revision:number;blocked?:boolean;
    onchange:()=>void;oncurrent:(description:PhotoDescriptionDTO)=>void;onbusy:(busy:boolean)=>void;ondirty:(dirty:boolean)=>void;
  }=$props();
  let current=$state<PhotoDescriptionDTO>(),base=$state<PhotoDescriptionDTO>();
  let draft=$state(''),editing=$state(false),loading=$state(false),saving=$state(false);
  let conflict=$state(false),error=$state(''),notice=$state('');
  let generation=0;
  let mounted=false;
  const allowed=$derived(['owner','editor','viewer'].includes(client.accessRole));
  const dirty=$derived(editing&&draft!==base?.source);
  const oversized=$derived(new TextEncoder().encode(draft).length>65536);

  function message(cause:unknown):string{return cause instanceof Error?cause.message:String(cause)}
  async function load(){
    const request=++generation;
    loading=true;error='';
    try{
      const description=await client.library.description(photo);
      if(request===generation){current=description;oncurrent(description)}
    }catch(cause){
      if(request===generation)error=message(cause);
    }finally{
      if(request===generation)loading=false;
    }
  }
  function edit(){
    if(!current||blocked)return;
    base=current;draft=current.source;editing=true;notice='';error='';
  }
  function cancel(){
    if(dirty&&!confirm('Discard this unsaved description?'))return;
    editing=false;base=undefined;conflict=false;error='';
  }
  async function save(){
    if(!base||!allowed||!dirty||blocked||saving||conflict||oversized)return;
    ++generation;
    loading=false;saving=true;onbusy(true);error='';notice='';
    try{
      const description=await client.library.editDescription(photo,{source:draft,expectedRevision:base.revision});
      if(!mounted)return;
      current=description;editing=false;notice='Description saved.';
      oncurrent(description);onchange();
    }catch(cause){
      if(!mounted)return;
      if(cause instanceof APIError&&cause.status===409)conflict=true;
      else error=message(cause);
    }finally{
      if(mounted){saving=false;onbusy(false)}
    }
  }
  $effect(()=>{
    void revision;
    if(allowed&&!saving)void load();
  });
  $effect(()=>{ondirty(dirty)});
  onMount(()=>{
    mounted=true;
    return ()=>{mounted=false;generation++;ondirty(false);onbusy(false)};
  });
</script>

{#if allowed}
  <section class="photo-description" aria-label="Photo description" data-photo-description>
    <h3>Description</h3>
    {#if error}<p role="alert">{error}</p><button type="button" disabled={saving||loading} onclick={()=>void load()}>Reload description</button>{/if}
    {#if notice}<p role="status">{notice}</p>{/if}
    {#if editing}
      {#if conflict}
        <p role="alert">This photo changed before you saved. Your draft is still here.</p>
        {#if current&&current.revision!==base?.revision}
          <div class="description-copy" aria-label="Current saved description">
            {#if current.html}{@html current.html}{:else}<p>No saved description.</p>{/if}
          </div>
          <button type="button" data-reapply-description disabled={saving||loading} onclick={()=>{base=current;conflict=false;error=''}}>Use latest revision and keep draft</button>
        {:else if !loading&&!error}
          <button type="button" onclick={()=>void load()}>Reload latest revision</button>
        {/if}
      {/if}
      <form onsubmit={event=>{event.preventDefault();void save()}}>
        <CommentEditor source={draft} disabled={saving} label="Description" onchange={value=>draft=value}/>
        {#if oversized}<p role="alert">The description exceeds the text limit.</p>{/if}
        <button type="submit" data-save-description disabled={!dirty||saving||blocked||conflict||oversized}>Save description</button>
        <button type="button" disabled={saving} onclick={cancel}>Cancel</button>
      </form>
    {:else if current}
      {#if current.html}<div class="description-copy" data-description-copy>{@html current.html}</div>
      {:else}<p>No description yet.</p>{/if}
      <button type="button" class="quiet" data-edit-description disabled={blocked||loading} onclick={edit}>{current.source?'Edit description':'Add description'}</button>
    {:else if loading}
      <p role="status">Loading description…</p>
    {/if}
  </section>
{/if}

<style>
  .description-copy { overflow-wrap:anywhere }
  .description-copy :global(pre) { white-space:pre-wrap }
</style>
