<script lang="ts" generics="T extends {id:string;label:string}">
  import {tick} from 'svelte';
  let {title,choices,selected,query,onsearch,onchoose,more=false,busy=false,onmore=()=>{},tags=false,sidebar=false}:{
    title:string;choices:T[];selected:T[];query:string;onsearch:(query:string)=>void;onchoose:(choice:T)=>void;
    more?:boolean;busy?:boolean;onmore?:()=>void;tags?:boolean;sidebar?:boolean;
  }=$props();
  let limit=$state(8);
  const rows=$derived.by(()=>{
    const rows=new Map(choices.map(choice=>[choice.id,choice]));
    for(const choice of selected)if(!rows.has(choice.id)&&choice.label.toLocaleLowerCase().includes(query.toLocaleLowerCase()))rows.set(choice.id,choice);
    return [...rows.values()];
  });
  $effect(()=>{query;limit=8});
  function showMore():void{if(limit<rows.length)limit+=20;else onmore()}
  async function choose(choice:T,input:HTMLInputElement):Promise<void>{onchoose(choice);await tick();input.checked=selected.some(item=>item.id===choice.id)}
</script>
<div class="filter-choice-picker" class:sidebar aria-busy={busy}>
  <label class="choice-search"><span class="sr-only">Find {title.toLowerCase()}</span><input data-choice-search data-tag-search={tags?'':undefined} type="search" value={query} oninput={event=>onsearch(event.currentTarget.value)} placeholder={'Find '+title.toLowerCase()} maxlength="256"/></label>
  <div class="filter-choices">
    {#each rows.slice(0,limit) as choice(choice.id)}
      <label><input type="checkbox" data-filter-choice={choice.id} data-tag-choice={tags?choice.id:undefined} checked={selected.some(item=>item.id===choice.id)} onchange={event=>void choose(choice,event.currentTarget)}/><span>{choice.label}</span></label>
    {/each}
  </div>
  {#if busy}<p role="status">Searching {title.toLowerCase()}…</p>
  {:else if !rows.length}<p>{query?'No matching '+title.toLowerCase()+'.':'No '+title.toLowerCase()+' yet.'}</p>{/if}
  {#if limit<rows.length||more}<button class="quiet" disabled={busy} onclick={showMore}>Show more {title.toLowerCase()}</button>{/if}
</div>
<style>
  .choice-search input{width:100%;min-width:0;box-sizing:border-box}.filter-choices{display:grid;gap:.45rem;margin:.5rem 0}.filter-choices label{display:flex;align-items:center;gap:.55rem;min-height:36px;margin:0;padding:.3rem 0;cursor:pointer}.filter-choices input{flex:none}.filter-choices span{overflow-wrap:anywhere}p{font-size:.85rem}@media(max-width:600px){.filter-choices label{min-height:44px}}
  .sidebar .choice-search input,.sidebar .filter-choices label { min-height:var(--sidebar-item-size);padding-block:2px }
  .sidebar .filter-choices { gap:var(--sidebar-item-spacing);margin:var(--sidebar-item-spacing) 0 }
  .sidebar .filter-choices label { padding-inline:4px }
</style>
