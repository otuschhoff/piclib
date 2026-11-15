<script lang="ts">
  import { onMount } from 'svelte';
  import { APIError, type Client } from './api';
  import type { RootDTO, JobDTO, JobDetail } from './contracts';
  import JobActions from './JobActions.svelte';
  import {jobActivity,type JobActivity} from './jobActivity';
  let { client, revision, desktop, onfailure, onactivity }: { client: Client; revision: number; desktop: boolean; onfailure: (cause: unknown) => void; onactivity?:(activity:JobActivity)=>void } = $props();
  let roots = $state<RootDTO[]>([]);
  let jobs = $state<JobDTO[]>([]);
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
  let mounted = false;
  let loading = false;
  let pending: { key: string; intent: string } | null = null;

  function failure(cause: unknown,loadingFailure=false): void {
    if (!mounted) return;
    const message=cause instanceof Error ? cause.message : String(cause);
    if(loadingFailure)loadError=message;else error=message;
    onactivity?.(jobActivity([],false,true));
    if (cause instanceof APIError && cause.status === 401 && cause.code === 'unauthenticated') onfailure(cause);
  }
  async function load(): Promise<void> {
    if (!mounted || loading) return;
    loading = true;
    const active = client;
    const selection = selected;
    const jobCursor = before;
    const itemCursor = after;
    try {
      const [rootPage, jobPage, itemPage, latestPage] = await Promise.all([
        active.library.roots(), active.library.jobs(jobCursor), selection ? active.library.job(selection, itemCursor) : Promise.resolve(null),
        jobCursor?active.library.jobs():Promise.resolve(null),
      ]);
      if (!mounted || client !== active) return;
      roots = rootPage.roots;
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
  onMount(() => {
    mounted = true; void load();
    const timer = setInterval(() => { void load(); }, 1000);
    return () => { mounted = false; clearInterval(timer); };
  });
</script>

<section aria-labelledby="job-center-heading" data-job-center>
  <h3 id="job-center-heading">Job center</h3>
  <p>Read-only SHA-256 verification of explicitly named files. No directory scanning, source edits, imports, or deletion. Completed items are checkpoints; an interrupted file is reread from its beginning.</p>
  {#if error}<p role="alert">{error}</p>{/if}
  {#if loadError}<p role="alert">{loadError} <button onclick={()=>void load()}>Retry activity</button></p>{/if}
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
  <button disabled={busy} onclick={() => { before = ''; void load(); }}>Latest jobs / refresh</button>
  <button disabled={busy || !nextBefore} onclick={() => { before = nextBefore; void load(); }}>Older jobs</button>
  <ul aria-label="Durable jobs">
    {#each jobs as job (job.id)}
      <li><button onclick={() => { selected = job.id; detail = null; after = 0; void load(); }}>Job {job.id}</button> · {job.kind} · {job.state} · finished {job.completed}/{job.total} · failed {job.failed} · cancelled {job.cancelled}<JobActions {client} {job}/></li>
    {/each}
  </ul>
  {#if detail}
    <h4>Job {detail.job.id}: {detail.job.state}</h4>
    <progress aria-label="Processed items" max={detail.job.total} value={detail.job.completed + detail.job.failed + detail.job.cancelled}></progress>
    <p>Finished {detail.job.completed}; failed {detail.job.failed}; cancelled {detail.job.cancelled}; running {detail.job.running}; total {detail.job.total}.</p>
    {#if detail.job.kind==='scan-reference-v1'}<p>This job tracks an inventory pass. Per-file scan outcomes, reviews and partial failures are shown in Reference-only scans below. Start a new incremental scan rather than retrying this pass.</p>{/if}
    <JobActions {client} job={detail.job} {busy} oncontrol={control}/>
    <ul aria-label="Job item outcomes">
      {#each detail.items as item (item.ordinal)}
        <li><code>{item.path}</code> · {item.state} · attempt {item.attempts} · {item.bytes} bytes
          {#if item.errorCode}<strong>{item.errorCode}{item.errorCode === 'interrupted' ? ' (resumes from item checkpoints)' : item.retryable ? ' (transient; bounded retry)' : ' (intervention required)'}</strong>{/if}
          {#if item.sha256}<code>{detail.job.kind==='scan-reference-v1'?'Run receipt':'SHA-256'} {item.sha256}</code>{/if}
        </li>
      {/each}
    </ul>
    <button disabled={busy || !after} onclick={() => { after = 0; void load(); }}>First item page</button>
    <button disabled={busy || !detail.nextAfter} onclick={nextItems}>Next item page</button>
  {/if}
</section>
