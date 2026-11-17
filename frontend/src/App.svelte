<script lang="ts">
  import { onMount, tick } from 'svelte';
  import { APIError, Client, request, sessionFrom, stateFrom } from './api';
  import type { Session, State, Capabilities, LibraryInfo } from './contracts';
  import PhotoLibrary from './PhotoLibrary.svelte';
  import JobCenter from './JobCenter.svelte';
  import LibraryBrowser from './LibraryBrowser.svelte';
  import LibrarySettings from './LibrarySettings.svelte';
  import StatisticsOverview from './StatisticsOverview.svelte';
  import ConnectionLogin from './ConnectionLogin.svelte';
  import DesktopConnections from './DesktopConnections.svelte';
  import {exchangeToken} from './enrollment';
  import {exactTime} from './access';
  import type { PrototypeInfo } from './grid';
  import {activityLabel,type JobActivity} from './jobActivity';
  import Icon from './Icon.svelte';

  let session = $state<Session | null>(null);
  let snapshot = $state<State | null>(null);
  let prototype = $state<PrototypeInfo | null>(null);
  let client = $state<Client | null>(null);
  let events: EventSource | null = null;
  let error = $state('');
  let connection = $state('Connecting');
  let code = $state('');
  let deviceLabel = $state('');
  let username = $state('owner');
  let loginMethod = $state('password');
  let ownerPassword = $state('');
  let currentPassword = $state('');
  let capabilities = $state<Capabilities | null>(null);
  let library = $state<LibraryInfo | null>(null);
  let timezone = $state('UTC');
  let confirmRemote = $state(false);
  let publicURL = $state('');
  let tlsCert = $state('');
  let tlsKey = $state('');
  let listen = $state('127.0.0.1:8080');
  let busy = $state(false);
  let signedOut = $state(false);
  let smokeStarted = false;
  let smokeFinishing = false;
  let readySent = false;
  let eventWork = Promise.resolve();
  let runtimeSettingsOpen = $state(true);
  let runtimeTab=$state('activity');
  let activityOpener:HTMLElement|null=null;
  async function openActivity():Promise<void>{
    activityOpener=document.activeElement instanceof HTMLElement?document.activeElement:null;
    runtimeTab='activity';runtimeSettingsOpen=true;await tick();
    document.querySelector<HTMLElement>('#job-center-heading')?.focus();
  }
  async function closeActivity():Promise<void>{
    runtimeSettingsOpen=false;await tick();
    (activityOpener?.isConnected?activityOpener:document.querySelector<HTMLElement>('[data-activity-status]'))?.focus();
  }
  let activity=$state<JobActivity|null>(null);
  $effect(()=>{client;activity=null});
  let settingsOpen=$state(false);
  let requestedFile=$state<{photoId:string;fileId:string;nonce:number}|null>(null);
  let recordNonce=0;
  const productionBrowsing = $derived(!!capabilities?.canReadMedia && !prototype?.enabled);
  const visibilityScope=$derived(`${capabilities?.accessRole??''}/${capabilities?.accessRole==='owner'?'':library?.privacyRevision??''}`);
  $effect(() => { if (productionBrowsing) runtimeSettingsOpen = false; });

  async function command(path: string, body: object = {}): Promise<void> {
    const active = client;
    if (!active) throw new Error('Sign in required');
    const value = await active.command(path, body);
    if (client === active) snapshot = value;
  }

  async function act(path: string, body: object = {}): Promise<void> {
    busy = true;
    error = '';
    try { await command(path, body); const active = client; if (active) { const caps = await active.library.capabilities(); if (client === active) { active.setCapabilities(caps); capabilities = caps; } } }
    catch (cause) { showFailure(cause); }
    finally { busy = false; }
  }

  async function smoke(): Promise<void> {
    if (!session?.smoke || capabilities?.canReadMedia || smokeStarted || !client || !snapshot) return;
    smokeStarted = true;
    if (!snapshot.browser.running) await command('desktop/browser/start', { listen: snapshot.browser.listen });
    await command('probe');
    await command('desktop/close');
  }

  async function acceptState(value: unknown, active: Client): Promise<void> {
    if (client !== active) return;
    // Events are invalidations; always requery the authoritative snapshot.
    stateFrom(value);
    const [state, caps] = await Promise.all([active.state(), active.library.capabilities()]);
    if (client !== active) return;
    active.setCapabilities(caps);
    const info = await active.prototype();
    if (client !== active) return;
    snapshot = state;
    capabilities = caps;
    if (capabilities.catalogAvailable) await refreshCatalog();
    if (client !== active) return;
    prototype = info;
    if (session?.role === 'desktop' && !readySent) {
      readySent = true;
      await command('desktop/ready');
    }
    if (!session?.smoke || capabilities?.canReadMedia) return;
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
    events?.close();
    capabilities = null;
    session = sessionFrom(await request('session'));
    client = new Client(session);
    const active = client;
    active.accessRole = '';
    const caps = await active.library.capabilities();
    if (client !== active) return;
    active.setCapabilities(caps);
    capabilities = caps;
    if (capabilities.catalogAvailable) {
      await refreshCatalog();
      timezone = library?.timezone ?? 'UTC';
    }
    const state = await active.state();
    if (client !== active) return;
    snapshot = state;
    listen = snapshot.browser.listen;
    signedOut = false;
    events?.close();
    const source = new EventSource('/api/v1/events');
    events = source;
    source.addEventListener('state', (event: MessageEvent<string>) => {
      if (events !== source || client !== active) return;
      connection = 'Connected';
      eventWork = eventWork.then(() => acceptState(JSON.parse(event.data), active)).catch((cause: unknown) => {
        if (client === active) showFailure(cause);
      });
    });
    source.onerror = () => {
      if (events !== source || client !== active) return;
      connection = 'Disconnected; reconnecting';
      void request('session').catch((cause: unknown) => {
        if (events !== source || client !== active) return;
        if (cause instanceof APIError && cause.status === 401) {
          events?.close();
          signedOut = cause.host === 'browser';
          endBrowserSession('');
          signedOut = cause.host === 'browser';
          connection = signedOut ? 'Session ended; sign in again' : 'Desktop session ended';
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
      if(loginMethod==='token')await exchangeToken(code,deviceLabel);
      else await request('session/login', 'POST', loginMethod === 'password' ? { username, password: code } : { code });
      code = '';
      await connect();
    } catch (cause) { showFailure(cause); }
    finally { code = ''; busy = false; }
  }

  function openDialog(node: HTMLDialogElement): void { node.showModal(); }

  async function refreshCatalog(): Promise<void> {
    const active = client;
    if (!active) return;
    const info = await active.library.info();
    if (client === active) library = info;
  }

  function endBrowserSession(message: string): void {
    events?.close();
    events = null;
    client = null; session = null; snapshot = null; prototype = null;
    capabilities = null; library = null;
    settingsOpen=false;requestedFile=null;
    ownerPassword = ''; currentPassword = ''; code = '';
    loginMethod = 'password';
    signedOut = true; connection = message;
  }

  function showFailure(cause: unknown): void {
    if (cause instanceof APIError && cause.status === 401 && cause.code === 'unauthenticated') {
      endBrowserSession('Session ended; sign in again');
      signedOut = cause.host === 'browser';
    }

    error = cause instanceof Error ? cause.message : String(cause);
  }

  function showStatisticRecord(photoId:string,fileId:string):void {
    settingsOpen=false;
    requestedFile={photoId,fileId,nonce:++recordNonce};
  }

  async function ownerAction(setup: boolean): Promise<void> {
    const active = client;
    const role = session?.role;
    if (!active) return;
    busy = true; error = '';
    try {
      if (setup) await active.library.setupOwner({ password: ownerPassword });
      else await active.library.changePassword({ currentPassword, newPassword: ownerPassword });
      ownerPassword = ''; currentPassword = '';
      if (role === 'browser') {
        if (client === active || client === null) endBrowserSession('Password saved; sign in again');
      } else if (client === active) {
        const caps = await active.library.capabilities();
        if (client === active) { active.setCapabilities(caps); capabilities = caps; }
      }
    } catch (cause) { showFailure(cause); }
    finally { busy = false; }
  }

  async function logout(): Promise<void> {
    if (!client) return;
    busy = true; error = '';
    try { await client.library.logout(); endBrowserSession('Signed out'); }
    catch (cause) { showFailure(cause); }
    finally { busy = false; }
  }

  async function updateTimezone(): Promise<void> {
    const active = client;
    if (!active || !library) return;
    busy = true; error = '';
    try {
      const info = await active.library.timezone({ expectedRevision: library.revision, zone: timezone });
      if (client !== active) return;
      library = info;
      await refreshCatalog();
    } catch (cause) { showFailure(cause); }
    finally { busy = false; }
  }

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
<svelte:window onkeydown={event=>{if(productionBrowsing&&event.key==='Escape'&&event.target instanceof Element&&event.target.closest('[data-library-settings]')){event.preventDefault();void closeActivity()}}}/>

<svelte:head>
  <meta name="description" content="Piclib personal photo library" />
</svelte:head>

{#if client && capabilities?.accessRole==='owner' && session?.role==='desktop'}
  {#key client}<DesktopConnections {client} onfailure={showFailure}/>{/key}
{/if}

{#if !prototype?.enabled && !(client && capabilities?.canReadMedia)}
<header class="application-bar">
  <h1>Piclib</h1>
  <p>Your photos, organized.</p>
  {#if client&&capabilities?.catalogAvailable}<button class="icon-button" onclick={()=>{settingsOpen=true}} data-open-settings aria-label="Settings" title="Settings"><Icon name="settings"/></button>{/if}
</header>

{/if}

{#if prototype?.enabled && session && snapshot}
  <PhotoLibrary role={session.role} csrf={session.csrf} revision={snapshot.revision} initial={prototype} canEdit={client?.canEdit??false} />
{/if}
{#if !prototype?.enabled && client && capabilities?.canReadMedia && snapshot && session}
  {#key visibilityScope}
  <LibraryBrowser {client} revision={snapshot.revision} desktop={session.role==='desktop'} onfailure={showFailure} onsettings={()=>{settingsOpen=true}} onactivity={()=>void openActivity()} {requestedFile}/>
  {/key}
{/if}

{#if productionBrowsing&&error}
  <div class="production-notice" role="alert"><span>{error}</span><button class="icon-button" aria-label="Dismiss notification" title="Dismiss notification" onclick={()=>{error=''}}><Icon name="close"/></button></div>
{/if}
<main class:production-runtime={productionBrowsing} class:preferences-open={productionBrowsing&&settingsOpen} class:authentication={!productionBrowsing&&!prototype?.enabled}>
  {#if client&&snapshot&&capabilities?.catalogAvailable}
    {#key client}
    {#key visibilityScope}
    <LibrarySettings {client} bind:open={settingsOpen} revision={snapshot.revision} canManageUsers={capabilities.canManageUsers} onfailure={showFailure}>
      {#snippet statistics(storage:boolean,active:boolean)}
        {#if client&&snapshot}<StatisticsOverview {client} revision={snapshot.revision} {storage} {active} canOpenPhoto={capabilities?.canReadMedia??false} onopen={showStatisticRecord} onfailure={showFailure}/>{/if}
      {/snippet}
      {#snippet server()}
        {#if client?.isOwner&&snapshot&&session}
          {#if session.role==='desktop'}
            <p>Owner authentication required · {capabilities?.tlsConfigured ? 'Direct TLS configured' : capabilities?.reverseProxy ? 'HTTPS via loopback reverse proxy' : 'Private loopback HTTP only'}</p>
            <p>Remote exposure requires a configured owner, HTTPS deployment settings, and explicit confirmation. Configure HTTPS at startup or while browser access is stopped.</p>
            <p>{snapshot.browser.running ? 'Running' : 'Stopped'} · {snapshot.browser.connections} active event connections</p>
            {#if snapshot.browser.url}<p><a href={snapshot.browser.url} target="_blank" rel="noreferrer">{snapshot.browser.url}</a></p>{/if}
            {#if snapshot.browser.accessFile}<p>Private connection information: <code>{snapshot.browser.accessFile}</code></p>{/if}
            {#if snapshot.browser.error}<p role="alert">{snapshot.browser.error}</p>{/if}
            <label>Listen address<input bind:value={listen} disabled={snapshot.browser.running || busy} /></label>
            <label><input type="checkbox" bind:checked={confirmRemote} disabled={snapshot.browser.running || busy} />Confirm configured remote HTTPS exposure</label>
            <details><summary>HTTPS settings for this process (desktop only)</summary>
              <p>These fields replace all HTTPS settings; empty fields clear them. Private key/certificate paths stay on this Mac; key bytes are never uploaded. Persist settings in an explicit startup config for restart.</p>
              <label>Public HTTPS origin<input bind:value={publicURL} placeholder="https://photos.example.test" disabled={snapshot.browser.running || busy} /></label>
              <label>Certificate chain path (empty for loopback reverse proxy)<input bind:value={tlsCert} disabled={snapshot.browser.running || busy} /></label>
              <label>Private key path<input bind:value={tlsKey} disabled={snapshot.browser.running || busy} /></label>
              <button onclick={() => void act('desktop/browser/configure', { listen, publicURL, tlsCert, tlsKey, confirmRemote })} disabled={snapshot.browser.running || busy}>Apply stopped-listener settings</button>
            </details>
            <button onclick={() => void act('desktop/browser/start', { listen, confirmRemote })} disabled={snapshot.browser.running || busy}>Start browser access</button>
            <button onclick={() => void act('desktop/browser/stop')} disabled={!snapshot.browser.running || busy}>Stop browser access</button>
            <button onclick={() => void act('desktop/close')} disabled={busy}>Close desktop window</button>
            <button onclick={() => void act('desktop/quit')} disabled={busy}>Quit everything</button>
          {:else}<p>Server deployment and listener control require the trusted desktop or startup operator. This browser cannot change private TLS paths or stop the server.</p>{/if}
        {/if}
      {/snippet}
    </LibrarySettings>
    {/key}
    {/key}
  {/if}
  <details data-library-settings bind:open={runtimeSettingsOpen} ontoggle={event=>{const summary=event.currentTarget.querySelector('summary');if(event.currentTarget.open&&document.activeElement===summary)activityOpener=summary}}>
  <summary data-activity-status>{productionBrowsing?'Account & activity':signedOut?'Sign in':'Library status'}{#if productionBrowsing&&client?.canEdit&&capabilities?.jobsAvailable}<small class:activity-attention={activity?.error||!!activity?.attention} title="Latest bounded jobs page; open for outcomes, older jobs and controls. This is not a library-wide total.">{activityLabel(activity)}{activity?.more?' (recent page)':''}</small>{/if}</summary>
  <section aria-label="Account and activity">
    {#if productionBrowsing&&client?.canEdit&&capabilities?.jobsAvailable}
      <header class="sheet-header"><h2>Activity</h2><button class="quiet icon-button" data-close-activity onclick={()=>void closeActivity()} aria-label="Close Activity" title="Close Activity"><Icon name="close"/></button></header>
      <nav aria-label="Activity and connection"><button data-activity-tab aria-pressed={runtimeTab==='activity'} onclick={()=>runtimeTab='activity'}><Icon name="activity"/>Activity</button><button data-connection-tab aria-pressed={runtimeTab==='account'} onclick={()=>runtimeTab='account'}><Icon name="user"/>Account &amp; connection</button></nav>
    {/if}
    {#if client && snapshot && session && capabilities?.jobsAvailable && client.canEdit}<div hidden={productionBrowsing&&runtimeTab!=='activity'}>{#key client}<JobCenter {client} revision={snapshot.revision} desktop={session.role === 'desktop'} onfailure={showFailure} onactivity={value=>activity=value}/>{/key}</div>{/if}
    <div hidden={productionBrowsing&&client?.canEdit&&capabilities?.jobsAvailable&&runtimeTab==='activity'}>
    <p class="eyebrow">Your photo library</p>
    <h2 id="bootstrap-heading">{productionBrowsing?'Account & connection':'Welcome to Piclib'}</h2>
    <p>{prototype?.enabled ? 'Only explicitly selected licensed fixtures are shown. Your photos have not been scanned or changed.' : signedOut?'Sign in to browse and organize your photo library.':'Scanning adds photos without moving originals. Importing copies, metadata writes and browser access require their separate permissions and approvals.'}</p>
    <p role="status">{signedOut?'Sign-in required':connection}{session ? ` · ${session.role} host` : ''}{session && capabilities ? ` · ${capabilities.username} (${capabilities.accessRole})` : ''}</p>
    {#if error&&!productionBrowsing}<p role="alert">{error}</p>{/if}
    {#if signedOut}
      <form onsubmit={(event) => { event.preventDefault(); void login(); }}>
        <h3>Sign in to the library</h3>
        <p>Use your library account. The owner can help you connect.</p>
        <label>Authentication<select bind:value={loginMethod} onchange={()=>{code='';error=''}}><option value="password">Username and password</option><option value="token">Owner-issued token</option><option value="connection">Connect with trusted desktop</option><option value="pair">Private local pairing code</option></select></label>
        {#if loginMethod === 'password'}<label>Username<input bind:value={username} required minlength="3" maxlength="64" pattern="[a-z][a-z0-9._\-]*" autocomplete="username" autocapitalize="none" spellcheck="false" /></label>{/if}
        {#if loginMethod==='token'}<label>Browser/device label (unverified)<input bind:value={deviceLabel} maxlength="128" required autocomplete="off"/></label>{/if}
        {#if loginMethod!=='connection'}
        <label>{loginMethod === 'password' ? 'Password' : loginMethod==='token'?'Enrollment token':'One-time local access code'}<input type="password" bind:value={code} required autocomplete={loginMethod === 'password' ? 'current-password' : 'off'} /></label>
        <button type="submit" disabled={busy}>Sign in</button>
        {/if}
      </form>
      {#if loginMethod==='connection'}<ConnectionLogin onauthenticated={connect}/>{/if}
      <details><summary>Other sign-in methods &amp; privacy</summary><p>Use your named account and password, an owner-issued enrollment token, or ask the trusted desktop owner to approve a connection. Initial local pairing requires the private browser-access.json code and is unavailable remotely. Credentials are never included in URLs, logs or browser storage.</p></details>
    {/if}
    {#if session && snapshot}
      {#if session.role === 'browser'}
        <p>Browser session expires at <time datetime={exactTime(session.expiresAt)}>{exactTime(session.expiresAt)}</time> (absolute expiry; activity does not extend it).</p>
        <button onclick={() => void logout()} disabled={busy}>Sign out this browser</button>
      {/if}
      {#if client?.isOwner && capabilities?.canSetupOwner}
        <form onsubmit={(event) => { event.preventDefault(); void ownerAction(true); }}>
          <h3>Set up the single library owner</h3>
          <p>Required before remote exposure. The password and unexpired remote sessions survive ordinary restarts. Saving a password revokes browser sessions.</p>
          <label>New owner password<input type="password" bind:value={ownerPassword} minlength="12" maxlength="1024" autocomplete="new-password" required /></label>
          <button type="submit" disabled={busy}>Create owner password</button>
        </form>
      {:else if client?.isOwner && capabilities?.ownerConfigured}
        <details><summary>Change owner password</summary>
          <form onsubmit={(event) => { event.preventDefault(); void ownerAction(false); }}>
            {#if session.role === 'browser'}
              <label>Current password<input type="password" bind:value={currentPassword} autocomplete="current-password" required /></label>
            {:else}<p>The trusted local desktop can reset the password. All browser sessions will be revoked.</p>{/if}
            <label>New password<input type="password" bind:value={ownerPassword} minlength="12" maxlength="1024" autocomplete="new-password" required /></label>
            <button type="submit" disabled={busy}>Save password and revoke browser sessions</button>
          </form>
        </details>
      {/if}
      {#if library}
        <section aria-label="Production catalog transport">
          <h3>Durable catalog</h3>
          <p>Library <code>{library.id}</code> · schema {library.schemaVersion} · timezone {library.timezone}</p>
          {#if client?.isOwner}<label>Floating-date timezone<input bind:value={timezone} /></label>
          <button onclick={() => void updateTimezone()} disabled={busy}>Save timezone policy</button>
          {/if}
          {#if client?.canEdit && capabilities?.canScan}<p>Source controls, scan history and inventory review are available under Add photos → Source management &amp; scan history.</p>{/if}
        </section>
      {/if}
      {#if client?.isOwner}<details><summary>Connection diagnostics</summary>
      <p>Completed connection checks: {snapshot.checks}. This diagnostic does not read or modify photos.</p>
      <button onclick={() => void act('probe')} disabled={busy}>Check shared service</button>
      </details>{/if}
    {/if}
    </div>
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
