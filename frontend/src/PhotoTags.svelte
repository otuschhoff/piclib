<script lang="ts">
  import {onMount,untrack} from 'svelte';
  import type {Client} from './api';
  import type {TagTarget} from './tagSelection';
  import {TagAssignments,TagSearch} from './tags';
  import TagPicker from './TagPicker.svelte';
  let {client,photos,revision,onfailure,onchanged,bulk=false}:{client:Client;photos:TagTarget[];revision:number;onfailure:(cause:unknown)=>void;onchanged:()=>void;bulk?:boolean}=$props();
  let stamp=$state(0),mounted=$state(false);
  const search=untrack(()=>new TagSearch(client,()=>stamp++,onfailure));
  const model=untrack(()=>new TagAssignments(client,()=>stamp++,onfailure,onchanged));
  const view=$derived.by(()=>{void stamp;return {chosen:model.chosen,assigned:model.assigned,total:model.total,busy:model.busy,reading:model.reading,error:model.error,message:model.message,outcomes:model.outcomes,chips:model.chips,chipPage:model.chipPage,chipNext:model.chipNext}});
  const page=$derived.by(()=>{void stamp;return {tags:search.tags,query:search.query,loading:search.loading,error:search.error,page:search.page,more:!!search.next}});
  const signature=$derived(photos.map(photo=>photo.id+':'+photo.revision).join(','));
  const readable=$derived(['owner','editor','viewer'].includes(client.accessRole));
  onMount(()=>{mounted=true;void search.load();return()=>{mounted=false;model.dispose();search.dispose()}});
  $effect(()=>{void revision;void signature;if(mounted)untrack(()=>model.setTargets(photos))});
</script>
{#if readable}<details data-photo-tags data-tag-bulk={bulk?true:undefined} aria-busy={view.busy||view.reading}>
  <summary>{bulk?'Tag selected photos ('+photos.length+' explicit photo IDs)':'Photo tags'}</summary>
  {#if bulk}<p>Add/remove one label without replacing any other assignment. Mixed-state counts distinguish tags on all, some or none of the selection. Mutations freeze IDs/revisions and process at most 100 photos per request; errors/conflicts are not automatically retried. Source files remain unchanged.</p>{:else}<p>Labels help find this photo. Adding or removing a tag leaves the original unchanged.</p>{/if}
  {#if view.error}<p role="alert">{view.error}</p>{/if}
  {#if view.message}<p role="status">{view.message}</p>{/if}
  {#if view.reading}<p role="status">Reading exact selected-photo tag membership.</p>{/if}
  {#if !bulk}
    <ul aria-label="Assigned tag chips">{#each view.chips as tag(tag.tagId)}<li>
      <button data-photo-tag-chip={tag.tagId} onclick={()=>void model.choose({id:tag.tagId,label:tag.label,revision:tag.revision})}>{tag.label}</button>
      {#if client.canEdit}<button disabled={view.busy} aria-label={'Remove tag '+tag.label} onclick={()=>void model.choose({id:tag.tagId,label:tag.label,revision:tag.revision}).then(chosen=>{if(chosen)return model.mutate('remove')})}>Remove</button>{/if}
    </li>{/each}</ul>
    <button disabled={!view.chipPage||view.busy} onclick={()=>void model.previousChips()}>Previous assigned tags</button>
    <button disabled={!view.chipNext||view.busy} onclick={()=>void model.nextChips()}>Next assigned tags</button>
  {/if}
  <TagPicker {...page} disabled={view.busy} onsearch={query=>void search.load(query)} onprevious={()=>void search.previousPage()} onnext={()=>void search.nextPage()} onchoose={tag=>void model.choose(tag)}/>
  {#if view.chosen}
    <p data-tag-selected-id={view.chosen.id}>{view.chosen.label} · tag {view.chosen.id}, revision {view.chosen.revision}</p>
    <button disabled={view.busy||view.reading} onclick={()=>void model.refresh(true)}>Refresh current tag counts and photo revisions (keep selection)</button>
    {#if !view.reading&&!view.error}<p data-tag-membership={view.assigned===0n?'none':view.assigned===view.total?'all':'some'}>{view.assigned.toString()} of {view.total.toString()} selected photos assigned ({view.assigned===0n?'none':view.assigned===view.total?'all':'some'}).</p>{/if}
    <button data-tag-apply disabled={view.busy||view.reading||view.chosen.deleted||!client.canEdit||!photos.length} onclick={()=>void model.mutate('add')}>Add tag to frozen selection</button>
    <button data-tag-remove disabled={view.busy||view.reading||view.chosen.deleted||!client.canEdit||!photos.length} onclick={()=>void model.mutate('remove')}>Remove tag from frozen selection</button>
  {/if}
  <ul>{#each view.outcomes as row(row.photoId)}<li>Photo {row.photoId}: {row.status}; revision {row.revision}. {row.message}</li>{/each}</ul>
</details>{/if}
