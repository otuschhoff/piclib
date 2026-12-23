<script lang="ts">
  import {onMount,untrack} from 'svelte';
  import type {Client} from './api';
  import {AccessSettings,rolesFor,exactTime} from './access';
  import {durationPresets,formatSecondsHuman} from './settingsNavigation';
  let {client,onfailure,active=true}:{client:Client;onfailure:(cause:unknown)=>void;active?:boolean}=$props();
  let revision=$state(0),principalId=$state(''),role=$state(''),scope=$state('enroll'),label=$state(''),lifetime=$state('86400');
  // App keys this owner-only component by its authenticated client.
  // svelte-ignore state_referenced_locally
  const model=new AccessSettings(client,()=>revision++,cause=>onfailure(cause));
  const view=$derived.by(()=>{void revision;return {data:model.data,users:model.users,secret:model.secret,busy:model.busy,error:model.error,conflict:model.conflict}});
  const roles=$derived(rolesFor(view.users.find(user=>user.id===principalId)));
  $effect(()=>{if(!roles.includes(role))role=roles[0]??''});
  let proposedAge=$state('2592000');
  onMount(()=>{void model.run(async()=>{await model.load(true);proposedAge=model.proposedAge});return ()=>model.dispose()});
  function changed(){model.clearSecret()}
  $effect(()=>{if(!active)untrack(()=>model.clearSecret())});
</script>
{#if client.isOwner}
<details class="settings-disclosure" aria-label="Remote access settings" ontoggle={event=>{if(!event.currentTarget.open)model.clearSecret()}}>
  <summary>Tokens, devices &amp; session lifetime</summary>
  <div class="settings-stack" style="margin-top:.75rem">
    {#if client.session.role==='browser'}<p class="settings-hint">This browser session expires at <time datetime={exactTime(client.session.expiresAt)}>{exactTime(client.session.expiresAt)}</time>. Activity does not extend this absolute expiry.</p>{/if}
    <div class="settings-card-header" style="margin-bottom:0">
      <p class="settings-hint">Tokens are bound to a named account and role ceiling. Session expiry is absolute; reducing the policy caps existing sessions too.</p>
      <button class="quiet" disabled={view.busy} onclick={()=>void model.run(()=>model.load())}>Refresh remote access (keep policy draft)</button>
    </div>
    {#if view.error}<p role="alert">{view.error}</p>{/if}
    {#if view.secret}
      <section class="settings-card" aria-label="Show-once token">
        <h4>Copy this token now — shown once</h4>
        <p class="settings-hint">Keep this credential private. Closing this panel or changing settings clears it. It is not saved in browser storage or copied automatically.</p>
        <output aria-label="New secret token">{view.secret}</output>
        <div class="settings-actions"><button class="quiet" onclick={()=>model.clearSecret()}>Close and forget token</button></div>
      </section>
    {/if}
    <section class="settings-card">
      <form oninput={changed} onchange={changed} onsubmit={event=>{event.preventDefault();void model.issue({principalId,role,scope,label,lifetimeSeconds:lifetime})}}>
        <fieldset disabled={view.busy}><legend>Issue an access token</legend>
          <div class="settings-form-grid">
            <label>Token principal<select bind:value={principalId} required><option value="">Choose account</option>{#each view.users.filter(user=>!user.disabled) as user}<option value={user.id}>{user.username} ({user.role})</option>{/each}</select></label>
            <label>Token role ceiling<select bind:value={role} required>{#each roles as allowed}<option value={allowed}>{allowed}</option>{/each}</select></label>
            <label>Token scope<select bind:value={scope}><option value="enroll">Browser enrollment</option><option value="api">Explicit API bearer</option></select></label>
            <label>Token/device label<input bind:value={label} maxlength="128" placeholder="e.g. iPad Safari" required/></label>
          </div>
          <label>Token lifetime in seconds{#if formatSecondsHuman(lifetime)} ({formatSecondsHuman(lifetime)}){/if}<input type="number" value={lifetime} oninput={event=>{lifetime=event.currentTarget.value}} min="3600" max="7776000" step="1" required/></label>
          <div class="settings-presets" aria-label="Token lifetime presets">
            {#each durationPresets as preset}<button type="button" class="quiet" aria-pressed={lifetime===preset.seconds} onclick={()=>{lifetime=preset.seconds;changed()}}>{preset.label}</button>{/each}
          </div>
          <p class="settings-hint">Default 24 hours; allowed 1 hour–90 days. Secrets are returned only on issue or rotation.</p>
          <div class="settings-actions"><button class="primary" disabled={!principalId||!role}>Issue token (show once)</button></div>
        </fieldset>
      </form>
    </section>
    <section class="settings-card">
      <h4>Issued tokens (no secrets)</h4>
      {#if (view.data?.tokens.length??0)===0}<p class="settings-hint">No tokens issued yet.</p>{/if}
      <ul class="settings-list">{#each view.data?.tokens??[] as token(token.id)}
        <li class="settings-row">
          <div class="settings-row-main">
            <strong>{token.label}</strong> · {token.username}
            {' '}<span class="settings-badge">{token.role}</span>
            {' '}<span class="settings-badge">{token.scope}</span>
            {' '}<span class="settings-badge" class:ok={!token.revoked} class:warn={token.revoked}>{token.revoked?'Revoked':'Active'}</span>
            <p class="settings-row-meta">Issued {exactTime(token.createdAt)} · expires {exactTime(token.expiresAt)}</p>
          </div>
          <div class="settings-row-actions">
            <button class="quiet" disabled={view.busy||token.revoked} onclick={()=>void model.rotate(token.id,token.revision)}>Rotate token {token.label}</button>
            <button class="settings-danger" disabled={view.busy||token.revoked} onclick={()=>void model.run(async()=>{await client.library.revokeToken({id:token.id});await model.load()})}>Revoke token {token.label}</button>
          </div>
        </li>
      {/each}</ul>
    </section>
    <section class="settings-card">
      <h4>Remote devices and sessions</h4>
      {#if (view.data?.devices.length??0)===0}<p class="settings-hint">No active remote devices.</p>{/if}
      <ul class="settings-list">{#each view.data?.devices??[] as device(device.id)}
        <li class="settings-row">
          <div class="settings-row-main">
            <strong>{device.label}</strong> · {device.username}
            {' '}<span class="settings-badge">{device.role}</span>
            <p class="settings-row-meta">Origin {device.origin} · expires {exactTime(device.expiresAt)} · last seen {exactTime(device.lastSeen)}</p>
          </div>
          <div class="settings-row-actions">
            <button class="settings-danger" disabled={view.busy} onclick={()=>void model.run(async()=>{await client.library.revokeDevice({id:device.id});await model.load()})}>Revoke device {device.label}</button>
          </div>
        </li>
      {/each}</ul>
    </section>
    <section class="settings-card">
      <form oninput={changed} onsubmit={event=>{event.preventDefault();model.proposedAge=String(proposedAge);void model.savePolicy()}}>
        <h4>Absolute remote session lifetime</h4>
        <p class="settings-hint">Current maximum {formatSecondsHuman(view.data?.policy.maxAgeSeconds)||'loading'} ({view.data?.policy.maxAgeSeconds??'loading'} seconds · revision {view.data?.policy.revision??'loading'}) · default 30 days.</p>
        <label>Proposed maximum seconds{#if formatSecondsHuman(proposedAge)} ({formatSecondsHuman(proposedAge)}){/if}<input type="number" value={proposedAge} oninput={event=>{proposedAge=event.currentTarget.value}} min="3600" max="7776000" step="1" required disabled={view.busy}/></label>
        <div class="settings-presets" aria-label="Session lifetime presets">
          {#each durationPresets as preset}<button type="button" class="quiet" disabled={view.busy} aria-pressed={proposedAge===preset.seconds} onclick={()=>{proposedAge=preset.seconds;changed()}}>{preset.label}</button>{/each}
        </div>
        {#if view.conflict}<p role="alert">Policy conflict: proposed {proposedAge} seconds retained. Current {view.data?.policy.maxAgeSeconds??'unavailable; refresh required'} seconds. No automatic retry.</p><button type="button" class="quiet" disabled={view.busy||!view.data} onclick={()=>model.retryPolicy()}>Use current revision and retain proposal</button>{/if}
        <div class="settings-actions"><button class="primary" disabled={view.busy||view.conflict||!view.data}>Save absolute session lifetime</button></div>
      </form>
    </section>
  </div>
</details>
{/if}
