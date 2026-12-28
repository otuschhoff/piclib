<script lang="ts">
  import {untrack} from 'svelte';
  import type {ScanDTO} from './contracts';
  import {isScanning,sampleScanSpeed,type ScanSpeedSample} from './scanSpeed';
  let {run}:{run:ScanDTO}=$props();
  let speed=$state<ScanSpeedSample|null>(null);
  const phases:Record<string,string>={
    queued:'Waiting to start',
    inventory:'Scanning folders & reading photos',
    processing:'Finishing photo reads',
    reconciling:'Saving photos to library',
    completed:'Scan complete',
    completed_with_errors:'Scan finished with errors',
    failed:'Scan failed',
    cancelled:'Scan cancelled',
    interrupted:'Scan interrupted',
  };
  const scanning=$derived(isScanning(run.state));
  $effect(()=>{
    const snapshot={id:run.id,revision:run.revision,state:run.state,discovered:run.discovered,pending:run.pending};
    untrack(()=>{speed=sampleScanSpeed(snapshot,performance.now(),speed)});
  });
</script>

<div class="scan-progress" data-scan-run={run.id} data-scan-phase={run.state} role="status">
  <div class="scan-progress-head">
    {#if scanning}<span class="settings-spinner" aria-hidden="true"></span>{/if}
    <strong>{phases[run.state]??run.state.replaceAll('_',' ')}</strong>
    {#if scanning}
      <span class="settings-hint scan-speed" data-scan-speed>
        {#if speed?.id===run.id&&speed.filesPerSecond!==null}
          {speed.filesPerSecond.toFixed(1)} files/s
        {:else}
          Measuring speed…
        {/if}
      </span>
    {/if}
  </div>

  <div class="scan-stats">
    <span class="settings-badge" title="Total files seen so far in this folder">{run.discovered.toLocaleString()} scanned</span>
    {#if run.cataloged>0}<span class="settings-badge ok" title="New or updated photos added to your library">{run.cataloged.toLocaleString()} added</span>{/if}
    {#if run.unchanged>0}<span class="settings-badge" title="Photos already in your library with no changes">{run.unchanged.toLocaleString()} unchanged</span>{/if}
    {#if run.ready>0}<span class="settings-badge" title="Photos hashed and read; waiting for folder scan to finish before appearing in the library">{run.ready.toLocaleString()} staged to add</span>{/if}
    {#if run.pending>0}<span class="settings-badge" title="Photos discovered and waiting to be read">{run.pending.toLocaleString()} reading</span>{/if}
    {#if run.ignored>0}<span class="settings-badge" title="Non-photo or unsupported files (videos, documents, system files) — not duplicates">{run.ignored.toLocaleString()} non-photo skipped</span>{/if}
    {#if run.review>0}<span class="settings-badge warn" title="Files needing manual review">{run.review.toLocaleString()} need review</span>{/if}
    {#if run.failed>0}<span class="settings-badge warn" title="Files that could not be read">{run.failed.toLocaleString()} failed</span>{/if}
  </div>

  {#if run.state==='inventory'||run.state==='queued'}
    <p class="settings-hint scan-note">Walking folders and reading photos as they're found — total count isn't known until discovery finishes.{#if run.ready>0} Staged photos will appear in your library once the scan finishes.{/if}</p>
  {:else if !run.inventoryComplete&&scanning}
    <p class="settings-hint scan-note">Finishing photo reads — photos will publish to your library once the folder inventory is validated.</p>
  {/if}
  {#if run.ignored>0}
    <p class="settings-hint scan-note">Non-photo files (videos, documents, system files, etc.) are skipped automatically — duplicates are not counted here.</p>
  {/if}
  {#if run.error}<p role="alert" style="margin:.35rem 0 0">{run.error}</p>{/if}
</div>

<style>
  .scan-progress{display:grid;gap:.4rem}
  .scan-progress-head{display:flex;align-items:center;gap:.45rem;flex-wrap:wrap}
  .scan-speed{margin:0;margin-left:auto;font-variant-numeric:tabular-nums}
  .scan-stats{display:flex;flex-wrap:wrap;gap:.35rem}
  .scan-note{margin:0;font-size:.82rem}
</style>
