<script lang="ts">
  import {untrack} from 'svelte';
  import {APIError,type Client} from './api';
  import type {TagChoice,TagFilters} from './tagSelection';
  import {TagSearch,type LabelSort} from './tags';
  import Icon from './Icon.svelte';
  import LabelSortControl from './LabelSort.svelte';
  import SidebarSection from './SidebarSection.svelte';

  let {client,revision,filters,sort,onsort,onchoose,onfailure}:{client:Client;revision:number;filters:TagFilters;sort:LabelSort;onsort:(sort:LabelSort)=>void;onchoose:(tag:TagChoice)=>void;onfailure:(cause:unknown)=>void}=$props();
  let open=$state(true),query=$state(''),stamp=$state(0),created=$state(0);
  let label=$state(''),createError=$state(''),notice=$state(''),saving=$state(false);
  let dialog=$state<HTMLDialogElement>();
  let opener=$state<HTMLButtonElement>();
  const createHeading=$props.id();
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
    void revision;void created;void client.accessRole;
    if(!open)return;
    const text=query,order=sort;
    const timer=setTimeout(()=>void search.load(text,0,'',order),text?180:0);
    return ()=>clearTimeout(timer);
  });
  $effect(()=>()=>search.dispose());
  function showCreate(){
    if(!dialog)return;
    label='';createError='';notice='';
    dialog.showModal();
    dialog.querySelector('input')?.focus();
  }
  function closeCreate(){
    dialog?.close();
    opener?.focus();
  }
  async function create(){
    if(!client.canEdit||saving||!label.trim())return;
    saving=true;createError='';
    try{
      const tag=await client.library.createTag({label:label.trim()});
      client.invalidateReads();
      open=true;created++;
      notice=`Created “${tag.label}”.`;
      closeCreate();
    }catch(cause){
      createError=cause instanceof Error?cause.message:String(cause);
      if(cause instanceof APIError&&cause.status===401)onfailure(cause);
    }finally{saving=false}
  }
</script>

{#if ['owner','editor','viewer'].includes(client.accessRole)}
  <div class="sidebar-labels" data-sidebar-labels>
  <SidebarSection title="Labels" bind:open initialHeight={260}>
    {#snippet actions()}
      {#if open}<div class="label-order"><LabelSortControl {sort} onchange={onsort} compact/></div>{/if}
      {#if client.canEdit}
        <button type="button" class="quiet icon-button" data-create-sidebar-label bind:this={opener}
          aria-label="Create label" title="Create label" aria-haspopup="dialog" onclick={showCreate}><Icon name="add"/></button>
      {/if}
    {/snippet}
    {#if open}
      <label class="search-field label-search">
        <Icon name="search"/>
        <input type="search" aria-label="Find a label" placeholder="Find a label" bind:value={query} data-tag-search/>
      </label>
      {#if notice}<p class="label-hint" role="status">{notice}</p>{/if}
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
  {#if client.canEdit}
    <dialog class="create-label-dialog" data-create-label-dialog bind:this={dialog} aria-labelledby={createHeading}
      oncancel={event=>{event.preventDefault();if(!saving)closeCreate()}}>
      <h2 id={createHeading}>Create label</h2>
      <form onsubmit={event=>{event.preventDefault();void create()}}>
        <label>Label name<input data-sidebar-label-name bind:value={label} disabled={saving} required/></label>
        {#if createError}<p role="alert">{createError}</p>{/if}
        <div class="create-label-actions">
          <button type="button" disabled={saving} onclick={closeCreate}>Cancel</button>
          <button type="submit" class="primary" data-save-sidebar-label disabled={saving||!label.trim()}>Create label</button>
        </div>
      </form>
    </dialog>
  {/if}
  </div>
{/if}

<style>
  .label-search { display:block;position:relative;margin:0 0 var(--sidebar-item-spacing) }
  .label-search :global(.icon) { inset-inline-start:4px }
  .label-search input { box-sizing:border-box;width:100%;min-height:var(--sidebar-item-size);padding:3px 6px 3px 21px;margin:0 }
  .label-hint { color:var(--muted);font-size:12px;margin:6px 10px }
  ul { list-style:none;margin:0;padding:0 }
  li + li { margin-top:var(--sidebar-item-spacing) }
  small { color:var(--muted);margin-inline-start:auto }
  .label-pages { display:flex;flex-wrap:wrap }
  .create-label-dialog { width:min(24rem,calc(100vw - 24px)) }
  .create-label-dialog h2 { margin:0 0 12px }
  .create-label-dialog label { display:grid;gap:4px }
  .create-label-dialog input { min-width:0 }
  .create-label-actions { display:flex;justify-content:flex-end;gap:6px;flex-wrap:wrap }
</style>
