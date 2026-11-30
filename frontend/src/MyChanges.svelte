<script lang="ts">
  import { onDestroy } from 'svelte';
  import { APIError, type ChangeFilters, type ChangeKind, type ChangesPage, type Client, type LibraryChange } from './api';

  let { client, revision, active, onfailure }: {
    client: Client; revision: number; active: boolean; onfailure: (cause: unknown) => void;
  } = $props();

  let kind = $state<ChangeKind | ''>('');
  let photo = $state('');
  let target = $state('');
  let filters = $state.raw<ChangeFilters>({});
  let before = $state('');
  let page = $state.raw<ChangesPage | null>(null);
  let reload = $state(0);
  let loading = $state(false);
  let busy = $state(false);
  let loadError = $state('');
  let actionError = $state('');
  let outcome = $state('');
  let destroyed = false;
  const kinds = { label: 'Label', album: 'Album', title: 'Title' };
  onDestroy(() => { destroyed = true; });

  function authFailure(cause: unknown): void {
    if (cause instanceof APIError && cause.status === 401 && cause.code === 'unauthenticated') onfailure(cause);
  }

  $effect(() => {
    revision;
    reload;
    if (!active || !client.canEdit || busy) return;
    let current = true;
    loading = true;
    loadError = '';
    void client.changes(before, filters).then(result => {
      if (!current || destroyed) return;
      page = result;
      loading = false;
    }, cause => {
      if (!current || destroyed) return;
      loadError = cause instanceof Error ? cause.message : String(cause);
      loading = false;
      authFailure(cause);
    });
    return () => { current = false; };
  });

  function refresh(): void {
    client.invalidateReads();
    loading = true;
    reload++;
  }

  function showPage(cursor: string): void {
    if (loading || busy || before === cursor) return;
    page = null;
    before = cursor;
    loading = true;
  }

  function applyFilters(): void {
    if (busy) return;
    page = null;
    before = '';
    filters = { kind, photo: photo.trim(), target: target.trim() };
    loading = true;
  }

  function clearFilters(): void {
    kind = ''; photo = ''; target = '';
    applyFilters();
  }

  function actionLabel(direction: LibraryChange['direction']): string {
    return direction === 'undo' ? 'Undo' : 'Redo';
  }

  async function replay(change: LibraryChange): Promise<void> {
    const { id, direction, version } = change;
    if (!active || !client.canEdit || !direction || busy || loading || loadError) return;
    const label = actionLabel(direction);
    busy = true;
    actionError = '';
    outcome = '';
    try {
      const { changed, skipped } = await client.replayChange({ id, direction, version });
      if (!destroyed) outcome = `${label}: ${changed} changed, ${skipped} skipped.`;
    } catch (cause) {
      if (!destroyed) {
        authFailure(cause);
        const detail = cause instanceof Error ? cause.message : String(cause);
        actionError = cause instanceof APIError && cause.status === 409
          ? `${label} could not use this version. Review the refreshed history before trying again. ${detail}`
          : `${label} could not be confirmed. Review the refreshed history before trying again. ${detail}`;
      }
    } finally {
      // Only a fresh GET may supply the next direction and version, even after an ambiguous failure.
      if (!destroyed) {
        refresh();
        busy = false;
      }
    }
  }

  function displayTime(value: string): string {
    const date = /^[0-9]+$/.test(value) ? new Date(Number(value) * 1000) : new Date(value);
    return Number.isFinite(date.getTime()) ? date.toLocaleString() : value || 'Time unavailable';
  }
</script>

{#if client.canEdit}
  <section aria-labelledby="my-changes-heading" data-my-changes>
    <h3 id="my-changes-heading" tabindex="-1">My changes</h3>
    <p>Review your label, album, and title changes. Undo or redo is available only when the history offers it. Items that can no longer be changed may be skipped.</p>
    <form class="filters" aria-label="Filter my changes" onsubmit={event => { event.preventDefault(); applyFilters(); }}>
      <label>Change type
        <select bind:value={kind} disabled={busy}>
          <option value="">All changes</option>
          <option value="label">Labels</option>
          <option value="album">Albums</option>
          <option value="title">Titles</option>
        </select>
      </label>
      <label>Photo ID <input type="text" bind:value={photo} disabled={busy} /></label>
      <label>Album or label ID <input type="text" bind:value={target} disabled={busy} /></label>
      <button type="submit" disabled={busy}>Apply filters</button>
      <button type="button" disabled={busy} onclick={clearFilters}>Clear filters</button>
    </form>

    <nav class="pagination" aria-label="My changes pages">
      <button type="button" disabled={busy || loading || !before} onclick={() => showPage('')}>Latest changes</button>
      <button type="button" disabled={busy || loading || !!loadError || !page?.next || page.next === before} onclick={() => { if (page?.next) showPage(page.next); }}>Older changes</button>
      <button type="button" disabled={busy || loading} onclick={refresh}>{loadError ? 'Retry loading' : 'Refresh changes'}</button>
    </nav>
    {#if loadError}<p role="alert">Could not load changes: {loadError}{page ? ' The results below may be out of date.' : ''}</p>{/if}
    {#if actionError}<p role="alert">{actionError}</p>{/if}
    <p role="status">{busy ? 'Applying change…' : outcome}</p>
    <p role="status">
      {#if loading}Loading changes…
      {:else if !loadError && page}
        {#if !page.changes.length}No changes match this page and filters.
        {:else}Showing {page.changes.length} {before ? 'older' : 'latest'} {page.changes.length === 1 ? 'change' : 'changes'}.
        {/if}
      {/if}
    </p>
    {#if page?.changes.length}
      <ul class="changes" aria-label="Recorded changes">
        {#each page.changes as change (change.id)}
          <li>
            <strong>{change.summary}</strong>
            <span>{Object.hasOwn(kinds, change.kind) ? kinds[change.kind as ChangeKind] : change.kind} · {displayTime(change.createdAt)} · {change.count} {change.count === 1 ? 'item' : 'items'}</span>
            {#if change.direction}
              <button type="button" aria-label={`${actionLabel(change.direction)}: ${change.summary}`}
                aria-disabled={busy || loading || !!loadError} onclick={() => void replay(change)}>{actionLabel(change.direction)}</button>
            {:else}
              <span>No undo or redo available</span>
            {/if}
          </li>
        {/each}
      </ul>
    {/if}
  </section>
{/if}

<style>
  .filters, .pagination { display: flex; flex-wrap: wrap; align-items: end; gap: .5rem; }
  .pagination { margin-block-start: .75rem; }
  label { display: grid; gap: .25rem; }
  .changes { display: grid; gap: .5rem; list-style: none; padding: 0; }
  .changes li { display: grid; justify-items: start; gap: .25rem; border-top: 1px solid var(--line); padding-block: .5rem; overflow-wrap: anywhere; }
  button[aria-disabled='true'] { opacity: .6; cursor: not-allowed; }
</style>
