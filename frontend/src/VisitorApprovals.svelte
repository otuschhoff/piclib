<script lang="ts">
  import {onMount,untrack} from 'svelte';
  import type {Client} from './api';
  import type {VisitorRequestDTO} from './contracts';
  let {client}:{client:Client}=$props();
  let requests=$state<VisitorRequestDTO[]>([]),roles=$state<Record<string,string>>({});
  let error=$state(''),busy=$state(false),dialog=$state<HTMLDialogElement>();
  let stopped=false,generation=0,reading=false,dirty=false;
  async function refresh():Promise<void>{
    if(stopped||!client.isOwner)return;
    dirty=true;
    if(reading||busy)return;
    reading=true;dirty=false;
    const epoch=++generation;
    try{
      const result=await client.library.visitorRequests();
      if(stopped||epoch!==generation||!client.isOwner)return;
      requests=result.requests;error='';
      const next:Record<string,string>={};
      for(const item of requests)next[item.id]=roles[item.id]??'viewer';
      roles=next;
    }catch(cause){if(!stopped&&epoch===generation){error=cause instanceof Error?cause.message:String(cause)}}
    finally{reading=false;if(dirty&&!stopped&&!busy)void refresh()}
  }
  async function decide(item:VisitorRequestDTO,approve:boolean):Promise<void>{
    if(busy||!client.isOwner)return;
    busy=true;error='';generation++;dirty=true;
    try{
      const result=await client.library.visitorDecision({id:item.id,approve,role:roles[item.id]??'viewer'});
      if(stopped)return;
      requests=approve?requests.map(value=>value.id===item.id?result:value):requests.filter(value=>value.id!==item.id);
    }catch(cause){if(!stopped)error=cause instanceof Error?cause.message:String(cause)}
    finally{if(!stopped){busy=false;void refresh()}}
  }
  $effect(()=>{
    if(dialog){
      const visible=client.isOwner&&(requests.length>0||!!error);
      untrack(()=>{if(!dialog)return;if(visible&&!dialog.open)dialog.showModal();else if(!visible&&dialog.open)dialog.close()});
    }
  });
  onMount(()=>{const unsubscribe=client.subscribeInvalidation(()=>void refresh());void refresh();return()=>{stopped=true;generation++;unsubscribe()}});
</script>
{#if client.isOwner}
<dialog class="visitor-approvals" data-visitor-approvals aria-label="Browser access requests" bind:this={dialog} oncancel={event=>{event.preventDefault()}}>
  {#if error}<p role="alert">{error}</p><button disabled={busy} onclick={()=>void refresh()}>Retry requests</button>{/if}
  {#each requests as item(item.id)}
    <section data-visitor-request={item.id}>
      <h2>{item.name} {item.status==='approved'?'is ready to connect':'is requesting access'}</h2>
      {#if item.status==='approved'}
        <p>Give this PIN to {item.name} verbally or through another trusted channel.</p>
        <output class="visitor-pin" aria-label="Connection PIN">{item.pin}</output>
        <p>{item.role==='editor'?'Editor':'Viewer'} access · waiting for the PIN to be entered.</p>
      {:else}
        <p>Do you know this person and want to let them into your library?</p>
        <label>Access<select data-visitor-role bind:value={roles[item.id]} disabled={busy}><option value="viewer">Viewer — view pictures</option><option value="editor">Editor — organize and change pictures</option></select></label>
      {/if}
      <details><summary>Request details</summary><p>The name was supplied by the visitor and is not a verified identity. Requested from {item.origin}. Reject requests you do not recognize.</p></details>
      <div class="approval-actions">{#if item.status==='pending'}<button class="primary" data-approve-visitor disabled={busy} onclick={()=>void decide(item,true)}>Approve</button>{/if}<button data-reject-visitor disabled={busy} onclick={()=>void decide(item,false)}>{item.status==='approved'?'Cancel access request':'Decline'}</button></div>
    </section>
  {/each}
</dialog>
{/if}
<style>
  .visitor-approvals { width:min(28rem,calc(100vw - 2rem));max-height:calc(100dvh - 2rem);overflow:auto;padding:1.25rem;border:1px solid var(--line);border-radius:var(--radius);background:var(--surface);color:var(--text) }
  section { padding:0;background:transparent }
  section+section { margin-top:1.5rem;padding-top:1.5rem;border-top:1px solid var(--line) }
  h2 { margin-top:0;font-size:1.25rem;overflow-wrap:anywhere }
  p { line-height:1.5;overflow-wrap:anywhere }
  label { display:flex;flex-direction:column;gap:.5rem }
  select { width:100%;min-width:0 }
  .visitor-pin { display:block;font-family:monospace;font-size:2.5rem;font-weight:bold;letter-spacing:.4rem;text-align:center;padding:1rem;background:var(--background);border-radius:var(--radius) }
  details { margin:1rem 0;color:var(--muted);font-size:.85rem }
  .approval-actions { display:flex;gap:.5rem;flex-wrap:wrap }
  dialog::backdrop { background:#0006 }
</style>
