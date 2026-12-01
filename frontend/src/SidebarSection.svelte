<script lang="ts">
  import type {Snippet} from 'svelte';
  import Icon from './Icon.svelte';
  import ResizeDivider from './ResizeDivider.svelte';
  import type {IconName} from './icons';

  let {title,icon,open=$bindable(false),initialHeight=240,actions,children}:{
    title:string;icon:IconName;open?:boolean;initialHeight?:number;actions?:Snippet;children:Snippet;
  }=$props();
  const bodyId=$props.id();
  let height=$state<number>();
  let bodyHeight=$state(0);
</script>

<section class="sidebar-section" data-sidebar-section={title.toLowerCase()} aria-label={title}>
  <header>
    <button type="button" class="sidebar-nav-row section-toggle" aria-expanded={open} aria-controls={bodyId} onclick={()=>open=!open}>
      <Icon name="chevronRight"/><Icon name={icon}/><span>{title}</span>
    </button>
    {#if actions}{@render actions()}{/if}
  </header>
  <div id={bodyId} class="section-body" hidden={!open} bind:offsetHeight={bodyHeight}
    style:height={height===undefined?undefined:`${height}px`} style:max-height={`${height??initialHeight}px`}>
    {@render children()}
  </div>
  {#if open}
    <ResizeDivider orientation="horizontal" label={`Resize ${title} section`} controls={bodyId}
      size={bodyHeight} min={24} max={560} onresize={value=>height=value}/>
  {/if}
</section>

<style>
  section { margin-block:4px }
  section:has(.section-toggle[aria-expanded=false]) { border-bottom:1px solid var(--line);padding-block-end:4px }
  header { display:flex;align-items:center;gap:4px }
  .section-toggle { flex:1;font-weight:650 }
  .section-toggle[aria-expanded=true] :global([data-icon=chevronRight]) { transform:rotate(90deg) }
  .section-body { overflow:auto;padding:2px;box-sizing:border-box }
</style>
