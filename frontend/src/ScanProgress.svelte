<script lang="ts">
  import type {ScanDTO} from './contracts';
  let {run}:{run:ScanDTO}=$props();
  const phases:Record<string,string>={queued:'Waiting to start',inventory:'Finding files and reading photos',processing:'Finishing photo reads',reconciling:'Reconciling the validated inventory',completed:'Scan complete',completed_with_errors:'Scan finished with errors',failed:'Scan failed',cancelled:'Scan cancelled',interrupted:'Scan interrupted'};
</script>

<div data-scan-run={run.id} data-scan-phase={run.state} role="status">
  <strong>{phases[run.state]??run.state.replaceAll('_',' ')}</strong>
  <p>{run.discovered} files found · {run.cataloged} cataloged · {run.unchanged} unchanged · {run.pending} pending · {run.ready} ready · {run.review} need review · {run.failed} failed · {run.ignored} excluded</p>
  {#if run.state==='inventory'||run.state==='queued'}<p>Finding files; the final file count is not known yet. Hashing and metadata extraction run as files are found. No completion estimate is shown.</p>
  {:else if !run.inventoryComplete}<p>The inventory is not yet validated. Staged reads do not publish photos or mark files missing.</p>{/if}
  {#if run.ready>0}<p>Ready files have staged hashes and metadata; catalog publication waits for a complete validated inventory.</p>{/if}
  {#if run.error}<p role="alert">{run.error}</p>{/if}
</div>
