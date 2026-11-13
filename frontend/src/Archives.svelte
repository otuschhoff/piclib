<script lang="ts">
  import {onMount} from 'svelte';
  import {APIError,type Client} from './api';
  import {parseArchiveDTO,type ArchiveDTO} from './contracts';
  let {client,onfailure}:{client:Client;onfailure:(cause:unknown)=>void}=$props();
  let open=false,mounted=false,epoch=0;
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
    if(mounted&&active===epoch&&open){classifyApproved=false;status=`Classification ${job.id} queued without cataloging staged photos. Refresh detected collections after it completes; archive references are never permanent.`}
  }
  async function discard(){
    if(!archive||!discardApproved)return;
    const active=epoch;const value=await client.library.discardArchive(archive.id);
    if(mounted&&active===epoch&&open){save(value);status='Owned private stage discarded. Managed copies and immutable migration reports are retained.'}
  }
  onMount(()=>{mounted=true;return()=>{mounted=false;epoch++}});
</script>

{#if client.isOwner}
<details data-archives ontoggle={event=>{open=event.currentTarget.open;if(open)void act(refresh);else epoch++}}>
  <summary>Privately stage multipart Takeout ZIP archives</summary>
  <p>Archives belong to the current owner principal. Declared numbered ZIP files are independent ZIP parts, not split-disk archives. Never upload personal content without permission. Staging is not a backup or completed import.</p>
  <p>Limits: 16 parts, 64 MiB per part, 128 MiB compressed total, 512 MiB expanded; four active sets globally and two per owner. ZIP64, encrypted/split ZIPs, links, traversal, comparison collisions and unsafe expansion are rejected. Larger exports must be extracted independently into an authorized source directory.</p>
  {#if error}<p role="alert">{error}</p>{/if}
  {#if status}<p role="status">{status}</p>{/if}
  <button disabled={busy} onclick={()=>void act(refresh)}>Refresh private archive sets</button>
  <form onsubmit={event=>{event.preventDefault();void act(start)}}>
    <label>Declared ZIP part count<input type="number" min="1" max="16" step="1" bind:value={expectedParts} disabled={busy} required/></label>
    <label><input type="checkbox" bind:checked={startApproved} disabled={busy}/> I declare this exact numbered part count and approve bounded private staging only.</label>
    <button disabled={busy||!startApproved||!Number.isInteger(expectedParts)||expectedParts<1||expectedParts>16}>Declare private archive set</button>
  </form>
  <label>Private archive set<select bind:value={selected} disabled={busy} onchange={()=>{files=[];extractApproved=false;classifyApproved=false;discardApproved=false}}><option value="">Choose owned archive</option>{#each archives as item(item.id)}<option value={item.id}>{item.id} · {item.state} · {item.parts.length}/{item.expectedParts} declared parts</option>{/each}</select></label>
  {#if archive}
    <p>State {archive.state} · revision {archive.revision} · {archive.parts.filter(part=>part.state==='complete').length}/{archive.expectedParts} verified numbered parts · {archive.expandedBytes} expanded bytes</p>
    {#if archive.error}<p role="alert">Persisted archive error: {archive.error}. An incomplete, interrupted or failed set never becomes a completed import.</p>{/if}
    <ul>{#each archive.parts as part}<li>Part {part.number} · {part.state} · {part.bytes} bytes · SHA-256 {part.sha256||'not yet verified'}</li>{/each}</ul>
    {#if archive.state==='incomplete'}
      <label>First submitted part number<input type="number" min="1" max={archive.expectedParts} step="1" bind:value={firstPart} disabled={busy}/></label>
      <label>ZIP files in the exact displayed numbered order<input type="file" accept=".zip,application/zip" multiple disabled={busy} onchange={event=>files=[...(event.currentTarget.files??[])]}/></label>
      <ul aria-label="Explicit ZIP part mapping">{#each mapping as part}<li>Part {part.number}: {part.file.name} · {part.file.size} bytes</li>{/each}</ul>
      <p>Filename text is never filesystem authority. Verify the numbered mapping before uploading; existing verified part numbers cannot be replaced.</p>
      <button disabled={busy||!validParts} onclick={()=>void act(upload)}>Upload exactly mapped archive parts</button>
    {/if}
    <label><input type="checkbox" bind:checked={extractApproved} disabled={busy||archive.state!=='uploaded'}/> I approve bounded extraction of the complete declared set into a new private stage, not photo import.</label>
    <button disabled={busy||archive.state!=='uploaded'||!extractApproved} onclick={()=>void act(extract)}>Extract verified private ZIP set</button>
    {#if archive.state==='ready'}
      <p>Verified extraction manifest SHA-256: {archive.manifestSha256}. Stage root {archive.rootId}; no permanent references or managed writes are allowed here.</p>
      <details><summary>Verified extracted paths and bytes</summary><ul>{#each archive.entries as entry}<li>{entry.path} · {entry.directory?'directory':entry.bytes+' bytes'} · part {entry.part} · {entry.sha256}</li>{/each}</ul></details>
      <label><input type="checkbox" bind:checked={classifyApproved} disabled={busy}/> I approve read-only inherited collection classification, without discovering staged media as permanent references.</label>
      <button disabled={busy||!classifyApproved} onclick={()=>void act(classify)}>Classify private archive collections</button>
    {/if}
    <label><input type="checkbox" bind:checked={discardApproved} disabled={busy||archive.state==='discarded'}/> I approve deletion of this owned private stage and revocation of its source grant after active migrations finish.</label>
    <button disabled={busy||!discardApproved||archive.state==='discarded'} onclick={()=>void act(discard)}>Discard owned archive staging</button>
  {/if}
</details>
{/if}
