<script lang="ts">
  import type {TagChoice} from './tagSelection';
  let {tags,query,loading,error,page,more,disabled=false,onsearch,onprevious,onnext,onchoose}:{
    tags:TagChoice[];query:string;loading:boolean;error:string;page:number;more:boolean;disabled?:boolean;
    onsearch:(query:string)=>void;onprevious:()=>void;onnext:()=>void;onchoose:(tag:TagChoice)=>void;
  }=$props();
</script>

<section class="tag-picker" aria-label="Searchable tag picker" aria-busy={loading}>
  <label>Find a tag<input type="search" {disabled} value={query} oninput={event=>onsearch(event.currentTarget.value)} placeholder="Flat labels; spelling and punctuation preserved" data-tag-search/></label>
  {#if error}<p role="alert">{error}</p>{/if}
  {#if loading}<p role="status">Reading a bounded tag page…</p>{/if}
  <ul>
    {#each tags as tag(tag.id)}<li><button type="button" {disabled} data-tag-choice={tag.id} onclick={()=>onchoose(tag)}>{tag.label}</button></li>{/each}
  </ul>
  {#if !loading&&!tags.length&&!error}<p>No matching tags on this page.</p>{/if}
  <div class="tag-pages">
    <button type="button" disabled={disabled||loading} onclick={()=>onsearch(query)}>Refresh current tag search</button>
    <button type="button" disabled={disabled||loading||page===0} onclick={onprevious}>Previous tags</button>
    <span>Tag page {page+1}</span>
    <button type="button" disabled={disabled||loading||!more} onclick={onnext}>Next tags</button>
  </div>
</section>

<style>
  .tag-picker ul { list-style:none;display:flex;flex-wrap:wrap;gap:.4rem;padding:0;max-height:16rem;overflow:auto }
  .tag-picker button { overflow-wrap:anywhere }
  .tag-pages { display:flex;align-items:center;gap:.5rem }
  input { max-width:100%;width:25rem }
</style>
