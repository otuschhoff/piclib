<script lang="ts">
  import {onMount,untrack} from 'svelte';
  import type {Client} from './api';
  import {AccessSettings,rolesFor,exactTime} from './access';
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
<details aria-label="Remote access settings" ontoggle={event=>{if(!event.currentTarget.open)model.clearSecret()}}>
  <summary>Tokens, devices &amp; session lifetime</summary>
  {#if client.session.role==='browser'}<p>This browser session expires at <time datetime={exactTime(client.session.expiresAt)}>{exactTime(client.session.expiresAt)}</time>. Activity does not extend this absolute expiry.</p>{/if}
  <p>Tokens are bound to a named account and role ceiling. Session expiry is absolute, not extended by activity. Reducing the policy caps existing sessions too. Ordinary restarts preserve unexpired remote sessions; revocation, logout and listener stop end affected sessions.</p>
  {#if view.error}<p role="alert">{view.error}</p>{/if}
  {#if view.secret}
    <section aria-label="Show-once token">
      <h3>Copy this token now — shown once</h3>
      <p>Keep this credential private. Closing this panel or changing settings clears it. It is not saved in browser storage or copied automatically.</p>
      <output aria-label="New secret token">{view.secret}</output>
      <button onclick={()=>model.clearSecret()}>Close and forget token</button>
    </section>
  {/if}
  <button disabled={view.busy} onclick={()=>void model.run(()=>model.load())}>Refresh remote access (keep policy draft)</button>
  <form oninput={changed} onchange={changed} onsubmit={event=>{event.preventDefault();void model.issue({principalId,role,scope,label,lifetimeSeconds:lifetime})}}>
    <fieldset disabled={view.busy}><legend>Issue an access token</legend>
      <label>Token principal<select bind:value={principalId} required><option value="">Choose account</option>{#each view.users.filter(user=>!user.disabled) as user}<option value={user.id}>{user.username} ({user.role})</option>{/each}</select></label>
      <label>Token role ceiling<select bind:value={role} required>{#each roles as allowed}<option value={allowed}>{allowed}</option>{/each}</select></label>
      <label>Token scope<select bind:value={scope}><option value="enroll">Browser enrollment</option><option value="api">Explicit API bearer</option></select></label>
      <label>Token/device label<input bind:value={label} maxlength="128" required/></label>
      <label>Token lifetime in seconds<input type="number" value={lifetime} oninput={event=>{lifetime=event.currentTarget.value}} min="3600" max="7776000" step="1" required/></label>
      <p>Default 24 hours; allowed 1 hour–90 days. Secrets are returned only on issue or rotation.</p>
      <button disabled={!principalId||!role}>Issue token (show once)</button>
    </fieldset>
  </form>
  <h3>Issued tokens (no secrets)</h3>
  <ul>{#each view.data?.tokens??[] as token(token.id)}
    <li>{token.username} · principal {token.principalId} · {token.role} · {token.scope} · {token.label} · issued {exactTime(token.createdAt)} · expires {exactTime(token.expiresAt)} · {token.revoked?'revoked':'active'}
      <button disabled={view.busy||token.revoked} onclick={()=>void model.rotate(token.id,token.revision)}>Rotate token {token.label}</button>
      <button disabled={view.busy||token.revoked} onclick={()=>void model.run(async()=>{await client.library.revokeToken({id:token.id});await model.load()})}>Revoke token {token.label}</button>
    </li>
  {/each}</ul>
  <h3>Remote devices and sessions</h3>
  <ul>{#each view.data?.devices??[] as device(device.id)}
    <li>{device.username} · principal {device.principalId} · {device.role} · {device.label} · origin {device.origin} · created {exactTime(device.createdAt)} · expires {exactTime(device.expiresAt)} · last seen {exactTime(device.lastSeen)}
      <button disabled={view.busy} onclick={()=>void model.run(async()=>{await client.library.revokeDevice({id:device.id});await model.load()})}>Revoke device {device.label}</button>
    </li>
  {/each}</ul>
  <form oninput={changed} onsubmit={event=>{event.preventDefault();model.proposedAge=String(proposedAge);void model.savePolicy()}}>
    <h3>Absolute remote session lifetime</h3>
    <p>Current maximum {view.data?.policy.maxAgeSeconds??'loading'} seconds · revision {view.data?.policy.revision??'loading'} · default 30 days.</p>
    <label>Proposed maximum seconds<input type="number" value={proposedAge} oninput={event=>{proposedAge=event.currentTarget.value}} min="3600" max="7776000" step="1" required disabled={view.busy}/></label>
    {#if view.conflict}<p role="alert">Policy conflict: proposed {proposedAge} seconds retained. Current {view.data?.policy.maxAgeSeconds??'unavailable; refresh required'} seconds. No automatic retry.</p><button type="button" disabled={view.busy||!view.data} onclick={()=>model.retryPolicy()}>Use current revision and retain proposal</button>{/if}
    <button disabled={view.busy||view.conflict||!view.data}>Save absolute session lifetime</button>
  </form>
</details>
{/if}
