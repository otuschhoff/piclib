<script lang="ts">
  import type {Snippet} from 'svelte';
  import Icon from './Icon.svelte';
  import ResizeDivider from './ResizeDivider.svelte';
  import type {IconName} from './icons';

  let {title,icon,open=$bindable(false),initialHeight=240,actions,children}:{
    title:string;icon?:IconName;open?:boolean;initialHeight?:number;actions?:Snippet;children:Snippet;
  }=$props();
  const bodyId=$props.id();
  let height=$state<number>();
  let bodyHeight=$state(0);
</script>

<section class="sidebar-section" data-sidebar-section={title.toLowerCase()} aria-label={title}>
  <header>
    <button type="button" class="sidebar-nav-row section-toggle" aria-expanded={open} aria-controls={bodyId} onclick={()=>open=!open}>
      <Icon name="chevronRight"/>{#if icon}<Icon name={icon}/>{/if}<span>{title}</span>
    </button>
    {#if actions}{@render actions()}{/if}
  </header>
  <div id={bodyId} class="section-body" hidden={!open} bind:offsetHeight={bodyHeight}
    style:max-height={`${height??initialHeight}px`}>
    {@render children()}
  </div>
  {#if open}
    <ResizeDivider orientation="horizontal" label={`Resize ${title} section`} controls={bodyId}
      size={height??bodyHeight} min={24} max={560} onresize={value=>height=value}/>
  {/if}
</section>

<style>
  section { border-bottom:1px solid var(--line);padding-block:var(--sidebar-item-spacing) }
  header { display:flex;align-items:center;gap:2px }
  [data-sidebar-section="labels"] header { flex-wrap:wrap;column-gap:6px;row-gap:4px }
  [data-sidebar-section="labels"] .section-toggle { flex:1 0 auto;width:auto }
  .section-toggle { flex:1;font-weight:650 }
  .section-toggle span { white-space:nowrap }
  .section-toggle[aria-expanded=true] :global([data-icon=chevronRight]) { transform:rotate(90deg) }
  .section-body { overflow-y:auto;padding:2px;box-sizing:border-box }
  section :global(.resize-divider.horizontal) { height:7px }
</style>
