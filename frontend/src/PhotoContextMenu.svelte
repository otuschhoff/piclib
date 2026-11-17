<script lang="ts">
  import {onMount} from 'svelte';
  import type {BrowseItem} from './contracts';
  import {privacyState} from './photoPrivacy';
  import Icon from './Icon.svelte';

  let {photos,x,y,disabled=false,onprivate,onclose}:{
    photos:BrowseItem[];x:number;y:number;disabled?:boolean;
    onprivate:(value:boolean)=>void;onclose:(restoreFocus:boolean)=>void;
  }=$props();
  let menu:HTMLDivElement;
  let left=$state(0),top=$state(0);
  const visibility=$derived(photos.every(photo=>privacyState(photo)==='private')?'private':photos.every(photo=>privacyState(photo)==='public')?'public':'mixed');
  function keyboard(event:KeyboardEvent):void{
    if(event.key==='Escape'){event.preventDefault();event.stopPropagation();onclose(true);return}
    if(event.key==='Tab'){onclose(true);return}
    if(!['ArrowDown','ArrowUp','Home','End'].includes(event.key))return;
    event.preventDefault();event.stopPropagation();
    const buttons=[...menu.querySelectorAll<HTMLButtonElement>('button:not(:disabled)')];
    const index=buttons.findIndex(button=>button===document.activeElement);
    const next=event.key==='Home'?0:event.key==='End'?buttons.length-1:(index+(event.key==='ArrowDown'?1:-1)+buttons.length)%buttons.length;
    buttons[next]?.focus();
  }
  onMount(()=>{
    const rect=menu.getBoundingClientRect();
    left=Math.max(8,Math.min(x,window.innerWidth-rect.width-8));
    top=Math.max(8,Math.min(y,window.innerHeight-rect.height-8));
    const first=menu.querySelector<HTMLButtonElement>('button:not(:disabled)');
    if(first)first.focus();else menu.focus();
  });
</script>

<svelte:window onpointerdown={event=>{if(event.target instanceof Node&&!menu.contains(event.target))onclose(false)}} onresize={()=>onclose(true)}/>
<div class="photo-context-menu" role="menu" aria-label="Photo actions" tabindex="-1" bind:this={menu} style:left={`${left}px`} style:top={`${top}px`} onkeydown={keyboard}>
  <button class="privacy-action-private" role="menuitem" data-photo-privacy="private" disabled={disabled||visibility==='private'} onclick={()=>onprivate(true)}><Icon name="lock"/>Make private{photos.length>1?` (${photos.length} selected)`:''}</button>
  <button class="privacy-action-public" role="menuitem" data-photo-privacy="public" disabled={disabled||visibility==='public'} onclick={()=>onprivate(false)}><Icon name="unlock"/>Make public{photos.length>1?` (${photos.length} selected)`:''}</button>
  <div role="none"><small>Private photos are visible only to the owner.{#if photos.some(photo=>photo.variants.some(member=>member.id!==photo.id))}<br/>Both JPEG and ORF variants change together.{/if}{#if disabled}<br/>Wait for the current change, or save/discard unsaved photo edits.{/if}</small></div>
</div>
