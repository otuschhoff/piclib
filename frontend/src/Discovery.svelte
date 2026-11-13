<script lang="ts">
  import {onMount,untrack} from 'svelte';
  import Collections from './Collections.svelte';
  import Archives from './Archives.svelte';
  import type {Client} from './api';
  import type {RootDTO,FileDTO,OrganizationCommand,OrganizationResult,OperationDTO} from './contracts';
  let {client,revision,desktop,photos,onfailure,onchanged=()=>{}}:{client:Client;revision:number;desktop:boolean;photos:string[];onfailure:(cause:unknown)=>void;onchanged?:()=>void|Promise<void>}=$props();
  let roots=$state<RootDTO[]>([]),files=$state<{photo:string;file:FileDTO}[]>([]);
  let approvedRoots=$state<string[]>([]);
  let chosen=$state<string[]>([]),path=$state(''),destination=$state(''),prefix=$state('Imported');
  let busy=$state(false),error=$state(''),status=$state(''),confirmed=$state(false),roleApproved=$state(false),writeApproved=$state(false);
  let plan=$state<OrganizationResult|null>(null),operation=$state<OperationDTO|null>(null),open=$state(false);
  let mounted=false,loading=false,generation=0,selection='',saved:OrganizationCommand|null=null,requestID='';
  function fail(cause:unknown):void{error=cause instanceof Error?cause.message:String(cause);onfailure(cause)}
  function invalidate():void{plan=null;saved=null;confirmed=false;writeApproved=false;requestID=''}
  function intentStamp():string{return JSON.stringify([photos,chosen,destination,prefix])}
  async function load():Promise<void>{
    if(!mounted||loading||!open)return;loading=true;
    const stamp=photos.join(','),epoch=generation;
    try{
      const current=await client.library.operationRoots();
      const entries=await Promise.all(photos.slice(0,100).map(async photo=>({photo,result:await client.library.files(photo)})));
      if(!mounted||epoch!==generation||stamp!==photos.join(','))return;
      roots=current.roots.map(x=>x.root);approvedRoots=current.roots.filter(x=>x.writeApproved).map(x=>x.root.id);
      const sources=new Set(roots.filter(x=>x.kind==='reference'&&!x.forgotten).map(x=>x.id));
      files=entries.flatMap(x=>x.result.files.filter(f=>sources.has(f.rootId)&&f.status==='present').map(file=>({photo:x.photo,file})));
      if(selection!==stamp){selection=stamp;chosen=files.map(x=>x.file.id);invalidate()}
      else if(chosen.some(id=>!files.some(x=>x.file.id===id))){chosen=chosen.filter(id=>files.some(x=>x.file.id===id));invalidate();status='Source availability changed. Review the remaining physical file selection and generate a fresh preview.'}
      if(!roots.some(x=>x.id===destination&&x.kind==='managed'&&x.active)){destination=roots.find(x=>x.default&&x.active)?.id??roots.find(x=>x.kind==='managed'&&x.active)?.id??'';invalidate()}
      if(operation){const result=await client.library.operations();operation=result.operations.find(x=>x.id===operation?.id)??operation}
    }catch(cause){if(mounted)fail(cause)}finally{loading=false}
  }
  async function act(work:()=>Promise<void>):Promise<void>{
    if(busy)return;busy=true;error='';
    try{await work();await load()}catch(cause){fail(cause)}finally{busy=false}
  }
  async function scan(root:RootDTO):Promise<void>{
    const job=await client.library.scan({rootId:root.id,requestKey:crypto.randomUUID(),forceHash:false});
    status=`Discovery scan ${job.id} queued. Metadata and duplicate evidence are indexed without moving files.`;
    await onchanged();
  }
  async function manage(root:RootDTO,action:string):Promise<void>{
    await client.library.manageRoot({rootId:root.id,expectedRevision:root.revision,action,confirmed:true});
    await onchanged();
    roleApproved=false;invalidate();
    status=action==='forget'?'Catalog references retired. Source files and retained annotations/history were not deleted.':action==='pause'?'Scan cancellation requested; completed observations remain. Rescan to continue.':'Directory configuration updated. Write consent, if needed, is separate.';
  }
  async function preview():Promise<void>{
    await act(async()=>{
      const selected=new Set(chosen);
      const input:OrganizationCommand={photos:[...new Set(files.filter(x=>selected.has(x.file.id)).map(x=>x.photo))],files:[...chosen],rootId:destination,prefix,labelOriginal:false,token:''};
      const stamp=intentStamp(),result=await client.library.organization(input);
      if(!mounted||stamp!==intentStamp()){invalidate();status='Selection changed during preview. Generate a fresh import preview.';return}
      saved=input;plan=result;
      requestID=crypto.randomUUID();confirmed=false;status='Review the exact files, metadata warnings and verified reuse before approval.';
    });
  }
  async function apply():Promise<void>{
    if(!plan||!saved||!confirmed)return;
    const preview={...saved,token:plan.token},id=requestID;
    await act(async()=>{
      operation=await client.library.applyOrganization({preview,requestId:id,mode:'copy',confirmed:true});
      status=`Managed import ${operation.id} queued. Originals stay unchanged. Track per-file results under verified imports/recovery.`;
      invalidate();
    });
  }
  $effect(()=>{revision;const stamp=photos.join(',');untrack(()=>{if(stamp!==selection){generation++;invalidate()}void load()})});
  onMount(()=>{mounted=true;const timer=setInterval(()=>void load(),1500);return()=>{mounted=false;generation++;clearInterval(timer)}});
</script>

<details data-discovery bind:open ontoggle={()=>void load()}>
  <summary>Sources: discover in place and import selected discoveries ({photos.length} photos)</summary>
  <p>Unmanaged directories are read-only sources. Albums, tags, comments and duplicate review organize the catalog, not your original folders. Configure managed storage only when ready to import.</p>
  <p>Manage sources and scans shows detailed inventory progress, unsupported files, errors and identity review.</p>
  {#if client.isOwner}<Collections {client} {onfailure}/>{/if}
  {#if client.isOwner}<Archives {client} {onfailure}/>{/if}
  {#if error}<p role="alert">{error}</p>{/if}
  {#if status}<p role="status">{status}</p>{/if}
  {#if client.isOwner && desktop}
    <form onsubmit={event=>{event.preventDefault();void act(async()=>{const root=await client.library.discoverRoot(path);path='';await scan(root)})}}>
      <label>Discover an unmanaged directory<input bind:value={path} placeholder="/absolute/photo/folder" required/></label>
      <button disabled={busy}>Discover in place</button>
    </form>
  {:else}
    <p>The server owner authorizes directories with --authorize-root before they can be discovered here. Browser paths are never treated as server filesystem authority.</p>
  {/if}
  {#if client.isOwner}<label><input type="checkbox" bind:checked={roleApproved}/> I approve the selected directory role change or removal. Managed files may receive separately approved writes; forgetting references retires catalog instances, not originals.</label>{/if}
  {#each ['managed','reference'] as kind}
    <h4>{kind==='managed'?'Managed directories':'Unmanaged discoveries'}</h4>
    <ul aria-label={kind==='managed'?'Managed directories':'Unmanaged discoveries'}>
      {#each roots.filter(x=>x.kind===kind&&!x.forgotten) as root(root.id)}
        <li data-discovery-root={root.id}>
          <strong>{root.name}</strong> ({root.id}) {root.default?'Default managed destination':''} · {root.availability}
          <p>{root.photos} photos / {root.files} files / {root.bytes} last-observed bytes; {root.missing} missing/offline catalog instances. Last successful scan: {root.lastScan||'Never'}; latest scan {root.scanState||'Not started'} {root.scanError}</p>
          {#if root.active}
            <button disabled={busy||root.availability!=='available'} onclick={()=>void act(()=>scan(root))}>Discover / rescan {root.name}</button>
            {#if client.isOwner}<button disabled={busy||!['queued','inventory','processing','reconciling','interrupted'].includes(root.scanState)} onclick={()=>void act(()=>manage(root,'pause'))}>Pause scan {root.name}</button>
            {#if kind==='reference'}
              <button disabled={busy||!roleApproved} onclick={()=>void act(()=>manage(root,'managed'))}>Use {root.name} as managed destination</button>
              <button disabled={busy||!roleApproved} onclick={()=>void act(()=>manage(root,'remove'))}>Remove {root.name}, retain offline catalog</button>
            {:else}
              <button disabled={busy||!roleApproved} onclick={()=>void act(()=>manage(root,'default'))}>Make {root.name} default</button>
              <button disabled={busy||!roleApproved} onclick={()=>void act(()=>manage(root,'reference'))}>Make {root.name} unmanaged / read-only</button>
            {/if}{/if}
          {:else}
            {#if client.isOwner}<button disabled={busy} onclick={()=>void act(()=>manage(root,'reconnect'))}>Reconnect {root.name}</button>
            {#if kind==='reference'}<button disabled={busy||!roleApproved} onclick={()=>void act(()=>manage(root,'forget'))}>Forget catalog references for {root.name}</button>{/if}{/if}
          {/if}
        </li>
      {/each}
    </ul>
  {/each}
  <p>Use a separate non-overlapping authorized directory as the managed destination. Changing roles clears write consent and invalidates old approvals; active jobs/operations must settle first.</p>
  <h4>Import selected discoveries</h4>
  {#if photos.length>100||chosen.length>200}<p role="alert">Select at most 100 photos and 200 physical files per import.</p>{/if}
  <p>Select photos in the library, then choose exact physical files below (all versions/representations are listed). Byte-identical files belonging to different photos retain separate annotations and are not silently merged; inspect duplicates before importing.</p>
  <fieldset disabled={busy}>
    {#each files as entry(entry.file.id)}
      <label><input type="checkbox" checked={chosen.includes(entry.file.id)} onchange={event=>{chosen=event.currentTarget.checked?[...chosen,entry.file.id]:chosen.filter(x=>x!==entry.file.id);invalidate()}}/> Photo {entry.photo}, file {entry.file.id}: {entry.file.path} ({entry.file.format}, source {entry.file.rootId})</label>
    {/each}
    <label>Managed import destination<select bind:value={destination} onchange={invalidate}><option value="">Choose managed destination</option>{#each roots.filter(x=>x.kind==='managed'&&x.active) as root}<option value={root.id}>{root.name}</option>{/each}</select></label>
    <label>Managed import folder<input bind:value={prefix} oninput={invalidate}/></label>
    {#if client.isOwner}<label><input type="checkbox" bind:checked={writeApproved}/> I separately approve verified publications in this managed destination.</label>
    <button disabled={!destination||!writeApproved} onclick={()=>void act(async()=>{const root=roots.find(x=>x.id===destination);if(!root)throw Error('Refresh directories before write approval');await client.library.approveWrites({rootId:root.id,expectedRevision:root.revision,approved:true});writeApproved=false;invalidate();status='Managed write consent saved. Generate a fresh import preview.'})}>Approve managed destination writes</button>
    {/if}<button disabled={!destination||!chosen.length||chosen.length>200||photos.length>100} onclick={()=>void preview()}>Preview import of selected discoveries</button>
  </fieldset>
  {#if plan}
    <section aria-label="Managed import preview">
      <p>{plan.requiredBytes} bytes to copy, {plan.availableBytes} bytes available. Expires {plan.expires}.</p>
      {#if !approvedRoots.includes(destination)}<p>Approve managed destination writes separately above before importing. A preview never grants filesystem authority.</p>{/if}
      {#each plan.errors as issue}<p role="alert">{issue}</p>{/each}
      {#each plan.items as item}<p>File {item.fileId}: {item.source} to {item.destination}. {item.reuseFileId?`Reuse verified managed file ${item.reuseFileId}`:'Copy and verify; retain original'}.</p>{#each item.errors as issue}<p role="alert">{issue}</p>{/each}{#each item.warnings as warning}<p>{warning}</p>{/each}{/each}
      <label><input type="checkbox" bind:checked={confirmed}/> I approve these exact copies/reuses and unchanged source sidecars. No unmanaged original will move or be deleted.</label>
      <button disabled={busy||!confirmed||!plan.canApply||!approvedRoots.includes(destination)} onclick={()=>void apply()}>Import selected discoveries into managed storage</button>
    </section>
  {/if}
  {#if operation}<p>Import {operation.id}: {operation.state}; {operation.processed}/{operation.total} file checkpoints, job {operation.jobState}. {operation.error}</p>{/if}
</details>
