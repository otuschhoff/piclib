<script lang="ts">
  import type {Snippet} from 'svelte';
  import Icon from './Icon.svelte';
  import ResizeDivider from './ResizeDivider.svelte';
  let {title,open=$bindable(false),initialHeight=240,actions,children}:{
    title:string;open?:boolean;initialHeight?:number;actions?:Snippet;children:Snippet;
  }=$props();
  const bodyId=$props.id();
  let height=$state<number>();
  let bodyHeight=$state(0);
</script>

<section class="sidebar-section" data-sidebar-section={title.toLowerCase()} aria-label={title}>
  <header>
    <button type="button" class="sidebar-nav-row section-toggle" aria-expanded={open} aria-controls={bodyId} onclick={()=>open=!open}>
      <span>{title}</span><Icon name="chevronRight"/>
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
  section { border-bottom:1px solid var(--line);padding:var(--sidebar-item-spacing) 0;background:transparent;border-radius:0 }
  header { display:flex;align-items:center;gap:2px }
  [data-sidebar-section="labels"] { container-type:inline-size }
  [data-sidebar-section="labels"] header { display:grid;grid-template-columns:minmax(0,1fr) auto auto;gap:0 6px }
  [data-sidebar-section="labels"] header :global(.label-order) { grid-column:2 }
  [data-sidebar-section="labels"] header :global([data-create-sidebar-label]) { grid-column:3;grid-row:1 }
  @container (width < 168px) {
    [data-sidebar-section="labels"] header:has(:global([data-create-sidebar-label])) :global(.label-order) {
      grid-column:1 / 3;grid-row:2;justify-self:start;margin:0 0 2px 3px;
    }
  }
  .section-toggle { flex:1;font-weight:650 }
  .section-toggle span { white-space:nowrap }
  .section-toggle[aria-expanded=true] :global([data-icon=chevronRight]) { transform:rotate(90deg) }
  .section-body { overflow-y:auto;padding-block:2px;box-sizing:border-box }
  section :global(.resize-divider.horizontal) { height:7px }
</style>
