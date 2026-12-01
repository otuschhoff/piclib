<script lang="ts">
  import type {LabelSort} from './tags';
  let {sort,onchange,compact=false}:{sort:LabelSort;onchange:(sort:LabelSort)=>void;compact?:boolean}=$props();
</script>

{#if compact}
<div class="sort-buttons" role="group" aria-label="Label order">
  <button type="button" aria-label="Sort labels by name (A–Z)" aria-pressed={sort==='name'} onclick={()=>onchange('name')}>A–Z</button>
  <button type="button" aria-label="Sort labels by photo count" aria-pressed={sort==='count'} onclick={()=>onchange('count')}>Most photos</button>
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
  .sort-buttons { display:flex;flex-wrap:wrap;gap:4px;margin:4px 0 }
  .sort-buttons button { padding:2px 6px;min-height:24px;font-size:12px;line-height:1.2 }
</style>
