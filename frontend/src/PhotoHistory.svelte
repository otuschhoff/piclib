<script lang="ts">
  import {type Client, type HistorySide, type PhotoHistoryEvent} from './api';
  import {changeFailure, changeOutcome} from './changeHistory';

  let {client, photo, photoRevision, revision, blocked, onrestore, onbusy}: {
    client: Client; photo: string; photoRevision: string; revision: number; blocked: boolean;
    onrestore: (id: string) => void;
    onbusy: (busy: boolean) => void;
  } = $props();
  let open = $state(false), events = $state<PhotoHistoryEvent[]>([]), next = $state('');
  let loading = $state(false), restoring = $state(false), error = $state(''), notice = $state('');
  let generation = 0;
  const readable = $derived(['owner', 'editor', 'viewer'].includes(client.accessRole));

  $effect(() => {
    // Drop pages from any older catalog snapshot or permission scope.
    void revision; void photoRevision; void client.principalId; void client.accessRole;
    if (open && readable) void load();
    return () => { generation++; };
  });

  async function load(cursor = '', clearError = true) {
    const request = ++generation;
    loading = true;
    if (!cursor) { events = []; next = ''; }
    if (clearError) error = '';
    try {
      const page = await client.photoHistory(photo, cursor);
      if (request !== generation) return;
      const known = new Set(events.map(event => event.id));
      events = [...events, ...page.events.filter(event => !known.has(event.id))];
      next = page.next === cursor ? '' : page.next;
    } catch (cause) {
      if (request === generation && !error) error = changeFailure(cause);
    } finally {
      if (request === generation) loading = false;
    }
  }

  async function restore(event: PhotoHistoryEvent, side: HistorySide) {
    if (!canRestore(event) || blocked || loading || restoring) return;
    restoring = true; error = ''; notice = '';
    onbusy(true);
    const id = photo, actor = client.principalId;
    try {
      const receipt = await client.restorePhotoHistory(id, event.id, side, photoRevision);
      if (client.principalId !== actor) return;
      notice = changeOutcome(`Restore ${event.kind}`, receipt);
      onrestore(id);
    } catch (cause) {
      if (client.principalId === actor) error = changeFailure(cause);
    } finally {
      restoring = false;
      onbusy(false);
    }
  }
  function canRestore(event:PhotoHistoryEvent):boolean {
    return event.canRestore && (event.kind==='description' && readable || event.kind==='title' && client.canEdit);
  }
</script>

{#if readable}
  <details data-photo-history ontoggle={event => open = event.currentTarget.open}>
    <summary data-photo-history-toggle>History</summary>
    <p>Restore an earlier or later description here. Owners and editors can also restore version titles.</p>
    {#if blocked}<p>Finish any unsaved edits or active changes before restoring.</p>{/if}
    {#if notice}<p data-photo-history-result role="status">{notice}</p>{/if}
    {#if error}<p role="alert">{error}</p><button disabled={loading || restoring} onclick={() => void load()}>Reload history</button>{/if}
    {#if loading}<p role="status">Loading photo history…</p>
    {:else if open && !error && !events.length}<p>No recorded changes for this photo.</p>{/if}
    {#if events.length}
      <ol>
        {#each events as event (event.id)}
          <li data-photo-history-event={event.id} data-history-kind={event.kind}>
            <p><strong>{event.summary}</strong> {event.direction === 'undo' ? '· Undo' : event.direction === 'redo' ? '· Redo' : ''}</p>
            <p><time datetime={event.createdAt}>{event.createdAt}</time>{event.actor ? ` · ${event.actor}` : ''}</p>
            {#if event.kind === 'title' || event.kind === 'description' || event.before || event.after}
              <dl><dt>Before</dt><dd>{event.before || '(empty)'}</dd><dt>After</dt><dd>{event.after || '(empty)'}</dd></dl>
            {/if}
            {#if canRestore(event)}
              <div class="history-actions">
                <button data-restore-title={event.kind==='title'?'before':undefined} data-restore-description={event.kind==='description'?'before':undefined}
                  disabled={blocked || loading || restoring} onclick={() => void restore(event, 'before')}>Restore {event.kind} before</button>
                <button data-restore-title={event.kind==='title'?'after':undefined} data-restore-description={event.kind==='description'?'after':undefined}
                  disabled={blocked || loading || restoring} onclick={() => void restore(event, 'after')}>Restore {event.kind} after</button>
              </div>
            {/if}
          </li>
        {/each}
      </ol>
    {/if}
    {#if next}<button disabled={loading || restoring} onclick={() => void load(next)}>Load older changes</button>{/if}
  </details>
{/if}

<style>
  ol { padding-inline-start: 1.4rem; }
  li + li { margin-block-start: 0.9rem; }
  dd { margin-inline-start: 0; white-space: pre-wrap; overflow-wrap: anywhere; }
  .history-actions { display: flex; flex-wrap: wrap; gap: 0.35rem; }
</style>
