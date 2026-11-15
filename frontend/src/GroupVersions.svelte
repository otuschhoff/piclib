<script lang="ts">
  import {APIError,type Client} from './api';
  import type {BrowseItem,EditionDTO,GroupCommand,GroupPreviewDTO,GroupResultDTO} from './contracts';
  let {client,photos,selected=[],onfailure,onchanged}:{client:Client;photos:string[];selected?:BrowseItem[];onfailure:(cause:unknown)=>void;onchanged:(id:string)=>void}=$props();
  let retained=$state(''),metadata=$state(''),preferred=$state(''),editions=$state<EditionDTO[]>([]);
  let preview=$state<GroupPreviewDTO|null>(null),undo=$state<GroupResultDTO|null>(null),confirmed=$state(false);
  let titles=$state<Record<string,string>>({}),order=$state<string[]>([]);
  let error=$state(''),message=$state(''),busy=$state(false);
  let loaded=$state('');
  let selectionNotice=$state('');
  let intent=0;
  let previewErrors=$state<string[]>([]);
  function photoName(id:string):string{return selected.find(photo=>photo.id===id)?.path.split('/').pop()||`Photo ${id}`}
  function fail(cause:unknown){error=String(cause);onfailure(cause)}
  function input():GroupCommand{return {photos,retained,metadataPhoto:metadata,preferred,order,titles:editions.map(v=>({id:v.id,title:titles[v.id]??v.title})),expectedCatalogRevision:preview?.catalogRevision??'',confirm:confirmed}}
  function stale(){intent++;preview=null;confirmed=false}
  async function load(){
    busy=true;error='';stale();const stamp=photos.join(',');
    try{
      if(photos.length<2||photos.length>20)throw Error('Select between 2 and 20 independent photos.');
      const results=await Promise.all(photos.map(id=>client.library.editions(id)));
      if(stamp!==photos.join(','))return;
      editions=results.flatMap(v=>v.editions);retained=photos[0]??'';metadata=retained;preferred=results[0]?.photo.preferredVersion??editions[0]?.id??'';
      titles=Object.fromEntries(editions.map(v=>[v.id,v.title]));order=editions.map(v=>v.id);loaded=stamp;previewErrors=[];selectionNotice='';stale();message='Compare editions, choose the retained photo and metadata source, then preview.';
    }catch(cause){fail(cause)}finally{busy=false}
  }
  async function plan(){busy=true;stale();const stamp=intent;try{const result=await client.library.previewGroup(input());if(stamp===intent){preview=result;confirmed=false;error=''}}catch(cause){fail(cause)}finally{busy=false}}
  async function apply(){if(!preview||!confirmed)return;busy=true;try{undo=await client.library.group(input());stale();message='Grouped transactionally. Source IDs redirect to the retained photo. Undo requires an unchanged catalog.';onchanged(undo.photoId)}catch(cause){if(cause instanceof APIError&&cause.status===409)stale();fail(cause)}finally{busy=false}}
  async function reverse(){if(!undo)return;busy=true;try{const result=await client.library.undoGroup(undo.id);undo=null;message='Original identities, memberships, numbers and annotation scopes restored.';onchanged(result.photoId)}catch(cause){fail(cause)}finally{busy=false}}
  function move(id:string,delta:number){const i=order.indexOf(id),j=i+delta;if(j<0||j>=order.length)return;const next=[...order];[next[i],next[j]]=[next[j]!,next[i]!];order=next;stale()}
  $effect(()=>{if(loaded&&loaded!==photos.join(',')){stale();editions=[];loaded='';selectionNotice='Selection changed; reload grouping choices.'}});
</script>
<details class="group-versions">
  <summary>Group selected photos as versions</summary>
  <p>Catalog only, no file moves/writes. Up to 20 photos / 200 editions. All version, representation and file IDs survive. RAW/JPEG links remain distinct from version grouping.</p>
  <p>{photos.length} photos selected. Choose 2–20 independent photos in the library, then compare their editions here.</p>
  <button disabled={busy||photos.length<2||photos.length>20} onclick={()=>void load()}>Load grouping choices</button>
  {#if error}<p role="alert">{error} Refresh the preview before retrying a conflict.</p>{/if}
  {#if message}<p role="status">{message}</p>{/if}
  {#if selectionNotice}<p>{selectionNotice}</p>{/if}
  {#if client.isOwner && undo}<button disabled={busy} onclick={()=>void reverse()}>Undo last grouping</button>{/if}
  <fieldset disabled={busy}><legend>Explicit version grouping</legend>
  {#if editions.length}
    <label>Retained photo identity<select bind:value={retained} onchange={stale}>{#each photos as id}<option value={id}>{photoName(id)} · {id}</option>{/each}</select></label>
    <label>Photo-level metadata and description source<select bind:value={metadata} onchange={stale}>{#each photos as id}<option value={id}>{photoName(id)} · {id}</option>{/each}</select></label>
    <label>Preferred edition<select bind:value={preferred} onchange={stale}>{#each editions as v(v.id)}<option value={v.id}>{photoName(v.photoId)} / v{v.number} {v.title} · {v.id}</option>{/each}</select></label>
    <ol class="version-comparison">{#each order as id,i(id)}
      {@const v=editions.find(v=>v.id===id)!}
      <li><strong>{photoName(v.photoId)} / v{v.number}</strong>
        {#if !v.fileId||previewErrors.includes(v.id)}<p>Preview unavailable. No substitute edition is shown; reload grouping choices to retry.</p>{:else}<img loading="lazy" src={`/api/v1/media/files/${encodeURIComponent(v.fileId)}/preview?revision=${encodeURIComponent(v.sourceRevision)}`} alt={`${photoName(v.photoId)} version ${v.number}`} onerror={()=>previewErrors=[...new Set([...previewErrors,v.id])]}/>{/if}
        <details><summary>Edition identity</summary>Photo {v.photoId} / v{v.number} · {id} · file {v.fileId}</details><label>Edition title<input bind:value={titles[id]} maxlength="512" oninput={stale}/></label>
        <button disabled={i===0} onclick={()=>move(id,-1)}>Earlier in group</button><button disabled={i===order.length-1} onclick={()=>move(id,1)}>Later in group</button>
      </li>
    {/each}</ol>
    <button disabled={busy} onclick={()=>void plan()}>Preview version grouping</button>
  {/if}
  {#if preview}
    <h3>Grouping preview · catalog revision {preview.catalogRevision}</h3>
    <ul>{#each preview.editions as v(v.id)}<li>Version {v.id}: original photo {v.photoId} → photo {retained}, v{v.number}, position {v.position}, title {v.title||'(untitled)'}</li>{/each}</ul>
    <p>{preview.comments} comments, {preview.metadata} metadata history rows and {preview.memberships} album memberships preserved. Memberships are unioned. Photo-level comments retain their origin photo IDs; version comments follow their unchanged version IDs.</p>
    {#each preview.sources as m(m.photoId)}
      <details><summary>Metadata conflicts / source photo {m.photoId} {m.photoId===metadata?'(chosen)':''}</summary>
        <p>Description: {m.description}</p><p>Date: {m.date?.local??'unknown'} · tags: {m.tags.join(', ')} · rating: {m.rating??'unset'} · location: {JSON.stringify(m.location)}</p>
        {#each m.fields as f}<p>{f.name}: {f.value||'(no value)'} {f.issue} · {f.conflicts.length} source conflicts</p>{/each}
      </details>
    {/each}
    <label><input type="checkbox" bind:checked={confirmed}/> I reviewed the conflicts and choose photo {metadata}'s photo-level metadata. Other photo-level values remain inactive provenance; comments, scoped metadata and memberships are preserved, not discarded.</label>
    <button disabled={busy||!confirmed} onclick={()=>void apply()}>Confirm catalog version grouping</button>
  {/if}
  </fieldset>
</details>
<style>
  fieldset{min-width:0}
  .version-comparison{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,240px),1fr));gap:1rem;padding:0;list-style-position:inside}
  li{padding:1rem;border:1px solid var(--line,#888);border-radius:12px;overflow-wrap:anywhere}
  img{display:block;width:100%;height:200px;object-fit:contain;background:var(--viewer,#222);margin-block:.75rem}
</style>
