<script lang="ts">
  import type {ScanDTO} from './contracts';
  let {run}:{run:ScanDTO}=$props();
  const phases:Record<string,string>={queued:'Waiting to start',inventory:'Finding files',processing:'Reading and indexing photos',reconciling:'Checking missing files',completed:'Scan complete',completed_with_errors:'Scan finished with errors',failed:'Scan failed',cancelled:'Scan cancelled',interrupted:'Scan interrupted'};
</script>

<div data-scan-run={run.id} data-scan-phase={run.state} role="status">
  <strong>{phases[run.state]??run.state.replaceAll('_',' ')}</strong>
  <p>{run.discovered} files found · {run.cataloged} cataloged · {run.unchanged} unchanged · {run.pending} pending · {run.ready} ready · {run.review} need review · {run.failed} failed · {run.ignored} excluded</p>
  {#if !run.inventoryComplete}<p>Finding files; the final file count is not known yet. No completion estimate is shown.</p>{/if}
  {#if run.error}<p role="alert">{run.error}</p>{/if}
</div>
