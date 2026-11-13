<script lang="ts">
  let {status,busy,hasSelection,onapprove,oncancel}:{
    status:string;busy:boolean;hasSelection:boolean;onapprove:()=>void;oncancel:()=>void;
  }=$props();
</script>
<p role="status">Request status: {status}</p>
{#if status==='approved'}
  <p>Approval granted; waiting for the browser's single matching answer. You can still cancel this pending approval before the browser completes enrollment.</p>
{:else if status==='ready'}
  <p>Approved and answered; waiting for the browser to complete enrollment. You can still cancel this pending approval until it is consumed.</p>
{/if}
<button disabled={busy||status!=='pending'||!hasSelection} onclick={onapprove}>Approve connection</button>
<button disabled={busy||!['pending','approved','ready'].includes(status)} onclick={oncancel}>{status==='pending'?'Reject connection':'Cancel pending approval'}</button>
