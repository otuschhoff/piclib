<script lang="ts">
  import {onMount,untrack} from 'svelte';
  import type {Client} from './api';
  import {chooseTagFilter,removeTagFilter,setTagMatch,type TagFilters,type TagFilterMode,type TagChoice} from './tagSelection';
  import {TagSearch} from './tags';
  import FilterChoices from './FilterChoices.svelte';
  let {client,filters,advanced=false,active=false,onchange,onfailure}:{client:Client;filters:TagFilters;advanced?:boolean;active?:boolean;onchange:(filters:TagFilters)=>void;onfailure:(cause:unknown)=>void}=$props();
  let stamp=$state(0),mode=$state<TagFilterMode>('all');
  const modes:TagFilterMode[]=['any','all','exclude'];
  const readable=$derived(['owner','editor','viewer'].includes(client.accessRole));
  const search=untrack(()=>new TagSearch(client,()=>stamp++,cause=>{if(search.query===query)onfailure(cause)}));
  const page=$derived.by(()=>{void stamp;return {tags:search.tags,query:search.query,loading:search.loading,error:search.error,page:search.page,more:!!search.next}});
  let mounted=false;
  let timer:ReturnType<typeof setTimeout>;
  let query=$state(''),extra=$state<TagChoice[]>([]),error=$state('');
  const selected=$derived(mode==='exclude'?filters.exclude:[...filters.all,...filters.any]);
  const choices=$derived<TagChoice[]>(page.query===query?[...new Map([...extra,...(page.loading?[]:page.tags)].map(tag=>[tag.id,tag])).values()]:[]);
  function find(text:string):void{query=text;extra=[];clearTimeout(timer);timer=setTimeout(()=>void search.load(text),200)}
  function more():void{extra=choices;void search.nextPage()}
  function choose(tag:TagChoice):void{
    error='';
    if(!Object.values(filters).flat().some(item=>item.id===tag.id)&&Object.values(filters).flat().length>=100){error='Choose at most 100 tags.';return}
    onchange(selected.some(item=>item.id===tag.id)?removeTagFilter(filters,tag.id):chooseTagFilter(filters,advanced?mode:'all',tag));
  }
  $effect(()=>{if(!advanced)mode='all'});
  $effect(()=>{if(active&&mounted)untrack(()=>{extra=[];void search.load(query)})});
  onMount(()=>{mounted=true;void search.load();return()=>{mounted=false;clearTimeout(timer);search.dispose()}});
</script>
{#if readable}<section data-tag-filters aria-label="Tag filters">
  {#if advanced}<label>Label matching<select data-tag-filter-mode value={mode} onchange={event=>{mode=event.currentTarget.value==='any'?'any':event.currentTarget.value==='exclude'?'exclude':'all';if(mode!=='exclude')onchange(setTagMatch(filters,mode))}}><option value="all">All selected</option><option value="any">Any selected</option><option value="exclude">Exclude selected</option></select></label>{/if}
  <p class="filter-explanation">{mode==='exclude'?'Hide photos with any of these labels.':mode==='all'?'Show photos with every selected label.':'Show photos with any selected label.'} Filtering does not edit photos.</p>
  <FilterChoices title="Labels" {choices} {selected} {query} onsearch={find} onchoose={choose} more={page.more&&page.query===query} busy={page.loading||page.query!==query} onmore={more} tags/>
  {#if error}<p role="alert">{error}</p>{/if}
  {#if page.error&&page.query===query}<p role="alert">{page.error} <button onclick={()=>void search.load()}>Retry tags</button></p>{/if}
  {#each modes as kind}
    {#if filters[kind].length}<p>{{all:'All selected',any:'Any selected',exclude:'Exclude'}[kind]}: {#each filters[kind] as tag(tag.id)}<button onclick={()=>onchange(removeTagFilter(filters,tag.id))} aria-label={'Remove '+kind+' tag filter '+tag.label}>{tag.label} ×</button>{/each}</p>{/if}
  {/each}
  {#if Object.values(filters).some(tags=>tags.length)}<button data-clear-tag-filters onclick={()=>onchange({any:[],all:[],exclude:[]})}>Clear label filters</button>{/if}
</section>{/if}
