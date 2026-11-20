<script lang="ts">
  import {onMount,untrack} from 'svelte';
  import type {Client} from './api';
  import TagPicker from './TagPicker.svelte';
  import {TagManager,TagSearch} from './tags';
  let {client,onfailure,onshow,active=true,revision=0}:{client:Client;onfailure:(cause:unknown)=>void;onshow?:((tag:TagChoice)=>void)|undefined;active?:boolean;revision?:number}=$props();
  import type {TagChoice} from './tagSelection';
  let stamp=$state(0);
  const search=untrack(()=>new TagSearch(client,()=>stamp++,onfailure));
  const destinations=untrack(()=>new TagSearch(client,()=>stamp++,onfailure));
  const model=untrack(()=>new TagManager(client,search,()=>stamp++,onfailure));
  const view=$derived.by(()=>{void stamp;return {selected:model.selected,preview:model.preview,deleting:model.deleting,confirmed:model.confirmed,busy:model.busy,error:model.error,message:model.message,history:model.history,historyNext:model.historyNext}});
  const page=$derived.by(()=>{void stamp;return {tags:search.tags,query:search.query,loading:search.loading,error:search.error,page:search.page,more:!!search.next}});
  const targetPage=$derived.by(()=>{void stamp;return {tags:destinations.tags.filter(tag=>tag.id!==view.selected?.id),query:destinations.query,loading:destinations.loading,error:destinations.error,page:destinations.page,more:!!destinations.next}});
  let label=$state(''),rename=$state(''),target=$state<TagChoice>(),deleted=$state(false),mergeOpen=$state(false),historyOpen=$state(false);
  let mounted=$state(false),timer:ReturnType<typeof setTimeout>,destinationTimer:ReturnType<typeof setTimeout>;
  const readable=$derived(['owner','editor','viewer'].includes(client.accessRole));
  onMount(()=>{mounted=true;return()=>{model.dispose();search.dispose();destinations.dispose();clearTimeout(timer);clearTimeout(destinationTimer)}});
  $effect(()=>{void revision;if(mounted&&active)untrack(()=>{if(!model.busy)void search.load()})});
  function draftChanged(){model.preview=null;model.deleting=false;model.confirmed=false;stamp++}
  function choose(tag:TagChoice){rename=tag.label;target=undefined;mergeOpen=false;historyOpen=false;void model.choose(tag)}
  function find(query:string){clearTimeout(timer);timer=setTimeout(()=>void search.load(query),180)}
  function findDestination(query:string){clearTimeout(destinationTimer);destinationTimer=setTimeout(()=>void destinations.load(query),180)}
  async function create(){model.label=label;await model.create();if(!model.label&&!model.error){label='';if(model.selected)rename=model.selected.label;target=undefined;mergeOpen=false;historyOpen=false}}
</script>
<section data-tag-manager aria-label="Label management">
  {#if readable}
  <h3>Manage labels</h3>
  <p>Rename, combine, or remove labels without changing your photo files.</p>
  {#if view.error}<p role="alert">{view.error} Your draft is still here.</p>{/if}
  {#if view.message}<p role="status">{view.message}</p>{/if}
  {#if client.canEdit}
    <form onsubmit={event=>{event.preventDefault();void create()}}>
      <label>New label<input data-tag-create-label bind:value={label} disabled={view.busy} required/></label>
      <button data-tag-create disabled={view.busy}>Create label</button>
      {#if view.error&&label}<button type="button" disabled={view.busy} onclick={()=>void search.load(label)}>Find an existing label</button>{/if}
    </form>
  {:else}<p>You can browse labels. Only owners and editors can make changes.</p>{/if}
  <details><summary>Recovery options</summary><label><input type="checkbox" bind:checked={deleted} onchange={()=>{search.includeDeleted=deleted;void search.load()}}/> Include deleted labels</label></details>
  <TagPicker {...page} counts disabled={view.busy} onsearch={find} onprevious={()=>void search.previousPage()} onnext={()=>void search.nextPage()} onchoose={choose}/>
  {#if view.selected}
    <section data-tag-selected-id={view.selected.id}>
      <h4>{view.selected.label}</h4>
      <p>{view.selected.assigned} {view.selected.assigned==='1'?'photo':'photos'}</p>
      {#if view.selected.deleted}<p data-tag-deleted>{view.selected.mergedInto?'Merged into another label.':'Deleted label.'} No photo files were deleted.</p>
      {:else if onshow}<button data-tag-show-photos disabled={view.busy} onclick={()=>onshow?.(view.selected!)}>Show photos</button>{/if}
      {#if client.canEdit&&!view.selected.deleted}
        <form onsubmit={event=>{event.preventDefault();model.rename=rename;void model.renameTag()}}>
          <label>Label name<input data-tag-rename-label bind:value={rename} disabled={view.busy} oninput={draftChanged} required/></label>
          <button data-tag-rename disabled={view.busy||rename===view.selected.label}>Rename</button>
        </form>
        <button data-tag-open-merge aria-expanded={mergeOpen} disabled={view.busy} onclick={()=>{mergeOpen=!mergeOpen;draftChanged();if(mergeOpen)void destinations.load()}}>Merge into another label</button>
        {#if mergeOpen}<section data-tag-merge-target aria-label="Merge destination">
          <TagPicker {...targetPage} counts disabled={view.busy} onsearch={findDestination} onprevious={()=>void destinations.previousPage()} onnext={()=>void destinations.nextPage()} onchoose={tag=>{target=tag;draftChanged()}}/>
          {#if target}<p>Keep “{target.label}”</p>{/if}
          <button data-tag-merge-preview disabled={view.busy||!target} onclick={()=>{if(target){model.target=target.id;void model.impact('merge')}}}>Preview merge</button>
        </section>{/if}
        <button data-tag-delete-preview disabled={view.busy} onclick={()=>{mergeOpen=false;void model.impact('delete')}}>Delete label</button>
        {#if view.preview||view.deleting}
          <section data-tag-impact aria-label="Tag change impact preview">
            {#if view.preview}<p>Replace “{view.preview.source.label}” with “{view.preview.target.label}”. {view.preview.photos} photos are affected; {view.preview.shared} already have both labels.</p>
            {:else}<p>Delete {view.selected.label} and its {view.selected.assigned} assignments only. Photos, versions, albums and files remain untouched.</p>{/if}
            <label><input data-tag-confirm type="checkbox" checked={view.confirmed} onchange={event=>{model.confirmed=event.currentTarget.checked;stamp++}}/> I reviewed the affected photos.</label>
            <button data-tag-merge={view.preview?true:undefined} data-tag-delete={view.deleting?true:undefined} disabled={view.busy||!view.confirmed} onclick={()=>void model.applyImpact()}>{view.deleting?'Confirm label deletion':'Merge labels'}</button>
          </section>
        {/if}
      {/if}
      <button data-tag-history aria-expanded={historyOpen} disabled={view.busy} onclick={()=>{historyOpen=!historyOpen;if(historyOpen)void model.loadHistory()}}>Label history &amp; recovery</button>
      {#if historyOpen}
      <ul>{#each view.history as row(row.id)}<li data-tag-history-action={row.action}>{row.action} · actor {row.actor} · {row.createdAt} · {row.restored?'restored':'recorded'}
        {#if client.canEdit&&!row.restored}<button data-tag-restore={row.id} disabled={view.busy} onclick={()=>void model.restore(row)}>Undo this change if still safe</button>{/if}
      </li>{/each}</ul>
      {#if view.historyNext}<button disabled={view.busy} onclick={()=>void model.loadHistory(view.historyNext)}>Next history page</button>{/if}
      {/if}
      <details><summary>Technical details</summary><p>Label {view.selected.id}, revision {view.selected.revision}.</p><button disabled={view.busy} onclick={()=>void model.choose(view.selected!)}>Reload label</button></details>
    </section>
  {/if}
  {:else}<p>Sign in with library read permission to view tags.</p>{/if}
</section>
