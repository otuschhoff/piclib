<script lang="ts">
  import {onMount,tick} from 'svelte';
  import {APIError,type Client} from './api';
  import type {CommentDTO,CommentHistoryDTO,EditionDTO} from './contracts';
  import Icon from './Icon.svelte';
  import CommentEditor from './CommentEditor.svelte';
  import RemovalConfirmation from './RemovalConfirmation.svelte';
  let {client,photo,photoRevision,onfailure,ondirty=()=>{}}:{client:Client;photo:string;photoRevision:string;onfailure:(cause:unknown)=>void;ondirty?:(dirty:boolean)=>void}=$props();
  let comments=$state<CommentDTO[]>([]),editions=$state<EditionDTO[]>([]),history=$state<CommentHistoryDTO[]>([]);
  let source=$state(''),version=$state(''),editing=$state<CommentDTO|null>(null),editorKey=$state(0);
  let revision=$state(''),error=$state(''),message=$state(''),busy=$state(false),deleted=$state(false),dirty=$state(false);
  let historyID=$state(''),historyBefore=$state('');
  let conflict=$state(false);
  let removing=$state<CommentDTO|null>(null),removalRow:HTMLElement|undefined;
  const visible=$derived(comments.filter(c=>deleted||!c.deleted));
  const tooLarge=$derived(new TextEncoder().encode(source).length>65536);
  function fail(cause:unknown){error=String(cause);onfailure(cause)}
  async function load(){try{const [list,versions]=await Promise.all([client.library.comments(photo),client.library.editions(photo)]);comments=list.comments;revision=list.photoRevision;editions=versions.editions;error=''}catch(cause){fail(cause)}}
  function changed(){dirty=true;message=''}
  function clear(){source='';version='';editing=null;dirty=false;conflict=false;editorKey++}
  function edit(c:CommentDTO){
    if(busy||dirty&&!confirm('Discard this unsaved comment draft?'))return;
    editing=c;
    source=c.format==='plain'?c.source.replace(/[\x21-\x2f\x3a-\x40\x5b-\x60\x7b-\x7e]/g,'\\$&').replace(/\r\n?/g,'\n').replace(/([^\n])\n(?=[^\n])/g,'$1\\\n'):c.source;
    version=c.versionId;dirty=false;history=[];conflict=false;message='';editorKey++;
  }
  async function save(){
    if(busy||!source.trim()||tooLarge||conflict)return;
    busy=true;error='';
    try{
      const currentPhotoRevision=BigInt(photoRevision)>BigInt(revision)?photoRevision:revision;
      await client.library.comment({id:editing?.id??'',photoId:photo,versionId:version,source,format:'markdown',expectedRevision:editing?.revision??currentPhotoRevision,action:editing?'edit':'create'});
      clear();message='Comment saved to catalog.';await load();
    }catch(cause){fail(cause);conflict=cause instanceof APIError&&cause.status===409;message='Draft retained. Refresh current comments/history before explicitly reapplying a conflict.'}
    finally{busy=false}
  }
  function cancelRemoval(){
    removing=null;
    void tick().then(()=>removalRow?.querySelector<HTMLButtonElement>('[data-delete-comment]')?.focus());
  }
  async function action(c:CommentDTO,next:'delete'|'restore'){
    if(busy||!client.canEdit)return;
    busy=true;error='';message='';
    try{
      await client.library.comment({id:c.id,photoId:photo,versionId:c.versionId,source:'',format:c.format,expectedRevision:c.revision,action:next});
      if(next==='delete'&&editing?.id===c.id&&!dirty)clear();
      removing=null;message=next==='delete'?'Comment deleted; restore is available.':'Comment restored.';await load();
    }catch(cause){if(next==='delete')cancelRemoval();fail(cause)}finally{busy=false}
  }
  async function showHistory(id:string,more=false){
    try{const result=await client.library.commentHistory(id,more?historyBefore:'');history=more?[...history,...result.history]:result.history;historyID=id;historyBefore=result.history.length===100?result.history.at(-1)?.revision??'':''}catch(cause){fail(cause)}
  }
  function reapply(){if(editing){const current=comments.find(c=>c.id===editing?.id);if(!current||current.deleted){error='Current comment is deleted or unavailable; restore it first.';return}editing=current}conflict=false;message='Current revision loaded; draft unchanged. Save explicitly to reapply.'}
  $effect(()=>{ondirty(dirty)});
  onMount(()=>{void load();return()=>ondirty(false)});
</script>
<svelte:window onbeforeunload={event=>{if(dirty){event.preventDefault();event.returnValue=''}}}/>
<details class="comments-panel">
  <summary><Icon name="comment"/>Comments</summary>
  <p>Use the formatting buttons or edit the Markdown source directly. Comments stay in the catalog. Embedded HTML and images are disabled.</p>
  <details><summary>Comment options</summary>
  <button data-refresh-comments onclick={()=>void load()} disabled={busy}><Icon name="refresh"/>Refresh comments (keep draft)</button>
  <a href={`/api/v1/annotations/photos/${encodeURIComponent(photo)}/export`} download><Icon name="download"/>Export comments JSON</a>
  <label><input type="checkbox" bind:checked={deleted} data-show-deleted-comments/> Show recoverable deleted comments</label>
  </details>
  {#if error}<p role="alert">{error}</p>{/if}
  {#if conflict}<button data-reapply-comment onclick={reapply}>Use current revision for retained draft</button>{/if}
  {#if message}<p role="status">{message}</p>{/if}
  {#if client.canEdit}<form onsubmit={event=>{event.preventDefault();void save()}}>
    <h3>{editing?'Edit comment':'New comment'}</h3>
    <label>Scope<select bind:value={version} disabled={busy||!!editing} onchange={changed}><option value="">Entire photo</option>{#each editions as v(v.id)}<option value={v.id}>v{v.number} {v.title}</option>{/each}</select></label>
    {#key editorKey}<CommentEditor {source} disabled={busy} onchange={value=>{source=value;changed()}}/>{/key}
    {#if tooLarge}<p role="alert">Comments can contain up to 64 KiB of text.</p>{/if}
    <p>{dirty?'Unsaved draft — navigation will ask before discarding.':'No unsaved changes.'}</p>
    <button data-save-comment disabled={busy||!source.trim()||tooLarge||conflict} type="submit"><Icon name="save"/>Save comment</button>
    <button data-discard-comment type="button" disabled={busy} onclick={()=>{if(!dirty||confirm('Discard this unsaved comment draft?'))clear()}}>Discard draft</button>
  </form>{/if}
  {#each visible as c(c.id)}
    <article class="comment" data-comment-id={c.id}>
      <header>{c.author} · {#if c.versionId}{@const edition=editions.find(v=>v.id===c.versionId)}{edition?'v'+edition.number:'Version'}{:else}Photo{/if} · {c.updatedAt} {c.deleted?'(deleted)':''}</header>
      {#if c.format==='plain'}<pre>{c.source}</pre>{:else}<div class="comment-markdown">{@html c.html}</div>{/if}
      {#if client.canEdit}
        {#if c.deleted}
          <button type="button" data-restore-comment disabled={busy} onclick={()=>void action(c,'restore')}><Icon name="undo"/>Restore comment</button>
        {:else if removing?.id===c.id}
          <RemovalConfirmation label="Delete comment" detail="Hide this comment? Its text and history can still be recovered."
            {busy} onconfirm={()=>{if(removing)void action(removing,'delete')}} oncancel={cancelRemoval}/>
        {:else}
          <button onclick={()=>edit(c)}><Icon name="edit"/>Edit comment</button>
          <button type="button" data-delete-comment disabled={busy||!!removing} onclick={event=>{
            removalRow=event.currentTarget.closest('article')??undefined;removing=c;
          }}><Icon name="trash"/>Delete comment</button>
        {/if}
      {/if}
      <details><summary>Comment details &amp; history</summary>
      <p>Photo {c.originPhotoId}{c.versionId?' · version '+c.versionId:''} · revision {c.revision}</p>
      <button onclick={()=>void showHistory(c.id)}>Comment history</button>
      {#if historyID===c.id}
        <ol>{#each history as h(h.revision)}<li>revision {h.revision} · photo {h.photoId} {h.versionId?'version '+h.versionId:''} · {h.updatedAt} {h.deleted?'deleted':''}<pre>{h.source}</pre></li>{/each}</ol>
        {#if historyBefore}<button onclick={()=>void showHistory(c.id,true)}>Older revisions</button>{/if}
      {/if}
      </details>
    </article>
  {/each}
</details>
