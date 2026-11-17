<script lang="ts">
  import {iconPaths,type IconName} from './icons';
  let {name}: {name: IconName} = $props();
</script>

<svg class="icon" data-icon={name} width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false">
  <path d={iconPaths[name]}/>
</svg>

<style>
  .icon { display:inline-block;width:1.2em;height:1.2em;vertical-align:-.22em;margin-inline-end:.4em;flex-shrink:0;pointer-events:none }
  :global(.icon-button) .icon { margin:0 }
  :global(.search-field) .icon { position:absolute;left:11px;top:50%;transform:translateY(-50%);margin:0;color:var(--muted) }
</style>
