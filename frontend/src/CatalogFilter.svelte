<script lang="ts">
  import {onMount} from 'svelte';
  import type {Client} from './api';
  import {createRefresh} from './refresh';
  import FilterChoices from './FilterChoices.svelte';
  import type {FilterChoice,MatchMode} from './browseFilters';
  let {client,kind,revision,selected,mode='all',advanced=false,sidebar=false,onchange,onmode,onfailure}:{
    client:Client;kind:'people'|'albums';revision:number;selected:FilterChoice[];mode?:MatchMode;advanced?:boolean;sidebar?:boolean;
    onchange:(choices:FilterChoice[])=>void;onmode:(mode:MatchMode)=>void;onfailure:(cause:unknown)=>void;
  }=$props();
  let choices=$state<FilterChoice[]>([]),query=$state(''),after=$state(''),next=$state(''),busy=$state(false),error=$state('');
  const title=$derived(kind==='people'?'People':'Albums');
  const matches=$derived(kind==='people'?choices:choices.filter(choice=>choice.label.toLocaleLowerCase().includes(query.toLocaleLowerCase())));
  let searchTimer:ReturnType<typeof setTimeout>;
  let searchEpoch=0;
  let mounted=false;
  const refresh=createRefresh(async()=>{
    const active=client,cursor=after,text=query,epoch=searchEpoch;busy=true;
    try{
      if(kind==='people'){
        const result=await active.library.people(cursor,text);
        if(!mounted||client!==active||epoch!==searchEpoch)return;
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
          return {id:album.id,label:parts.join(' / ')+(album.kind==='smart'?' · Smart album':''),smart:album.kind==='smart'};
        });
      }
      error='';
    }catch(cause){if(mounted&&epoch===searchEpoch){error=cause instanceof Error?cause.message:String(cause);onfailure(cause)}}
    finally{if(mounted&&epoch===searchEpoch)busy=false}
  },cause=>{if(mounted){error=cause instanceof Error?cause.message:String(cause);onfailure(cause)}});
  function choose(choice:FilterChoice):void{
    error='';
    if(selected.some(item=>item.id===choice.id))onchange(selected.filter(item=>item.id!==choice.id));
    else if(selected.length>=100)error='Choose at most 100 values in this filter.';
    else if(choice.smart&&selected.filter(item=>item.smart).length>=8)error='Choose at most 8 smart albums in one filter.';
    else onchange([...selected,choice]);
  }
  $effect(()=>{revision;if(mounted){after='';void refresh.request()}});
  function search(text:string):void{
    query=text;clearTimeout(searchTimer);
    if(kind==='people'){searchEpoch++;after='';next='';choices=[];busy=true;searchTimer=setTimeout(()=>void refresh.request(),200)}
  }
  onMount(()=>{mounted=true;void refresh.request();return()=>{mounted=false;clearTimeout(searchTimer);refresh.dispose()}});
</script>
<fieldset class="catalog-filter" data-catalog-filter={kind}>
  <legend>{title}</legend>
  {#if advanced}<label>Match {title.toLowerCase()}<select value={mode} onchange={event=>onmode(event.currentTarget.value==='any'?'any':'all')}><option value="all">All selected</option><option value="any">Any selected</option></select></label>{/if}
  {#if !sidebar}<p class="filter-explanation">{kind==='people'?(mode==='all'?'Photos containing everyone selected.':'Photos containing anyone selected.'):(mode==='all'?'Photos in every selected album.':'Photos in any selected album.')}</p>{/if}
  <FilterChoices {title} choices={matches} {selected} {query} {sidebar} onsearch={search} onchoose={choose} more={!!next} {busy} onmore={()=>{after=next;void refresh.request()}}/>
  {#if selected.length}<button onclick={()=>onchange([])}>Clear {title.toLowerCase()}</button>{/if}
  {#if error}<p role="alert">{error} <button disabled={busy} onclick={()=>void refresh.request()}>Retry {title.toLowerCase()}</button></p>{/if}
</fieldset>
<style>
  .catalog-filter{min-width:0;margin:0;padding:0;border:0}legend{position:absolute;width:1px;height:1px;overflow:hidden;clip-path:inset(50%)}p{font-size:.85rem}
</style>
