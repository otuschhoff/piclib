<script lang="ts">
  import {onMount,untrack} from 'svelte';
  import type {Client} from './api';
  import {chooseTagFilter,removeTagFilter,setTagMatch,type TagFilters,type TagFilterMode} from './tagSelection';
  import {TagSearch} from './tags';
  import TagPicker from './TagPicker.svelte';
  let {client,filters,advanced=false,active=false,onchange,onfailure}:{client:Client;filters:TagFilters;advanced?:boolean;active?:boolean;onchange:(filters:TagFilters)=>void;onfailure:(cause:unknown)=>void}=$props();
  let stamp=$state(0),mode=$state<TagFilterMode>('all');
  const modes:TagFilterMode[]=['any','all','exclude'];
  const readable=$derived(['owner','editor','viewer'].includes(client.accessRole));
  const search=untrack(()=>new TagSearch(client,()=>stamp++,onfailure));
  const page=$derived.by(()=>{void stamp;return {tags:search.tags,query:search.query,loading:search.loading,error:search.error,page:search.page,more:!!search.next}});
  let mounted=false;
  $effect(()=>{if(!advanced)mode='all'});
  $effect(()=>{if(active&&mounted)untrack(()=>{void search.load(search.query)})});
  onMount(()=>{mounted=true;void search.load();return()=>{mounted=false;search.dispose()}});
</script>
{#if readable}<section data-tag-filters aria-label="Tag filters">
  <h3>Tags</h3>
  {#if advanced}<label>Tag matching<select data-tag-filter-mode value={mode} onchange={event=>{mode=event.currentTarget.value==='any'?'any':event.currentTarget.value==='exclude'?'exclude':'all';if(mode!=='exclude')onchange(setTagMatch(filters,mode))}}><option value="all">All selected (AND)</option><option value="any">Any selected (OR)</option><option value="exclude">Exclude selected (NOT)</option></select></label>{/if}
  <TagPicker {...page} onsearch={query=>void search.load(query)} onprevious={()=>void search.previousPage()} onnext={()=>void search.nextPage()} onchoose={tag=>onchange(chooseTagFilter(filters,advanced?mode:'all',tag))}/>
  {#each modes as kind}
    {#if filters[kind].length}<p>{{all:'All selected',any:'Any selected',exclude:'Exclude'}[kind]}: {#each filters[kind] as tag(tag.id)}<button onclick={()=>onchange(removeTagFilter(filters,tag.id))} aria-label={'Remove '+kind+' tag filter '+tag.label}>{tag.label} ×</button>{/each}</p>{/if}
  {/each}
  <button data-clear-tag-filters onclick={()=>onchange({any:[],all:[],exclude:[]})}>Clear only tag filters</button>
</section>{/if}
