<script lang="ts">
  import type {Client} from './api';
  import type {AuditEventDTO} from './contracts';
  let {client,onfailure}:{client:Client;onfailure:(cause:unknown)=>void}=$props();
  let events=$state<AuditEventDTO[]>([]),busy=$state(false),loaded=$state(false),error=$state('');
  async function load():Promise<void>{
    if(!client.isOwner||busy)return;
    const active=client;busy=true;error='';
    try{
      const result=await active.library.audit();
      if(client!==active||!active.isOwner)return;
      events=result.events.slice(0,100);loaded=true;
    }catch(cause){
      if(client!==active)return;
      error=cause instanceof Error?cause.message:String(cause);onfailure(cause);
    }finally{if(client===active)busy=false}
  }
</script>
{#if client.isOwner}
<details aria-label="Recent activity">
  <summary>Recent activity</summary>
  <p>Load up to 100 recent persisted activity events. This view does not poll automatically. Comments and job authors remain in their dedicated views.</p>
  <button disabled={busy} onclick={()=>void load()}>{busy?'Loading recent activity…':loaded?'Refresh recent activity':'Load recent activity'}</button>
  {#if error}<p role="alert">Could not load recent activity: {error}. {loaded?'Previously loaded results are retained.':''}</p>{/if}
  {#if loaded}
    {#if events.length}
      <ol>{#each events as event(event.id)}
        <li>
          <p>Actor: {event.username||'Unattributed'} · principal {event.principalId||'unknown'}</p>
          <p>Action: {event.action} · date {event.createdAt} · revision {event.revision} · event {event.id}</p>
        </li>
      {/each}</ol>
    {:else}<p>No recent activity recorded.</p>{/if}
  {:else if !busy}<p>Activity has not been loaded.</p>{/if}
</details>
{/if}
