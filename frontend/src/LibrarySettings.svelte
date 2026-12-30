<script lang="ts">
  import {tick,type Snippet} from 'svelte';
  import type {Client} from './api';
  import AccessSettings from './AccessSettings.svelte';
  import DriveSettings from './DriveSettings.svelte';
  import Users from './Users.svelte';
  import TagManagement from './TagManagement.svelte';
  import ScanSettings from './ScanSettings.svelte';
  import ThumbnailSettings from './ThumbnailSettings.svelte';
  import {nextSettingsTab,settingsTabs,type SettingsTab} from './settingsNavigation';
  import Icon from './Icon.svelte';
  import type {IconName} from './icons';
  import {defaultSidebarAppearance,sidebarItemSizes,sidebarItemSpacings,type SidebarAppearance} from './sidebarAppearance';
  const tabIcons:Record<SettingsTab,IconName>={overview:'overview',storage:'storage',appearance:'grid',drive:'cloud',users:'people',tags:'tags',performance:'performance',server:'globe'};
  const ownerOnlyTabs=new Set<SettingsTab>(['drive','users','performance','server']);
  import type {TagChoice} from './tagSelection';
  let {client,open=$bindable(false),revision,jobRevision=0,canManageUsers,statistics,server,onfailure,onlabel,
    sidebarAppearance=defaultSidebarAppearance,sidebarStorageError='',savingSidebarAppearance=false,onsidebarappearance=()=>{}}:{
    client:Client;open?:boolean;revision:number;jobRevision?:number;canManageUsers:boolean;
    statistics:Snippet<[boolean,boolean]>;server:Snippet<[boolean]>;onfailure:(cause:unknown)=>void;onlabel?:(tag:TagChoice)=>void;
    sidebarAppearance?:SidebarAppearance;sidebarStorageError?:string;savingSidebarAppearance?:boolean;onsidebarappearance?:(value:SidebarAppearance)=>void;
  }=$props();
  let tab=$state<SettingsTab>('overview');
  let activated=$state(false),visited=$state<SettingsTab[]>([]);
  let dialog=$state<HTMLDialogElement>();
  let opener:HTMLElement|null=null;
  $effect(()=>{
    if(open&&dialog&&!dialog.open){
      activated=true;
      opener=document.activeElement instanceof HTMLElement?document.activeElement:null;
      dialog.show();
      void tick().then(()=>{if(dialog?.open)dialog.querySelector<HTMLButtonElement>('[role="tab"][aria-selected="true"]')?.focus()});
    }else if(!open&&dialog?.open){
      dialog.close();
      if(opener?.isConnected)opener.focus();
      opener=null;
    }
  });
  function choose(next:SettingsTab){tab=next;if(!visited.includes(next))visited=[...visited,next]}
  function closed(){
    if(dialog?.open)return;
    open=false;
    if(opener?.isConnected)opener.focus();
    opener=null;
  }
  function keyboard(event:KeyboardEvent){
    if(event.key==='Escape'){event.preventDefault();open=false;return}
    if(!(event.target instanceof HTMLElement)||event.target.getAttribute('role')!=='tab')return;
    const next=nextSettingsTab(tab,event.key);
    if(next){event.preventDefault();choose(next);void tick().then(()=>dialog?.querySelector<HTMLButtonElement>(`[data-settings-tab="${next}"]`)?.focus())}
  }
</script>

<dialog class="library-settings" data-library-preferences bind:this={dialog} aria-labelledby="library-settings-heading" aria-modal="false" onclose={closed} onkeydown={keyboard}>
  {#if open||activated}
    <header class="settings-header">
      <div><h2 id="library-settings-heading">Settings</h2><p>Manage your library. Browsing and background jobs can continue.</p></div>
      <button class="quiet icon-button" onclick={()=>{open=false}} data-close-settings aria-label="Close Settings" title="Close Settings (Escape)"><Icon name="close"/></button>
    </header>
    <div class="settings-tabs" role="tablist" aria-label="Settings sections">
      {#each settingsTabs as item}
        <button id={'settings-tab-'+item.id} role="tab" data-settings-tab={item.id} aria-selected={tab===item.id} aria-controls="settings-panel" tabindex={tab===item.id?0:-1} onclick={()=>choose(item.id)}><Icon name={tabIcons[item.id]}/>{item.label}{#if !client.isOwner&&ownerOnlyTabs.has(item.id)}<Icon name="lock"/>{/if}</button>
      {/each}
    </div>
    <div role="tabpanel" id="settings-panel" aria-labelledby={'settings-tab-'+tab} tabindex="0">
      <div hidden={tab!=='overview'&&tab!=='storage'}>
        {@render statistics(tab==='storage',open&&(tab==='overview'||tab==='storage'))}
      </div>
      {#if tab==='appearance'}
        <div class="settings-stack">
          <section class="settings-card">
            <div class="settings-card-header">
              <div><h3>Library sidebar</h3><p>Changes apply immediately and are saved on this device.</p></div>
              <button type="button" class="quiet" disabled={savingSidebarAppearance} data-reset-sidebar-appearance onclick={()=>onsidebarappearance(defaultSidebarAppearance)}>Reset sidebar appearance</button>
            </div>
            <div class="sidebar-appearance">
              <label>Item size <select value={sidebarAppearance.size} disabled={savingSidebarAppearance} data-sidebar-item-size onchange={event=>{
                const option=sidebarItemSizes.find(option=>String(option.value)===event.currentTarget.value);
                if(option)onsidebarappearance({...sidebarAppearance,size:option.value});
              }}>
                {#each sidebarItemSizes as {value,label} (value)}<option {value}>{label}</option>{/each}
              </select></label>
              <label>Item spacing <select value={sidebarAppearance.spacing} disabled={savingSidebarAppearance} data-sidebar-item-spacing onchange={event=>{
                const option=sidebarItemSpacings.find(option=>String(option.value)===event.currentTarget.value);
                if(option)onsidebarappearance({...sidebarAppearance,spacing:option.value});
              }}>
                {#each sidebarItemSpacings as {value,label} (value)}<option {value}>{label}</option>{/each}
              </select></label>
            </div>
            <div class="sidebar-preview" aria-hidden="true" style:font-size={`${sidebarAppearance.size}px`} style:gap={`${sidebarAppearance.spacing}px`}>
              <span class="sidebar-preview-row active"><Icon name="image"/>All photos</span>
              <span class="sidebar-preview-row"><Icon name="album"/>Summer trip</span>
              <span class="sidebar-preview-row"><Icon name="tags"/>Favorites</span>
            </div>
            {#if sidebarStorageError}<p role="status">{sidebarStorageError}</p>{/if}
          </section>
        </div>
      {/if}
      {#if visited.includes('drive')}<div hidden={tab!=='drive'}>
        <h3>Google Drive</h3>
        {#if client.isOwner}<DriveSettings {client} active={open&&tab==='drive'} libraryRevision={revision+jobRevision} {onfailure}/>
        {:else}<p class="settings-restricted">Only the owner can connect Drive or change selections. You can see public synchronization counts in Overview and Storage; account details and credentials stay private.</p>{/if}
      </div>{/if}
      {#if visited.includes('users')}<div hidden={tab!=='users'}>
        <h3>Users &amp; sessions</h3>
        {#if client.isOwner}
          {#if canManageUsers}<Users {client} active={open&&tab==='users'} {onfailure}/>{/if}
          <AccessSettings {client} active={open&&tab==='users'} {onfailure}/>
        {:else}<p class="settings-restricted">Only the owner can manage users, tokens, devices and session lifetime. You are signed in as {client.accessRole}.</p>{/if}
      </div>{/if}
      {#if visited.includes('tags')}<div hidden={tab!=='tags'}>
        <TagManagement {client} {onfailure} {revision} active={open&&tab==='tags'} onshow={onlabel}/>
      </div>{/if}
      {#if visited.includes('performance')}<div hidden={tab!=='performance'}>
        <ThumbnailSettings {client} active={open&&tab==='performance'} {onfailure}/>
        <ScanSettings {client} active={open&&tab==='performance'} {onfailure}/>
      </div>{/if}
      {#if visited.includes('server')}<div hidden={tab!=='server'}>
        <h3>Server / Remote</h3>
        <p>Share this library with browsers without moving any pictures.</p>
        {#if client.isOwner}{@render server(open&&tab==='server')}
        {:else}<p class="settings-restricted">Only the owner can manage server access. No private paths or connection secrets are shown here.</p>{/if}
      </div>{/if}
    </div>
  {/if}
</dialog>

<style>
  .library-settings { position:fixed;inset:5rem 1rem 1rem auto;margin:0;width:min(64rem,calc(100vw - 2rem));max-width:calc(100vw - 2rem);height:calc(100dvh - 6rem);max-height:calc(100dvh - 6rem);overflow:hidden;z-index:30;box-shadow:0 6px 32px #0005;padding:0;border-color:var(--line) }
  .library-settings[open] { display:flex;flex-direction:column }
  header { display:flex;align-items:center;justify-content:space-between;gap:1rem;flex-shrink:0;padding:.85rem 1.25rem;background:var(--surface);border-bottom:1px solid var(--line) }
  header h2 { margin:0 }
  header p { margin:.25rem 0 0;font-size:.85rem;color:var(--muted) }
  .settings-tabs { display:flex;padding:.55rem 1.25rem;gap:.25rem;flex-wrap:nowrap;overflow-x:auto;scrollbar-width:thin;flex-shrink:0;border-bottom:1px solid var(--line) }
  .settings-tabs button { flex:0 0 auto;white-space:nowrap }
  [role="tab"][aria-selected="true"] { border-color:var(--accent);background:var(--accent-soft);color:var(--accent) }
  [role="tabpanel"] { min-width:0;min-height:0;flex:1;overflow:auto;outline-offset:-3px;padding:1.25rem }
  .settings-restricted { border:1px solid var(--line);border-radius:var(--radius);padding:1rem }
  .sidebar-appearance { display:flex;flex-wrap:wrap;align-items:end;gap:12px }
  .sidebar-appearance label { display:grid;gap:4px;margin:0 }
  .sidebar-appearance select { margin:0 }
  .sidebar-preview { margin-top:1rem;padding:.65rem;border:1px solid var(--line);border-radius:var(--radius);background:var(--sidebar);display:flex;flex-direction:column;max-width:240px }
  .sidebar-preview-row { display:flex;align-items:center;gap:.5rem;padding:.25rem .5rem;border-radius:6px;color:var(--text) }
  .sidebar-preview-row.active { background:var(--accent-soft);color:var(--accent);font-weight:600 }
  @media(max-width:700px){.library-settings{inset:.5rem;width:calc(100vw - 1rem);max-width:calc(100vw - 1rem);height:calc(100dvh - 1rem);max-height:calc(100dvh - 1rem)}header{padding:1rem;gap:.5rem}header p{font-size:.85rem}.settings-tabs,[role="tabpanel"]{padding:1rem}}
</style>
