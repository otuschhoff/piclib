<script module lang="ts">
  import type {Client} from './api';
  const recent = new WeakMap<Client,string[]>();
</script>

<script lang="ts">
  import {tick} from 'svelte';
  import type {TagDTO,TagMembershipDTO} from './contracts';
  import type {TagTarget} from './tagSelection';
  import {labelMembership,saveLabelEdits,type LabelEdit,type LabelResult,type LabelUndo} from './labelEdits';

  let {client,photos,revision,onchanged,bulk=false,active=true,onfilter,ondirty=()=>{},blocked=false}:{client:Client;photos:(TagTarget&{label?:string})[];revision:number;onchanged:()=>void;bulk?:boolean;active?:boolean;onfilter?:(tag:TagMembershipDTO)=>void;ondirty?:(dirty:boolean)=>void;blocked?:boolean}=$props();
  let expanded=$state(false), query=$state(''), cursor=$state(''), next=$state(''), resolvedQuery=$state('');
  let rows=$state<TagDTO[]>([]), assigned=$state(new Map<string,TagMembershipDTO>()), chips=$state<TagMembershipDTO[]>([]), chipCursor=$state(''), chipNext=$state('');
  let targets=$state<TagTarget[]>([]), draft=$state<LabelEdit[]>([]), results=$state<LabelResult[]>([]), undo=$state<LabelUndo>();
  let resultNames=$state(new Map<string,string>());
  let loading=$state(false), busy=$state(false), error=$state(''), chipError=$state(''), epoch=$state(0), reviewed=$state(false), undone=$state(false);
  let field=$state<HTMLInputElement>(), opener=$state<HTMLButtonElement>(), list=$state<HTMLUListElement>();
  let alive=true;
  const scope=$derived(photos.map(photo=>photo.id).join(','));
  const editing=$derived(active&&(bulk||expanded)&&client.canEdit&&photos.length>0);
  const name=$derived(query.trim().normalize('NFC'));
  const exact=$derived(rows.some(tag=>tag.label.normalize('NFC').toLowerCase()===name.toLowerCase()||tag.normalized===name.toLowerCase()));
  const validName=$derived(!!name&&!/\p{Cc}/u.test(query)&&new TextEncoder().encode(name).length<=256);
  const issues=$derived([...new Map(results.flatMap(result=>result.issues.map(issue=>[issue.photoId,issue] as const))).values()]);
  const scopeChanged=$derived(draft.length>0&&targets.map(photo=>photo.id).join(',')!==scope);
  const readable=$derived(['owner','editor','viewer'].includes(client.accessRole));

  $effect(()=>()=>{alive=false});
  $effect(()=>{ondirty(busy || draft.length>0)});
  $effect(()=>()=>ondirty(false));
  $effect(()=>{
    void scope;void revision;void chipCursor;void epoch;
    if(bulk||!readable||!photos[0])return;
    let current=true;
    chipError='';
    void client.library.photoTags(photos[0].id,chipCursor,'24').then(page=>{
      if(current){chips=page.tags;chipNext=page.nextCursor}
    }).catch(cause=>{if(current)chipError=cause instanceof Error?cause.message:String(cause)});
    return ()=>{current=false};
  });
  $effect(()=>{
    void scope;void revision;void epoch;void cursor;void query;
    if(!editing||busy)return;
    let current=true;
    loading=true;error='';
    const timer=setTimeout(()=>void load().finally(()=>{if(current){resolvedQuery=query;loading=false}}),name?180:0);
    async function load(){
      try{
        if(name&&!validName){if(current){rows=[];next='';error='Use a shorter label name without control characters.'}return}
        const ids=photos.map(photo=>photo.id);
        const page=await client.library.tags(name,cursor,'24');
        if(!current)return;
        const recentIDs=!name&&!cursor?(recent.get(client)??[]):[];
        const remembered=await Promise.all(recentIDs.map(async id=>{
          try{return await client.library.tag(id)}catch(cause){
            if(cause instanceof Error&&'status' in cause&&cause.status===404)return undefined;
            throw cause;
          }
        }));
        const found=[...new Map([...remembered.filter(tag=>tag&&!tag.deleted),...page.tags].map(tag=>[tag!.id,tag!])).values()];
        if(!current)return;
        const snapshot=await labelMembership(client.library,ids,found);
        if(current){
          if(!draft.length)targets=snapshot.photos;
          assigned=snapshot.counts;rows=found;next=page.nextCursor;
        }
      }catch(cause){if(current){rows=[];next='';error=cause instanceof Error?cause.message:String(cause)}}
    }
    return ()=>{current=false;clearTimeout(timer)};
  });

  function search(text:string){if(text!==query||cursor){loading=true;query=text;cursor=''}}
  async function toggle(){expanded=!expanded;await tick();if(expanded)field?.focus();else opener?.focus()}
  function stage(edit:LabelEdit){
    if(scopeChanged||busy||loading||!targets.length)return;
    draft=[...draft.filter(old=>edit.tag?old.tag?.id!==edit.tag.id:old.tag||old.label.toLowerCase()!==edit.label.toLowerCase()),edit];
    field?.focus();
  }
  function stageExisting(tag:TagMembershipDTO,action:'add'|'remove'){
    const count=Number(tag.assigned);
    stage({tag:{id:tag.tagId,label:tag.label,revision:tag.revision},label:tag.label,action,count:action==='add'?photos.length-count:count});
  }
  function arrows(event:KeyboardEvent){
    if(event.key!=='ArrowDown'&&event.key!=='ArrowUp')return;
    const buttons=[...(list?.querySelectorAll<HTMLButtonElement>('button:enabled')??[])];
    if(!buttons.length)return;
    event.preventDefault();
    const index=buttons.findIndex(button=>button===event.target);
    const to=index<0?(event.key==='ArrowDown'?0:buttons.length-1):index+(event.key==='ArrowDown'?1:-1);
    if(to<0||to>=buttons.length)field?.focus();else buttons[to]?.focus();
  }
  async function save(reverse=false){
    if(busy||blocked||!client.canEdit||(!reverse&&(scopeChanged||loading||!draft.length)))return;
    const receipt=reverse?undo:undefined;
    if(reverse&&!receipt)return;
    if(!reverse)resultNames=new Map(photos.map(photo=>[photo.id,photo.label??'Selected photo']));
    busy=true;reviewed=false;undone=reverse;
    const role=client.accessRole;
    try{
      const {results:outcomes,undo:nextUndo}=await saveLabelEdits(client.library,$state.snapshot(draft),$state.snapshot(targets),()=>alive&&client.accessRole===role,receipt,(input,group)=>client.mutateGroupedTags(input,group));
      if(!alive||client.accessRole!==role)return;
      results=outcomes;undo=nextUndo;
      if(!reverse){
        draft=outcomes.filter(result=>result.error&&!result.nameTaken&&!result.changed&&!result.issues.length).map(result=>result.edit);
        const used=nextUndo?.edits.map(edit=>edit.tag.id)??[];
        recent.set(client,[...new Set([...used.reverse(),...(recent.get(client)??[])])].slice(0,6));
      }
      if(outcomes.some(result=>result.changed))onchanged();
    }catch(cause){if(alive)error=cause instanceof Error?cause.message:String(cause)}
    finally{if(alive){busy=false;cursor='';chipCursor='';epoch++}}
  }
  function photoName(id:string){return resultNames.get(id)??'Photo no longer in selection'}
</script>

{#if readable}
  <section class="labels" data-photo-tags data-tag-bulk={bulk?true:undefined} aria-label={bulk?'Edit labels':'Photo labels'}>
    {#if !bulk}
      <header><h3>Labels</h3>{#if client.canEdit}<button bind:this={opener} data-edit-photo-labels aria-expanded={expanded} disabled={busy} onclick={toggle}>{expanded?'Hide label editor':chips.length?'Edit labels':'Add labels'}</button>{/if}</header>
      {#if chipError}<p role="alert">{chipError} <button onclick={()=>{chipCursor='';epoch++}}>Reload labels</button></p>{/if}
      {#if chips.length}<ul class="chips" aria-label="Assigned labels">
        {#each chips as tag(tag.tagId)}
          <li>{#if onfilter}<button title={'Show photos labeled '+tag.label} onclick={()=>onfilter?.(tag)}>{tag.label}</button>{:else}<span>{tag.label}</span>{/if}</li>
        {/each}
      </ul>{:else if !chipError}<p class="muted">No labels yet.</p>{/if}
      {#if chipCursor}<button onclick={()=>{chipCursor=''}}>First labels</button>{/if}
      {#if chipNext}<button onclick={()=>{chipCursor=chipNext}}>More assigned labels</button>{/if}
    {/if}
    {#if editing}
      {#if bulk}<h3>{photos.length} selected {photos.length===1?'photo':'photos'}</h3>{/if}
      <p class="muted">Add or remove labels. Other labels and original files stay unchanged.</p>
      <label>Find or create a label<input bind:this={field} type="search" data-tag-search value={query} disabled={busy} oninput={event=>search(event.currentTarget.value)} onkeydown={arrows}/></label>
      {#if error}<p role="alert">{error} <button onclick={()=>{cursor='';epoch++}}>Reload labels</button></p>{/if}
      {#if scopeChanged}<p role="alert">Your selection changed. Discard these pending edits to start with the new selection.</p>{/if}
      {#if loading}<p role="status">Loading labels…</p>
      {:else if !error}
        {#if !name&&!cursor&&(recent.get(client)?.length??0)>0}<p class="muted">Recently used labels are shown first.</p>{/if}
        <ul class="choices" data-label-results-query={resolvedQuery} bind:this={list}>
          {#each rows as row(row.id)}
            {@const tag=assigned.get(row.id)}
            {#if tag}
              {@const count=Number(tag.assigned)}
              {@const pending=draft.find(edit=>edit.tag?.id===row.id)}
              <li>
                <span><strong>{tag.label}</strong> <small data-tag-membership={count===0?'none':count===photos.length?'all':'some'}>{bulk?`${count} of ${photos.length}`:count?'On this photo':'Not on this photo'}</small></span>
                <span class="actions">
                  {#if pending}<button onclick={()=>{draft=draft.filter(edit=>edit!==pending)}} disabled={busy}>Cancel pending {pending.action}</button>
                  {:else}
                    {#if count<photos.length}<button data-tag-choice={tag.tagId} data-label-name={tag.label} aria-label={'Add '+tag.label+(count?` to the remaining ${photos.length-count}`:'')} onclick={()=>stageExisting(tag,'add')} onkeydown={arrows} disabled={busy||scopeChanged}>{count?`Add to remaining ${photos.length-count}`:'Add'}</button>{/if}
                    {#if count>0}<button data-tag-remove={tag.tagId} aria-label={'Remove '+tag.label} onclick={()=>stageExisting(tag,'remove')} onkeydown={arrows} disabled={busy||scopeChanged}>{bulk?`Remove from ${count}`:'Remove'}</button>{/if}
                  {/if}
                </span>
              </li>
            {/if}
          {/each}
          {#if validName&&!exact&&!draft.some(edit=>!edit.tag&&edit.label.toLowerCase()===name.toLowerCase())}
            <li><button data-tag-create-inline disabled={busy||scopeChanged} onkeydown={arrows} onclick={()=>stage({label:name,action:'add',count:photos.length})}>Create and apply “{name}”</button></li>
          {/if}
        </ul>
        {#if !rows.length&&!name}<p>No labels yet. Type a name to create one.</p>{/if}
        {#if cursor}<button disabled={busy} onclick={()=>{loading=true;cursor=''}}>First results</button>{/if}
        {#if next}<button disabled={busy} onclick={()=>{loading=true;cursor=next}}>More labels</button>{/if}
      {/if}
      <footer>
        {#if draft.length}
          <ul aria-label="Pending label changes">{#each draft as edit(edit.tag?.id??'new:'+edit.label)}
            <li>{edit.action==='add'?(edit.tag?'Add':'Create and add'):'Remove'} “{edit.label}” {edit.action==='add'?'to':'from'} {edit.count} {edit.count===1?'photo':'photos'} <button aria-label={'Cancel pending edit for '+edit.label} disabled={busy} onclick={()=>{draft=draft.filter(item=>item!==edit);if(!draft.length)epoch++}}>Cancel</button></li>
          {/each}</ul>
          <button onclick={()=>{draft=[];epoch++}} disabled={busy}>Discard changes</button>
        {/if}
        <button class="primary" data-tag-apply disabled={busy||blocked||loading||scopeChanged||!draft.length} onclick={()=>void save()}>Apply {draft.length||''} {draft.length===1?'change':'changes'}</button>
        {#if undo}<button data-tag-undo disabled={busy||blocked||!!draft.length} onclick={()=>void save(true)}>Undo last apply</button>{/if}
        {#if busy}<p role="status">Saving label changes…</p>{/if}
        {#if results.length}
          <div role="status" data-label-result>
            {#each results as result}
              {#if result.nameTaken}<p>“{result.edit.label}” is already in use. Choose its existing label from the search results, or choose another name.</p><button onclick={()=>{search(result.edit.label);field?.focus()}}>Find existing label</button>
              {:else}<p>{undone?'Undo: ':''}{result.edit.label} {result.edit.action==='add'?'added to':'removed from'} {result.changed} {result.changed===1?'photo':'photos'}.{result.error?' Some changes could not be confirmed.':''}</p>{/if}
            {/each}
            {#if issues.length}<p>{issues.length} {issues.length===1?'photo needs':'photos need'} review. Newer edits were not overwritten.</p><button aria-expanded={reviewed} onclick={()=>{reviewed=!reviewed}}>Review {issues.length} {issues.length===1?'photo':'photos'}</button>{/if}
          </div>
          {#if reviewed}<ul aria-label="Photos needing review">{#each issues as issue(issue.photoId)}<li>{photoName(issue.photoId)} — {issue.status==='not_found'?'No longer available':issue.status==='not_attempted'?'Not attempted':'Changed elsewhere or not confirmed'}</li>{/each}</ul>{/if}
          {#if issues.length||results.some(result=>result.error)}
            <details><summary>Technical details</summary>{#each results as result}
              {#if result.error}<p>{result.edit.label}: {result.error}</p>{/if}
              {#each result.issues as issue}<p>Photo {issue.photoId}, revision {issue.revision}: {issue.message||issue.status}</p>{/each}
            {/each}</details>
          {/if}
        {/if}
      </footer>
    {/if}
  </section>
{/if}

<style>
  .labels { display:grid;gap:.45rem;min-width:0 }
  header,.chips,.actions { display:flex;align-items:center;gap:.4rem;flex-wrap:wrap }
  header { justify-content:space-between }
  h3,p { margin:.25rem 0 }
  label { display:grid;gap:.25rem }
  input { width:100%;min-width:0;box-sizing:border-box }
  ul { list-style:none;padding:0;margin:.25rem 0 }
  .choices li { display:flex;flex-wrap:wrap;justify-content:space-between;align-items:center;gap:.35rem;padding:.4rem 0;border-bottom:1px solid var(--line);overflow-wrap:anywhere }
  .choices small,.muted { color:var(--muted) }
  .chips button { border-radius:1rem }
  footer { padding:.65rem 0;background:var(--surface);border-top:1px solid var(--line) }
  footer li { display:flex;align-items:center;gap:.5rem;flex-wrap:wrap }
</style>
