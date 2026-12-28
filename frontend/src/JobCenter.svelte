<script lang="ts">
  import { onMount } from 'svelte';
  import { APIError, type Client } from './api';
  import { createRefresh } from './refresh';
  import type { RootDTO, JobDTO, JobDetail, ScanDTO, DrivePlanDTO } from './contracts';
  import { formatBytes } from './format';
  import JobActions from './JobActions.svelte';
  import ScanProgress from './ScanProgress.svelte';
  import {jobActivity,type JobActivity} from './jobActivity';
  let { client, revision, desktop, onfailure, onactivity, ondriveprogress, onopendrive }: { client: Client; revision: number; desktop: boolean; onfailure: (cause: unknown) => void; onactivity?:(activity:JobActivity)=>void; ondriveprogress?:(summary:string)=>void; onopendrive?:()=>void } = $props();
  let roots = $state<RootDTO[]>([]);
  let jobs = $state<JobDTO[]>([]);
  let scans = $state<ScanDTO[]>([]);
  let drivePlans = $state<DrivePlanDTO[]>([]);
  let detail = $state<JobDetail | null>(null);
  let selected = $state('');
  let rootID = $state('');
  let rootPath = $state('');
  let paths = $state('');
  let before = $state('');
  let nextBefore = $state('');
  let after = $state(0);
  let busy = $state(false);
  let error = $state('');
  let loadError = $state('');
  let loaded = $state(false);
  let mounted = false;
  let loading = false;
  let pending: { key: string; intent: string } | null = null;
  const rootNames = $derived(new Map(roots.map((r) => [r.id, r.name])));
  const hasActiveJobs = $derived(
    jobs.some((j) => ['running', 'queued', 'cancel_requested'].includes(j.state)) ||
      drivePlans.some((p) => ['queued', 'transferring', 'running', 'pausing'].includes(p.state) || ((p.state === 'offline' || p.state === 'quota') && !!p.retryAt))
  );
  function friendlyJobKind(kind: string): string {
    switch (kind) {
      case 'drive-sync-v1': return 'Google Drive sync';
      case 'verified-publication-v1': return 'Photo copy / import';
      case 'scan-reference-v1': return 'Folder scan';
      case 'verify-files-v1': return 'File verification';
      case 'similarity-analysis-v1': return 'Similarity analysis';
      case 'archive-classification-v1': return 'Takeout ZIP scan';
      default: return kind.replace(/-v\d+$/, '').replaceAll('-', ' ');
    }
  }
  function friendlyJobState(state: string): { label: string; tone: 'ok' | 'warn' | 'neutral' } {
    if (state === 'completed') return { label: 'Completed', tone: 'ok' };
    if (state === 'running') return { label: 'Running', tone: 'ok' };
    if (state === 'queued') return { label: 'Queued', tone: 'warn' };
    if (state === 'cancel_requested') return { label: 'Stopping…', tone: 'warn' };
    if (state === 'failed' || state === 'completed_with_errors' || state === 'interrupted') return { label: 'Needs attention', tone: 'warn' };
    if (state === 'cancelled') return { label: 'Cancelled', tone: 'neutral' };
    return { label: state.replaceAll('_', ' '), tone: 'neutral' };
  }
  function drivePlanForJob(jobId: string): DrivePlanDTO | undefined {
    return drivePlans.find((p) => p.jobId === jobId);
  }
  function computeDrivePill(plans: DrivePlanDTO[]): string {
    const active = plans.find((p) => ['queued', 'transferring', 'running', 'pausing'].includes(p.state) || ((p.state === 'offline' || p.state === 'quota') && !!p.retryAt));
    if (!active) return '';
    if (active.state === 'offline') return 'Drive · reconnecting…';
    if (active.state === 'quota') return 'Drive · waiting on quota…';
    const transfer = Number(active.transferBytes) || Number(active.bytes) || 0;
    const done = Number(active.processedBytes) || 0;
    if (active.livePhase === 'verifying') {
      return active.liveFilesTotal > 0 ? `Drive · verifying ${active.liveFilesDone}/${active.liveFilesTotal}` : 'Drive · verifying…';
    }
    if (active.livePhase === 'publishing') return 'Drive · saving manifest…';
    if (active.livePhase === 'backup') return 'Drive · backing up DB…';
    if (active.liveFilesTotal > 0) {
      const pct = transfer > 0 ? Math.min(100, Math.round((done / transfer) * 100)) : 0;
      return `Drive · ${active.liveFilesDone}/${active.liveFilesTotal} (${pct}%)`;
    }
    if (transfer > 0 && done > 0) {
      const pct = Math.min(100, Math.round((done / transfer) * 100));
      return `Drive · ${pct}%`;
    }
    return 'Drive · syncing…';
  }

  function failure(cause: unknown,loadingFailure=false): void {
    if (!mounted) return;
    const message=cause instanceof Error ? cause.message : String(cause);
    if(loadingFailure)loadError=message;else error=message;
    onactivity?.(jobActivity([],false,true));
    if (cause instanceof APIError && cause.status === 401 && cause.code === 'unauthenticated') onfailure(cause);
  }
  const refresh = createRefresh(loadSnapshot, cause => failure(cause, true));
  function load(): Promise<void> { return refresh.request(); }
  async function loadSnapshot(): Promise<void> {
    if (!mounted || loading) return;
    loading = true;
    const active = client;
    const selection = selected;
    const jobCursor = before;
    const itemCursor = after;
    try {
      const [rootPage, jobPage, itemPage, latestPage, scanPage, drivePage] = await Promise.all([
        active.library.roots(), active.library.jobs(jobCursor), selection ? active.library.job(selection, itemCursor) : Promise.resolve(null),
        jobCursor?active.library.jobs():Promise.resolve(null),
        active.library.scans(),
        active.isOwner ? active.library.driveStatus().catch(() => null) : Promise.resolve(null),
      ]);
      if (!mounted || client !== active) return;
      roots = rootPage.roots;
      scans = scanPage.scans;
      drivePlans = drivePage?.plans ?? [];
      ondriveprogress?.(computeDrivePill(drivePlans));
      loaded = true;
      if (before === jobCursor) { jobs = jobPage.jobs; nextBefore = jobPage.nextBefore; }
      if (selected === selection && after === itemCursor) detail = itemPage;
      const latest=latestPage??jobPage;
      loadError='';
      onactivity?.(jobActivity(latest.jobs,!!latest.nextBefore,!!error));
      if (!rootID) rootID = roots.find((root) => root.active)?.id ?? '';
    } catch (cause) { failure(cause,true); }
    finally { loading = false; }
  }
  async function act(work: () => Promise<unknown>): Promise<void> {
    busy = true; error = '';
    try { await work(); await load(); }
    catch (cause) { failure(cause); await load(); }
    finally { busy = false; }
  }
  async function verify(): Promise<void> {
    const files = paths.split('\n').filter((path) => path !== '');
    const intent = JSON.stringify({ rootID, files });
    if (pending?.intent !== intent) pending = { key: crypto.randomUUID(), intent };
    const key = pending.key;
    await act(async () => {
      const job = await client.library.verify({ rootId: rootID, paths: files, requestKey: key });
      selected = job.id; detail = null; after = 0; before = ''; pending = null;
    });
  }
  function control(retry: boolean): void {
    const job = detail?.job;
    if (job && client.canControlJob(job)) void act(() => client.library.controlJob(job.id, retry ? 'retry' : 'cancel', job.revision));
  }
  function nextItems(): void {
    if (detail) { after = detail.nextAfter; void load(); }
  }
  $effect(() => { revision; void load(); });
  $effect(() => {
    if (!hasActiveJobs) return;
    const timer = setInterval(() => { void load(); }, 2500);
    return () => clearInterval(timer);
  });
  onMount(() => {
    mounted = true; void load();
    return () => { mounted = false; refresh.dispose(); };
  });
</script>

<section aria-labelledby="job-center-heading" data-job-center>
  <div style="display:flex;align-items:center;justify-content:space-between;gap:.5rem;flex-wrap:wrap;margin-bottom:.35rem">
    <h3 id="job-center-heading" tabindex="-1" style="margin:0">Background jobs</h3>
    <div style="display:flex;gap:.4rem;flex-wrap:wrap">
      <button class="quiet" disabled={busy} onclick={() => { before = ''; void load(); }}>Refresh</button>
      {#if nextBefore}<button class="quiet" disabled={busy} onclick={() => { before = nextBefore; void load(); }}>Older jobs</button>{/if}
      {#if before}<button class="quiet" disabled={busy} onclick={() => { before = ''; void load(); }}>Latest</button>{/if}
    </div>
  </div>
  <p class="settings-hint" style="margin:0 0 .6rem">Closing Activity does not cancel work. Active jobs update automatically every few seconds.{#if loadError} Last observed results below may be out of date.{/if}</p>
  {#if error}<p role="alert">{error}</p>{/if}
  {#if loadError}<p role="alert">{loadError} <button onclick={()=>void load()}>Retry activity</button></p>{/if}
  {#if !loaded&&!loadError}<p role="status">Loading background jobs...</p>{/if}
  {#if loaded&&!loadError&&!jobs.length}<p class="settings-hint">No recent jobs yet. Start a scan or import in Add photos.</p>{/if}
  <ul class="activity-jobs" aria-label="Durable jobs">
    {#each jobs as job (job.id)}
      {@const stateInfo = friendlyJobState(job.state)}
      {@const folderName = rootNames.get(job.rootId)}
      {@const drivePlan = job.kind === 'drive-sync-v1' ? drivePlanForJob(job.id) : undefined}
      <li class:needs-attention={['failed','interrupted','completed_with_errors'].includes(job.state)} data-job-state={job.state}>
        <div style="display:flex;align-items:center;justify-content:space-between;gap:.5rem;flex-wrap:wrap">
          <button class="quiet" aria-pressed={selected===job.id} data-job-id={job.id} onclick={() => { selected = selected === job.id ? '' : job.id; detail = null; after = 0; if (selected) void load(); }}>
            <strong>{friendlyJobKind(job.kind)}</strong>{#if folderName} · {folderName}{/if} <span style="opacity:.65">#{job.id}</span>
          </button>
          <span class="settings-badge" class:ok={stateInfo.tone==='ok'} class:warn={stateInfo.tone==='warn'}>{stateInfo.label}</span>
        </div>
        {#if job.kind==='scan-reference-v1'}
          {@const run=scans.find(run=>run.id===job.id)}
          {#if run}<ScanProgress {run}/>{:else}<p class="settings-hint" style="margin:0">Scan summary recorded; open Add photos → Folders for per-file scan history.</p>{/if}
        {:else if drivePlan}
          {@const dTransfer = Number(drivePlan.transferBytes) || Number(drivePlan.bytes) || 0}
          {@const dDone = Number(drivePlan.processedBytes) || 0}
          {@const dPct = dTransfer > 0 ? Math.min(100, Math.round((dDone / dTransfer) * 100)) : 100}
          {#if dTransfer > 0}
            <progress aria-label={`Google Drive progress for job ${job.id}`} max={dTransfer} value={Math.min(dDone, dTransfer)}></progress>
            <span class="settings-row-meta">
              {#if drivePlan.liveDetail}{drivePlan.liveDetail} · {/if}{formatBytes(drivePlan.processedBytes)} / {formatBytes(String(dTransfer))} ({dPct}%)
            </span>
          {/if}
          {#if drivePlan.liveCurrentFile}
            <span class="settings-row-meta" style="opacity:.8">Current: <code>{drivePlan.liveCurrentFile}</code></span>
          {/if}
          {#if drivePlan.error && job.state !== 'completed'}
            <span class="settings-row-meta">{drivePlan.error}</span>
          {/if}
          {#if onopendrive}
            <div><button type="button" class="quiet" onclick={onopendrive}>Open Google Drive settings</button></div>
          {/if}
        {:else}
          <progress aria-label={`Processed items for job ${job.id}`} max={Math.max(1,job.total)} value={job.total?job.completed+job.failed+job.cancelled:undefined}></progress>
          <span class="settings-row-meta">
            {job.completed} / {job.total} completed{#if job.running} · {job.running} running{/if}{#if job.failed} · {job.failed} failed{/if}{#if job.cancelled} · {job.cancelled} cancelled{/if}
          </span>
        {/if}
        <JobActions {client} {job}/>
      </li>
    {/each}
  </ul>
  {#if selected&&!detail&&!loadError}<p role="status">Loading selected job...</p>{/if}
  {#if detail}
    <section class="activity-detail" aria-label="Selected job" data-selected-job={detail.job.id} data-state={detail.job.state}>
    <h4>Job {detail.job.id}: {detail.job.state.replaceAll('_',' ')}</h4>
    {#if detail.job.kind==='scan-reference-v1'}
      {@const run=scans.find(run=>run.id===detail?.job.id)}
      {#if run}<ScanProgress {run}/>{:else}<p>Per-file scan progress is not available on this history page.</p>{/if}
    {:else}
      <progress aria-label="Processed items" max={Math.max(1,detail.job.total)} value={detail.job.total?detail.job.completed + detail.job.failed + detail.job.cancelled:undefined}></progress>
      <p>Completed {detail.job.completed}; failed {detail.job.failed}; cancelled {detail.job.cancelled}; running {detail.job.running}; total {detail.job.total}.</p>
    {/if}
    {#if !detail.job.total}<p>Item inventory is not yet available. No completion estimate is shown.</p>{/if}
    {#if detail.job.failed||['failed','interrupted','completed_with_errors'].includes(detail.job.state)}<p role="status">Review the failed items below and check source availability, permissions and task-specific recovery before retrying. Successful checkpoints are retained; retry never grants new write access.</p>{/if}
    {#if detail.job.kind==='scan-reference-v1'}<p>This job tracks an inventory pass. Open Add photos → Source management &amp; scan history for per-file outcomes and partial failures. Start a new incremental scan rather than retrying this pass.</p>{/if}
    <JobActions {client} job={detail.job} {busy} oncontrol={control}/>
    <ul aria-label="Job item outcomes">
      {#each detail.items as item (item.ordinal)}
        <li><strong>{item.path}</strong> · {item.state}
          {#if item.errorCode}<p role="status">{item.errorCode}{item.errorCode === 'interrupted' ? ' (resumes from item checkpoints)' : item.retryable ? ' (transient; bounded retry)' : ' (intervention required)'}</p>{/if}
          <details><summary>Item evidence</summary><p>Attempt {item.attempts} · {item.bytes} bytes</p>
          {#if item.sha256}<code>{detail.job.kind==='scan-reference-v1'?'Run receipt':'SHA-256'} {item.sha256}</code>{/if}</details>
        </li>
      {/each}
    </ul>
    <button disabled={busy || !after} onclick={() => { after = 0; void load(); }}>First item page</button>
    <button disabled={busy || !detail.nextAfter} onclick={nextItems}>Next item page</button>
    </section>
  {/if}
  <details data-integrity-tools><summary>Advanced: verify explicit files &amp; source authorization</summary>
  <p>Read-only SHA-256 verification of explicitly named files. No directory scanning, source edits, imports, or deletion. Completed items are checkpoints; an interrupted file is reread from its beginning.</p>
  {#if client.isOwner && desktop}
    <form onsubmit={(event) => { event.preventDefault(); void act(async () => { await client.library.authorizeRoot(rootPath); rootPath = ''; }); }}>
      <label>Authorize a read-only source directory<input bind:value={rootPath} placeholder="/absolute/photo/source" required /></label>
      <p>Explicit OS-owner authorization persists across restart until revoked. Only local directories are currently supported; the application-state tree and Apple packages are excluded.</p>
      <button disabled={busy} type="submit">Authorize directory</button>
    </form>
  {:else}
    <p>Only the local desktop or an explicit server startup flag can authorize source directories. Browser requests cannot choose arbitrary server paths.</p>
  {/if}
  <ul aria-label="Authorized sources">
    {#each roots as root (root.id)}
      <li>{root.name} · <code>{root.id}</code> · {root.availability}
        {#if client.isOwner && desktop && root.active}<button disabled={busy} onclick={() => void act(() => client.library.revokeRoot(root.id, root.revision))}>Revoke {root.name}</button>{/if}
      </li>
    {/each}
  </ul>
  <form onsubmit={(event) => { event.preventDefault(); void verify(); }}>
    <label>Authorized source<select bind:value={rootID}>{#each roots.filter((root) => root.active) as root (root.id)}<option value={root.id}>{root.name} ({root.availability})</option>{/each}</select></label>
    <label>Files to verify, one relative path per line<textarea bind:value={paths} rows="4" placeholder="2020/photo.jpg" required></textarea></label>
    <p>1-200 files, at most 8 GiB each; symlinks, hardlinks, mount crossings, cloud placeholders, and unsafe paths are rejected. Retries retain the submitted file identity; submit a new job after replacing a source.</p>
    <button disabled={busy || !roots.some((root) => root.id === rootID && root.active && root.availability === 'available')} type="submit">Verify explicit files</button>
  </form>
  </details>
</section>
<style>
  .activity-jobs{list-style:none;padding:0;display:grid;gap:.75rem}
  .activity-jobs li,.activity-detail{border:1px solid var(--line);border-radius:12px;padding:1rem;overflow-wrap:anywhere}
  .activity-jobs li{display:grid;gap:.5rem}
  .activity-jobs button{text-align:left;text-transform:capitalize}
  .needs-attention{border-left:4px solid var(--warning,#ab7014)!important}
  progress{width:100%;accent-color:var(--accent,#477767)}
</style>
