<script lang="ts">
  import type {Client} from './api';
  import type {JobDTO} from './contracts';
  import Icon from './Icon.svelte';
  let {client,job,busy=false,oncontrol}:{client:Client;job:JobDTO;busy?:boolean;oncontrol?:(retry:boolean)=>void}=$props();
  function control(retry:boolean):void{if(!busy&&client.canControlJob(job))oncontrol?.(retry)}
</script>
<p>Initiated by: {job.actorName||'Unattributed historical/system job'}</p>
{#if oncontrol && client.canControlJob(job)}
  {#if ['queued','running','interrupted'].includes(job.state)}
    <button disabled={busy} onclick={()=>control(false)}><Icon name="close"/>Cancel job</button>
  {:else if job.kind!=='scan-reference-v1'&&['cancelled','failed','completed_with_errors'].includes(job.state)}
    <button disabled={busy} onclick={()=>control(true)}><Icon name="refresh"/>Retry unfinished items</button>
  {/if}
{/if}
