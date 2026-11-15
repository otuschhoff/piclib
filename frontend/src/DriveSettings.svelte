<script lang="ts">
  import {onMount,untrack} from 'svelte';
  import type {Client} from './api';
  import {DriveSettings} from './drive';
  let {client,onfailure,libraryRevision=0,active=true}:{client:Client;onfailure:(cause:unknown)=>void;libraryRevision?:number;active?:boolean}=$props();
  let mounted=$state(false);
  let revision=$state(0),selectionId=$state(''),rootId=$state(''),subpath=$state(''),folderId=$state('');
  let originalConsent=$state(false),comments=$state(false),albums=$state(false),relationships=$state(false),people=$state(false),tags=$state(false);
  let folderName=$state('Piclib managed photos'),folderConsent=$state(false),finishConsent=$state(false);
  let connectConsent=$state(false),disconnectConsent=$state(false),applyConsent=$state(false),deleteConsent=$state(false),renameConsent=$state(false);
  let decisions=$state<Record<string,string>>({});
  let stateConsent=$state<Record<string,boolean>>({});
  let historyState=$state(''),historySelection=$state('');
  // svelte-ignore state_referenced_locally
  const model=new DriveSettings(client,()=>revision++,onfailure);
  const view=$derived.by(()=>{void revision;return {data:model.data,roots:model.roots.filter(item=>item.root.kind==='managed'&&item.root.active&&!item.root.forgotten),plan:model.plan,url:model.authorizationURL,ready:model.connectionReady,folder:model.createdFolder,busy:model.busy,error:model.error}});
  const selectedRoot=$derived(view.roots.find(item=>item.root.id===rootId));
  const historyStates=$derived([...new Set(view.data?.plans.map(plan=>plan.state)??[])].sort());
  const history=$derived(view.data?.plans.filter(plan=>(!historyState||plan.state===historyState)&&(!historySelection||plan.selectionId===historySelection))??[]);
  const decisionsComplete=$derived(view.plan?.items.every(item=>item.choices.length===0||item.choices.includes(decisions[item.key]??''))??false);
  onMount(()=>{mounted=true;return ()=>{mounted=false;model.dispose()}});
  $effect(()=>{
    void libraryRevision;const visible=active;
    if(mounted)untrack(()=>{model.setVisible(visible);if(visible)model.refreshStatus()});
  });
  $effect(()=>{
    if(!active){
      connectConsent=false;finishConsent=false;disconnectConsent=false;folderConsent=false;originalConsent=false;
      applyConsent=false;deleteConsent=false;renameConsent=false;stateConsent={};
    }
  });
  function resetReview(){decisions={};applyConsent=false;deleteConsent=false;renameConsent=false}
  async function preview(id:string){resetReview();await model.preview(id)}
  function apply(){
    const plan=view.plan;if(!plan||!applyConsent||!decisionsComplete)return;
    void model.apply({id:plan.id,snapshot:plan.snapshot,confirmed:true,approveDeletes:deleteConsent,approveRenames:renameConsent,decisions:plan.items.filter(item=>item.choices.length>0).map(item=>({key:item.key,choice:decisions[item.key]??''}))});
    applyConsent=false;
  }
</script>
{#if client.isOwner}
<details aria-label="Google Drive synchronization settings" data-drive-settings open ontoggle={event=>{if(!event.currentTarget.open)model.clearAuthorization()}}>
  <summary>Connection &amp; selected folders</summary>
  <p>Only explicitly selected managed subdirectories can synchronize. Unmanaged originals, the catalog database, authentication/session data, AI models and biometric vectors are never uploaded. Disconnect stops further sync work and does not delete either side.</p>
  {#if view.error}<p role="alert">{view.error}</p>{/if}
  <button disabled={view.busy} onclick={()=>void model.run(()=>model.load())}>Refresh Drive status</button>
  {#if !view.data}<p role="status">{view.error?'Drive status is unavailable. Refresh to retry; no connection state is assumed.':'Reading the recorded Drive configuration...'}</p>{/if}
  {#if view.data}
    {#each view.data.warnings as warning}<p>{warning}</p>{/each}
    <p role="status" data-drive-connection-state>{view.data.connected?'Connected':view.data.configured?'Ready to connect':'Not configured'}</p>
    <details><summary>Transfer limits &amp; safety</summary><p>Limits: {view.data.limits.files} payloads, {view.data.limits.fileBytes} bytes per payload, {view.data.limits.runBytes} bytes per run. Plans must fit the disclosed limits; partial listing is never deletion authority.</p></details>
    {#if !view.data.configured}
      <p>Drive is not configured. The trusted startup operator must supply a protected OAuth client configuration. No credentials or local configuration paths can be supplied from this browser.</p>
    {:else if !view.data.connected}
      <label><input type="checkbox" bind:checked={connectConsent}/>I authorize connecting my Google account using only the app-created/selected-files Drive scope.</label>
      <button disabled={view.busy||!connectConsent} onclick={()=>{connectConsent=false;void model.connect()}}>Connect Google Drive in system browser</button>
      {#if view.url}<a href={view.url} target="_blank" rel="noopener noreferrer">Continue authorization at Google</a><p>After authorization, return here and refresh status. Never paste authorization codes or tokens into Piclib.</p>{/if}
      <button disabled={view.busy} onclick={()=>void model.checkConnection()}>Check completed Google authorization</button>
      {#if view.ready}
        <p>Google returned a private authorization receipt. Only this original owner session can finish connecting.</p>
        <label><input type="checkbox" bind:checked={finishConsent}/>Complete the pending Google Drive connection from this owner session.</label>
        <button disabled={view.busy||!finishConsent} onclick={()=>{finishConsent=false;void model.finish()}}>Finish connecting Google Drive</button>
      {/if}
    {:else}
      <p>Connected account: {view.data.account}</p>
      <label><input type="checkbox" bind:checked={disconnectConsent}/>Stop synchronization and forget the stored Drive connection without deleting photos.</label>
      <button disabled={!disconnectConsent} onclick={()=>{disconnectConsent=false;resetReview();void model.disconnect()}}>Disconnect Google Drive</button>
      <form onsubmit={event=>{event.preventDefault();if(folderConsent){folderConsent=false;void model.createFolder(folderName)}}}>
        <fieldset disabled={view.busy}>
          <legend>Create an app-authorized Drive folder</legend>
          <label>New Drive folder name<input bind:value={folderName} required maxlength="120"/></label>
          <label><input type="checkbox" bind:checked={folderConsent}/>Create a new folder in this connected account (no photos transferred).</label>
          <button disabled={!folderConsent}>Create new Drive synchronization folder</button>
        </fieldset>
      </form>
      {#if view.folder}<p>Created {view.folder.name} · account {view.folder.account} · folder ID {view.folder.id}</p><button disabled={view.busy} onclick={()=>{folderId=view.folder?.id??''}}>Use this new folder for the selection</button>{/if}
      <form onsubmit={event=>{
        event.preventDefault();
        if(!selectedRoot||!originalConsent)return;
        resetReview();
        void model.saveSelection({id:selectionId,rootId,subpath,folderId,originalMetadataConsent:originalConsent,comments,albums,relationships,people,tags});
      }}>
        <fieldset disabled={view.busy}>
          <legend>{selectionId?'Edit an existing selection':'Select a managed subtree and authorized Drive folder'}</legend>
          {#if selectionId}<p>Editing selection {selectionId}. Changed bindings require fresh review.</p><button type="button" onclick={()=>{selectionId='';rootId='';subpath='';folderId='';originalConsent=false;comments=false;albums=false;relationships=false;people=false;tags=false;resetReview()}}>Start a new selection instead</button>{/if}
          <label>Managed root<select bind:value={rootId} required><option value="">Choose managed root</option>{#each view.roots as item}<option value={item.root.id}>{item.root.name} {item.writeApproved?'(write approved)':'(read only)'}</option>{/each}</select></label>
          <label>Relative managed subdirectory<input bind:value={subpath} placeholder="Empty selects the root" maxlength="1024"/></label>
          <label>App-authorized Drive folder ID<input bind:value={folderId} required maxlength="256" autocomplete="off"/></label>
          <p>Names are not identities. Folder/account/root IDs and revisions bind this selection. Overlapping subtrees or remote folders are rejected. An arbitrary existing folder ID does not grant Piclib access.</p>
          <label><input type="checkbox" bind:checked={originalConsent} required/>I approve uploading original payloads, including any embedded names, dates, locations or other metadata. Embedded metadata is not scrubbed.</label>
          <label><input type="checkbox" bind:checked={comments}/>Include portable comments and their approved annotation content</label>
          <label><input type="checkbox" bind:checked={tags}/>Include logical tag labels and assignments in approved portable metadata (embedded original tags are not scrubbed)</label>
          <label><input type="checkbox" bind:checked={albums}/>Include portable album names and memberships</label>
          <label><input type="checkbox" bind:checked={relationships}/>Include portable edition/version relationships</label>
          <label><input type="checkbox" bind:checked={people}/>Separately approve portable person names and face geometry (never biometric vectors or keys)</label>
          <button disabled={!rootId||!folderId||!originalConsent}>Save synchronization selection</button>
        </fieldset>
      </form>
      <h3>Selections and last verified state</h3>
      <ul>{#each view.data.selections as selection(selection.id)}
        <li>Managed root {selection.rootId} / {selection.subpath||'(root)'} → Drive folder {selection.folderId} · {selection.state} · {selection.enabled?'enabled':'disabled'} · last verified {selection.verifiedAt||'never'}
          <button disabled={view.busy||!selection.enabled} onclick={()=>void preview(selection.id)}>Preview selection {selection.id}</button>
          <button disabled={view.busy} onclick={()=>{selectionId=selection.id;rootId=selection.rootId;subpath=selection.subpath;folderId=selection.folderId;originalConsent=false;comments=selection.comments;albums=selection.albums;relationships=selection.relationships;people=selection.people;tags=selection.tags;resetReview()}}>Edit selection {selection.id}</button>
          <label><input type="checkbox" checked={stateConsent[selection.id]??false} onchange={event=>{stateConsent={...stateConsent,[selection.id]:event.currentTarget.checked}}}/>Approve {selection.enabled?'disabling':'re-enabling'} this selection; fresh review is still required before any transfer.</label>
          <button disabled={view.busy||!stateConsent[selection.id]} onclick={()=>{stateConsent={...stateConsent,[selection.id]:false};resetReview();void model.selectionState(selection.id,!selection.enabled)}}>{selection.enabled?'Disable':'Re-enable'} selection {selection.id}</button>
        </li>
      {/each}</ul>
      {#if view.plan}
        <section aria-label="Reviewed Drive synchronization plan">
          <h3>Read-only comparison — {view.plan.state}</h3>
          <p>Plan {view.plan.id} · {view.plan.bytes} bytes. Nothing is transferred by preview. Both sides are revalidated before apply. Missing files and incomplete listings never authorize automatic deletion.</p>
          {#each view.plan.warnings as warning}<p>{warning}</p>{/each}
          <ul>{#each view.plan.items as item(item.key)}
            <li><strong>{item.path}</strong> · {item.classification} · {item.bytes} bytes
              <p>Local SHA-256: {item.localHash||'none'} · remote SHA-256: {item.remoteHash||'none'} · remote ID: {item.remoteId||'none'}</p>
              <p>Local metadata: {item.localMetadataHash||'none'} · remote metadata: {item.remoteMetadataHash||'none'}</p>
              {#each item.fieldChanges as change}<pre>{JSON.stringify(change,null,2)}</pre>{/each}
              {#if item.outgoingMetadata}<details><summary>Exact outgoing portable metadata</summary><pre>{JSON.stringify(item.outgoingMetadata,null,2)}</pre></details>{/if}
              {#if item.incomingMetadata}<details><summary>Untrusted incoming metadata to review</summary><pre>{JSON.stringify(item.incomingMetadata,null,2)}</pre></details>{/if}
              {#if item.choices.length>0}<label>Decision for {item.path}<select value={decisions[item.key]??''} onchange={event=>{decisions={...decisions,[item.key]:event.currentTarget.value};applyConsent=false}} required><option value="">Choose explicitly</option>{#each item.choices as choice}<option value={choice}>{choice.replaceAll('_',' ')}</option>{/each}</select></label>{/if}
            </li>
          {/each}</ul>
          <label><input type="checkbox" bind:checked={deleteConsent}/>Separately approve only the selected deletion decisions: local recovery or Drive trash, never permanent deletion.</label>
          <label><input type="checkbox" bind:checked={renameConsent}/>Separately approve only the selected rename decisions.</label>
          <label><input type="checkbox" bind:checked={applyConsent}/>I reviewed every selected payload/metadata/conflict decision and approve this exact preview.</label>
          <button disabled={view.busy||view.plan.state!=='preview'||!applyConsent||!decisionsComplete} onclick={apply}>Apply reviewed Drive plan</button>
        </section>
      {/if}
      <h3>Durable transfers and review history</h3>
      <label>Filter Drive history by state<select bind:value={historyState}><option value="">All states</option>{#each historyStates as state}<option value={state}>{state}</option>{/each}</select></label>
      <label>Filter Drive history by selection<select bind:value={historySelection}><option value="">All selections</option>{#each view.data.selections as selection}<option value={selection.id}>{selection.id} / {selection.subpath||'(root)'}</option>{/each}</select></label>
      {#if history.length===0}<p>No matching plans in the available history.</p>{/if}
      <ul>{#each history as plan(plan.id)}
        <li>Plan {plan.id} · {plan.state} · {plan.processedBytes} / {plan.bytes} bytes · last verified {plan.verifiedAt||'never'}
          {#if plan.error}<p role="alert">{plan.error}</p>{/if}
          {#if plan.retryAt}<p>Retry not before {plan.retryAt}</p>{/if}
          <details><summary>Inspect recorded items for plan {plan.id}</summary><ul>{#each plan.items as item}<li>{item.path} · {item.classification} · {item.bytes} bytes · local SHA-256 {item.localHash||'none'} · remote SHA-256 {item.remoteHash||'none'}{#each item.fieldChanges as change}<p>{change.field}: {change.classification}</p>{/each}</li>{/each}</ul></details>
          <button disabled={view.busy} onclick={()=>void model.control(plan.id,'pause')}>Pause plan {plan.id}</button>
          <button disabled={view.busy} onclick={()=>void model.control(plan.id,'retry')}>Explicitly retry plan {plan.id}</button>
        </li>
      {/each}</ul>
    {/if}
  {/if}
</details>
{/if}
