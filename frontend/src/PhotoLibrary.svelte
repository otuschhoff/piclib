<script lang="ts">
  import { onMount, tick, untrack } from 'svelte';
  import { request } from './api';
  import { anchoredTop, ImagePool, layout, percentile, photoPage, prototypeInfo, selectionIDs } from './grid';
  import type { GridReport, Photo, PhotoPage, PrototypeInfo } from './grid';

  let { role, csrf, revision, initial, canEdit = true }: { role: string; csrf: string; revision: number; initial: PrototypeInfo; canEdit?: boolean } = $props();
  const startup = untrack(() => initial);
  let info = $state(startup);
  let query = $state('');
  let filter = $state('');
  let scope = $state('all');
  let view = $state('Grid');
  let fit = $state(true);
  let size = $state(160);
  let width = $state(1000);
  let height = $state(550);
  let top = $state(0);
  let total = $state(startup.count);
  let viewport: HTMLDivElement;
  let fileInput = $state<HTMLInputElement>();
  let pages = $state<Record<number, PhotoPage>>({});
  let pageErrors = $state<Record<number, string>>({});
  let selected = $state(new Set<string>());
  let anchor = '';
  let focused = $state('');
  let message = $state('');
  let error = $state('');
  let poolRevision = $state(0);
  let viewer = $state<Photo | null>(null);
  let version = $state(1);
  let stack = $state<Photo | null>(null);
  let report = $state<GridReport | null>(null);
  let measuring = $state(false);
  let gateStage = $state('');
  let warmWall = $state(false);
  let warmKeys = $state<string[]>([]);
  let testWidth = $state(0);
  const inflight = new Map<number, AbortController>();
  const cursors = new Map<number, string>();
  let generation = 0;
  let awaitingFirstPage = true;
  let maxPages = 0;
  let maxCachedPages = 0;
  let maxCells = 0;
  let cellLimit = 0;
  let initialized = false;
  let lastCheckpoint = '';
  let debounce: ReturnType<typeof setTimeout>;
  let selectionWork = Promise.resolve();
  let commandWork: Promise<unknown> = Promise.resolve();
  let savedPosition: Record<string, number> = {};
  const pool = new ImagePool(() => { poolRevision++; },fetch,undefined,10000,6);
  const geometry = $derived(layout(total, width, height, size, top, view === 'List'));
  const rows = $derived(Array.from({ length: Math.max(0, geometry.last - geometry.first) }, (_, i) => geometry.first + i));
  const visible = $derived.by(() => {
    const photos: Photo[] = [];
    for (let i = geometry.start; i < geometry.end; i++) {
      const p = pages[Math.floor(i / 200) * 200]?.items[i % 200];
      if (p) photos.push(p);
    }
    return photos;
  });
  function mediaKey(p: Photo, v = 1, edge = 320) { return `${p.id}/${v}/${edge}`; }
  function media(key: string) { void poolRevision; return pool.get(key); }
  function fail(cause: unknown) { error = cause instanceof Error ? cause.message : String(cause); }
  function post(path: string, body: object = {}) {
    const send = () => request('prototype/' + path, 'POST', body, csrf);
    const pending = commandWork.then(send, send);
    commandWork = pending;
    return pending;
  }

  function updatePages(): void {
    const needed: number[] = [];
    if (awaitingFirstPage) needed.push(0);
    else for (let at = Math.floor(geometry.start / 200) * 200; at < geometry.end; at += 200) needed.push(at);
    for (const [at, controller] of inflight) if (!needed.includes(at)) controller.abort();
    for (const at of needed) {
      if (inflight.size >= 2) break;
      if (pages[at] || pageErrors[at] || inflight.has(at)) continue;
      const controller = new AbortController();
      let timedOut = false;
      const timer = setTimeout(() => { if (!controller.signal.aborted) { timedOut = true; controller.abort(); } }, 10000);
      const epoch = generation;
      pool.setPaused(true);
      inflight.set(at, controller);
      maxPages = Math.max(maxPages, inflight.size);
      const cursor = cursors.get(at);
      const params = new URLSearchParams({ q: filter, scope, ...(cursor ? { cursor } : { at: String(at) }) });
      void fetch('/api/v1/prototype/photos?' + params, { signal: controller.signal, credentials: 'same-origin' })
        .then(async (response) => {
          const data: unknown = await response.json();
          if (epoch !== generation || controller.signal.aborted) return;
          if (response.status === 409 && cursor) { cursors.clear(); message = 'Library updated; refreshing expired cursor'; return; }
          if (!response.ok) throw new Error(`Photo page HTTP ${response.status}: ${JSON.stringify(data)}`);
          const page = photoPage(data);
          if (page.offset !== at) throw new Error('Photo page offset mismatch');
          total = page.total;
          if (awaitingFirstPage && at === 0) {
            awaitingFirstPage = false;
            const next = layout(total, width, height, size, top, view === 'List');
            top = Math.min(top, Math.max(0, next.height - height));
            viewport.scrollTop = top;
          }
          const next = { ...pages, [at]: page };
          const keys = Object.keys(next).map(Number).sort((a, b) => Math.abs(a - geometry.start) - Math.abs(b - geometry.start));
          for (const key of keys.slice(6)) delete next[key];
          pages = next;
          maxCachedPages = Math.max(maxCachedPages, Object.keys(pages).length);
          if (page.next) cursors.set(at + 200, page.next);
          if (cursors.size > 16) cursors.delete(cursors.keys().next().value!);
        })
        .catch((cause: unknown) => {
          if (epoch === generation && (!controller.signal.aborted || timedOut)) { const failure = timedOut ? new Error('Photo page request timed out') : cause; pageErrors = { ...pageErrors, [at]: String(failure) }; fail(failure); }
        })
        .finally(() => { clearTimeout(timer); if (inflight.get(at) === controller) inflight.delete(at); if (initialized) updatePages(); });
    }
    pool.setPaused(inflight.size>0);
  }
  async function refresh(reset = false): Promise<void> {
    generation++;
    awaitingFirstPage = true;
    for (const controller of inflight.values()) controller.abort();
    cursors.clear();
    pages = {};
    pageErrors = {};
    if (reset) { total = info.count; top = 0; if (viewport) viewport.scrollTop = 0; anchor = ''; }
    info = prototypeInfo(await request('prototype'));
    if (scope === 'album') total = info.album;
    await tick();
    updatePages();
  }
  $effect(() => { void geometry.start; void geometry.end; void pages; updatePages(); });
  $effect(() => {
    const keys = warmWall ? [...warmKeys] : visible.map((p) => mediaKey(p));
    if (viewer) keys.push(mediaKey(viewer, version, 1024));
    if (stack) for (let v = 1; v <= stack.versions; v++) keys.push(mediaKey(stack, v));
    pool.want(keys);
  });
  $effect(() => {
    void revision;
    if (initialized) void refresh().catch(fail);
  });
  $effect(() => {
    const stage = gateStage;
    if (initialized && info.smoke && stage && stage !== lastCheckpoint) { lastCheckpoint = stage; void post('checkpoint', { stage }).catch(fail); }
  });
  $effect(() => {
    clearTimeout(debounce);
    const q = query;
    debounce = setTimeout(() => { if (filter !== q) { filter = q; void refresh(true).catch(fail); } }, 180);
  });
  async function resize(nextWidth: number, nextHeight: number) {
    const index = Math.floor(top / geometry.rowHeight) * geometry.columns;
    const fraction = (top % geometry.rowHeight) / geometry.rowHeight;
    width = Math.max(200, nextWidth); height = Math.max(200, nextHeight);
    await tick();
    const next = layout(total, width, height, size, top, view === 'List');
    top = anchoredTop(index, fraction, next.columns, next.rowHeight);
    if (viewport) viewport.scrollTop = top;
  }
  async function changeSize(nextSize: number) {
    const index = Math.floor(top / geometry.rowHeight) * geometry.columns;
    const fraction = (top % geometry.rowHeight) / geometry.rowHeight;
    size = nextSize;
    await tick();
    top = anchoredTop(index, fraction, geometry.columns, geometry.rowHeight);
    viewport.scrollTop = top;
  }
  async function changeView(nextView: string) {
    savedPosition[view + ':' + scope + ':' + filter] = top;
    view = nextView;
    await tick();
    top = savedPosition[view + ':' + scope + ':' + filter] ?? 0;
    viewport.scrollTop = top;
  }
  async function changeScope(nextScope: string) {
    savedPosition[view + ':' + scope + ':' + filter] = top;
    scope = nextScope;
    await refresh(true);
    await waitFor(() => Boolean(pages[0]) || total === 0);
    if (scope !== nextScope) return;
    top = Math.min(savedPosition[view + ':' + scope + ':' + filter] ?? 0, Math.max(0, geometry.height - height));
    viewport.scrollTop = top;
  }
  function queueSelection(input: object) {
    selectionWork = selectionWork.then(async () => { selected = selectionIDs(await post('selection', input)); }).catch(fail);
    return selectionWork;
  }
  function select(photo: Photo, event: { shiftKey: boolean; metaKey: boolean; ctrlKey: boolean }) {
    const from = anchor;
    const op = event.shiftKey && from ? 'range' : event.metaKey || event.ctrlKey ? 'toggle' : 'replace';
    if (op !== 'range') anchor = photo.id;
    focused = photo.id;
    return queueSelection({ op, from, to: photo.id, query: filter, scope, add: event.metaKey || event.ctrlKey });
  }
  async function addAlbum(id = '') { if (!canEdit) return; await selectionWork; info = prototypeInfo(await post('album', { id })); message = info.intent; await refresh(); }
  async function files(names: string[]) { if (!canEdit) return; info = prototypeInfo(await post('files', { names })); message = info.intent; }
  function chooseFiles() {
    if (!canEdit) return;
    if (role === 'desktop') void post('choose').catch(fail);
    else fileInput?.click();
  }
  async function drop(event: DragEvent, album: boolean) {
    event.preventDefault();
    if (!canEdit) return;
    const data = event.dataTransfer;
    if (!data) return;
    const id = data.getData('application/x-piclib-fixture');
    try {
      if (id && album) await addAlbum(id);
      else if (data.files.length) await files(Array.from(data.files, (file) => file.name));
      else throw new Error('Drop fixture photos onto Review album, or drop files for a names-only intent');
    } catch (cause) { fail(cause); }
  }
  async function closeViewer() {
    const id = viewer?.id ?? stack?.id ?? focused;
    viewer = null; stack = null;
    await tick();
    viewport.querySelector<HTMLButtonElement>(`[data-photo-id="${id}"]`)?.focus({ preventScroll: true });
  }
  async function focusIndex(index: number) {
    index = Math.max(0, Math.min(total - 1, index));
    const row = Math.floor(index / geometry.columns);
    if (row * geometry.rowHeight < top || (row + 1) * geometry.rowHeight > top + height) {
      top = row * geometry.rowHeight; viewport.scrollTop = top;
    }
    await waitFor(() => Boolean(pages[Math.floor(index / 200) * 200]?.items[index % 200]));
    const photo = pages[Math.floor(index / 200) * 200]!.items[index % 200]!;
    focused = photo.id;
    await tick();
    viewport.querySelector<HTMLButtonElement>(`[data-photo-id="${photo.id}"]`)?.focus({ preventScroll: true });
    return photo;
  }
  async function keyboard(event: KeyboardEvent) {
    if (event.altKey && event.key.toLowerCase() === 'o') { event.preventDefault(); chooseFiles(); return; }
    if (event.altKey && event.key.toLowerCase() === 'a') { event.preventDefault(); await addAlbum(); return; }
    if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'a') {
      event.preventDefault(); await queueSelection({ op: 'all', query: filter, scope }); return;
    }
    const current = visible.find((p) => p.id === focused) ?? visible[0];
    const index = current ? Object.values(pages).find((p) => p.items.some((v) => v.id === current.id))!.offset + Object.values(pages).find((p) => p.items.some((v) => v.id === current.id))!.items.findIndex((v) => v.id === current.id) : geometry.start;
    const delta = ({ ArrowRight: 1, ArrowLeft: -1, ArrowDown: geometry.columns, ArrowUp: -geometry.columns } as Record<string, number>)[event.key];
    if (delta !== undefined || event.key === 'Home' || event.key === 'End') {
      event.preventDefault();
      const photo = await focusIndex(event.key === 'Home' ? 0 : event.key === 'End' ? total - 1 : index + delta!);
      if (event.shiftKey) await select(photo, event);
    } else if (event.key === 'Enter' && current) { event.preventDefault(); version = 1; viewer = current; }
    else if (event.key === ' ' && current) { event.preventDefault(); await select(current, event); }
  }
  function modal(node: HTMLDialogElement) { node.showModal(); }
  async function bounded<T>(work: Promise<T>, label: string, milliseconds = 5000): Promise<T> {
    let timer: ReturnType<typeof setTimeout> | undefined;
    try { return await Promise.race([work, new Promise<never>((_, reject) => { timer = setTimeout(() => reject(new Error(`${label} stalled; keep the benchmark window visible`)), milliseconds); })]); }
    finally { if (timer !== undefined) clearTimeout(timer); }
  }
  function nextFrame() { return bounded(new Promise<number>((resolve) => requestAnimationFrame(resolve)), 'Animation frame', 2000); }
  async function waitFor(predicate: () => boolean, timeout = 10000) {
    const deadline = performance.now() + timeout;
    while (!predicate()) {
      if (performance.now() > deadline) throw new Error(`Grid operation timed out: ${gateStage || 'loading'}`);
      await new Promise((resolve) => setTimeout(resolve, 16));
    }
    await tick();
  }
  function ready() { return visible.length === geometry.end - geometry.start && visible.every((p) => Boolean(pool.get(mediaKey(p))?.url)); }
  function sampleBounds() {
    const mounted = viewport.querySelectorAll('.photo-cell').length;
    if (mounted > geometry.limit) throw new Error(`Mounted ${mounted} cells exceed viewport bound ${geometry.limit}`);
    const mountedRows = Array.from(viewport.querySelectorAll<HTMLElement>('.photo-row'));
    for (let i = 0; i < mountedRows.length; i++) {
      const rect = mountedRows[i]!.getBoundingClientRect();
      if (Math.abs(rect.height - geometry.rowHeight) > .5 || (i > 0 && Math.abs(rect.top - mountedRows[i-1]!.getBoundingClientRect().bottom) > .5)) throw new Error('Virtual rows contain a gap or overlap');
    }
    maxCells = Math.max(maxCells, mounted);
    cellLimit = Math.max(cellLimit, geometry.limit);
  }
  async function runGate() {
    if (measuring) return;
    measuring = true; report = null; error = '';
    const result: GridReport = { count: info.count, engine: navigator.userAgent, warmP95: 0, frameP95: 0, warmSamples: 0, frames: 0, maxCells: 0, cellLimit: 0, maxImages: 0, maxPages: 0, maxCachedImages: 0, maxCachedPages: 0, cancelled: 0, interactions: false, error: '', updates: 0, invalidations: 0, warmVisible: 0 };
    try {
      gateStage = 'initial images'; filter = ''; query = ''; scope = 'all'; view = 'Grid';
      await refresh(true); await waitFor(ready); sampleBounds();
      gateStage = 'cross-page selection'; const first = await focusIndex(0);
      await select(first, { shiftKey: false, metaKey: false, ctrlKey: false });
      const far = await focusIndex(1200);
      await select(far, { shiftKey: true, metaKey: false, ctrlKey: false });
      if (selected.size !== 1201 || !selected.has(first.id) || !selected.has(far.id)) throw new Error('Cross-page stable-ID range selection failed');
      const before = Math.floor(top / geometry.rowHeight) * geometry.columns;
      await changeSize(112);
      sampleBounds();
      if (!(geometry.start <= before && before < geometry.end)) throw new Error('Thumbnail resize lost the visible anchor');
      await waitFor(ready);
      document.querySelector<HTMLButtonElement>('[data-fit-toggle]')!.click(); await tick();
      if (viewport.querySelector<HTMLImageElement>('img')?.style.objectFit !== 'cover') throw new Error('Square crop mode did not reach actual images');
      sampleBounds();
      document.querySelector<HTMLButtonElement>('[data-fit-toggle]')!.click(); await tick();
      gateStage = 'resize'; testWidth = 640; await new Promise((r) => setTimeout(r, 80));
      await waitFor(ready);
      sampleBounds();
      testWidth = 0; await new Promise((r) => setTimeout(r, 80));
      await focusIndex(1200);
      gateStage = 'keyboard and viewer';
      viewport.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowLeft', bubbles: true }));
      await waitFor(() => focused !== far.id);
      viewport.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true }));
      await waitFor(() => focused === far.id);
      viewport.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
      await waitFor(() => viewer?.id === far.id);
      await waitFor(() => Boolean(pool.get(mediaKey(far, 1, 1024))?.url));
      await closeViewer();
      if (document.activeElement?.getAttribute('data-photo-id') !== far.id) throw new Error('Viewer did not restore stable-ID focus');
      gateStage = 'view state'; const position = top;
      await changeView('List'); await waitFor(ready);
      await changeView('Grid'); await waitFor(ready);
      if (Math.abs(top - position) > 2 || !selected.has(first.id)) throw new Error('View navigation lost state');
      gateStage = 'version stack'; await focusIndex(0); stack = first;
      await waitFor(() => [1,2,3].every((v) => Boolean(pool.get(mediaKey(first,v))?.url)));
      await closeViewer();
      gateStage = 'album drop'; const transfer = new DataTransfer();
      transfer.setData('application/x-piclib-fixture', first.id);
      document.querySelector('[data-album-drop]')!.dispatchEvent(new DragEvent('drop', { bubbles: true, cancelable: true, dataTransfer: transfer }));
      await waitFor(() => info.album === 1201);
      const allPosition = top;
      await changeScope('album'); await waitFor(ready);
      await changeScope('all'); await waitFor(ready);
      if (Math.abs(top - allPosition) > 2 || !selected.has(first.id)) throw new Error('Scope navigation lost state');
      gateStage = 'external drop'; const external = new DataTransfer();
      external.items.add(new File(['prototype only'], 'fixture-drop.orf', { type: 'application/octet-stream' }));
      viewport.dispatchEvent(new DragEvent('drop', { bubbles: true, cancelable: true, dataTransfer: external }));
      await waitFor(() => message.includes('filenames acknowledged'));
      gateStage = 'search'; query = 'Mountain'; await waitFor(() => filter === 'Mountain'); await waitFor(ready);
      if (!visible.every((p) => p.title.startsWith('Mountain')) || !selected.has(first.id)) throw new Error('Search lost state or showed stale results');
      query = 'no-such-fixture'; await waitFor(() => filter === 'no-such-fixture' && total === 0);
      if (viewport.querySelectorAll('.photo-cell').length !== 0 || !selected.has(first.id)) throw new Error('Empty query lost selection or retained stale cells');
      query = ''; await waitFor(() => filter === ''); await waitFor(ready);
      result.interactions = true;
      gateStage = '100 cached visible thumbnails'; warmKeys = Array.from({ length: 100 }, (_, i) => `f${(i+1).toString(36)}/1/320`);
      warmWall = true;
      await waitFor(() => warmKeys.every((key) => Boolean(pool.get(key)?.url)));
      const warm: number[] = [];
      for (let i = 0; i < 5; i++) {
        warmWall = false; await tick();
        const start = performance.now();
        warmWall = true; await tick();
        const images = Array.from(document.querySelectorAll<HTMLImageElement>('.warm-wall img'));
        const bounds = images.map(img => img.getBoundingClientRect());
        const clipped = bounds.find(r => r.width <= 0 || r.height <= 0 || r.top < 0 || r.bottom > innerHeight || r.left < 0 || r.right > innerWidth);
        if (images.length !== 100 || clipped) {
          const wall = document.querySelector('.warm-wall')?.getBoundingClientRect();
          throw new Error(`Warm sample must contain 100 actually visible images: ${JSON.stringify({mounted: images.length, viewport: `${innerWidth}x${innerHeight}`, wall, clipped})}`);
        }
        await bounded(Promise.all(images.map((img) => img.decode())), 'Cached image decode');
        await nextFrame(); await nextFrame();
        warm.push(performance.now()-start);
      }
      result.warmP95 = percentile(warm); result.warmSamples = warm.length;
      result.warmVisible = 100;
      gateStage = 'scroll with invalidations'; warmWall = false;
      await changeSize(160); await focusIndex(0); await waitFor(ready);
      const frames: number[] = [];
      const progressBefore = info.progress, revisionBefore = revision;
      const frameDeadline = performance.now() + 10000;
      let previous = await nextFrame();
      for (let i = 0; i < 200; i++) {
        if (i % 15 === 0) void post('tick').catch(fail);
        viewport.scrollTop = Math.min(geometry.height - height, i * 360);
        top = viewport.scrollTop;
        const now = await nextFrame();
        if (now > frameDeadline) throw new Error('Scroll sampling exceeded 10 seconds; benchmark must run in a foreground window');
        sampleBounds();
        frames.push(now - previous); previous = now;
      }
      result.frameP95 = percentile(frames); result.frames = frames.length;
      await waitFor(() => info.progress - progressBefore >= 10 && revision - revisionBefore >= 10);
      result.updates = info.progress - progressBefore; result.invalidations = revision - revisionBefore;
      gateStage = 'rapid scrolling'; for (const fraction of [.8,.1,.95,.05,.6]) { top = geometry.height*fraction; viewport.scrollTop = top; await nextFrame(); }
      await waitFor(ready);
      result.maxCells = maxCells; result.cellLimit = cellLimit; result.maxImages = pool.maxActive;
      result.maxPages = maxPages; result.maxCachedImages = pool.maxCached; result.maxCachedPages = maxCachedPages; result.cancelled = pool.cancelled;
      if (error) throw new Error(error);
    } catch (cause) { result.error = cause instanceof Error ? cause.message : String(cause); fail(cause); }
    report = result;
    try { await post('report', result); } catch (cause) { fail(cause); }
    measuring = false;
  }
  onMount(() => {
    const observer = new ResizeObserver((entries) => {
      const rect = entries[0]!.contentRect; void resize(rect.width, rect.height).catch(fail);
    });
    observer.observe(viewport);
    initialized = true;
    void refresh(true).then(() => { if (info.smoke && canEdit) void runGate(); }).catch(fail);
    return () => { initialized = false; clearTimeout(debounce); observer.disconnect(); pool.dispose(); for (const controller of inflight.values()) controller.abort(); };
  });
</script>

<header class="application-bar">
  <h1>Piclib</h1>
  <label><span>Global search</span><input type="search" bind:value={query} maxlength="200" placeholder="Search fixture titles or IDs" /></label>
  <span class="prototype-label">Photo-grid prototype · no production catalog</span>
</header>
<nav aria-label="Library views">
  {#each ['Grid','Timeline','List','Map','People','Folders','Compare'] as destination}
    <button disabled={!['Grid','List'].includes(destination)} aria-pressed={view === destination}
      title={['Grid','List'].includes(destination) ? destination : 'Not implemented in this prototype'}
      onclick={() => void changeView(destination).catch(fail)}>{destination}</button>
  {/each}
</nav>
<div class="library-shell">
  <aside aria-label="Prototype library">
    <h2>Library</h2>
    <button aria-pressed={scope === 'all'} onclick={() => void changeScope('all').catch(fail)}>All fixtures ({info.count.toLocaleString()})</button>
    <button data-album-drop aria-pressed={scope === 'album'} ondragover={(e) => e.preventDefault()} ondrop={(e) => void drop(e,true)}
      onclick={() => void changeScope('album').catch(fail)}>Review album ({info.album})</button>
    <p>Two licensed ORFs, six real-image crop variants, synthetic records. All album and selection state is memory-only.</p>
    <p>Analysis simulation: {info.progress} updates</p>
    {#if canEdit}<details><summary>Actions</summary>
      <button onclick={() => void addAlbum().catch(fail)} disabled={!selected.size}>Add selected to Review album (Alt+A)</button>
      <button onclick={chooseFiles}>Choose files (Alt+O)</button>
      <button onclick={() => void runGate()} disabled={measuring}>Run grid decision gate</button>
      {#if measuring}<p role="status">{gateStage}</p>{/if}
    </details>
    <input class="file-input" type="file" multiple accept="image/*,.orf" bind:this={fileInput} onchange={event => { const input = event.currentTarget; if (input.files?.length) void files(Array.from(input.files, (f) => f.name)).catch(fail); input.value = ''; }} />{/if}
  </aside>
  <div class="photo-workspace">
    <div class="grid-toolbar">
      <span role="status">{total.toLocaleString()} results · {selected.size.toLocaleString()} selected</span>
      <label>Thumbnail size<input type="range" min="72" max="280" step="8" value={size} oninput={(e) => void changeSize(Number(e.currentTarget.value))} /></label>
      <button data-fit-toggle aria-pressed={fit} onclick={() => fit = !fit}>{fit ? 'Fit aspect ratio' : 'Square crop'}</button>
      <button onclick={() => { anchor = ''; void queueSelection({op:'clear'}); }}>Clear selection</button>
    </div>
    <p class="grid-hint">Shift: range · Command/Ctrl: toggle · arrows/Home/End: navigate · Space: select · Enter: viewer · drop files for a names-only intent (max 20). No originals are served.</p>
    {#if error}<div role="alert">{error}<button onclick={() => { error = ''; pageErrors = {}; updatePages(); }}>Retry pages</button></div>{/if}
    {#if message}<p role="status">{message}</p>{/if}
    <div class="grid-viewport" class:list={view === 'List'} style:max-width={testWidth ? `${testWidth}px` : undefined}
      bind:this={viewport} role="grid" tabindex={visible.some((p) => p.id === focused) ? -1 : 0} aria-label="Fixture photo library" aria-rowcount={Math.ceil(total / geometry.columns)} aria-colcount={geometry.columns}
      onscroll={() => { top = viewport.scrollTop; }} onkeydown={(e) => void keyboard(e).catch(fail)}
      ondragover={(e) => e.preventDefault()} ondrop={(e) => void drop(e,false)} data-file-drop-target>
      <div class="grid-space" style:height={`${geometry.height}px`}>
        {#each rows as row (row)}
          <div role="row" aria-rowindex={row+1} class="photo-row" style:top={`${row*geometry.rowHeight}px`} style:height={`${geometry.rowHeight}px`} style:grid-template-columns={`repeat(${geometry.columns}, minmax(0,1fr))`}>
            {#each Array.from({ length: Math.min(geometry.columns, total-row*geometry.columns) }, (_, col) => row*geometry.columns+col) as index (index)}
              {@const photo = pages[Math.floor(index/200)*200]?.items[index%200]}
              <div role="gridcell" aria-colindex={index%geometry.columns+1} aria-selected={photo ? selected.has(photo.id) : false} class="photo-cell">
                {#if photo}
                  {@const image = media(mediaKey(photo))}
                  <button class="photo-button" data-photo-id={photo.id} tabindex={focused === photo.id ? 0 : -1}
                    draggable="true" ondragstart={(e) => e.dataTransfer?.setData('application/x-piclib-fixture',photo.id)}
                    onfocus={() => focused=photo.id} onclick={(e) => void select(photo,e)} ondblclick={() => { version=1;viewer=photo; }}
                    aria-label={`${photo.title}, ${photo.id}, ${photo.versions} versions`}>
                    <span class="thumbnail" style:height={`${view==='List'?70:size}px`}>
                      {#if image?.url}<img src={image.url} alt={photo.title} style:object-fit={fit?'contain':'cover'} />
                      {:else if image?.error}<span class="image-error">{image.error}</span>{:else}<span class="loading">Loading thumbnail...</span>{/if}
                    </span>
                    <span class="photo-caption">{photo.title}<small>{photo.id} · {photo.width}×{photo.height}</small></span>
                  </button>
                  {#if image?.error}<button class="retry-image" onclick={() => pool.retry(mediaKey(photo))}>Retry thumbnail</button>{/if}
                  {#if photo.versions>1}<button class="stack-badge" aria-label={`Expand ${photo.versions} versions of ${photo.id}`} onclick={() => stack=photo}>{photo.versions} versions</button>{/if}
                {:else}<span class="loading">{pageErrors[Math.floor(index/200)*200] ? 'Page failed - retry above' : 'Loading photo records...'}</span>{/if}
              </div>
            {/each}
          </div>
        {/each}
      </div>
      {#if total===0}<p class="empty-grid">No matching fixtures. Try another search or scope.</p>{/if}
    </div>
    {#if warmWall}
      <div class="warm-wall" aria-label="100 cached visible thumbnails">
        {#each warmKeys as key (key)}{#if media(key)?.url}<img src={media(key)!.url} alt="Warm fixture" />{/if}{/each}
      </div>
    {/if}
    {#if report}<pre class="grid-report" data-grid-report>{JSON.stringify(report,null,2)}</pre>{/if}
  </div>
</div>
{#if viewer}
  {@const preview = media(mediaKey(viewer,version,1024))}
  <dialog use:modal class="photo-viewer" aria-label={`Viewer ${viewer.id}`} oncancel={(e) => {e.preventDefault();void closeViewer();}}>
    <button onclick={() => void closeViewer()}>Close viewer</button><h2>{viewer.title} · v{version}</h2>
    {#if preview?.url}<img src={preview.url} alt={viewer.title} />
    {:else if preview?.error}<p role="alert">{preview.error}</p><button onclick={() => viewer && pool.retry(mediaKey(viewer,version,1024))}>Retry preview</button>
    {:else}<p>Loading preview...</p>{/if}
    <p>1024-pixel prototype derivative, not an original.</p>
  </dialog>
{/if}
{#if stack}
  <dialog use:modal aria-label={`Versions of ${stack.id}`} oncancel={(e) => {e.preventDefault();void closeViewer();}}>
    <button onclick={() => void closeViewer()}>Close versions</button><h2>{stack.versions} prototype versions</h2>
    <div class="version-strip">{#each Array.from({length:stack.versions},(_,i)=>i+1) as v}
      {@const image = media(mediaKey(stack,v))}
      <div>
      <button onclick={() => {viewer=stack;version=v;stack=null;}}>
        {#if image?.url}<img src={image.url} alt={`Version ${v}`} />{:else if image?.error}<span>{image.error}</span>{:else}<span>Loading...</span>{/if}v{v}
      </button>
      {#if image?.error}<button onclick={() => stack && pool.retry(mediaKey(stack,v))}>Retry version {v}</button>{/if}
      </div>
    {/each}</div>
  </dialog>
{/if}
