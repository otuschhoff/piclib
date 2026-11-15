<script lang="ts">
  import {onMount,untrack} from 'svelte';
  import type {Client} from './api';
  import TagPicker from './TagPicker.svelte';
  import {TagManager,TagSearch} from './tags';
  let {client,onfailure}:{client:Client;onfailure:(cause:unknown)=>void}=$props();
  let stamp=$state(0);
  const search=untrack(()=>new TagSearch(client,()=>stamp++,onfailure));
  const model=untrack(()=>new TagManager(client,search,()=>stamp++,onfailure));
  const view=$derived.by(()=>{void stamp;return {selected:model.selected,preview:model.preview,deleting:model.deleting,confirmed:model.confirmed,busy:model.busy,error:model.error,message:model.message,history:model.history,historyNext:model.historyNext}});
  const page=$derived.by(()=>{void stamp;return {tags:search.tags,query:search.query,loading:search.loading,error:search.error,page:search.page,more:!!search.next}});
  let label=$state(''),rename=$state(''),target=$state(''),deleted=$state(false);
  const readable=$derived(['owner','editor','viewer'].includes(client.accessRole));
  onMount(()=>{void search.load();return()=>{model.dispose();search.dispose()}});
  function draftChanged(){model.preview=null;model.deleting=false;model.confirmed=false;stamp++}
</script>
<section data-tag-manager aria-label="Tag management">
  {#if readable}
  <h3>Photo tags</h3>
  <p>Create labels to find and organize pictures. Renaming a tag keeps its assignments; merging or deleting always needs an impact preview. Catalog edits never move, rewrite or delete pictures.</p>
  <details><summary>Tag names &amp; matching</summary><p>Lookup trims whitespace, uses Unicode NFC and case folding, and preserves display spelling. The normalized label must be nonempty, free of control characters and at most 256 UTF-8 bytes. Slashes do not create folders.</p></details>
  {#if view.error}<p role="alert">{view.error} Drafts are retained; refresh current revisions before retrying.</p>{/if}
  {#if view.message}<p role="status">{view.message}</p>{/if}
  {#if client.canEdit}
    <form onsubmit={event=>{event.preventDefault();model.label=label;void model.create()}}>
      <label>New tag label<input data-tag-create-label bind:value={label} disabled={view.busy} required/></label>
      <button data-tag-create disabled={view.busy}>Create tag</button>
      <button type="button" disabled={view.busy||!label} onclick={()=>void search.load(label)}>Find and explicitly reuse an existing label (keep draft)</button>
    </form>
  {:else}<p>Tags are readable; creating, changing or restoring them requires library edit permission.</p>{/if}
  <label><input type="checkbox" bind:checked={deleted} onchange={()=>{search.includeDeleted=deleted;void search.load()}}/> Include deleted tags for recovery</label>
  <TagPicker {...page} disabled={view.busy} onsearch={query=>void search.load(query)} onprevious={()=>void search.previousPage()} onnext={()=>void search.nextPage()} onchoose={tag=>{rename=tag.label;void model.choose(tag)}}/>
  {#if view.selected}
    <section data-tag-selected-id={view.selected.id}>
      <h4>{view.selected.label}</h4>
      <p>Tag {view.selected.id}, revision {view.selected.revision}; {view.selected.assigned} assignments. {view.selected.deleted?'Deleted; history retained.':'Active.'}</p>
      {#if view.selected.deleted}<p data-tag-deleted>Merged into {view.selected.mergedInto||'no other tag'}; no photo files were deleted.</p>{/if}
      <button disabled={view.busy} onclick={()=>void model.choose(view.selected!)}>Refresh selected tag (keep drafts)</button>
      {#if client.canEdit&&!view.selected.deleted}
        <form onsubmit={event=>{event.preventDefault();model.rename=rename;void model.renameTag()}}>
          <label>Rename display label<input data-tag-rename-label bind:value={rename} disabled={view.busy} oninput={draftChanged} required/></label>
          <button data-tag-rename disabled={view.busy}>Rename stable tag</button>
        </form>
        <label>Merge into stable tag ID<input data-tag-merge-target bind:value={target} disabled={view.busy} oninput={draftChanged}/></label>
        <button data-tag-merge-preview disabled={view.busy||!target} onclick={()=>{model.target=target;void model.impact('merge')}}>Preview merge impact</button>
        <button data-tag-delete-preview disabled={view.busy} onclick={()=>void model.impact('delete')}>Preview tag deletion</button>
        {#if view.preview||view.deleting}
          <section data-tag-impact aria-label="Tag change impact preview">
            {#if view.preview}<p>Merge {view.preview.source.label} into {view.preview.target.label}: {view.preview.photos} photos, {view.preview.shared} shared assignments. Both identities/revisions are checked; unrelated tags stay unchanged.</p>
            {:else}<p>Delete {view.selected.label} and its {view.selected.assigned} assignments only. Photos, versions, albums and files remain untouched.</p>{/if}
            <label><input data-tag-confirm type="checkbox" checked={view.confirmed} onchange={event=>{model.confirmed=event.currentTarget.checked;stamp++}}/> I reviewed this exact revision and impact; retain recoverable history.</label>
            <button data-tag-merge={view.preview?true:undefined} data-tag-delete={view.deleting?true:undefined} disabled={view.busy||!view.confirmed} onclick={()=>void model.applyImpact()}>{view.deleting?'Delete tag only':'Merge reviewed tags'}</button>
          </section>
        {/if}
      {/if}
      <button data-tag-history disabled={view.busy} onclick={()=>void model.loadHistory()}>Read recoverable history</button>
      <ul>{#each view.history as row(row.id)}<li data-tag-history-action={row.action}>{row.action} · actor {row.actor} · {row.createdAt} · {row.restored?'restored':'recorded'}
        {#if client.canEdit&&!row.restored}<button data-tag-restore={row.id} disabled={view.busy} onclick={()=>void model.restore(row)}>Restore this history conditionally</button>{/if}
      </li>{/each}</ul>
      {#if view.historyNext}<button disabled={view.busy} onclick={()=>void model.loadHistory(view.historyNext)}>Next history page</button>{/if}
    </section>
  {/if}
  {:else}<p>Sign in with library read permission to view tags.</p>{/if}
</section>
