<script lang="ts">
  import { onMount, tick } from 'svelte';
  import { APIError, Client, request, sessionFrom, stateFrom, catalogEventRevision, jobEventRevision } from './api';
  import { createRefresh } from './refresh';
  import type { Session, State, Capabilities, LibraryInfo } from './contracts';
  import PhotoLibrary from './PhotoLibrary.svelte';
  import JobCenter from './JobCenter.svelte';
  import MyChanges from './MyChanges.svelte';
  import LibraryBrowser from './LibraryBrowser.svelte';
  import LibrarySettings from './LibrarySettings.svelte';
  import {defaultSidebarAppearance,readSidebarAppearance,parseDesktopSidebarAppearance,sidebarAppearanceKey,type SidebarAppearance} from './sidebarAppearance';
  let sidebarAppearance=$state(defaultSidebarAppearance),sidebarStorageError=$state(''),savingSidebarAppearance=$state(false);

  async function changeSidebarAppearance(value:SidebarAppearance):Promise<void> {
    if(savingSidebarAppearance||!session)return;
    sidebarAppearance=value;
    savingSidebarAppearance=true;
    try {
      if(session.role==='desktop'){
        await request('desktop/sidebar-appearance','POST',value,session.csrf);
      }else{
        localStorage.setItem(sidebarAppearanceKey,`${value.size}:${value.spacing}`);
      }
      sidebarStorageError='';
    } catch {
      sidebarStorageError='Sidebar settings could not be saved on this device. Changes apply until you reload.';
    } finally {
      savingSidebarAppearance=false;
    }
  }
  import RemoteSharing from './RemoteSharing.svelte';
  import StatisticsOverview from './StatisticsOverview.svelte';
  import DesktopConnections from './DesktopConnections.svelte';
  import VisitorLogin from './VisitorLogin.svelte';
  import VisitorApprovals from './VisitorApprovals.svelte';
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
  let ownerPassword = $state('');
  let currentPassword = $state('');
  let capabilities = $state<Capabilities | null>(null);
  let library = $state<LibraryInfo | null>(null);
  let timezone = $state('UTC');
  let busy = $state(false);
  let signedOut = $state(false);
  let smokeStarted = false;
  let smokeFinishing = false;
  let readySent = false;
  let eventRefresh: ReturnType<typeof createRefresh> | null = null;
  let eventFailure = $state('');
  let catalogRevision = $state(0);
  let jobRevision = $state(0);
  let runtimeSettingsOpen = $state(true);
  let runtimeTab=$state('activity');
  let activitySection=$state<'jobs'|'changes'>('jobs');
  let activityOpener:HTMLElement|null=null;
  async function openActivity():Promise<void>{
    activityOpener=document.activeElement instanceof HTMLElement?document.activeElement:null;
    runtimeTab='activity';activitySection=capabilities?.jobsAvailable?'jobs':'changes';runtimeSettingsOpen=true;await tick();
    document.querySelector<HTMLElement>(activitySection==='jobs'?'#job-center-heading':'#my-changes-heading')?.focus();
  }
  async function closeActivity():Promise<void>{
    runtimeSettingsOpen=false;await tick();
    (activityOpener?.isConnected?activityOpener:document.querySelector<HTMLElement>('[data-activity-status]'))?.focus();
  }
  async function showOwnerSetup():Promise<void>{
    settingsOpen=false;runtimeSettingsOpen=true;runtimeTab='account';
    activityOpener=document.querySelector<HTMLElement>('[data-open-settings]');
    await tick();
    document.querySelector<HTMLInputElement>('[data-library-settings] input[autocomplete="new-password"]')?.focus();
  }
  let activity=$state<JobActivity|null>(null);
  let driveProgressPill=$state('');
  $effect(()=>{client;activity=null;driveProgressPill=''});
  let settingsOpen=$state(false);
  let requestedLabel=$state<{tag:import('./tagSelection').TagChoice;nonce:number}|null>(null);
  let requestedFile=$state<{photoId:string;fileId:string;nonce:number}|null>(null);
  let recordNonce=0;
  const productionBrowsing = $derived(!!capabilities?.canReadMedia && !prototype?.enabled);
  const myChangesAvailable = $derived(productionBrowsing && !!capabilities?.catalogAvailable && !!client?.canEdit);
  const activityAvailable = $derived(productionBrowsing && !!client?.canEdit && (!!capabilities?.jobsAvailable || myChangesAvailable));
  const showingChanges = $derived(myChangesAvailable && (!capabilities?.jobsAvailable || activitySection === 'changes'));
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

  async function acceptState(value: unknown, active: Client, catalogChanged: boolean, jobChanged: boolean): Promise<void> {
    if (client !== active) return;
    const incoming = stateFrom(value);
    if (catalogChanged) {
      active.invalidateReads();
      const [state, caps] = await Promise.all([active.state(), active.library.capabilities()]);
      if (client !== active) return;
      active.setCapabilities(caps);
      const info = (prototype && !prototype.enabled && !session?.smoke) ? prototype : await active.prototype();
      if (client !== active) return;
      snapshot = state;
      capabilities = caps;
      if (capabilities.catalogAvailable) await refreshCatalog();
      if (client !== active) return;
      prototype = info;
      catalogRevision++;
      jobRevision++;
      active.invalidate();
      active.invalidateJobs();
    } else {
      if (!snapshot || incoming.revision >= snapshot.revision) snapshot = incoming;
      if (jobChanged) {
        jobRevision++;
        active.invalidateJobs();
      }
    }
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
    eventRefresh?.dispose();
    eventFailure = '';
    capabilities = null;
    session = sessionFrom(await request('session'));
    try {
      sidebarAppearance=session.role==='desktop'
        ?parseDesktopSidebarAppearance(await request('desktop/sidebar-appearance'))
        :readSidebarAppearance(localStorage.getItem(sidebarAppearanceKey));
      sidebarStorageError='';
    } catch {
      sidebarAppearance=defaultSidebarAppearance;
      sidebarStorageError='Saved sidebar settings could not be read. Defaults are in use.';
    }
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
    signedOut = false;
    events?.close();
    const source = new EventSource('/api/v1/events');
    events = source;
    let latest: unknown;
    let acceptedRevision = -1;
    let acceptedJobRevision = -1;
    let opened = 0, acceptedOpen = -1, connectionFailure = '';
    source.onopen = () => { opened++; };
    const refresh = createRefresh(async () => {
      const value = latest;
      const revision = catalogEventRevision(value);
      const jobsRev = jobEventRevision(value);
      const currentOpen = opened;
      const catalogChanged = revision !== acceptedRevision || currentOpen !== acceptedOpen || !!prototype?.enabled || !!session?.smoke;
      const jobChanged = jobsRev !== acceptedJobRevision;
      await acceptState(value, active, catalogChanged, jobChanged);
      if (client === active) {
        acceptedRevision = revision; acceptedJobRevision = jobsRev; acceptedOpen = currentOpen;
        if (eventFailure && error === eventFailure) error = '';
        eventFailure = '';
      }
    }, cause => {
      if (client !== active) return;
      showFailure(cause);
      if (client === active) eventFailure = error;
    }, session?.smoke ? 50 : 400);
    eventRefresh = refresh;
    source.addEventListener('state', (event: MessageEvent<string>) => {
      if (events !== source || client !== active) return;
      connection = 'Connected';
      if (connectionFailure && error === connectionFailure) error = '';
      connectionFailure = '';
      try { latest = JSON.parse(event.data); void refresh.request(); }
      catch (cause) { showFailure(cause); }
    });
    source.onerror = () => {
      if (events !== source || client !== active) return;
      connection = 'Disconnected; reconnecting';
      void active.currentSession().catch((cause: unknown) => {
        if (events !== source || client !== active) return;
        if (cause instanceof APIError && cause.status === 401) {
          events?.close();
          signedOut = cause.host === 'browser';
          endBrowserSession('');
          signedOut = cause.host === 'browser';
          connection = signedOut ? 'Session ended; sign in again' : 'Desktop session ended';
          error = signedOut ? '' : cause.message;
        } else {
          connectionFailure = `Connection lost: ${String(cause)}`;
          error = connectionFailure;
        }
      });
    };
  }

  async function retryEvents(): Promise<void> {
    const refresh = eventRefresh;
    if (!refresh) return;
    busy = true;
    try { await refresh.request(); }
    finally { busy = false; }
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
    eventRefresh?.dispose();
    eventRefresh = null;
    eventFailure = '';
    events = null;
    client = null; session = null; snapshot = null; prototype = null;
    capabilities = null; library = null;
    settingsOpen=false;requestedFile=null;requestedLabel=null;
    ownerPassword = ''; currentPassword = '';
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
    return () => { events?.close(); eventRefresh?.dispose(); };
  });
</script>
<svelte:window onkeydown={event=>{if(productionBrowsing&&event.key==='Escape'&&event.target instanceof Element&&event.target.closest('[data-library-settings]')){event.preventDefault();void closeActivity()}}}/>

<svelte:head>
  <meta name="description" content="Piclib personal photo library" />
</svelte:head>

{#if client && capabilities?.accessRole==='owner' && session?.role==='desktop'}
  {#key client}<DesktopConnections {client} onfailure={showFailure}/>{/key}
{/if}
{#if client&&capabilities?.accessRole==='owner'}
  {#key client}<VisitorApprovals {client}/>{/key}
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
  <LibraryBrowser {client} {sidebarAppearance} revision={catalogRevision} {jobRevision} desktop={session.role==='desktop'} onfailure={showFailure} onsettings={()=>{settingsOpen=true}} onactivity={()=>void openActivity()} {requestedFile} {requestedLabel} settingsOpen={settingsOpen||runtimeSettingsOpen}/>
  {/key}
{/if}

{#if productionBrowsing&&error}
  <div class="production-notice" role="alert"><span>{error}</span>{#if eventFailure===error}<button data-event-retry onclick={()=>void retryEvents()} disabled={busy}>Retry updates</button>{/if}<button class="icon-button" aria-label="Dismiss notification" title="Dismiss notification" onclick={()=>{error=''}}><Icon name="close"/></button></div>
{/if}
<main class:production-runtime={productionBrowsing} class:preferences-open={productionBrowsing&&settingsOpen} class:authentication={!productionBrowsing&&!prototype?.enabled}>
  {#if client&&snapshot&&capabilities?.catalogAvailable}
    {#key client}
    {#key visibilityScope}
    <LibrarySettings {client} bind:open={settingsOpen} {sidebarAppearance} {sidebarStorageError} {savingSidebarAppearance} onsidebarappearance={changeSidebarAppearance} revision={catalogRevision} {jobRevision} canManageUsers={capabilities.canManageUsers} onfailure={showFailure} onlabel={tag=>{requestedLabel={tag,nonce:(requestedLabel?.nonce??0)+1};settingsOpen=false}}>
      {#snippet statistics(storage:boolean,active:boolean)}
        {#if client&&snapshot}<StatisticsOverview {client} revision={catalogRevision+jobRevision} {storage} {active} canOpenPhoto={capabilities?.canReadMedia??false} onopen={showStatisticRecord} onfailure={showFailure}/>{/if}
      {/snippet}
      {#snippet server(active:boolean)}
        {#if client?.isOwner&&snapshot&&session}
          {#if session.role==='desktop'}
            {#if capabilities?.canSetupOwner}<p>For browser sign-in, <button class="quiet" data-sharing-owner-setup onclick={()=>void showOwnerSetup()} disabled={busy}>set up the owner's password</button>.</p>{/if}
            <RemoteSharing {client} browser={snapshot.browser} {active} onfailure={showFailure}/>
            <details><summary>Advanced connection &amp; app controls</summary>
              <p>{snapshot.browser.connections} active authenticated event connections.</p>
              {#if snapshot.browser.accessFile}<p>Private connection information: <code>{snapshot.browser.accessFile}</code>. Keep this file local; it can contain a pairing credential.</p>{/if}
              <button onclick={() => void act('desktop/close')} disabled={busy}>Close desktop window</button><button onclick={() => void act('desktop/quit')} disabled={busy}>Quit everything</button>
            </details>
          {:else}<p>Server deployment and listener control require the trusted desktop or startup operator. This browser cannot change private TLS paths or stop the server.</p>{/if}
        {/if}
      {/snippet}
    </LibrarySettings>
    {/key}
    {/key}
  {/if}
  {#if signedOut}
    <VisitorLogin onauthenticated={connect}/>
  {:else}
  <details data-library-settings bind:open={runtimeSettingsOpen} ontoggle={event=>{const summary=event.currentTarget.querySelector('summary');if(event.currentTarget.open&&document.activeElement===summary)activityOpener=summary}}>
  <summary data-activity-status>{productionBrowsing?'Account & activity':signedOut?'Sign in':'Library status'}{#if productionBrowsing&&client?.canEdit&&capabilities?.jobsAvailable}<small class:activity-attention={activity?.error||!!activity?.attention} title="Latest bounded jobs page; open for outcomes, older jobs and controls. This is not a library-wide total.">{driveProgressPill?`${driveProgressPill} · `:''}{activityLabel(activity)}{activity?.more?' (recent page)':''}</small>{/if}</summary>
  <section aria-label="Account and activity">
    {#if activityAvailable}
      <header class="sheet-header"><h2>Activity</h2><button class="quiet icon-button" data-close-activity onclick={()=>void closeActivity()} aria-label="Close Activity" title="Close Activity"><Icon name="close"/></button></header>
      <nav aria-label="Activity and connection"><button data-activity-tab aria-pressed={runtimeTab==='activity'} onclick={()=>runtimeTab='activity'}><Icon name="activity"/>Activity</button><button data-connection-tab aria-pressed={runtimeTab==='account'} onclick={()=>runtimeTab='account'}><Icon name="user"/>Account &amp; connection</button></nav>
    {/if}
    {#if myChangesAvailable && capabilities?.jobsAvailable && runtimeTab==='activity'}
      <nav aria-label="Activity views">
        <button type="button" aria-pressed={!showingChanges} onclick={()=>activitySection='jobs'}>Background jobs</button>
        <button type="button" aria-pressed={showingChanges} onclick={()=>activitySection='changes'}>My changes</button>
      </nav>
    {/if}
    {#if client && snapshot && session && capabilities?.jobsAvailable && client.canEdit}<div hidden={productionBrowsing&&(runtimeTab!=='activity'||showingChanges)}>{#key client}<JobCenter {client} revision={jobRevision} desktop={session.role === 'desktop'} onfailure={showFailure} onactivity={value=>activity=value} ondriveprogress={value=>driveProgressPill=value} onopendrive={()=>{runtimeSettingsOpen=false;settingsOpen=true}}/>{/key}</div>{/if}
    {#if client && myChangesAvailable}
      <div hidden={runtimeTab!=='activity'||!showingChanges}>
        {#key client}
          {#key client.principalId}
            <MyChanges {client} revision={catalogRevision} active={runtimeSettingsOpen&&runtimeTab==='activity'&&showingChanges} onfailure={showFailure}/>
          {/key}
        {/key}
      </div>
    {/if}
    <div hidden={activityAvailable&&runtimeTab==='activity'}>
    <p class="eyebrow">Your photo library</p>
    <h2 id="bootstrap-heading">{productionBrowsing?'Account & connection':'Welcome to Piclib'}</h2>
    <p>{prototype?.enabled ? 'Only explicitly selected licensed fixtures are shown. Your photos have not been scanned or changed.' : signedOut?'Sign in to browse and organize your photo library.':'Scanning adds photos without moving originals. Importing copies, metadata writes and browser access require their separate permissions and approvals.'}</p>
    <p role="status">{signedOut?'Sign-in required':connection}{session ? ` · ${session.role} host` : ''}{session && capabilities ? ` · ${capabilities.username} (${capabilities.accessRole})` : ''}</p>
    {#if error&&!productionBrowsing}<p role="alert">{error}{#if eventFailure===error}<button data-event-retry onclick={()=>void retryEvents()} disabled={busy}>Retry updates</button>{/if}</p>{/if}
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
  {/if}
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
