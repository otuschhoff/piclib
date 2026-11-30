<script lang="ts">
  import type {LabelSort} from './tags';
  let {sort,onchange}:{sort:LabelSort;onchange:(sort:LabelSort)=>void}=$props();
</script>

<label class="label-sort">
  Sort labels
  <select value={sort} onchange={event=>onchange(event.currentTarget.value==='count'?'count':'name')}>
    <option value="name">Name (A–Z)</option>
    <option value="count">Most photos</option>
  </select>
</label>

<style>
  label { display:flex;align-items:center;justify-content:space-between;gap:6px;margin:6px 10px }
  select { min-width:0 }
</style>
