<script lang="ts">
  import {onMount} from 'svelte';
  import {APIError,type Client} from './api';
  import type {PrincipalDTO,PrincipalCommand} from './contracts';
  import {principalDraft,rebasePrincipalDraft} from './userDraft';
  import RecentActivity from './RecentActivity.svelte';
  let {client,onfailure,active=true}:{client:Client;onfailure:(cause:unknown)=>void;active?:boolean}=$props();
  let users=$state<PrincipalDTO[]>([]),editing=$state<PrincipalDTO|null>(null),editorOpen=$state(false);
  let proposed=$state<PrincipalCommand>(principalDraft());
  let busy=$state(false),error=$state(''),message=$state(''),conflict=$state(false),current=$state<PrincipalDTO|null>(null);
  let mounted=false;
  function edit(user:PrincipalDTO|null,openForm=true){editing=user;proposed=principalDraft(user);editorOpen=openForm;conflict=false;current=null;error='';message=''}
  async function load(){const result=await client.library.users();if(mounted)users=result.users}
  async function refresh(){try{await load();if(mounted&&conflict)current=users.find(user=>user.id===editing?.id||!editing&&user.username===proposed.username)??null}catch(cause){if(mounted){error=String(cause);onfailure(cause)}}}
  async function save(){
    if(!client.isOwner||busy||conflict)return;
    busy=true;error='';message='';
    try{const user=await client.library.saveUser({...proposed});if(!mounted)return;edit(user);message='User saved. Passwords are never returned.';await load()}
    catch(cause){
      if(!mounted)return;
      error=cause instanceof Error?cause.message:String(cause);
      if(cause instanceof APIError&&cause.status===409){conflict=true;current=null;await refresh();message='Conflict: draft retained. Compare current and proposed values before explicitly retrying.'}
      onfailure(cause);
    }finally{busy=false}
  }
  function rebase(){if(!current||!editing)return;proposed=rebasePrincipalDraft(proposed,current);editing=current;conflict=false;message='Current revision selected; proposed draft and password retained. Save explicitly to apply.'}
  onMount(()=>{mounted=true;void refresh();return()=>{mounted=false;proposed.password=''}});
  $effect(()=>{if(!active)proposed.password=''});
</script>
{#if client.isOwner}
<details class="settings-stack" aria-label="User settings" open>
  <summary class="sr-only">People with access</summary>
  <section class="settings-card">
    <div class="settings-card-header">
      <div>
        <h4>People with access</h4>
        <p>One fixed owner. Editors organize and import; viewers browse and download. Albums are shared, not private. Disabling users or resetting passwords revokes their sessions.</p>
      </div>
      <div class="settings-row-actions">
        <button class="quiet" disabled={busy} onclick={()=>void refresh()}>Refresh users (keep draft)</button>
        <button class="primary" disabled={busy} onclick={()=>edit(null)}>New user</button>
      </div>
    </div>
    <ul class="settings-list">{#each users as user(user.id)}
      <li class="settings-row" title={`Revision ${user.revision}`}>
        <div class="settings-row-main">
          <strong>{user.username}</strong>
          {' '}<span class="settings-badge">{user.role}</span>
          {' '}<span class="settings-badge" class:ok={!user.disabled} class:warn={user.disabled}>{user.disabled?'Disabled':'Enabled'}</span>
        </div>
        <div class="settings-row-actions">
          {#if user.role!=='owner'}<button class="quiet" disabled={busy} onclick={()=>edit(user)}>Edit access / reset password for {user.username}</button>{:else}<span class="settings-hint">Fixed owner — use the owner password panel</span>{/if}
        </div>
      </li>
    {/each}</ul>
  </section>
  {#if error}<p role="alert">{error}</p>{/if}
  {#if message}<p role="status">{message}</p>{/if}
  {#if conflict}
    <section class="settings-card" aria-label="User access conflict">
      <h4>Current vs proposed</h4>
      <p class="settings-hint">Current: {current?`${current.username} · ${current.role} · ${current.disabled?'disabled':'enabled'} · revision ${current.revision}`:'User not found or current record unavailable; refresh before retrying.'}</p>
      <p class="settings-hint">Proposed: {proposed.username} · {proposed.role} · {proposed.disabled?'disabled':'enabled'} · based on revision {proposed.expectedRevision||'new user'} · {proposed.password?'password reset requested (hidden)':'no password change'}</p>
      <div class="settings-actions">
        {#if editing && current && current.role!=='owner'}<button class="primary" disabled={busy} onclick={rebase}>Use current revision and keep proposed draft</button>{/if}
        {#if !editing}<button class="primary" disabled={busy} onclick={()=>{conflict=false;message='New-user draft retained. Choose an unused username, then save explicitly.'}}>Retry as a new user (keep draft)</button>{/if}
      </div>
    </section>
  {/if}
  <!-- Kept as <details> rather than {#if} so form validation constraints stay in SSR DOM while collapsed by default. -->
  <details class="settings-disclosure" bind:open={editorOpen}>
    <summary>{editing?`Edit user: ${editing.username}`:'Create user'}</summary>
    <form style="margin-top:.75rem" onsubmit={event=>{event.preventDefault();void save()}}>
      <fieldset disabled={busy}><legend class="sr-only">{editing?`Edit user: ${editing.username}`:'Create user'}</legend>
        <div class="settings-form-grid">
          <label>Username<input bind:value={proposed.username} required minlength="3" maxlength="64" pattern="[a-z][a-z0-9._\-]*" autocomplete="off" autocapitalize="none" spellcheck="false"/></label>
          <label>Role<select bind:value={proposed.role}><option value="editor">Editor</option><option value="viewer">Viewer</option></select></label>
          <label>{editing?'Reset password (leave blank to keep current)':'Initial password'}<input type="password" bind:value={proposed.password} minlength="12" maxlength="1024" required={!editing} autocomplete="new-password"/></label>
        </div>
        <p class="settings-hint">Username: 3–64 lowercase ASCII characters starting with a letter. Password: at least 12 characters. Leaving this section clears password fields.</p>
        <label><input type="checkbox" bind:checked={proposed.disabled}/> Disabled (uncheck to enable)</label>
        <div class="settings-actions">
          <button class="primary" type="submit" disabled={conflict}>Save user</button>
        </div>
      </fieldset>
    </form>
  </details>
  <RecentActivity {client} {onfailure}/>
</details>
{/if}
