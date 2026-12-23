<script lang="ts">
  import {onMount} from 'svelte';
  import {APIError,type Client} from './api';
  import {parseArchiveDTO,type ArchiveDTO} from './contracts';
  import {formatBytes} from './format';
  let {client,onfailure,defaultOpen=false,onclassified=()=>{}}:{client:Client;onfailure:(cause:unknown)=>void;defaultOpen?:boolean;onclassified?:()=>void}=$props();
  // svelte-ignore state_referenced_locally
  let open=$state(defaultOpen),mounted=false,epoch=0;
  let busy=$state(false),error=$state(''),status=$state(''),archives=$state<ArchiveDTO[]>([]),selected=$state('');
  let expectedParts=$state(1),firstPart=$state(1),files=$state<File[]>([]);
  let startApproved=$state(false),extractApproved=$state(false),classifyApproved=$state(false),discardApproved=$state(false);
  const archive=$derived(archives.find(item=>item.id===selected));
  const mapping=$derived(files.map((file,index)=>({number:firstPart+index,file})));
  const validParts=$derived(!!archive&&Number.isInteger(firstPart)&&mapping.length>0&&mapping.every(part=>part.number>=1&&part.number<=archive.expectedParts&&part.file.size<=64*1024*1024&&!archive.parts.some(existing=>existing.number===part.number))&&mapping.reduce((sum,part)=>sum+part.file.size,0)<=128*1024*1024);
  function save(value:ArchiveDTO){archives=[...archives.filter(item=>item.id!==value.id),value];selected=value.id;extractApproved=false;classifyApproved=false;discardApproved=false}
  async function act(work:()=>Promise<void>){
    if(busy||!mounted||!client.isOwner)return;
    const active=epoch;busy=true;error='';
    try{await work()}catch(cause){
      if(!mounted||active!==epoch)return;
      if(cause instanceof APIError&&cause.progress){
        try{save(parseArchiveDTO(cause.progress))}catch(invalid){error=invalid instanceof Error?invalid.message:String(invalid);onfailure(invalid);return}
      }
      error=cause instanceof Error?cause.message:String(cause);onfailure(cause);
    }finally{busy=false}
  }
  async function refresh(){const active=epoch;const value=await client.library.archives();if(mounted&&active===epoch&&open)archives=value.archives}
  async function start(){
    if(!startApproved)return;
    const active=epoch;const value=await client.library.startArchive({id:crypto.randomUUID(),expectedParts,confirmed:true});
    if(mounted&&active===epoch&&open){save(value);startApproved=false;status='Declared part set is incomplete. No extraction, photo import or complete-import claim has occurred.'}
  }
  async function upload(){
    if(!archive||!validParts)return;
    const active=epoch;const value=await client.archiveParts(archive.id,mapping);
    if(mounted&&active===epoch&&open){save(value);files=[];status='Submitted numbered parts verified. Extraction still requires separate consent after every declared part is present.'}
  }
  async function extract(){
    if(!archive||!extractApproved)return;
    const active=epoch;const value=await client.library.extractArchive(archive.id);
    if(mounted&&active===epoch&&open){save(value);status='Private extraction verified; this is not a completed photo import. Classify collections, review coverage, then approve managed copies separately.'}
  }
  async function classify(){
    if(!archive||!classifyApproved)return;
    const active=epoch;const job=await client.library.classifyArchive({archiveId:archive.id,confirmed:true});
    if(mounted&&active===epoch&&open){classifyApproved=false;status=`Classification ${job.id} queued. Refresh detected Takeout collections below once complete.`;onclassified()}
  }
  async function discard(){
    if(!archive||!discardApproved)return;
    const active=epoch;const value=await client.library.discardArchive(archive.id);
    if(mounted&&active===epoch&&open){save(value);status='Owned private stage discarded. Managed copies and immutable migration reports are retained.'}
  }
  onMount(()=>{mounted=true;if(defaultOpen){open=true;void act(refresh)}return()=>{mounted=false;epoch++}});
</script>

{#if client.isOwner}
<details class="settings-disclosure" data-archives open={defaultOpen||undefined} ontoggle={event=>{open=event.currentTarget.open;if(open)void act(refresh);else epoch++}}>
  <summary>Privately stage multipart Takeout ZIP archives</summary>
  <div class="settings-stack" style="margin-top:.75rem">
    <div class="settings-card-header" style="margin-bottom:0">
      <p class="settings-hint" style="margin:0">Staging is not a backup or completed import. Limits: up to 16 parts, 64 MiB per part, 128 MiB compressed total, 512 MiB expanded. Larger exports should be extracted to a folder first.</p>
      <button class="quiet" disabled={busy} onclick={()=>void act(refresh)}>Refresh private archive sets</button>
    </div>
    {#if error}<p role="alert">{error}</p>{/if}
    {#if status}<p role="status">{status}</p>{/if}
    <section class="settings-card">
      <form onsubmit={event=>{event.preventDefault();void act(start)}}>
        <div class="settings-form-grid">
          <label>Declared ZIP part count<input type="number" min="1" max="16" step="1" bind:value={expectedParts} disabled={busy} required/></label>
          {#if archives.length}
            <label>Existing archive set<select bind:value={selected} disabled={busy} onchange={()=>{files=[];extractApproved=false;classifyApproved=false;discardApproved=false}}><option value="">Choose owned archive</option>{#each archives as item(item.id)}<option value={item.id}>{item.id.slice(0,8)}… · {item.state} · {item.parts.length}/{item.expectedParts} parts</option>{/each}</select></label>
          {/if}
        </div>
        <label><input type="checkbox" bind:checked={startApproved} disabled={busy}/> I declare this exact numbered part count and approve bounded private staging only.</label>
        <div class="settings-actions">
          <button class="primary" disabled={busy||!startApproved||!Number.isInteger(expectedParts)||expectedParts<1||expectedParts>16}>Declare private archive set</button>
        </div>
      </form>
    </section>
    {#if archive}
      <section class="settings-card">
        <div class="settings-card-header">
          <div>
            <h4>Archive {archive.id.slice(0,8)}…</h4>
            <p>{archive.parts.filter(part=>part.state==='complete').length}/{archive.expectedParts} verified numbered parts{#if Number(archive.expandedBytes)>0} · {formatBytes(archive.expandedBytes)} expanded{/if}</p>
          </div>
          <span class="settings-badge" class:ok={archive.state==='ready'} class:warn={archive.state==='incomplete'||archive.state==='failed'}>State {archive.state}</span>
        </div>
        {#if archive.error}<p role="alert">Archive error: {archive.error}.</p>{/if}
        {#if archive.parts.length}
          <ul class="settings-list">{#each archive.parts as part}<li class="settings-row"><div class="settings-row-main"><strong>Part {part.number}</strong> <span class="settings-badge" class:ok={part.state==='complete'}>{part.state}</span> <span class="settings-hint">{formatBytes(part.bytes)}</span></div></li>{/each}</ul>
        {/if}
        {#if archive.state==='incomplete'}
          <div class="settings-form-grid" style="margin-top:.75rem">
            <label>First submitted part number<input type="number" min="1" max={archive.expectedParts} step="1" bind:value={firstPart} disabled={busy}/></label>
            <label>Choose Takeout ZIP file(s)<input type="file" accept=".zip,application/zip" multiple disabled={busy} onchange={event=>files=[...(event.currentTarget.files??[])]}/></label>
          </div>
          {#if mapping.length}
            <ul class="settings-list" aria-label="Explicit ZIP part mapping">{#each mapping as part}<li class="settings-row"><div class="settings-row-main"><strong>Part {part.number}:</strong> {part.file.name} <span class="settings-hint">({formatBytes(String(part.file.size))})</span></div></li>{/each}</ul>
          {/if}
          <div class="settings-actions">
            <button class="primary" disabled={busy||!validParts} onclick={()=>void act(upload)}>Upload exactly mapped archive parts</button>
          </div>
        {/if}
        {#if archive.state==='incomplete'||archive.state==='uploaded'}
          <label style="margin-top:.75rem"><input type="checkbox" bind:checked={extractApproved} disabled={busy||archive.state!=='uploaded'}/> I approve bounded extraction into private staging.</label>
          <div class="settings-actions">
            <button class="primary" disabled={busy||archive.state!=='uploaded'||!extractApproved} onclick={()=>void act(extract)}>Extract verified private ZIP set</button>
          </div>
        {/if}
        {#if archive.state==='ready'}
          <p class="settings-hint">Extraction verified ({archive.entries.length} entries). Classify to detect Google Photos Takeout collections.</p>
          <details class="settings-disclosure"><summary>Inspect extracted paths ({archive.entries.length})</summary><ul class="settings-list">{#each archive.entries.slice(0,100) as entry}<li class="settings-row"><div class="settings-row-main"><strong>{entry.path}</strong> <span class="settings-hint">{entry.directory?'directory':formatBytes(entry.bytes)} · part {entry.part}</span></div></li>{/each}</ul></details>
          <label style="margin-top:.75rem"><input type="checkbox" bind:checked={classifyApproved} disabled={busy}/> I approve read-only inherited collection classification.</label>
          <div class="settings-actions">
            <button class="primary" disabled={busy||!classifyApproved} onclick={()=>void act(classify)}>Classify private archive collections</button>
          </div>
        {/if}
        {#if archive.state!=='discarded'}
          <details class="settings-disclosure">
            <summary>Discard private staging</summary>
            <label style="margin-top:.5rem"><input type="checkbox" bind:checked={discardApproved} disabled={busy}/> I approve deletion of this owned private stage after active imports finish.</label>
            <div class="settings-actions"><button class="settings-danger" disabled={busy||!discardApproved} onclick={()=>void act(discard)}>Discard owned archive staging</button></div>
          </details>
        {/if}
      </section>
    {/if}
  </div>
</details>
{/if}
