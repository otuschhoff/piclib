<script lang="ts">
  import {untrack} from 'svelte';
  import type {Client} from './api';
  import type {TagChoice,TagFilters} from './tagSelection';
  import {TagSearch,type LabelSort} from './tags';
  import Icon from './Icon.svelte';
  import LabelSortControl from './LabelSort.svelte';
  import SidebarSection from './SidebarSection.svelte';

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
  <div class="sidebar-labels" data-sidebar-labels>
  <SidebarSection title="Labels" bind:open initialHeight={260}>
    {#snippet actions()}
      {#if open}<LabelSortControl {sort} onchange={onsort} compact/>{/if}
    {/snippet}
    {#if open}
      <label class="search-field label-search">
        <Icon name="search"/>
        <input type="search" aria-label="Find a label" placeholder="Find a label" bind:value={query} data-tag-search/>
      </label>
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
  </SidebarSection>
  </div>
{/if}

<style>
  .label-search { display:block;position:relative;margin:0 0 var(--sidebar-item-spacing) }
  .label-search input { box-sizing:border-box;width:100%;min-height:var(--sidebar-item-size);padding:3px 6px 3px 30px;margin:0 }
  .label-hint { color:var(--muted);font-size:12px;margin:6px 10px }
  ul { list-style:none;margin:0;padding:0 }
  li + li { margin-top:var(--sidebar-item-spacing) }
  small { color:var(--muted);margin-inline-start:auto }
  .label-pages { display:flex;flex-wrap:wrap }
</style>
