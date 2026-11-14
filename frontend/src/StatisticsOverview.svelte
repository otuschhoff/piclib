<script lang="ts">
  import {onMount,untrack} from 'svelte';
  import type {Client} from './api';
  import {LibraryStatistics,statisticsYear,statisticsTime} from './statistics';
  import {statisticBytes as formatStatisticBytes,statisticCount as formatStatisticCount} from './settingsNavigation';
  let {client,revision,storage,canOpenPhoto,onopen,onfailure}:{
    client:Client;revision:number;storage:boolean;canOpenPhoto:boolean;
    onopen:(photoId:string,fileId:string)=>void;onfailure:(cause:unknown)=>void;
  }=$props();
  let mounted=$state(false),stamp=$state(0),confirmation=$state(false),yearCategory=$state('tracked');
  const model=untrack(()=>new LibraryStatistics(client,()=>stamp++,onfailure));
  const view=$derived.by(()=>{void stamp;return {data:model.data,loading:model.loading,rebuilding:model.rebuilding,error:model.error,year:model.year,category:model.category,records:model.records,recordLoading:model.recordLoading,recordError:model.recordError,recordStale:model.recordStale,page:model.page,nextCursor:model.nextCursor}});
  const readable=$derived(['owner','editor','viewer'].includes(client.accessRole));
  const categories=$derived(view.data?(view.year==='all'?view.data.categories:view.data.years.find(year=>year.year===view.year)?.categories??[]):[]);
  onMount(()=>{mounted=true;return ()=>{mounted=false;model.dispose()}});
  $effect(()=>{void revision;void client.accessRole;if(mounted)untrack(()=>void model.refresh())});
  function rebuild(){const approved=confirmation;confirmation=false;void model.rebuild(approved)}
</script>

<section class="statistics" aria-label={storage?'Storage accounting':'Library overview'} aria-busy={view.loading}>
  <h3>{storage?'Storage accounting':'Library overview'}</h3>
  {#if !readable}<p>Sign in with library read permission to see statistics.</p>
  {:else}
    <p>Logical photos and active physical file instances are different counts. Bytes are recorded photo payload sizes, not decoded pixels, allocated disk blocks or Google Drive quota. Category rows overlap: do not sum them into a grand total.</p>
    <div class="toolbar">
      <button onclick={()=>void model.refresh()} disabled={view.loading}>Refresh statistics</button>
      {#if client.isOwner}
        <label><input type="checkbox" bind:checked={confirmation} disabled={view.rebuilding||view.data?.rebuilding}/>Rebuild the cached accounting with a bounded background operation.</label>
        <button data-statistics-rebuild disabled={!confirmation||view.loading||view.rebuilding||view.data?.rebuilding} onclick={rebuild}>Rebuild statistics</button>
      {:else}<button data-statistics-rebuild disabled>Rebuild statistics (owner only)</button>{/if}
    </div>
    {#if view.error}<p role="alert">{view.error} {view.data?.ready?'The prior published snapshot is retained; it may be out of date.':''}</p>{/if}
    {#if view.loading}<p role="status">Reading the cached overview; originals are not hashed and Google Drive is not contacted.</p>{/if}
    {#if view.data?.rebuilding||view.rebuilding}<p role="status">A bounded rebuild is running. Prior complete totals remain visible until atomic publication. Operation {view.data?.jobId??'pending'}.</p>{/if}
    {#if view.data?.error}<p role="alert">Last rebuild: {view.data.error}. Previously published totals are not replaced with partial results.</p>{/if}
    {#if !view.data?.ready}
      <p role="status">No complete statistics snapshot has been published yet. An owner can explicitly rebuild it; opening Settings does not start a scan or rebuild.</p>
    {:else}
      <p data-statistics-snapshot>Snapshot {view.data.generation}, observed {statisticsTime(view.data.updatedAt)}. Catalog revision {view.data.catalogRevision} (current {view.data.currentRevision}); synchronization revision {view.data.syncRevision} (current {view.data.currentSyncRevision}).</p>
      {#if view.data.stale}<p role="status">Stale: the library or synchronization state changed after this snapshot. Bounded background SQL maintenance updates an existing snapshot. Refresh reads the cache; an explicit owner rebuild also re-observes auxiliary storage.</p>{:else}<p role="status">Published accounting matches the current recorded catalog and synchronization revisions.</p>{/if}
      <label>Capture year
        <select data-statistics-year value={view.year} onchange={event=>void model.selectYear(event.currentTarget.value)}>
          <option value="all">All years</option>
          {#each view.data.years as year}<option value={year.year}>{statisticsYear(year.year)}</option>{/each}
          {#if view.year!=='all'&&!view.data.years.some(year=>year.year===view.year)}<option value={view.year}>{statisticsYear(view.year)} (no active files)</option>{/if}
        </select>
      </label>
      <div class="table-scroll">
        <table>
          <caption>{view.year==='all'?'All-years':statisticsYear(view.year)} photo payload accounting</caption>
          <thead><tr><th scope="col">Category</th><th scope="col">Photos</th><th scope="col">File instances</th><th scope="col">Known recorded payload bytes</th><th scope="col">Unknown sizes</th><th scope="col">Missing</th><th scope="col">Offline</th><th scope="col">Unique verified bytes</th><th scope="col">Duplicate groups</th><th scope="col">Potential redundant bytes</th><th scope="col">Contributors</th></tr></thead>
          <tbody>
            {#each categories as row}
              <tr data-statistics-total={row.id==='tracked'?true:undefined}>
                <th scope="row">{row.label}</th>
                <td data-statistic-metric="photos" data-value={row.photos}>{formatStatisticCount(row.photos)}</td>
                <td data-statistic-metric="files" data-value={row.files}>{formatStatisticCount(row.files)}</td>
                <td data-statistic-metric="bytes" data-value={row.bytes}>{formatStatisticBytes(row.bytes)}</td>
                <td>{formatStatisticCount(row.unknownSizes)}</td><td>{formatStatisticCount(row.missing)}</td><td>{formatStatisticCount(row.offline)}</td>
                <td>{formatStatisticBytes(row.uniqueBytes)}</td><td>{formatStatisticCount(row.duplicateGroups)}</td><td>{formatStatisticBytes(row.redundantBytes)}</td>
                <td><button data-statistics-drill onclick={()=>void model.openRecords(row.id)}>Show files</button></td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
      {#if categories.length===0}<p>No active file instances belong to the retained year selection.</p>{/if}
      <p>Managed and unmanaged file instances form a disjoint partition. A photo with files in both kinds appears in both photo counts. Missing/offline sizes are last-observed values, not fresh source verification. Unknown sizes are excluded from known byte totals, not asserted to be empty files.</p>
      <p>Exact duplicates require fully verified byte-identical content. The keeper is the lowest numeric active file-instance ID, not necessarily a managed or currently online file. Potential redundant bytes are an estimate, not permission to remove files. Unique verified bytes count one recorded blob per category; unverified files do not invent unique-content totals.</p>
      <p>Similar and low-resolution candidates use current indexed comparison evidence, not a fresh scan or every possible photo pair. Rejected current pairs and byte-identical copies are excluded; low-resolution counts include only the smaller endpoint of a resized/recompressed suggestion. Candidate payload bytes are recorded sizes, never estimated savings. Unanalyzed or stale evidence does not prove photos are dissimilar.</p>
      <h4>Per-year breakdown</h4>
      <p>Years use the owning photo's effective capture-date precision and UTC projection, matching Timeline. Unknown dates remain explicit. Each additive all-years metric reconciles to the sum of its year buckets.</p>
      <label>Per-year category<select bind:value={yearCategory}>{#each view.data.categories as row}<option value={row.id}>{row.label}</option>{/each}</select></label>
      <div class="table-scroll"><table>
        <caption>All capture years, including Unknown</caption>
        <thead><tr><th scope="col">Year</th><th scope="col">Photos</th><th scope="col">File instances</th><th scope="col">Known payload bytes</th><th scope="col">Unique verified bytes</th><th scope="col">Duplicate groups</th><th scope="col">Potential redundant bytes</th><th scope="col">Unknown sizes</th><th scope="col">Missing</th><th scope="col">Offline</th></tr></thead>
        <tbody>{#each view.data.years as year}{#each year.categories.filter(row=>row.id===yearCategory) as row}
          <tr><th scope="row"><button onclick={()=>void model.selectYear(year.year)}>{statisticsYear(year.year)}</button></th><td>{formatStatisticCount(row.photos)}</td><td>{formatStatisticCount(row.files)}</td><td>{formatStatisticBytes(row.bytes)}</td><td>{formatStatisticBytes(row.uniqueBytes)}</td><td>{formatStatisticCount(row.duplicateGroups)}</td><td>{formatStatisticBytes(row.redundantBytes)}</td><td>{formatStatisticCount(row.unknownSizes)}</td><td>{formatStatisticCount(row.missing)}</td><td>{formatStatisticCount(row.offline)}</td></tr>
        {/each}{/each}</tbody>
      </table></div>
      <h4>Google Drive accounting</h4>
      <p>{view.data.drive.configured?'Drive is configured.':'Drive is not configured.'} {view.data.drive.connected?'A connection is recorded.':'No connection is recorded.'} Enabled selections: {formatStatisticCount(view.data.drive.enabledSelections)}; disabled selections: {formatStatisticCount(view.data.drive.disabledSelections)}. Last recorded selection verification (including disabled history): {statisticsTime(view.data.drive.lastVerifiedAt)}.</p>
      <p>Selected files are active managed JPEG, ORF, PNG or TIFF instances up to 128 MiB under enabled, consented selections; selection counts can also include records without eligible files. Verified in sync requires both matching payload and required approved metadata at the last successful reconciliation. Disabled selections do not count as selected. Partial, pending, conflicted and failed states are not fully synchronized; contributing records disclose their reasons. Connection and verification timestamps are recorded state, not a live provider probe. Credentials, account identifiers and private folder bindings are not part of this public overview.</p>
      <h4>Auxiliary storage - separate from photo payloads</h4>
      <div class="table-scroll"><table>
        <caption>Known recorded auxiliary storage; not Google Drive quota or revision usage</caption>
        <thead><tr><th scope="col">Category</th><th scope="col">Observation state</th><th scope="col">Files</th><th scope="col">Known bytes</th><th scope="col">Observed</th><th scope="col">Scope and limitations</th></tr></thead>
        <tbody>{#each view.data.auxiliary as row}
          <tr><th scope="row">{row.label}</th><td>{row.state}</td><td>{row.state==='observed'||row.state==='incomplete'?formatStatisticCount(row.files):'Unknown'}</td><td>{row.state==='observed'||row.state==='incomplete'?formatStatisticBytes(row.bytes):'Unknown'}</td><td>{statisticsTime(row.updatedAt)}</td><td>{row.note}</td></tr>
        {/each}</tbody>
      </table></div>
      <p>Incomplete auxiliary observations are known subtotals, not complete storage usage. Unavailable and unobserved storage remains unknown rather than being reported as zero.</p>
      {#each view.data.notes as note}<p>{note}</p>{/each}
      {#if view.category}
        <section class="records" aria-label="Contributing file instances" aria-busy={view.recordLoading}>
          <h4>Contributing files - {view.data.categories.find(row=>row.id===view.category)?.label}, {view.year==='all'?'all years':statisticsYear(view.year)}</h4>
          <p>Snapshot {view.data.generation}; page {view.page+1}. Only this bounded page is held in memory. File bytes are recorded observations; opening a photo uses current authorization and availability.</p>
          <button onclick={()=>model.closeRecords()}>Close contributing files</button>
          {#if view.recordLoading}<p role="status">Loading exact contributors...</p>{/if}
          {#if view.recordError}<p role="alert">{view.recordError}</p>{/if}
          {#if view.recordStale}<button onclick={()=>void model.refresh()}>Refresh snapshot before reopening files</button>{/if}
          <div class="table-scroll"><table>
            <caption>{view.records.length} file instances on this page</caption>
            <thead><tr><th scope="col">Photo / file</th><th scope="col">Year</th><th scope="col">Storage kind</th><th scope="col">Availability</th><th scope="col">Recorded bytes</th><th scope="col">Verified content / reason</th><th scope="col">Allocated unique bytes</th><th scope="col">Allocated duplicate groups</th><th scope="col">Potential redundant bytes</th><th scope="col">Open</th></tr></thead>
            <tbody>{#each view.records as row}
              <tr data-statistics-record data-photo-id={row.photoId} data-file-id={row.fileId} data-bytes={row.bytes}>
                <th scope="row">{row.title}<small>Photo {row.photoId}; file {row.fileId}</small></th><td>{statisticsYear(row.year)}</td><td>{row.kind}</td><td>{row.status}</td><td>{row.unknownSize?'Unknown size':formatStatisticBytes(row.bytes)}</td>
                <td>{row.hash||'Not fully hashed'}{#if row.redundant}<strong>Nonkeeper instance</strong>{/if}{#if row.reason}<p>{row.reason}</p>{/if}</td>
                <td>{formatStatisticBytes(row.uniqueBytes)}</td><td>{formatStatisticCount(row.duplicateGroups)}</td><td>{formatStatisticBytes(row.redundantBytes)}</td>
                <td><button data-statistics-open-photo disabled={!canOpenPhoto} onclick={()=>onopen(row.photoId,row.fileId)}>Open photo</button></td>
              </tr>
            {/each}</tbody>
          </table></div>
          <button disabled={view.recordLoading||view.recordStale||view.page===0} onclick={()=>void model.previousPage()}>Previous files</button>
          <button disabled={view.recordLoading||view.recordStale||!view.nextCursor} onclick={()=>void model.nextPage()}>Next files</button>
        </section>
      {/if}
    {/if}
  {/if}
</section>

<style>
  .statistics { min-width:0 }
  .toolbar { display:flex;gap:.75rem;flex-wrap:wrap;align-items:center }
  .table-scroll { overflow:auto;margin:.75rem 0 }
  table { border-collapse:collapse;width:100%;font-variant-numeric:tabular-nums }
  caption { text-align:left;font-weight:600;padding:.5rem 0 }
  th,td { text-align:left;vertical-align:top;padding:.5rem;border-bottom:1px solid #8885 }
  small,strong { display:block;margin-top:.25rem }
  .records { border-top:2px solid #8885;margin-top:1.5rem;padding-top:1rem }
  select { margin-left:.5rem }
</style>
