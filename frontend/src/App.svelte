<script lang="ts">
  import { onMount } from 'svelte';
  import { APIError, Client, request, sessionFrom, stateFrom } from './api';
  import type { Session, State } from './contracts';
  import PhotoLibrary from './PhotoLibrary.svelte';
  import { prototypeInfo } from './grid';
  import type { PrototypeInfo } from './grid';

  const views = ['Grid', 'Timeline', 'List', 'Map', 'People', 'Folders', 'Compare'];
  let session = $state<Session | null>(null);
  let snapshot = $state<State | null>(null);
  let prototype = $state<PrototypeInfo | null>(null);
  let client: Client | null = null;
  let events: EventSource | null = null;
  let error = $state('');
  let connection = $state('Connecting');
  let code = $state('');
  let listen = $state('127.0.0.1:8080');
  let busy = $state(false);
  let signedOut = $state(false);
  let smokeStarted = false;
  let smokeFinishing = false;
  let readySent = false;
  let eventWork = Promise.resolve();

  async function command(path: string, body: object = {}): Promise<void> {
    if (!client) throw new Error('Sign in required');
    snapshot = await client.command(path, body);
  }

  async function act(path: string, body: object = {}): Promise<void> {
    busy = true;
    error = '';
    try { await command(path, body); }
    catch (cause) { error = cause instanceof Error ? cause.message : String(cause); }
    finally { busy = false; }
  }

  async function smoke(): Promise<void> {
    if (!session?.smoke || smokeStarted || !client || !snapshot) return;
    smokeStarted = true;
    if (!snapshot.browser.running) await command('desktop/browser/start', { listen: snapshot.browser.listen });
    await command('probe');
    await command('desktop/close');
  }

  async function acceptState(value: unknown): Promise<void> {
    if (!client) return;
    // Events are invalidations; always requery the authoritative snapshot.
    stateFrom(value);
    snapshot = await client.state();
    prototype = prototypeInfo(await request('prototype'));
    if (session?.role === 'desktop' && !readySent) {
      readySent = true;
      await command('desktop/ready');
    }
    if (!session?.smoke) return;
    await smoke();
    if (snapshot.closeRequested) await command('desktop/keep');
    if (snapshot.checks >= 2 && !smokeFinishing) {
      smokeFinishing = true;
      const checks = snapshot.checks;
      await command('desktop/browser/stop');
      await command('desktop/browser/start', { listen: snapshot.browser.listen });
      if (snapshot.checks !== checks) throw new Error('Listener restart discarded shared service state');
      await command('desktop/quit');
    }
  }

  async function connect(): Promise<void> {
    session = sessionFrom(await request('session'));
    client = new Client(session);
    snapshot = await client.state();
    listen = snapshot.browser.listen;
    signedOut = false;
    events?.close();
    events = new EventSource('/api/v1/events');
    events.addEventListener('state', (event: MessageEvent<string>) => {
      connection = 'Connected';
      eventWork = eventWork.then(() => acceptState(JSON.parse(event.data))).catch((cause: unknown) => {
        error = cause instanceof Error ? cause.message : String(cause);
      });
    });
    events.onerror = () => {
      connection = 'Disconnected; reconnecting';
      void request('session').catch((cause: unknown) => {
        if (cause instanceof APIError && cause.status === 401) {
          events?.close();
          signedOut = cause.host === 'browser';
          session = null;
          client = null;
          prototype = null;
          connection = signedOut ? 'Session ended; pair again' : 'Desktop session ended';
          error = signedOut ? '' : cause.message;
        } else {
          error = `Connection lost: ${String(cause)}`;
        }
      });
    };
  }

  async function login(): Promise<void> {
    busy = true;
    error = '';
    try {
      await request('session/login', 'POST', { code });
      code = '';
      await connect();
    } catch (cause) { error = cause instanceof Error ? cause.message : String(cause); }
    finally { busy = false; }
  }

  function openDialog(node: HTMLDialogElement): void { node.showModal(); }

  onMount(() => {
    const fragment = new URLSearchParams(location.hash.slice(1));
    const bootstrap = fragment.get('desktop');
    history.replaceState(null, '', location.pathname + location.search);
    void (async () => {
      if (bootstrap) await request('session/bootstrap', 'POST', { code: bootstrap });
      await connect();
    })().catch((cause: unknown) => {
      signedOut = cause instanceof APIError && cause.status === 401 && cause.host === 'browser' && !bootstrap;
      connection = 'Not connected';
      error = signedOut ? '' : `Startup failed: ${String(cause)}`;
    });
    return () => events?.close();
  });
</script>

<svelte:head>
  <meta name="description" content="Piclib personal photo library" />
</svelte:head>

{#if !prototype?.enabled}
<header class="application-bar">
  <h1>Piclib</h1>
  <label>
    <span>Global search</span>
    <input type="search" placeholder="Search will be available in a later phase" disabled />
  </label>
</header>

<nav aria-label="Library views">
  {#each views as view}
    <button type="button" disabled title="Photo views are not implemented yet">{view}</button>
  {/each}
</nav>
{/if}

{#if prototype?.enabled && session && snapshot}
  <PhotoLibrary role={session.role} csrf={session.csrf} revision={snapshot.revision} initial={prototype} />
{/if}

<main>
  <details open={!prototype?.enabled}>
  <summary>Runtime and browser access</summary>
  <section aria-labelledby="bootstrap-heading">
    <p class="eyebrow">Shared runtime</p>
    <h2 id="bootstrap-heading">A foundation for your photo library</h2>
    <p>{prototype?.enabled ? 'Only the explicitly selected licensed fixtures have been read. Your photos have not been scanned or changed.' : 'No photos have been read or changed.'} Scanning, imports, and the photo catalog are not implemented yet.</p>
    <p role="status">{connection}{session ? ` · ${session.role} host` : ''}</p>
    {#if error}<p role="alert">{error}</p>{/if}
    {#if signedOut}
      <form onsubmit={(event) => { event.preventDefault(); void login(); }}>
        <h3>Pair this browser</h3>
        <p>Read the one-time code from the private browser-access.json file in the server's library state directory. Codes are never included in the URL or application log.</p>
        <label>One-time access code<input type="password" bind:value={code} required autocomplete="off" /></label>
        <button type="submit" disabled={busy}>Sign in</button>
      </form>
    {/if}
    {#if session && snapshot}
      <h3>Shared service check</h3>
      <p>Runtime-only checks: {snapshot.checks}. This in-memory counter proves that desktop and browser use one service; it is not photo data.</p>
      <button onclick={() => void act('probe')} disabled={busy}>Check shared service</button>
      {#if session.role === 'desktop'}
        <h3>Browser access / Server</h3>
        <p>Loopback only · owner pairing required · HTTP (no TLS; remote access is disabled)</p>
        <p>{snapshot.browser.running ? 'Running' : 'Stopped'} · {snapshot.browser.connections} active event connections</p>
        {#if snapshot.browser.url}<p><a href={snapshot.browser.url} target="_blank" rel="noreferrer">{snapshot.browser.url}</a></p>{/if}
        {#if snapshot.browser.accessFile}<p>One-time code file: <code>{snapshot.browser.accessFile}</code></p>{/if}
        {#if snapshot.browser.error}<p role="alert">{snapshot.browser.error}</p>{/if}
        <label>Listen address<input bind:value={listen} disabled={snapshot.browser.running || busy} /></label>
        <button onclick={() => void act('desktop/browser/start', { listen })} disabled={snapshot.browser.running || busy}>Start browser access</button>
        <button onclick={() => void act('desktop/browser/stop')} disabled={!snapshot.browser.running || busy}>Stop browser access</button>
        <button onclick={() => void act('desktop/close')} disabled={busy}>Close desktop window</button>
        <button onclick={() => void act('desktop/quit')} disabled={busy}>Quit everything</button>
      {/if}
    {/if}
  </section>
  </details>
  {#if session?.role === 'desktop' && snapshot?.closeRequested}
    <dialog use:openDialog aria-labelledby="close-heading" class="close-prompt" oncancel={(event) => { event.preventDefault(); void act('desktop/cancel-close'); }}>
      <h2 id="close-heading">Browser access is still running</h2>
      <p>Keep serving with the desktop window hidden, or stop everything? Reopen the desktop from the Dock.</p>
      <button onclick={() => void act('desktop/keep')} disabled={busy}>Keep server running</button>
      <button onclick={() => void act('desktop/quit')} disabled={busy}>Quit everything</button>
      <button onclick={() => void act('desktop/cancel-close')} disabled={busy}>Cancel</button>
    </dialog>
  {/if}
</main>
