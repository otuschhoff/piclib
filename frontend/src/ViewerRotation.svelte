<script lang="ts">
  import {onMount,untrack,type Snippet} from 'svelte';
  import type {Client} from './api';
  import {createRefresh} from './refresh';
  import type {MetadataSyncDTO,OperationDTO,RotationDTO} from './contracts';
  import Icon from './Icon.svelte';
  let {client,file,sourceRevision,photoRevision,ready,disabled=false,onchanged,onfailure,leading}:{
    client:Client;file:string;sourceRevision:string;photoRevision:string;ready:boolean;disabled?:boolean;
    onchanged:(value:RotationDTO)=>void;onfailure:(cause:unknown)=>void;leading?:Snippet;
  }=$props();
  let current=$state<RotationDTO|null>(null),plan=$state<MetadataSyncDTO|null>(null);
  let busy=$state(false),loading=$state(true),error=$state(''),status=$state(''),operation=$state('');
  let mounted=false,request=0,checking=false;
  const locked=$derived(busy||loading||!!operation||disabled||!ready);
  function fail(cause:unknown):void{
    if(!mounted)return;
    error=cause instanceof Error?cause.message:String(cause);onfailure(cause);
  }
  async function load():Promise<void>{
    const attempt=++request;loading=true;
    try{const value=await client.library.rotation(file);if(mounted&&attempt===request)current=value}
    catch(cause){if(attempt===request)fail(cause)}
    finally{if(mounted&&attempt===request)loading=false}
  }
  $effect(()=>{sourceRevision;photoRevision;untrack(()=>{plan=null;if(mounted)void load()})});
  async function rotate(clockwise:boolean):Promise<void>{
    if(locked||!current||!client.canEdit)return;
    busy=true;error='';status='';plan=null;
    try{
      const value=await client.library.rotatePhoto(file,{expectedRevision:current.photoRevision,sourceRevision:current.sourceRevision,clockwise});
      if(mounted){current=value;status='Rotation saved in the catalog. Original file unchanged.';onchanged(value)}
    }catch(cause){fail(cause);if(mounted)await load()}
    finally{if(mounted)busy=false}
  }
  async function previewCommit():Promise<void>{
    if(locked||!current?.canCommit||!client.isOwner)return;
    busy=true;error='';status='';
    try{
      const value=await client.library.metadataSyncPreview({requestId:crypto.randomUUID(),file,orientation:true,jpeg:false,description:false,rating:false,tags:false,date:false,location:false,provenance:false,newFullFilename:false});
      if(mounted)plan=value;
    }catch(cause){fail(cause)}
    finally{if(mounted)busy=false}
  }
  async function outcome(value:OperationDTO):Promise<void>{
    if(!mounted)return;
    if(value.state==='completed'){
      operation='';status='Rotation saved to the file. The original is retained in file recovery.';
      const rotation=await client.library.rotation(file);
      if(mounted){current=rotation;onchanged(rotation)}
    }else if(['failed','interrupted','cancelled','completed_with_errors','needs_attention'].includes(value.state)||['failed','interrupted','cancelled','completed_with_errors'].includes(value.jobState)){
      operation='';
      throw Error('Rotation file commit needs attention in Activity / file recovery. '+(value.error||value.state));
    }
  }
  async function commit():Promise<void>{
    if(locked||!plan||!plan.writeApproved)return;
    busy=true;error='';
    const approved=plan;plan=null;
    try{
      const value=await client.library.metadataSyncApply({id:approved.id,token:approved.token,confirmed:true,conflictsConfirmed:true,jpegConsent:approved.jpeg,orientationConsent:true});
      if(mounted){operation=value.id;status='Saving file orientation with a recovery backup...';await outcome(value)}
    }catch(cause){fail(cause)}
    finally{if(mounted){busy=false;if(operation)void checkOperation()}}
  }
  const operationRefresh=createRefresh(checkOperationSnapshot,fail);
  function checkOperation():Promise<void>{return operationRefresh.request()}
  async function checkOperationSnapshot():Promise<void>{
    if(!operation||checking||busy)return;
    checking=true;
    try{
      const id=operation,result=await client.library.operations();
      if(!mounted||operation!==id)return;
      const value=result.operations.find(item=>item.id===id);
      if(!value)throw Error('Rotation operation is no longer listed. Check Activity / file recovery before retrying.');
      await outcome(value);
    }catch(cause){operation='';fail(cause)}
    finally{checking=false}
  }
  onMount(()=>{
    mounted=true;void load();
    const unsubscribe=client.subscribeInvalidation(()=>{if(operation)void checkOperation()});
    return()=>{mounted=false;request++;unsubscribe();operationRefresh.dispose()};
  });
</script>

<div class="viewer-rotation" data-viewer-rotation>
  <div class="viewer-controls" role="group" aria-label="Photo viewer controls">
    {@render leading?.()}
    {#if client.canEdit}
      <button class="quiet icon-button" data-viewer-rotate="left" title="Rotate 90 degrees left; save in catalog only" aria-label="Rotate left" disabled={locked||!current} onclick={()=>void rotate(false)}><Icon name="rotateLeft"/></button>
      <button class="quiet icon-button" data-viewer-rotate="right" title="Rotate 90 degrees right; save in catalog only" aria-label="Rotate right" disabled={locked||!current} onclick={()=>void rotate(true)}><Icon name="rotateRight"/></button>
      <button class="quiet icon-button" data-viewer-commit-rotation aria-label="Save rotation to file" title={!client.isOwner?'Save rotation to file (owner only)':current?.commitReason||'Save rotation to file (review first)'} disabled={locked||!current?.canCommit||!client.isOwner} onclick={()=>void previewCommit()}><Icon name="save"/></button>
    {/if}
  </div>
  {#if client.canEdit}
    {#if disabled}<small>Save or discard inspector drafts before rotating.</small>{/if}
    {#if current?.commitReason}<span class="sr-only" data-rotation-commit-reason>{current.commitReason}</span>{/if}
  {/if}
  {#if error}<p role="alert">{error} <button class="quiet" disabled={busy} onclick={()=>{error='';void load()}}>Refresh rotation</button></p>{/if}
  {#if status}<p role="status" data-rotation-status>{status}</p>{/if}
  {#if plan}
    <section class="rotation-confirm" aria-label="Save rotation to original file">
      <p>Save orientation {plan.orientation} to <strong>{plan.target}</strong>? This replaces only this physical file. Its complete original is backed up in private same-root recovery; compressed image/sensor data and MakerNotes are preserved. Other metadata is not synchronized.</p>
      <p>Original SHA-256: <code>{plan.originalHash}</code></p>
      {#each plan.warnings as warning}<p>{warning}</p>{/each}
      <button data-confirm-rotation-commit disabled={locked||!plan.writeApproved} onclick={()=>void commit()}>Commit orientation to file</button>
      <button class="quiet" disabled={busy} onclick={()=>plan=null}>Cancel</button>
    </section>
  {/if}
</div>

<style>
  .viewer-rotation { max-width:100%;font-size:.8rem }
  small { display:block;margin-top:.25rem;color:var(--muted,#a9b5c3) }
  p { margin:.35rem 0 }
  .rotation-confirm { padding:.65rem;border:1px solid #718398;border-radius:4px;max-height:14rem;overflow:auto }
  code { overflow-wrap:anywhere }
  :global(.viewer-stage.overlaid) .viewer-rotation > :is(p,small,.rotation-confirm) { width:fit-content;max-width:100%;margin-inline:auto;padding:.35rem .65rem;background:rgb(24 31 41 / 92%);border-radius:4px;pointer-events:auto }
</style>
