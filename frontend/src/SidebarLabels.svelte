<script lang="ts">
  import {untrack} from 'svelte';
  import type {Client} from './api';
  import type {TagChoice,TagFilters} from './tagSelection';
  import {TagSearch,type LabelSort} from './tags';
  import Icon from './Icon.svelte';
  import LabelSortControl from './LabelSort.svelte';

  let {client,revision,filters,sort,onsort,onchoose}:{client:Client;revision:number;filters:TagFilters;sort:LabelSort;onsort:(sort:LabelSort)=>void;onchoose:(tag:TagChoice)=>void}=$props();
  let open=$state(true),query=$state(''),stamp=$state(0);
  const search=untrack(()=>new TagSearch(client,()=>stamp++,()=>{}));
  const page=$derived.by(()=>{
    void stamp;
    const current=search.query===query&&search.sort===sort;
    return {tags:current?search.tags:[],loading:search.loading||!current,
      error:current?search.error:'',index:current?search.page:0,more:current&&!!search.next};
  });
  const included=$derived(new Set([...filters.all,...filters.any].map(tag=>tag.id)));
  const excluded=$derived(new Set(filters.exclude.map(tag=>tag.id)));
  $effect(()=>{
    void revision;void client.accessRole;
    if(!open)return;
    const text=query,order=sort;
    const timer=setTimeout(()=>void search.load(text,0,'',order),text?180:0);
    return ()=>clearTimeout(timer);
  });
  $effect(()=>()=>search.dispose());
</script>

{#if ['owner','editor','viewer'].includes(client.accessRole)}
  <details class="sidebar-labels" data-sidebar-labels bind:open>
    <summary><Icon name="chevronRight"/>Labels</summary>
    {#if open}
      <label class="search-field label-search">
        <Icon name="search"/>
        <input type="search" aria-label="Find a label" placeholder="Find a label" bind:value={query} data-tag-search/>
      </label>
      <LabelSortControl {sort} onchange={onsort}/>
      <p class="label-hint">Choose labels to filter photos.</p>
      {#if page.error}
        <p role="alert">{page.error}</p>
        <button type="button" class="quiet" onclick={()=>void search.load(query,0,'',sort)}>Retry</button>
      {:else if !page.loading&&!page.tags.length}
        <p class="label-hint">{query?'No matching labels.':'No labels yet.'}</p>
      {/if}
      <ul aria-label="Labels" aria-busy={page.loading}>
        {#each page.tags as tag(tag.id)}
          <li>
            <button type="button" class="sidebar-nav-row" title={tag.label} aria-pressed={included.has(tag.id)}
              disabled={page.loading} data-sidebar-label={tag.id} onclick={()=>onchoose(tag)}>
              <Icon name="tags"/><span>{tag.label}</span>
              {#if excluded.has(tag.id)}<small>Excluded</small>{/if}
              {#if sort==='count'}<small aria-label={`${tag.assigned} photos`}>{tag.assigned}</small>{/if}
            </button>
          </li>
        {/each}
      </ul>
      {#if page.loading}<p class="label-hint" role="status">Loading labels…</p>{/if}
      {#if page.index||page.more}
        <div class="label-pages">
          {#if page.index}<button type="button" class="quiet" disabled={page.loading} onclick={()=>void search.previousPage()}>Previous labels</button>{/if}
          {#if page.more}<button type="button" class="quiet" disabled={page.loading} onclick={()=>void search.nextPage()}>More labels</button>{/if}
        </div>
      {/if}
    {/if}
  </details>
{/if}

<style>
  details { margin:12px 0 }
  summary { display:flex;align-items:center;cursor:pointer;list-style:none;padding:7px 10px;font-weight:600 }
  summary::-webkit-details-marker { display:none }
  details[open] summary :global(.icon) { transform:rotate(90deg) }
  .label-search { display:block;position:relative;margin:4px 0 }
  .label-search input { box-sizing:border-box;width:100%;padding-inline-start:32px }
  .label-hint { color:var(--muted);font-size:12px;margin:6px 10px }
  ul { list-style:none;margin:0;padding:0;max-height:18rem;overflow:auto }
  li + li { margin-top:2px }
  small { color:var(--muted);margin-inline-start:auto }
  .label-pages { display:flex;flex-wrap:wrap }
</style>
