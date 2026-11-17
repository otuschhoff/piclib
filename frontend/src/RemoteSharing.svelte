<script lang="ts">
  import {onMount,untrack} from 'svelte';
  import type {Client} from './api';
  import type {BrowserStatus,RemoteSharingDTO} from './contracts';
  import {defaultRemoteSharing,sharingChanged,sharingValidation} from './remoteSharing';
  import Icon from './Icon.svelte';

  let {client,browser,active=true,onfailure}:{
    client:Client;browser:BrowserStatus;active?:boolean;onfailure:(cause:unknown)=>void;
  }=$props();
  let mounted=$state(false),busy=$state(false),error=$state(''),message=$state('');
  let data=$state<RemoteSharingDTO|null>(null),config=$state(defaultRemoteSharing());
  let generation=0;
  const canManage=$derived(client.isOwner&&client.session.role==='desktop');
  const listenerRunning=$derived(browser.running);
  const running=$derived(data?.running??listenerRunning);
  const dirty=$derived(!!data&&sharingChanged(config,data.config));
  const validation=$derived(sharingValidation(config));
  const interfaceAvailable=$derived(!data||data.interfaces.some(option=>option.id===config.interfaceId));
  const selectedInterface=$derived(data?.interfaces.find(option=>option.id===config.interfaceId)?.label??config.interfaceId);
  function fail(cause:unknown):void{error=cause instanceof Error?cause.message:String(cause);onfailure(cause)}
  function apply(result:RemoteSharingDTO,replace=false):void{
    const keepDraft=dirty&&!replace;
    data=result;if(!keepDraft)config={...result.config};
  }
  async function load():Promise<void>{
    if(busy||!canManage)return;
    const epoch=++generation;busy=true;error='';
    try{
      const result=await client.library.remoteSharingSettings();
      if(mounted&&epoch===generation)apply(result);
    }catch(cause){if(mounted&&epoch===generation)fail(cause)}
    finally{if(mounted&&epoch===generation)busy=false}
  }
  async function configure(action:'save'|'start'):Promise<void>{
    if(busy||!data||running||!canManage)return;
    if(validation||!interfaceAvailable){fail(new Error(validation||'This interface is no longer available. Choose an interface or refresh the list.'));return}
    const remote=config.interfaceId!=='localhost';
    const insecure=remote&&config.allowHTTP&&!config.forceHTTPS;
    if(action==='start'&&remote&&!confirm(`Start sharing Piclib on ${selectedInterface}? Other devices that can reach this interface will be able to open the sign-in page.`))return;
    if(action==='start'&&insecure&&!confirm('Allow unencrypted HTTP access? Passwords and photos sent over HTTP can be read by others on the network. Cancel and enable Force HTTPS to protect them.'))return;
    const epoch=++generation;busy=true;error='';message='';
    try{
      const result=await client.library.configureRemoteSharing({action,config:{...config},confirmRemote:action==='start'&&remote,confirmInsecureHTTP:action==='start'&&insecure});
      if(mounted&&epoch===generation){apply(result,true);message=action==='start'?'Sharing started. Use the address below to connect.':'Sharing settings saved. Nothing was started.'}
    }catch(cause){if(mounted&&epoch===generation)fail(cause)}
    finally{if(mounted&&epoch===generation)busy=false}
  }
  async function stop():Promise<void>{
    if(busy||!running||!canManage)return;
    const epoch=++generation;busy=true;error='';message='';
    try{
      await client.command('desktop/browser/stop');
      const result=await client.library.remoteSharingSettings();
      if(mounted&&epoch===generation){apply(result);message='Sharing stopped. Both ports are closed.'}
    }catch(cause){if(mounted&&epoch===generation)fail(cause)}
    finally{if(mounted&&epoch===generation)busy=false}
  }
  onMount(()=>{mounted=true;return()=>{mounted=false;generation++}});
  $effect(()=>{if(mounted&&active&&canManage){listenerRunning;untrack(()=>void load())}});
</script>

{#if canManage}
<section class="remote-sharing" data-remote-sharing aria-label="Browser sharing settings">
  <div class="sharing-heading"><div><h4>Share Piclib in a browser</h4><p>Choose who can reach this library. Everyone still needs to sign in.</p></div><strong class:sharing-running={running} data-sharing-status>{running?'Sharing is on':'Sharing is off'}</strong></div>
  {#if error}<p role="alert">{error}</p>{/if}
  {#if browser.error&&browser.error!==error}<p role="alert">{browser.error}</p>{/if}
  {#if message}<p role="status">{message}</p>{/if}
  {#if !data}<p role="status">{error?'Sharing settings could not be loaded.':'Loading sharing settings...'}</p>{/if}
  {#if data?.legacyMode&&running}<p role="status">A startup-configured listener is active. Its custom certificate or proxy settings have not been changed. Stop sharing before applying the simple settings below.</p>{/if}
  <form onsubmit={event=>{event.preventDefault();void configure('start')}}>
    <fieldset disabled={busy||running||!data}>
      <legend>Connection</legend>
      <div class="sharing-fields">
        <label>Share on
          <select data-sharing-interface bind:value={config.interfaceId}>
            {#if !data}<option value="localhost">Localhost - this computer only</option>{/if}
            {#if data&&!interfaceAvailable}<option value={config.interfaceId}>Unavailable interface - choose another</option>{/if}
            {#each data?.interfaces??[] as option(option.id)}<option value={option.id}>{option.label}</option>{/each}
          </select>
        </label>
        <label>HTTP port<input data-sharing-port type="number" min="1" max={config.enableHTTPS?65534:65535} step="1" required bind:value={config.port}/></label>
      </div>
      <p class="sharing-hint">Default: HTTP 4444 and HTTPS 4445. HTTPS always uses the next port.{#if config.enableHTTPS&&Number.isInteger(config.port)} HTTPS port: <strong data-sharing-https-port>{config.port+1}</strong>.{/if}</p>
      <label class="sharing-check"><input data-sharing-http type="checkbox" bind:checked={config.allowHTTP}/><span><strong>Allow HTTP</strong><small>{config.forceHTTPS&&config.enableHTTPS?'HTTP requests redirect to HTTPS; pictures and sign-in are not served over HTTP.':'Allow browser connections using HTTP.'}</small></span></label>
      <label class="sharing-check"><input data-sharing-https type="checkbox" checked={config.enableHTTPS} onchange={event=>{config.enableHTTPS=event.currentTarget.checked;if(!config.enableHTTPS)config.forceHTTPS=false}}/><span><strong>Enable HTTPS</strong><small>Encrypt connections using an automatically generated local certificate.</small></span></label>
      <label class="sharing-check"><input data-sharing-force-https type="checkbox" bind:checked={config.forceHTTPS} disabled={!config.enableHTTPS||!config.allowHTTP}/><span><strong>Force HTTPS</strong><small>Automatically forward HTTP requests to the equivalent HTTPS address.</small></span></label>
    </fieldset>
    {#if validation}<p role="status">{validation}</p>{/if}
    {#if !interfaceAvailable}<p role="alert">The selected interface no longer has this address. Refresh the list and choose another interface.</p>{/if}
    {#if config.interfaceId==='all'}<p class="sharing-warning">All interfaces includes Wi-Fi, Ethernet, VPNs and any public-facing interfaces. Use a specific interface to limit exposure.</p>{/if}
    {#if config.allowHTTP&&!config.forceHTTPS&&config.interfaceId!=='localhost'}<p class="sharing-warning">HTTP is unencrypted: passwords and pictures can be read on the network. Keep Force HTTPS enabled unless you understand this risk.</p>{/if}
    <div class="sharing-actions">
      {#if running}<button type="button" data-stop-sharing disabled={busy} onclick={()=>void stop()}><Icon name="close"/>Stop sharing</button>
      {:else}<button class="primary" data-start-sharing disabled={busy||!data||!!validation||!interfaceAvailable}><Icon name="cloud"/>Start sharing</button><button type="button" data-save-sharing disabled={busy||!data||!dirty||!!validation||!interfaceAvailable} onclick={()=>void configure('save')}>Save settings</button>{/if}
      <button type="button" class="quiet" data-refresh-sharing disabled={busy} onclick={()=>void load()}><Icon name="refresh"/>Refresh interfaces</button>
    </div>
  </form>
  {#if running}
    <div class="sharing-addresses" aria-label="Sharing addresses">
      <h4>Connect from another browser</h4>
      {#if data?.httpsURL}<p>HTTPS: <a data-sharing-https-url href={data.httpsURL} target="_blank" rel="noreferrer">{data.httpsURL}</a></p>{/if}
      {#if data?.httpURL}<p>{data.config.forceHTTPS?'HTTP redirects to HTTPS':'HTTP'}: <a data-sharing-http-url href={data.httpURL} target="_blank" rel="noreferrer">{data.httpURL}</a></p>{/if}
    </div>
    <p class="sharing-hint">Stop sharing before changing interfaces, ports or protocols.</p>
  {/if}
  {#if config.enableHTTPS}
    <div class="sharing-certificate">
      <h4>About the HTTPS certificate</h4>
      <p>Piclib creates a self-signed certificate for this computer{data?.hostname?` (${data.hostname})`:''}. Connecting browsers show a security warning until you explicitly trust the certificate on each device. Piclib does not change system trust settings.</p>
      <details><summary>Certificate &amp; local network details</summary>
        {#if data?.hostname}<p>Local network name: <strong data-sharing-hostname>{data.hostname}</strong>. Name discovery depends on the network and the computer's mDNS service.</p>{/if}
        {#if data?.certificateFingerprint}<p>SHA-256 fingerprint: <code data-sharing-fingerprint>{data.certificateFingerprint}</code></p><p>Expires: {data.certificateExpires}</p><a href="/api/v1/desktop/browser/sharing/certificate" download>Download public certificate</a>
        {:else}<p>The certificate is created when you first start sharing with HTTPS enabled.</p>{/if}
        <p>Only the public certificate can be downloaded. The private key stays in this library's protected local storage. Custom certificates and reverse proxies remain available through startup configuration.</p>
      </details>
    </div>
  {/if}
</section>
{:else}<p class="settings-restricted">Only the owner on the trusted desktop can configure browser sharing.</p>{/if}

<style>
  .sharing-heading { display:flex;align-items:start;justify-content:space-between;gap:1rem }
  .sharing-heading h4 { margin:0 }
  .sharing-heading p { margin:.5rem 0 }
  [data-sharing-status] { flex-shrink:0;padding:.3rem .6rem;border-radius:20px;background:var(--sidebar);font-size:.8rem }
  .sharing-running { color:var(--accent);background:var(--accent-soft) }
  .sharing-fields { display:grid;grid-template-columns:minmax(0,1fr) minmax(100px,150px);gap:1rem }
  .sharing-fields label { display:flex;flex-direction:column;gap:.4rem }
  .sharing-fields select { width:100% }
  .sharing-check { display:flex;align-items:start;gap:.75rem }
  .sharing-check input { flex-shrink:0 }
  .sharing-check small { display:block;margin-top:.25rem;line-height:1.5 }
  .sharing-hint { color:var(--muted);font-size:.85rem }
  .sharing-warning { border-left:3px solid #bc804e;padding:.6rem .8rem;background:var(--background) }
  .sharing-actions { display:flex;gap:.4rem;flex-wrap:wrap }
  .sharing-addresses,.sharing-certificate { margin-top:1rem;padding:1rem;border:1px solid var(--line);border-radius:var(--radius) }
  .sharing-addresses a,.sharing-certificate code { overflow-wrap:anywhere }
  .sharing-certificate p { line-height:1.5 }
  @media(max-width:500px){.sharing-heading{flex-direction:column;gap:.5rem}.sharing-fields{grid-template-columns:minmax(0,1fr)}}
</style>
