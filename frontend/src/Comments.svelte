<script lang="ts">
  import {onMount} from 'svelte';
  import {APIError,type Client} from './api';
  import type {CommentDTO,CommentHistoryDTO,EditionDTO} from './contracts';
  import Icon from './Icon.svelte';
  let {client,photo,onfailure,ondirty=()=>{}}:{client:Client;photo:string;onfailure:(cause:unknown)=>void;ondirty?:(dirty:boolean)=>void}=$props();
  let comments=$state<CommentDTO[]>([]),editions=$state<EditionDTO[]>([]),history=$state<CommentHistoryDTO[]>([]);
  let source=$state(''),format=$state('plain'),version=$state(''),editing=$state<CommentDTO|null>(null);
  let revision=$state(''),error=$state(''),message=$state(''),preview=$state(''),busy=$state(false),deleted=$state(false),dirty=$state(false);
  let historyID=$state(''),historyBefore=$state('');
  let conflict=$state(false);
  const visible=$derived(comments.filter(c=>deleted||!c.deleted));
  function fail(cause:unknown){error=String(cause);onfailure(cause)}
  async function load(){try{const [list,versions]=await Promise.all([client.library.comments(photo),client.library.editions(photo)]);comments=list.comments;revision=list.photoRevision;editions=versions.editions;error=''}catch(cause){fail(cause)}}
  function changed(){dirty=true;preview='';message=''}
  function clear(){source='';format='plain';version='';editing=null;preview='';dirty=false;conflict=false}
  function edit(c:CommentDTO){if(dirty&&!confirm('Discard this unsaved comment draft?'))return;editing=c;source=c.source;format=c.format;version=c.versionId;dirty=false;preview='';history=[];conflict=false;message=''}
  async function save(){
    busy=true;error='';
    try{
      await client.library.comment({id:editing?.id??'',photoId:photo,versionId:version,source,format,expectedRevision:editing?.revision??revision,action:editing?'edit':'create'});
      clear();message='Comment saved to catalog.';await load();
    }catch(cause){fail(cause);conflict=cause instanceof APIError&&cause.status===409;message='Draft retained. Refresh current comments/history before explicitly reapplying a conflict.'}
    finally{busy=false}
  }
  async function action(c:CommentDTO,next:'delete'|'restore'){
    if(next==='delete'&&!confirm('Delete this comment from normal view? Its source and history remain recoverable.'))return;
    busy=true;try{await client.library.comment({id:c.id,photoId:photo,versionId:c.versionId,source:'',format:c.format,expectedRevision:c.revision,action:next});message=next==='delete'?'Comment deleted; restore is available.':'Comment restored.';await load()}catch(cause){fail(cause)}finally{busy=false}
  }
  async function showHistory(id:string,more=false){
    try{const result=await client.library.commentHistory(id,more?historyBefore:'');history=more?[...history,...result.history]:result.history;historyID=id;historyBefore=result.history.length===100?result.history.at(-1)?.revision??'':''}catch(cause){fail(cause)}
  }
  async function renderPreview(){try{preview=(await client.library.markdown({source,format})).html}catch(cause){fail(cause)}}
  function reapply(){if(editing){const current=comments.find(c=>c.id===editing?.id);if(!current||current.deleted){error='Current comment is deleted or unavailable; restore it first.';return}editing=current}conflict=false;message='Current revision loaded; draft unchanged. Save explicitly to reapply.'}
  $effect(()=>{ondirty(dirty)});
  onMount(()=>{void load();return()=>ondirty(false)});
</script>
<svelte:window onbeforeunload={event=>{if(dirty){event.preventDefault();event.returnValue=''}}}/>
<details class="comments-panel">
  <summary><Icon name="comment"/>Comments</summary>
  <p>Write plain text or Markdown. Comments stay in the catalog; originals are unchanged. Embedded HTML and remote images are disabled.</p>
  <details><summary>Comment options</summary>
  <button data-refresh-comments onclick={()=>void load()} disabled={busy}><Icon name="refresh"/>Refresh comments (keep draft)</button>
  <a href={`/api/v1/annotations/photos/${encodeURIComponent(photo)}/export`} download><Icon name="download"/>Export comments JSON</a>
  <label><input type="checkbox" bind:checked={deleted}/> Show recoverable deleted comments</label>
  </details>
  {#if error}<p role="alert">{error}</p>{/if}
  {#if conflict}<button data-reapply-comment onclick={reapply}>Use current revision for retained draft</button>{/if}
  {#if message}<p role="status">{message}</p>{/if}
  {#if client.canEdit}<form onsubmit={event=>{event.preventDefault();void save()}}>
    <h3>{editing?'Edit comment':'New comment'}</h3>
    <label>Scope<select bind:value={version} disabled={!!editing} onchange={changed}><option value="">Entire photo</option>{#each editions as v(v.id)}<option value={v.id}>v{v.number} {v.title}</option>{/each}</select></label>
    <label>Comment format<select bind:value={format} onchange={changed}><option value="plain">Plain text</option><option value="markdown">Markdown</option></select></label>
    <label>Comment source<textarea bind:value={source} oninput={changed} maxlength="65536" rows="5"></textarea></label>
    <p>{dirty?'Unsaved draft — navigation will ask before discarding.':'No unsaved changes.'}</p>
    <button data-save-comment disabled={busy||!source.trim()||conflict} type="submit"><Icon name="save"/>Save comment</button>
    <button data-preview-comment type="button" disabled={!source} onclick={()=>void renderPreview()}><Icon name="search"/>Preview comment</button>
    <button data-discard-comment type="button" onclick={()=>{if(!dirty||confirm('Discard this unsaved comment draft?'))clear()}}>Discard draft</button>
  </form>{/if}
  {#if preview}<div class="comment-preview" aria-label="Comment preview">{@html preview}</div>{/if}
  {#each visible as c(c.id)}
    <article class="comment" data-comment-id={c.id}>
      <header>{c.author} · {#if c.versionId}{@const edition=editions.find(v=>v.id===c.versionId)}{edition?'v'+edition.number:'Version'}{:else}Photo{/if} · {c.updatedAt} {c.deleted?'(deleted)':''}</header>
      {#if c.format==='plain'}<pre>{c.source}</pre>{:else}<div class="comment-markdown">{@html c.html}</div>{/if}
      {#if client.canEdit}{#if !c.deleted}<button onclick={()=>edit(c)}><Icon name="edit"/>Edit comment</button><button disabled={busy} onclick={()=>void action(c,'delete')}><Icon name="trash"/>Delete comment</button>{:else}<button disabled={busy} onclick={()=>void action(c,'restore')}><Icon name="undo"/>Restore comment</button>{/if}{/if}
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
