<script lang="ts">
  import type {TagChoice} from './tagSelection';
  let {tags,query,loading,error,page,more,disabled=false,counts=false,selectedId='',onsearch,onprevious,onnext,onchoose}:{
    tags:(TagChoice&{assigned?:string;deleted?:boolean})[];query:string;loading:boolean;error:string;page:number;more:boolean;disabled?:boolean;counts?:boolean;selectedId?:string;
    onsearch:(query:string)=>void;onprevious:()=>void;onnext:()=>void;onchoose:(tag:TagChoice)=>void;
  }=$props();
</script>

<section class="tag-picker" aria-label="Searchable label picker" aria-busy={loading}>
  <label>Find a label<input type="search" {disabled} value={query} oninput={event=>onsearch(event.currentTarget.value)} placeholder="Search by name" data-tag-search/></label>
  {#if error}<p role="alert">{error} <button type="button" onclick={()=>onsearch(query)}>Retry</button></p>{/if}
  {#if loading}<p role="status">Loading labels…</p>{/if}
  <ul>
    {#each tags as tag(tag.id)}<li><button type="button" disabled={disabled||loading} data-tag-choice={tag.id} aria-pressed={selectedId?tag.id===selectedId:undefined} onclick={()=>onchoose(tag)}>{tag.label}</button>{#if counts}<small>{tag.assigned} {tag.assigned==='1'?'photo':'photos'}{tag.deleted?' · Deleted':''}</small>{/if}</li>{/each}
  </ul>
  {#if !loading&&!tags.length&&!error}<p>No matching labels.</p>{/if}
  {#if page||more}<div class="tag-pages">
    {#if page}<button type="button" disabled={disabled||loading} onclick={onprevious}>Previous labels</button>{/if}
    {#if more}<button type="button" disabled={disabled||loading} onclick={onnext}>More labels</button>{/if}
  </div>{/if}
</section>

<style>
  .tag-picker ul { list-style:none;display:flex;flex-wrap:wrap;gap:.4rem;padding:0;max-height:16rem;overflow:auto }
  .tag-picker button { overflow-wrap:anywhere }
  .tag-picker li { display:flex;align-items:center;gap:.45rem;flex-wrap:wrap }
  .tag-picker small { color:var(--muted) }
  .tag-pages { display:flex;align-items:center;gap:.5rem }
  input { max-width:100%;width:25rem }
</style>
