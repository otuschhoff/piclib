<script lang="ts">
  import type {LabelSort} from './tags';
  let {sort,onchange,compact=false}:{sort:LabelSort;onchange:(sort:LabelSort)=>void;compact?:boolean}=$props();
</script>

{#if compact}
<div class="sort-buttons" role="group" aria-label="Label order">
  <button type="button" aria-label="Sort labels by name (A–Z)" aria-pressed={sort==='name'} onclick={()=>onchange('name')}>A–Z</button>
  <button type="button" aria-label="Sort labels by photo count" aria-pressed={sort==='count'} onclick={()=>onchange('count')}>Count</button>
</div>
{:else}
<label class="label-sort">
  Sort labels
  <select value={sort} onchange={event=>onchange(event.currentTarget.value==='count'?'count':'name')}>
    <option value="name">Name (A–Z)</option>
    <option value="count">Most photos</option>
  </select>
</label>
{/if}

<style>
  label { display:flex;align-items:center;justify-content:space-between;gap:6px;margin:6px 10px }
  select { min-width:0 }
  .sort-buttons { display:flex;flex:none;flex-wrap:nowrap;width:max-content;border:1px solid var(--line);border-radius:var(--radius) }
  .sort-buttons button { flex:none;margin:0;padding:2px 5px;min-height:calc(var(--sidebar-item-size, 26px) - 2px);border:0;border-radius:0;font-size:11px;line-height:1.2;white-space:nowrap }
  .sort-buttons button:first-child { border-start-start-radius:inherit;border-end-start-radius:inherit }
  .sort-buttons button:last-child { border-start-end-radius:inherit;border-end-end-radius:inherit;border-inline-start:1px solid var(--line) }
  .sort-buttons button:focus-visible { outline-offset:-3px }
</style>
