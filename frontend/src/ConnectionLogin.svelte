<script lang="ts">
  import {onMount} from 'svelte';
  import {Enrollment} from './enrollment';
  import {exactTime} from './access';
  let {onauthenticated}:{onauthenticated:()=>Promise<void>}=$props();
  let revision=$state(0),label=$state('');
  const enrollment=new Enrollment(()=>revision++,()=>onauthenticated());
  const view=$derived.by(()=>{void revision;return {connection:enrollment.connection,error:enrollment.error,busy:enrollment.busy,answered:enrollment.answered,retryable:enrollment.retryable}});
  onMount(()=>()=>enrollment.stop());
</script>
<section aria-label="Connect with desktop">
  <h3>Connect with the trusted desktop</h3>
  <p>Request access only while speaking to the library owner. Ask them for the number shown on their trusted native desktop; select it once here. A number alone never grants access. Never approve unsolicited prompts.</p>
  <form onsubmit={event=>{event.preventDefault();void enrollment.start(label)}}>
    <label>Browser/device label (unverified)<input bind:value={label} maxlength="128" required autocomplete="off"/></label>
    <button disabled={view.busy}>Start new connection request</button>
  </form>
  {#if view.error}<p role="alert">{view.error}</p>{/if}
  {#if view.retryable}<button disabled={view.busy} onclick={()=>void enrollment.retry()}>Reconnect to connection updates</button>{/if}
  {#if view.connection}
    <p role="status">Connection {view.connection.status} · expires {exactTime(view.connection.expiresAt)}</p>
    {#if ['pending','approved'].includes(view.connection.status)}
      <p>{view.answered?'Answer submitted. Waiting for explicit desktop approval.':'Select the matching number from the trusted desktop. Only one answer is allowed.'}</p>
      {#each view.connection.choices as number}<button disabled={view.busy||view.answered} onclick={()=>void enrollment.answer(number)}>{number}</button>{/each}
    {/if}
    <button onclick={()=>enrollment.stop()}>Stop waiting</button>
  {/if}
</section>
