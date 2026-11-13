<script lang="ts">
  import {onMount} from 'svelte';
  import {APIError,type Client} from './api';
  import type {PrincipalDTO,PrincipalCommand} from './contracts';
  import {principalDraft,rebasePrincipalDraft} from './userDraft';
  import RecentActivity from './RecentActivity.svelte';
  let {client,onfailure}:{client:Client;onfailure:(cause:unknown)=>void}=$props();
  let users=$state<PrincipalDTO[]>([]),editing=$state<PrincipalDTO|null>(null);
  let proposed=$state<PrincipalCommand>(principalDraft());
  let busy=$state(false),error=$state(''),message=$state(''),conflict=$state(false),current=$state<PrincipalDTO|null>(null);
  function edit(user:PrincipalDTO|null){editing=user;proposed=principalDraft(user);conflict=false;current=null;error='';message=''}
  async function load(){users=(await client.library.users()).users}
  async function refresh(){try{await load();if(conflict)current=users.find(user=>user.id===editing?.id||!editing&&user.username===proposed.username)??null}catch(cause){error=String(cause);onfailure(cause)}}
  async function save(){
    if(!client.isOwner||busy||conflict)return;
    busy=true;error='';message='';
    try{const user=await client.library.saveUser({...proposed});edit(user);message='User saved. Passwords are never returned.';await load()}
    catch(cause){
      error=cause instanceof Error?cause.message:String(cause);
      if(cause instanceof APIError&&cause.status===409){conflict=true;current=null;await refresh();message='Conflict: draft retained. Compare current and proposed values before explicitly retrying.'}
      onfailure(cause);
    }finally{busy=false}
  }
  function rebase(){if(!current||!editing)return;proposed=rebasePrincipalDraft(proposed,current);editing=current;conflict=false;message='Current revision selected; proposed draft and password retained. Save explicitly to apply.'}
  onMount(()=>{void refresh()});
</script>
{#if client.isOwner}
<details aria-label="User settings">
  <summary>Settings — users and access</summary>
  <p>One fixed owner. Editors organize and import; viewers browse and download. Albums are shared, not private. Disabling users or resetting passwords revokes their sessions.</p>
  <button disabled={busy} onclick={()=>void refresh()}>Refresh users (keep draft)</button>
  <ul>{#each users as user(user.id)}<li>{user.username} · {user.role} · {user.disabled?'disabled':'enabled'} · revision {user.revision}
    {#if user.role!=='owner'}<button disabled={busy} onclick={()=>edit(user)}>Edit access / reset password for {user.username}</button>{:else}<span>Fixed owner — use the owner password panel</span>{/if}
  </li>{/each}</ul>
  <button disabled={busy} onclick={()=>edit(null)}>New user</button>
  {#if error}<p role="alert">{error}</p>{/if}
  {#if message}<p role="status">{message}</p>{/if}
  {#if conflict}
    <section aria-label="User access conflict">
      <h3>Current vs proposed</h3>
      <p>Current: {current?`${current.username} · ${current.role} · ${current.disabled?'disabled':'enabled'} · revision ${current.revision}`:'User not found or current record unavailable; refresh before retrying.'}</p>
      <p>Proposed: {proposed.username} · {proposed.role} · {proposed.disabled?'disabled':'enabled'} · based on revision {proposed.expectedRevision||'new user'} · {proposed.password?'password reset requested (hidden)':'no password change'}</p>
      {#if editing && current && current.role!=='owner'}<button disabled={busy} onclick={rebase}>Use current revision and keep proposed draft</button>{/if}
      {#if !editing}<button disabled={busy} onclick={()=>{conflict=false;message='New-user draft retained. Choose an unused username, then save explicitly.'}}>Retry as a new user (keep draft)</button>{/if}
    </section>
  {/if}
  <form onsubmit={event=>{event.preventDefault();void save()}}>
    <fieldset disabled={busy}><legend>{editing?'Edit user access':'Create user'}</legend>
      <label>Username<input bind:value={proposed.username} required minlength="3" maxlength="64" pattern="[a-z][a-z0-9._\-]*" autocomplete="off" autocapitalize="none" spellcheck="false"/></label>
      <p>3–64 lowercase ASCII characters; start with a letter, then letters, numbers, dots, underscores or hyphens.</p>
      <label>Role<select bind:value={proposed.role}><option value="editor">Editor</option><option value="viewer">Viewer</option></select></label>
      <label><input type="checkbox" bind:checked={proposed.disabled}/> Disabled (uncheck to enable)</label>
      <label>{editing?'Reset password (leave blank to keep current)':'Initial password'}<input type="password" bind:value={proposed.password} minlength="12" maxlength="1024" required={!editing} autocomplete="new-password"/></label>
      <button type="submit" disabled={conflict}>Save user</button>
    </fieldset>
  </form>
  <RecentActivity {client} {onfailure}/>
</details>
{/if}
