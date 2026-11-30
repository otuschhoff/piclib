<script lang="ts">
  import {onMount,tick} from 'svelte';
  import type {Client} from './api';
  import type {BrowseItem,TagMembershipDTO} from './contracts';
  import {labelMembership,type LabelEdit} from './labelEdits';
  import type {LabelSort} from './tags';
  import LabelSortControl from './LabelSort.svelte';
  import type {TagTarget} from './tagSelection';
  import {privacyState} from './photoPrivacy';
  import Icon from './Icon.svelte';

  let {client,photos,x,y,revision,sort='name',onsort=()=>{},disabled=false,labelsBlocked=false,onlabel,onprivate,onclose}:{
    client:Client;photos:BrowseItem[];x:number;y:number;revision:number;disabled?:boolean;labelsBlocked?:boolean;
    onlabel:(edit:LabelEdit,targets:TagTarget[])=>Promise<string>;
    sort?:LabelSort;onsort?:(sort:LabelSort)=>void;
    onprivate:(value:boolean)=>void;onclose:(restoreFocus:boolean)=>void;
  }=$props();
  let menu:HTMLDivElement;
  let left=$state(0),top=$state(0);
  let panel=$state<'actions'|'visibility'|'labels'>('actions');
  let query=$state(''),cursor=$state(''),previous=$state<string[]>([]),next=$state('');
  let labels=$state<(TagMembershipDTO&{photoCount:string})[]>([]),targets=$state<TagTarget[]>([]);
  let loading=$state(false),saving=$state(false),readError=$state(''),writeError=$state(''),reload=$state(0);
  const visibility=$derived(photos.every(photo=>privacyState(photo)==='private')?'private':photos.every(photo=>privacyState(photo)==='public')?'public':'mixed');

  $effect(()=>{
    void revision;void reload;
    if(panel!=='labels')return;
    const name=query.trim().normalize('NFC'),pageCursor=cursor,ids=photos.map(photo=>photo.id),order=sort;
    let active=true;
    loading=true;readError='';
    const timer=setTimeout(async()=>{
      try{
        if(/\p{Cc}/u.test(name)||new TextEncoder().encode(name).length>256)throw Error('Use a shorter label name without control characters.');
        const page=await client.library.tags(name,pageCursor,'24',false,order);
        if(!active)return;
        const snapshot=await labelMembership(client.library,ids,page.tags);
        if(active){
          labels=page.tags.map(tag=>({...snapshot.counts.get(tag.id)!,photoCount:tag.assigned}));
          targets=snapshot.photos;next=page.nextCursor;
        }
      }catch(cause){
        if(active){labels=[];next='';readError=cause instanceof Error?cause.message:String(cause)}
      }finally{if(active)loading=false}
    },name?180:0);
    return ()=>{active=false;clearTimeout(timer)};
  });

  async function toggle(tag:TagMembershipDTO,action:LabelEdit['action']){
    if(loading||saving||labelsBlocked||!client.canEdit)return;
    saving=true;writeError='';
    try{
      writeError=await onlabel({action,label:tag.label,tag:{id:tag.tagId,label:tag.label,revision:tag.revision},
        count:Number(action==='add'?BigInt(tag.total)-BigInt(tag.assigned):BigInt(tag.assigned))},$state.snapshot(targets));
    }finally{loading=true;cursor='';previous=[];reload++;saving=false}
  }
  async function show(nextPanel:typeof panel){
    const back=panel;
    panel=nextPanel;
    await tick();
    place();
    await tick();
    if(nextPanel==='labels')menu.querySelector('input')?.focus({preventScroll:true});
    else if(nextPanel==='visibility')focusFirst();
    else menu.querySelector<HTMLButtonElement>(`[data-photo-menu-${back}]`)?.focus({preventScroll:true});
  }
  function place(){
    const rect=menu.getBoundingClientRect();
    left=Math.max(8,Math.min(x,window.innerWidth-rect.width-8));
    top=Math.max(8,Math.min(y,window.innerHeight-rect.height-8));
  }
  function focusFirst(){
    (menu.querySelector<HTMLButtonElement>('button:not(:disabled)')??menu).focus({preventScroll:true});
  }
  function keyboard(event:KeyboardEvent):void{
    if(event.key==='Escape'||event.key==='ArrowLeft'&&panel==='visibility'){
      event.preventDefault();event.stopPropagation();
      if(panel==='actions')onclose(true);else void show('actions');
      return;
    }
    if(panel==='labels')return;
    if(event.key==='Tab'){onclose(true);return}
    if(event.key==='ArrowRight'&&panel==='actions'&&event.target instanceof HTMLButtonElement){
      event.preventDefault();event.stopPropagation();event.target.click();return;
    }
    if(!['ArrowDown','ArrowUp','Home','End'].includes(event.key))return;
    event.preventDefault();event.stopPropagation();
    const buttons=[...menu.querySelectorAll<HTMLButtonElement>('button:not(:disabled)')];
    const index=buttons.findIndex(button=>button===document.activeElement);
    const next=event.key==='Home'?0:event.key==='End'?buttons.length-1:(index+(event.key==='ArrowDown'?1:-1)+buttons.length)%buttons.length;
    buttons[next]?.focus();
  }
  onMount(()=>{
    place();focusFirst();
    const observer=new ResizeObserver(place);
    observer.observe(menu);
    return ()=>observer.disconnect();
  });
</script>

<svelte:window onpointerdown={event=>{if(event.target instanceof Node&&!menu.contains(event.target))onclose(false)}} onresize={()=>onclose(true)} onfocusin={event=>{if(panel==='labels'&&event.target instanceof Node&&!menu.contains(event.target))onclose(false)}}/>
<div class="photo-context-menu" role={panel==='labels'?'dialog':'menu'} aria-label={panel==='actions'?'Photo actions':panel==='labels'?'Labels':'Visibility'} tabindex="-1" bind:this={menu} style:left={`${left}px`} style:top={`${top}px`} onkeydown={keyboard}>
  {#if panel==='actions'}
    {#if client.canEdit}<button role="menuitem" aria-haspopup="dialog" data-photo-menu-labels onclick={()=>show('labels')}>Labels <span aria-hidden="true">›</span></button>{/if}
    {#if client.isOwner}<button role="menuitem" aria-haspopup="menu" data-photo-menu-visibility onclick={()=>show('visibility')}>Visibility <span aria-hidden="true">›</span></button>{/if}
  {:else if panel==='visibility'&&client.isOwner}
    <button role="menuitem" onclick={()=>show('actions')}>Back to photo actions</button>
    <button class="privacy-action-private" role="menuitem" data-photo-privacy="private" disabled={disabled||visibility==='private'} onclick={()=>onprivate(true)}><Icon name="lock"/>Make private{photos.length>1?` (${photos.length} selected)`:''}</button>
    <button class="privacy-action-public" role="menuitem" data-photo-privacy="public" disabled={disabled||visibility==='public'} onclick={()=>onprivate(false)}><Icon name="unlock"/>Make public{photos.length>1?` (${photos.length} selected)`:''}</button>
    <div role="none"><small>Private photos are visible only to the owner.{#if photos.some(photo=>photo.variants.some(member=>member.id!==photo.id))}<br/>Both JPEG and ORF variants change together.{/if}{#if disabled}<br/>Wait for the current change, or save/discard unsaved photo edits.{/if}</small></div>
  {:else if panel==='labels'&&client.canEdit}
    <button onclick={()=>show('actions')}>Back to photo actions</button>
    <label>Find a label<input data-context-label-search type="search" value={query} oninput={event=>{
      loading=true;query=event.currentTarget.value;cursor='';previous=[];writeError='';
    }}/></label>
    <LabelSortControl {sort} onchange={order=>{loading=true;cursor='';previous=[];onsort(order)}}/>
    {#if photos.length>1}<small>{photos.length} selected photos. Changes apply immediately.</small>{/if}
    {#if labelsBlocked}<small>Wait for the current change, or save/discard unsaved photo edits.</small>{/if}
    {#if saving||loading}<small role="status">{saving?'Updating label…':'Loading labels…'}</small>{/if}
    {#if writeError}<small role="alert">{writeError}</small>{/if}
    {#if readError}<small role="alert">{readError}</small><button onclick={()=>{loading=true;cursor='';previous=[];reload++}}>Retry</button>{/if}
    {#if !loading&&!readError&&!labels.length}<small>No matching labels.</small>{/if}
    <ul class="context-labels" aria-label="Available labels" aria-busy={loading||saving}>
      {#each labels as tag(tag.tagId)}
        {@const state=tag.assigned==='0'?false:tag.assigned===tag.total?true:'mixed'}
        <li>
          <button role="checkbox" aria-checked={state} aria-disabled={labelsBlocked||loading||saving} data-context-label={tag.tagId}
            onclick={()=>toggle(tag,state===true?'remove':'add')}>
            <span aria-hidden="true">{state===true?'✓':state==='mixed'?'−':'□'}</span>
            {tag.label}{#if state==='mixed'} ({tag.assigned}/{tag.total}){/if}
            {#if sort==='count'}<small>{tag.photoCount} {tag.photoCount==='1'?'photo':'photos'}</small>{/if}
          </button>
          {#if state==='mixed'}<button aria-label={`Remove ${tag.label} from selection`} disabled={labelsBlocked||loading||saving} onclick={()=>toggle(tag,'remove')}>Remove from selection</button>{/if}
        </li>
      {/each}
    </ul>
    {#if previous.length}<button disabled={loading||saving} onclick={()=>{loading=true;cursor=previous.at(-1)!;previous=previous.slice(0,-1)}}>Previous labels</button>{/if}
    {#if next}<button disabled={loading||saving} onclick={()=>{loading=true;previous=[...previous,cursor];cursor=next}}>More labels</button>{/if}
  {/if}
</div>

<style>
  label { display:block;padding:4px 10px }
  input { display:block;width:100%;margin-top:4px }
  .context-labels { list-style:none;margin:0;padding:0;max-height:14rem;overflow:auto;overflow-wrap:anywhere }
  .context-labels button[aria-disabled=true] { opacity:.6;cursor:not-allowed }
</style>
