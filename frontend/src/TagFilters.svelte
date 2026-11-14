<script lang="ts">
  import {onMount,untrack} from 'svelte';
  import type {Client} from './api';
  import {chooseTagFilter,removeTagFilter,type TagFilters,type TagFilterMode} from './tagSelection';
  import {TagSearch} from './tags';
  import TagPicker from './TagPicker.svelte';
  let {client,filters,onchange,onfailure}:{client:Client;filters:TagFilters;onchange:(filters:TagFilters)=>void;onfailure:(cause:unknown)=>void}=$props();
  let stamp=$state(0),mode=$state<TagFilterMode>('any');
  const modes:TagFilterMode[]=['any','all','exclude'];
  const readable=$derived(['owner','editor','viewer'].includes(client.accessRole));
  const search=untrack(()=>new TagSearch(client,()=>stamp++,onfailure));
  const page=$derived.by(()=>{void stamp;return {tags:search.tags,query:search.query,loading:search.loading,error:search.error,page:search.page,more:!!search.next}});
  onMount(()=>{void search.load();return()=>search.dispose()});
</script>
{#if readable}<section data-tag-filters aria-label="Tag filters">
  <h3>Tags</h3>
  <label>Tag matching<select data-tag-filter-mode bind:value={mode}><option value="any">Any of these tags</option><option value="all">All of these tags</option><option value="exclude">Exclude these tags</option></select></label>
  <TagPicker {...page} onsearch={query=>void search.load(query)} onprevious={()=>void search.previousPage()} onnext={()=>void search.nextPage()} onchoose={tag=>onchange(chooseTagFilter(filters,mode,tag))}/>
  {#each modes as kind}
    <p>{kind}: {#each filters[kind] as tag(tag.id)}<button onclick={()=>onchange(removeTagFilter(filters,tag.id))} aria-label={'Remove '+kind+' tag filter '+tag.label}>{tag.label} ×</button>{/each}</p>
  {/each}
  <button data-clear-tag-filters onclick={()=>onchange({any:[],all:[],exclude:[]})}>Clear only tag filters</button>
</section>{/if}
