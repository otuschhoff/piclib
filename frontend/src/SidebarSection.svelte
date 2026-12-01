<script lang="ts">
  import type {Snippet} from 'svelte';
  import Icon from './Icon.svelte';
  import type {IconName} from './icons';

  let {title,icon,open=$bindable(false),initialHeight=240,actions,children}:{
    title:string;icon:IconName;open?:boolean;initialHeight?:number;actions?:Snippet;children:Snippet;
  }=$props();
  const bodyId=$props.id();
  let height=$state<number>();
  const size=$derived(height??initialHeight);
</script>

<section class="sidebar-section" data-sidebar-section={title.toLowerCase()} aria-label={title}>
  <header>
    <button type="button" class="sidebar-nav-row section-toggle" aria-expanded={open} aria-controls={bodyId} onclick={()=>open=!open}>
      <Icon name="chevronRight"/><Icon name={icon}/><span>{title}</span>
    </button>
    {#if actions}{@render actions()}{/if}
  </header>
  <div id={bodyId} class="section-body" hidden={!open} style:height={height===undefined?undefined:`${height}px`} style:max-height={`${size}px`}>
    {@render children()}
  </div>
  {#if open}
    <input class="section-size" type="range" min="100" max="560" step="10" value={size}
      aria-label={`Resize ${title} section`} aria-valuetext={`${height===undefined?'Up to ':''}${size} pixels tall`}
      title={`Resize ${title} section`} oninput={event=>height=event.currentTarget.valueAsNumber}/>
  {/if}
</section>

<style>
  section { border-bottom:1px solid var(--line);margin-block:4px;padding-block-end:4px }
  header { display:flex;align-items:center;gap:4px }
  .section-toggle { flex:1;font-weight:650 }
  .section-toggle[aria-expanded=true] :global([data-icon=chevronRight]) { transform:rotate(90deg) }
  .section-body { overflow:auto;padding:2px;box-sizing:border-box }
  .section-size { display:block;width:60px;height:20px;margin:2px auto;cursor:ew-resize }
</style>
