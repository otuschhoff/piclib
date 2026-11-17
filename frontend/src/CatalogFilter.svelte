<script lang="ts">
  import {onMount} from 'svelte';
  import type {Client} from './api';
  import {createRefresh} from './refresh';
  import type {FilterChoice,MatchMode} from './browseFilters';
  let {client,kind,revision,selected,mode='all',advanced=false,onchange,onmode,onfailure}:{
    client:Client;kind:'people'|'albums';revision:number;selected:FilterChoice[];mode?:MatchMode;advanced?:boolean;
    onchange:(choices:FilterChoice[])=>void;onmode:(mode:MatchMode)=>void;onfailure:(cause:unknown)=>void;
  }=$props();
  let choices=$state<FilterChoice[]>([]),query=$state(''),after=$state(''),next=$state(''),busy=$state(false),error=$state('');
  const title=$derived(kind==='people'?'People':'Albums');
  const matches=$derived(choices.filter(choice=>choice.label.toLocaleLowerCase().includes(query.toLocaleLowerCase())));
  let mounted=false;
  const refresh=createRefresh(async()=>{
    const active=client,cursor=after;busy=true;
    try{
      if(kind==='people'){
        const result=await active.library.people(cursor);
        if(!mounted||client!==active)return;
        const rows=result.people.map(person=>({id:person.id,label:person.name}));
        choices=cursor?[...new Map([...choices,...rows].map(choice=>[choice.id,choice])).values()]:rows;
        next=result.more?result.people.at(-1)?.id??'':'';
      }else{
        const result=await active.library.albums();
        if(!mounted||client!==active)return;
        const byId=new Map(result.albums.map(album=>[album.id,album]));
        choices=result.albums.filter(album=>album.kind!=='folder').map(album=>{
          const parts=[album.name];let parent=album.parentId,depth=0;
          while(parent&&depth++<64){const folder=byId.get(parent);if(!folder)break;parts.unshift(folder.name);parent=folder.parentId}
          return {id:album.id,label:parts.join(' / '),smart:album.kind==='smart'};
        });
      }
      error='';
    }finally{if(mounted)busy=false}
  },cause=>{if(mounted){error=cause instanceof Error?cause.message:String(cause);onfailure(cause)}});
  function choose(choice:FilterChoice):void{
    error='';
    if(selected.some(item=>item.id===choice.id))onchange(selected.filter(item=>item.id!==choice.id));
    else if(selected.length>=100)error='Choose at most 100 values in this filter.';
    else if(choice.smart&&selected.filter(item=>item.smart).length>=8)error='Choose at most 8 smart albums in one filter.';
    else onchange([...selected,choice]);
  }
  $effect(()=>{revision;if(mounted){after='';void refresh.request()}});
  onMount(()=>{mounted=true;void refresh.request();return()=>{mounted=false;refresh.dispose()}});
</script>
<fieldset class="catalog-filter" data-catalog-filter={kind}>
  <legend>{title}</legend>
  {#if advanced}<label>Match {title.toLowerCase()}<select value={mode} onchange={event=>onmode(event.currentTarget.value==='any'?'any':'all')}><option value="all">All selected (AND)</option><option value="any">Any selected (OR)</option></select></label>{/if}
  <label class="choice-search"><span class="sr-only">Find {title.toLowerCase()}</span><input type="search" bind:value={query} placeholder={'Find '+title.toLowerCase()} maxlength="256"/></label>
  <div class="filter-choices">
    {#each matches as choice(choice.id)}<label><input data-filter-choice={choice.id} type="checkbox" checked={selected.some(item=>item.id===choice.id)} onchange={()=>choose(choice)}/>{choice.label}{choice.smart?' · Smart':''}</label>{/each}
  </div>
  {#if !busy&&!matches.length}<p>{query?'No matches in the loaded choices.':'No '+title.toLowerCase()+' yet.'}{next?' Load more people to continue searching.':''}</p>{/if}
  {#if next}<button disabled={busy} onclick={()=>{after=next;void refresh.request()}}>More people</button>{/if}
  {#if selected.length}<button onclick={()=>onchange([])}>Clear {title.toLowerCase()}</button>{/if}
  {#if error}<p role="alert">{error} <button disabled={busy} onclick={()=>void refresh.request()}>Retry {title.toLowerCase()}</button></p>{/if}
  {#if busy}<p role="status">Loading {title.toLowerCase()}…</p>{/if}
</fieldset>
<style>
  .catalog-filter{min-width:0;margin:0;padding:.75rem;border:1px solid var(--border,#3c4653);border-radius:.5rem}.filter-choices{display:grid;gap:.4rem;max-height:12rem;overflow:auto;margin:.5rem 0}.filter-choices label{display:flex;align-items:center;gap:.5rem}.choice-search input{width:100%;min-width:0}legend{font-weight:600}p{font-size:.85rem}
</style>
