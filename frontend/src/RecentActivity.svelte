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
<details class="settings-disclosure" aria-label="Recent activity">
  <summary>Recent activity</summary>
  <div class="settings-card-header" style="margin:.6rem 0 .5rem">
    <p class="settings-hint" style="margin:0">Load up to 100 recent persisted activity events. This view does not poll automatically. Comments and job authors remain in their dedicated views.</p>
    <button class="quiet" disabled={busy} onclick={()=>void load()}>{busy?'Loading recent activity…':loaded?'Refresh recent activity':'Load recent activity'}</button>
  </div>
  {#if error}<p role="alert">Could not load recent activity: {error}. {loaded?'Previously loaded results are retained.':''}</p>{/if}
  {#if loaded}
    {#if events.length}
      <ol class="settings-list">{#each events as event(event.id)}
        <li class="settings-row" title={`Principal ${event.principalId||'unknown'} · revision ${event.revision} · event ${event.id}`}>
          <div class="settings-row-main">
            <strong>{event.username||'Unattributed'}</strong>
            {' '}<span class="settings-badge">{event.action}</span>
            <p class="settings-row-meta">{event.createdAt}</p>
          </div>
        </li>
      {/each}</ol>
    {:else}<p class="settings-hint">No recent activity recorded.</p>{/if}
  {:else if !busy}<p class="settings-hint">Activity has not been loaded.</p>{/if}
</details>
{/if}
