<script lang="ts">
  import {tick,type Snippet} from 'svelte';
  import type {Client} from './api';
  import AccessSettings from './AccessSettings.svelte';
  import DriveSettings from './DriveSettings.svelte';
  import Users from './Users.svelte';
  import {nextSettingsTab,settingsTabs,type SettingsTab} from './settingsNavigation';
  let {client,open=$bindable(false),revision,canManageUsers,statistics,server,onfailure}:{
    client:Client;open?:boolean;revision:number;canManageUsers:boolean;
    statistics:Snippet<[boolean]>;server:Snippet;onfailure:(cause:unknown)=>void;
  }=$props();
  let tab=$state<SettingsTab>('overview');
  let dialog=$state<HTMLDialogElement>();
  let opener:HTMLElement|null=null;
  $effect(()=>{
    if(open&&dialog&&!dialog.open){
      opener=document.activeElement instanceof HTMLElement?document.activeElement:null;
      dialog.show();
      void tick().then(()=>{if(dialog?.open)dialog.querySelector<HTMLButtonElement>('[role="tab"][aria-selected="true"]')?.focus()});
    }else if(!open&&dialog?.open){
      dialog.close();tab='overview';
      if(opener?.isConnected)opener.focus();
      opener=null;
    }
  });
  function keyboard(event:KeyboardEvent){
    if(event.key==='Escape'){event.preventDefault();open=false;return}
    if(!(event.target instanceof HTMLElement)||event.target.getAttribute('role')!=='tab')return;
    const next=nextSettingsTab(tab,event.key);
    if(next){event.preventDefault();tab=next;void tick().then(()=>dialog?.querySelector<HTMLButtonElement>(`[data-settings-tab="${next}"]`)?.focus())}
  }
</script>

<dialog class="library-settings" data-library-preferences bind:this={dialog} aria-labelledby="library-settings-heading" aria-modal="false" onclose={()=>{open=false}} onkeydown={keyboard}>
  {#if open}
    <header>
      <div><h2 id="library-settings-heading">Library Settings</h2><p>Browsing and background jobs continue while this sheet is open.</p></div>
      <button onclick={()=>{open=false}} data-close-settings>Close Settings</button>
    </header>
    <div class="settings-tabs" role="tablist" aria-label="Settings sections">
      {#each settingsTabs as item}
        <button id={'settings-tab-'+item.id} role="tab" data-settings-tab={item.id} aria-selected={tab===item.id} aria-controls="settings-panel" tabindex={tab===item.id?0:-1} onclick={()=>{tab=item.id}}>{item.label}</button>
      {/each}
    </div>
    <div role="tabpanel" id="settings-panel" aria-labelledby={'settings-tab-'+tab} tabindex="0">
      {#if tab==='overview'||tab==='storage'}
        {@render statistics(tab==='storage')}
      {:else if tab==='drive'}
        <h3>Google Drive</h3>
        <p>Library-wide selected/verified/pending counts and last-observed bytes are available in Overview and Storage. They are not Google Drive quota usage.</p>
        {#if client.isOwner}<DriveSettings {client} libraryRevision={revision} {onfailure}/>
        {:else}<p>Only the library owner can connect Google Drive or administer selections. Public statistics never include account identifiers, credentials or folder bindings.</p><button disabled>Connect or configure Google Drive (owner only)</button>{/if}
      {:else if tab==='users'}
        <h3>Users &amp; sessions</h3>
        {#if client.isOwner}
          {#if canManageUsers}<Users {client} {onfailure}/>{/if}
          <AccessSettings {client} {onfailure}/>
        {:else}<p>Only the library owner can administer users, tokens, devices and session lifetime. Your current role is {client.accessRole}.</p><button disabled>Manage users and sessions (owner only)</button>{/if}
      {:else if tab==='tags'}
        <h3>Photo tags</h3>
        <p>Existing per-photo keywords are available in the catalog metadata editor and search. Dedicated tag management and bulk labeling are the next implementation phase; they are not enabled here yet.</p>
        <button disabled>Manage tags (not yet implemented)</button>
      {:else}
        <h3>Server</h3>
        {#if client.isOwner}{@render server()}
        {:else}<p>Only the owner can administer server listeners and deployment settings. No private paths or connection secrets are shown here.</p><button disabled>Configure server (owner only)</button>{/if}
      {/if}
    </div>
  {/if}
</dialog>

<style>
  .library-settings { position:fixed;inset:5rem 1rem 1rem auto;margin:0;width:min(72rem,calc(100vw - 2rem));max-width:calc(100vw - 2rem);max-height:calc(100vh - 6rem);overflow:auto;z-index:30;box-shadow:0 6px 32px #0005;padding:1.25rem }
  header { display:flex;align-items:start;justify-content:space-between;gap:1rem }
  header h2 { margin:0 }
  header p { margin:.5rem 0 }
  .settings-tabs { display:flex;padding:.5rem 0;gap:.25rem;flex-wrap:wrap }
  [role="tab"][aria-selected="true"] { border-color:#347bcb;background:#e2efff;color:#12355b }
  [role="tabpanel"] { min-width:0;outline-offset:3px }
  @media(max-width:700px){.library-settings{inset:.5rem;width:calc(100vw - 1rem);max-width:calc(100vw - 1rem);max-height:calc(100vh - 1rem)}}
</style>
