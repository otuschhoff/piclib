<script lang="ts">
  import {onMount,untrack,tick} from 'svelte';
  import type {Client} from './api';
  import {LibraryStatistics,statisticsYear,statisticsTime} from './statistics';
  import {statisticBytes as formatStatisticBytes,statisticBytesCompact as formatCompactBytes,statisticCount as formatStatisticCount} from './settingsNavigation';
  let {client,revision,storage,active=true,canOpenPhoto,onopen,onfailure}:{
    client:Client;revision:number;storage:boolean;active?:boolean;canOpenPhoto:boolean;
    onopen:(photoId:string,fileId:string)=>void;onfailure:(cause:unknown)=>void;
  }=$props();
  let mounted=$state(false),stamp=$state(0),confirmation=$state(false),yearCategory=$state('tracked');
  const model=untrack(()=>new LibraryStatistics(client,()=>stamp++,onfailure));
  const view=$derived.by(()=>{void stamp;return {data:model.data,loading:model.loading,rebuilding:model.rebuilding,error:model.error,year:model.year,category:model.category,records:model.records,recordLoading:model.recordLoading,recordError:model.recordError,recordStale:model.recordStale,page:model.page,nextCursor:model.nextCursor}});
  const readable=$derived(['owner','editor','viewer'].includes(client.accessRole));
  const categories=$derived(view.data?(view.year==='all'?view.data.categories:view.data.years.find(year=>year.year===view.year)?.categories??[]):[]);
  const tracked=$derived(categories.find(row=>row.id==='tracked'));
  let panel:HTMLElement,recordFocus=0;
  onMount(()=>{mounted=true;return ()=>{mounted=false;model.dispose()}});
  $effect(()=>{void revision;void client.accessRole;if(mounted&&active)untrack(()=>void model.refresh())});
  $effect(()=>{if(!active){recordFocus++;confirmation=false}});
  function rebuild(){const approved=confirmation;confirmation=false;void model.rebuild(approved)}
  function selectYear(year:string){recordFocus++;void model.selectYear(year)}
  async function showRecords(category:string){
    const request=++recordFocus;await model.openRecords(category);await tick();
    if(mounted&&active&&request===recordFocus&&model.category===category){const section=panel.querySelector<HTMLElement>('.records');section?.scrollIntoView({block:'start'});section?.focus({preventScroll:true})}
  }
</script>

<section class="statistics" bind:this={panel} aria-label={storage?'Storage accounting':'Library overview'} aria-busy={view.loading}>
  <div class="statistics-heading">
    <h3>{storage?'Storage accounting':'Library overview'}</h3>
    {#if readable}<button class="quiet" onclick={()=>void model.refresh()} disabled={view.loading}>Refresh statistics</button>{/if}
  </div>
  {#if !readable}<p>Sign in with library read permission to see statistics.</p>
  {:else}
    <p>{storage?'Recorded file sizes, storage categories and contributing files.':'Your photos, files and capture years at a glance.'}</p>
    {#if view.error}<p role="alert">{view.error} {view.data?.ready?'The prior published snapshot is retained; it may be out of date.':''}</p>{/if}
    {#if view.loading&&!view.data}<p role="status">Reading the cached overview; originals are not hashed and Google Drive is not contacted.</p>{/if}
    {#if view.data?.rebuilding||view.rebuilding}<p role="status">A bounded rebuild is running. Prior complete totals remain visible until atomic publication. Operation {view.data?.jobId??'pending'}.</p>{/if}
    {#if view.data?.error}<p role="alert">Last rebuild: {view.data.error}. Previously published totals are not replaced with partial results.</p>{/if}
    {#if !view.data}
      {#if !view.loading}<p role="status">Statistics are {view.error?'unavailable':'not yet read'}. No totals are assumed. Refresh to try again.</p>{/if}
    {:else if !view.data.ready}
      <p role="status">No complete statistics snapshot has been published yet. An owner can explicitly rebuild it; opening Settings does not start a scan or rebuild.</p>
    {:else}
      {#if view.data.stale}<p role="status">Stale: the library or synchronization state changed. These are the prior published totals; refresh reads the cache. Only an explicit owner rebuild re-observes auxiliary storage.</p>{/if}
      <label>Capture year
        <select data-statistics-year value={view.year} onchange={event=>selectYear(event.currentTarget.value)}>
          <option value="all">All years</option>
          {#each view.data.years as year}<option value={year.year}>{statisticsYear(year.year)}</option>{/each}
          {#if view.year!=='all'&&!view.data.years.some(year=>year.year===view.year)}<option value={view.year}>{statisticsYear(view.year)} (no active files)</option>{/if}
        </select>
      </label>
      {#if tracked}
        <div class="statistics-summary" data-statistics-total>
          <div><span>Photos</span><strong data-statistic-metric="photos" data-value={tracked.photos}>{formatStatisticCount(tracked.photos)}</strong><small>Logical pictures</small></div>
          <div><span>Files</span><strong data-statistic-metric="files" data-value={tracked.files}>{formatStatisticCount(tracked.files)}</strong><small>Active physical file instances</small></div>
          <div><span>Known photo bytes</span><strong class="byte-total" data-statistic-metric="bytes" data-value={tracked.bytes} title={formatStatisticBytes(tracked.bytes)}>{formatCompactBytes(tracked.bytes)}</strong><small>{formatStatisticCount(tracked.unknownSizes)} unknown sizes excluded</small></div>
          <button data-statistics-drill onclick={()=>void showRecords('tracked')}>Show files</button>
        </div>
        <p>{formatStatisticCount(tracked.missing)} missing · {formatStatisticCount(tracked.offline)} offline. Sizes are last recorded observations, not proof that these files are currently available.</p>
      {/if}
      <p class="observation" data-statistics-snapshot data-statistics-generation={view.data.generation}>Recorded {statisticsTime(view.data.updatedAt)} · snapshot {view.data.generation}</p>
      {#if !view.data.stale}<p class="observation" role="status">Up to date with the recorded catalog and synchronization state, not a fresh verification of sources.</p>{/if}
      {#if !storage}
        <div class="storage-summary" aria-label="Storage kinds">
          {#each categories.filter(row=>['managed','unmanaged'].includes(row.id)) as row}<article><h4>{row.label}</h4><p title={formatStatisticBytes(row.bytes)}>{formatStatisticCount(row.files)} files · {formatCompactBytes(row.bytes)}</p><button class="quiet" onclick={()=>void showRecords(row.id)}>Show {row.id} files</button></article>{/each}
        </div>
        <h4>Photos by capture year</h4>
        <p class="settings-hint">Dates follow Timeline's UTC projection and precision. Unknown dates remain a separate group.</p>
        <!-- svelte-ignore a11y_no_noninteractive_tabindex (Keyboard access to a horizontally scrolling table.) -->
        <div class="table-scroll" role="region" aria-label="Capture year summary" tabindex="0"><table>
          <caption>All capture years, including Unknown</caption>
          <thead><tr><th scope="col">Year</th><th scope="col">Photos</th><th scope="col">Files</th><th scope="col">Known photo bytes</th></tr></thead>
          <tbody>{#each view.data.years as year}{@const row=year.categories.find(row=>row.id==='tracked')}{#if row}<tr data-year-summary={year.year}><th scope="row"><button onclick={()=>selectYear(year.year)}>{statisticsYear(year.year)}</button></th><td>{formatStatisticCount(row.photos)}</td><td>{formatStatisticCount(row.files)}</td><td title={formatStatisticBytes(row.bytes)}>{formatCompactBytes(row.bytes)}</td></tr>{/if}{/each}</tbody>
        </table></div>
        <h4>Google Drive</h4>
        <p class="settings-hint">{view.data.drive.connected?'Connection recorded.':view.data.drive.configured?'Configured, not connected.':'Not configured.'} These are recorded synchronization counts, not a live provider check or Drive quota.</p>
        {#if view.data.drive.configured}
          <div class="storage-summary">{#each categories.filter(row=>['drive_selected','drive_verified','drive_pending','drive_conflicted','drive_failed'].includes(row.id)) as row}<article><h4>{row.label}</h4><p title={formatStatisticBytes(row.bytes)}>{formatStatisticCount(row.files)} files · {formatCompactBytes(row.bytes)}</p><button class="quiet" onclick={()=>void showRecords(row.id)}>Show files: {row.label}</button></article>{/each}</div>
        {/if}
        <p class="settings-hint">Storage includes every exact accounting category, year metric, observation and contributor. Category rows overlap and must not be added together. Similarity counts are not space-savings estimates.</p>
      {:else}
      <h4>Photo payload accounting</h4>
      <p class="settings-hint">Logical photos and active physical file instances are different counts. Bytes are recorded photo payload sizes, not decoded pixels, allocated disk blocks or Google Drive quota. Category rows overlap: do not sum them into a grand total.</p>
      <!-- svelte-ignore a11y_no_noninteractive_tabindex (Keyboard access to a horizontally scrolling table.) -->
      <div class="table-scroll" role="region" aria-label="Photo payload accounting" tabindex="0">
        <table>
          <caption>{view.year==='all'?'All-years':statisticsYear(view.year)} photo payload accounting</caption>
          <thead><tr><th scope="col">Category</th><th scope="col">Photos</th><th scope="col">File instances</th><th scope="col">Known recorded payload bytes</th><th scope="col">Unknown sizes</th><th scope="col">Missing</th><th scope="col">Offline</th><th scope="col">Unique verified bytes</th><th scope="col">Duplicate groups</th><th scope="col">Potential redundant bytes</th><th scope="col">Contributors</th></tr></thead>
          <tbody>
            {#each categories as row}
              <tr data-statistics-category={row.id}>
                <th scope="row">{row.label}</th>
                <td data-statistic-metric="photos" data-value={row.photos}>{formatStatisticCount(row.photos)}</td>
                <td data-statistic-metric="files" data-value={row.files}>{formatStatisticCount(row.files)}</td>
                <td data-statistic-metric="bytes" data-value={row.bytes} title={formatStatisticBytes(row.bytes)}>{formatCompactBytes(row.bytes)}</td>
                <td>{formatStatisticCount(row.unknownSizes)}</td><td>{formatStatisticCount(row.missing)}</td><td>{formatStatisticCount(row.offline)}</td>
                <td title={formatStatisticBytes(row.uniqueBytes)}>{formatCompactBytes(row.uniqueBytes)}</td><td>{formatStatisticCount(row.duplicateGroups)}</td><td title={formatStatisticBytes(row.redundantBytes)}>{formatCompactBytes(row.redundantBytes)}</td>
                <td><button class="quiet" data-statistics-drill onclick={()=>void showRecords(row.id)}>Show files</button></td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
      {#if categories.length===0}<p>No active file instances belong to the retained year selection.</p>{/if}
      <details class="settings-disclosure">
        <summary>How storage accounting &amp; deduplication are calculated</summary>
        <p class="settings-hint">Managed and unmanaged file instances form a disjoint partition. A photo with files in both kinds appears in both photo counts. Missing/offline sizes are last-observed values, not fresh source verification. Unknown sizes are excluded from known byte totals, not asserted to be empty files.</p>
        <p class="settings-hint">Exact duplicates require fully verified byte-identical content. The keeper is the lowest numeric active file-instance ID, not necessarily a managed or currently online file. Potential redundant bytes are an estimate, not permission to remove files. Unique verified bytes count one recorded blob per category; unverified files do not invent unique-content totals.</p>
        <p class="settings-hint">Similar and low-resolution candidates use current indexed comparison evidence, not a fresh scan or every possible photo pair. Rejected current pairs and byte-identical copies are excluded; low-resolution counts include only the smaller endpoint of a resized/recompressed suggestion. Candidate payload bytes are recorded sizes, never estimated savings. Unanalyzed or stale evidence does not prove photos are dissimilar.</p>
      </details>
      <h4>Per-year breakdown</h4>
      <p class="settings-hint">Years use the owning photo's effective capture-date precision and UTC projection, matching Timeline. Unknown dates remain explicit.</p>
      <label>Per-year category<select bind:value={yearCategory}>{#each view.data.categories as row}<option value={row.id}>{row.label}</option>{/each}</select></label>
      <!-- svelte-ignore a11y_no_noninteractive_tabindex (Keyboard access to a horizontally scrolling table.) -->
      <div class="table-scroll" role="region" aria-label="Detailed capture years" tabindex="0"><table>
        <caption>All capture years, including Unknown</caption>
        <thead><tr><th scope="col">Year</th><th scope="col">Photos</th><th scope="col">File instances</th><th scope="col">Known payload bytes</th><th scope="col">Unique verified bytes</th><th scope="col">Duplicate groups</th><th scope="col">Potential redundant bytes</th><th scope="col">Unknown sizes</th><th scope="col">Missing</th><th scope="col">Offline</th></tr></thead>
        <tbody>{#each view.data.years as year}{#each year.categories.filter(row=>row.id===yearCategory) as row}
          <tr><th scope="row"><button onclick={()=>selectYear(year.year)}>{statisticsYear(year.year)}</button></th><td>{formatStatisticCount(row.photos)}</td><td>{formatStatisticCount(row.files)}</td><td title={formatStatisticBytes(row.bytes)}>{formatCompactBytes(row.bytes)}</td><td title={formatStatisticBytes(row.uniqueBytes)}>{formatCompactBytes(row.uniqueBytes)}</td><td>{formatStatisticCount(row.duplicateGroups)}</td><td title={formatStatisticBytes(row.redundantBytes)}>{formatCompactBytes(row.redundantBytes)}</td><td>{formatStatisticCount(row.unknownSizes)}</td><td>{formatStatisticCount(row.missing)}</td><td>{formatStatisticCount(row.offline)}</td></tr>
        {/each}{/each}</tbody>
      </table></div>
      <h4>Google Drive accounting</h4>
      <p class="settings-hint">{view.data.drive.configured?'Drive is configured.':'Drive is not configured.'} {view.data.drive.connected?'A connection is recorded.':'No connection is recorded.'} Enabled selections: {formatStatisticCount(view.data.drive.enabledSelections)}; disabled selections: {formatStatisticCount(view.data.drive.disabledSelections)}. Last recorded verification: {statisticsTime(view.data.drive.lastVerifiedAt)}.</p>
      <details class="settings-disclosure">
        <summary>About Google Drive accounting counts</summary>
        <p class="settings-hint">Selected files are active managed JPEG, ORF, PNG or TIFF instances up to 128 MiB under enabled, consented selections; selection counts can also include records without eligible files. Verified in sync requires both matching payload and required approved metadata at the last successful reconciliation. Disabled selections do not count as selected. Partial, pending, conflicted and failed states are not fully synchronized; contributing records disclose their reasons. Connection and verification timestamps are recorded state, not a live provider probe. Credentials, account identifiers and private folder bindings are not part of this public overview.</p>
      </details>
      <h4>Auxiliary storage - separate from photo payloads</h4>
      <!-- svelte-ignore a11y_no_noninteractive_tabindex (Keyboard access to a horizontally scrolling table.) -->
      <div class="table-scroll" role="region" aria-label="Auxiliary storage observations" tabindex="0"><table>
        <caption>Known recorded auxiliary storage; not Google Drive quota or revision usage</caption>
        <thead><tr><th scope="col">Category</th><th scope="col">Observation state</th><th scope="col">Files</th><th scope="col">Known bytes</th><th scope="col">Observed</th><th scope="col">Scope and limitations</th></tr></thead>
        <tbody>{#each view.data.auxiliary as row}
          <tr><th scope="row">{row.label}</th><td>{row.state}</td><td>{row.state==='observed'||row.state==='incomplete'?formatStatisticCount(row.files):'Unknown'}</td><td title={row.state==='observed'||row.state==='incomplete'?formatStatisticBytes(row.bytes):undefined}>{row.state==='observed'||row.state==='incomplete'?formatCompactBytes(row.bytes):'Unknown'}</td><td>{statisticsTime(row.updatedAt)}</td><td>{row.note}</td></tr>
        {/each}</tbody>
      </table></div>
      <p class="settings-hint">Incomplete auxiliary observations are known subtotals, not complete storage usage. Unavailable and unobserved storage remains unknown rather than being reported as zero.</p>
      {#each view.data.notes as note}<p class="settings-hint">{note}</p>{/each}
      <details class="settings-disclosure"><summary>Snapshot revisions</summary><p class="settings-hint">Catalog revision {view.data.catalogRevision} (current {view.data.currentRevision}); synchronization revision {view.data.syncRevision} (current {view.data.currentSyncRevision}).</p></details>
      {/if}
      {#if view.category}
        <section class="records settings-card" tabindex="-1" aria-label="Contributing file instances" aria-busy={view.recordLoading}>
          <div class="settings-card-header">
            <div>
              <h4>Contributing files - {view.data.categories.find(row=>row.id===view.category)?.label}, {view.year==='all'?'all years':statisticsYear(view.year)}</h4>
              <p>Snapshot {view.data.generation}; page {view.page+1}. Only this bounded page is held in memory.</p>
            </div>
            <button class="quiet" onclick={()=>model.closeRecords()}>Close contributing files</button>
          </div>
          {#if view.recordLoading}<p role="status">Loading exact contributors...</p>{/if}
          {#if view.recordError}<p role="alert">{view.recordError}</p>{/if}
          {#if view.recordStale}<button class="quiet" onclick={()=>void model.refresh()}>Refresh snapshot before reopening files</button>{/if}
          <!-- svelte-ignore a11y_no_noninteractive_tabindex (Keyboard access to a horizontally scrolling table.) -->
          <div class="table-scroll" role="region" aria-label="Exact contributing file records" tabindex="0"><table>
            <caption>{view.records.length} file instances on this page</caption>
            <thead><tr><th scope="col">Photo / file</th><th scope="col">Year</th><th scope="col">Storage kind</th><th scope="col">Availability</th><th scope="col">Recorded bytes</th><th scope="col">Verified content / reason</th><th scope="col">Allocated unique bytes</th><th scope="col">Allocated duplicate groups</th><th scope="col">Potential redundant bytes</th><th scope="col">Open</th></tr></thead>
            <tbody>{#each view.records as row}
              <tr data-statistics-record data-photo-id={row.photoId} data-file-id={row.fileId} data-bytes={row.bytes}>
                <th scope="row" title={`Photo ${row.photoId}; file ${row.fileId}`}>{row.title}</th><td>{statisticsYear(row.year)}</td><td>{row.kind}</td><td>{row.status}</td><td title={row.unknownSize?undefined:formatStatisticBytes(row.bytes)}>{row.unknownSize?'Unknown size':formatCompactBytes(row.bytes)}</td>
                <td title={row.hash||undefined}>{row.hash?`${row.hash.slice(0,12)}…`:'Not fully hashed'}{#if row.redundant}<strong>Nonkeeper instance</strong>{/if}{#if row.reason}<p>{row.reason}</p>{/if}</td>
                <td title={formatStatisticBytes(row.uniqueBytes)}>{formatCompactBytes(row.uniqueBytes)}</td><td>{formatStatisticCount(row.duplicateGroups)}</td><td title={formatStatisticBytes(row.redundantBytes)}>{formatCompactBytes(row.redundantBytes)}</td>
                <td><button class="quiet" data-statistics-open-photo disabled={!canOpenPhoto} onclick={()=>onopen(row.photoId,row.fileId)}>Open photo</button></td>
              </tr>
            {/each}</tbody>
          </table></div>
          <div class="settings-actions">
            <button class="quiet" disabled={view.recordLoading||view.recordStale||view.page===0} onclick={()=>void model.previousPage()}>Previous files</button>
            <button class="quiet" disabled={view.recordLoading||view.recordStale||!view.nextCursor} onclick={()=>void model.nextPage()}>Next files</button>
          </div>
        </section>
      {/if}
    {/if}
      <details class="settings-disclosure" data-statistics-maintenance open={!!view.data&&!view.data.ready}>
        <summary>Accounting maintenance</summary>
        <p class="settings-hint">Refresh only reads published accounting. Rebuild starts a bounded background operation and re-observes auxiliary storage; it never silently scans or hashes originals.</p>
        {#if client.isOwner}
          <label><input type="checkbox" bind:checked={confirmation} disabled={view.rebuilding||view.data?.rebuilding}/>Rebuild the cached accounting with a bounded background operation.</label>
          <div class="settings-actions"><button class="primary" data-statistics-rebuild disabled={!confirmation||view.loading||view.rebuilding||view.data?.rebuilding} onclick={rebuild}>Rebuild statistics</button></div>
        {:else}<p class="settings-hint">Only the owner can rebuild accounting.</p><button data-statistics-rebuild disabled>Rebuild statistics (owner only)</button>{/if}
      </details>
    <p class="observation">Opening this page reads cached accounting, not your original files or Google Drive.</p>
  {/if}
</section>

<style>
  .statistics { min-width:0 }
  .statistics-summary{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:1rem;margin:1.25rem 0;padding:1.25rem;border:1px solid var(--line);border-radius:var(--radius);background:var(--background)}
  .statistics-summary strong{font-size:2rem;font-weight:650}.statistics-summary .byte-total{font-size:1.25rem;overflow-wrap:anywhere}
  .statistics-summary button{justify-self:start;grid-column:1/-1}
  .storage-summary{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,210px),1fr));gap:.75rem}
  article{border:1px solid var(--line);border-radius:var(--radius);padding:1rem;overflow-wrap:anywhere}
  article h4{margin:0}.observation{color:var(--muted);font-size:.85rem}
  .statistics-heading { display:flex;gap:.75rem;flex-wrap:wrap;align-items:center;justify-content:space-between }
  .statistics-heading h3 { margin:0 }
  .table-scroll { overflow:auto;margin:.75rem 0 }
  table { border-collapse:collapse;width:100%;font-variant-numeric:tabular-nums }
  caption { text-align:left;font-weight:600;padding:.5rem 0 }
  th,td { text-align:left;vertical-align:top;padding:.5rem;border-bottom:1px solid var(--line) }
  small,strong { display:block;margin-top:.25rem }
  .records { border-top:2px solid var(--line);margin-top:1.5rem;padding-top:1rem;scroll-margin-top:1rem }
  select { margin-left:.5rem }
  @media(max-width:600px){.statistics-summary{grid-template-columns:minmax(0,1fr);gap:.75rem}.statistics-summary strong{font-size:1.6rem}}
</style>
