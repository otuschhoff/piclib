<script lang="ts">
  import Icon from './Icon.svelte';
  import {APIError,type Client} from './api';
  import type {ExactGroupDTO,ExactMemberDTO,DuplicateComparison,DuplicateCleanupCommand,BrowseItem} from './contracts';
  import SimilarityReview from './SimilarityReview.svelte';
  let {client,onfailure,onchanged,onrecovery=()=>{},onversions=()=>{},selected=[]}:{client:Client;onfailure:(cause:unknown)=>void;onchanged:()=>void;onrecovery?:()=>void;onversions?:()=>void;selected?:BrowseItem[]}=$props();
  let mode=$state('exact'),loaded=$state(false),previewErrors=$state<string[]>([]);
  let groups=$state<ExactGroupDTO[]>([]),members=$state<ExactMemberDTO[]>([]),revision=$state(''),hash=$state(''),offset=$state(0),more=$state(false),groupMore=$state(false);
  let busy=$state(false),error=$state(''),message=$state(''),keeper=$state(''),remove=$state(''),approved=$state(false),versionApproved=$state(false),byteCompare=$state(true);
  let comparison=$state<DuplicateComparison|null>(null),values=$state<string[]>([]),mergeApproved=$state(false);
  let kept=$state<ExactMemberDTO|null>(null);
  let pending:DuplicateCleanupCommand|null=null;
  function fail(cause:unknown):void{if(cause instanceof APIError&&[403,409,410].includes(cause.status))changed();error=cause instanceof Error?cause.message:String(cause);onfailure(cause)}
  function changed():void{approved=false;versionApproved=false;comparison=null;values=[];mergeApproved=false;pending=null}
  async function load(after=''):Promise<void>{
    busy=true;error='';changed();members=[];hash='';keeper='';remove='';kept=null;previewErrors=[];
    try{const p=await client.library.exactCopies({after,sha256:'',offset:0,expectedRevision:after?revision:''});groups=p.groups;revision=p.revision;groupMore=p.more;loaded=true}
    catch(cause){fail(cause)}finally{busy=false}
  }
  async function inspect(selected:string,at=0):Promise<void>{
    busy=true;error='';changed();previewErrors=[];
    try{const p=await client.library.exactCopies({after:'',sha256:selected,offset:at,expectedRevision:revision});hash=selected;offset=at;members=p.members;revision=p.revision;more=p.more;remove='';if(at===0){kept=p.members.find(m=>m.status==='present'&&m.rootStatus==='available')??null;keeper=kept?.fileId??''}}
    catch(cause){fail(cause)}finally{busy=false}
  }
  async function compare():Promise<void>{
    busy=true;error='';values=[];mergeApproved=false;comparison=null;
    try{comparison=await client.library.compareDuplicates({sourceFile:remove,targetFile:keeper})}
    catch(cause){fail(cause)}finally{busy=false}
  }
  async function merge():Promise<void>{
    if(!comparison||!mergeApproved||!values.length)return;busy=true;error='';
    try{await client.library.mergeDuplicateMetadata({source:comparison.source.photoId,target:comparison.target.photoId,sourceRevision:comparison.source.revision,targetRevision:comparison.target.revision,values,confirmed:true});message='Selected metadata copied as explicit catalog overrides. Both histories remain; embedded bytes and comments were not modified.';changed();onchanged();const p=await client.library.exactCopies({after:'',sha256:hash,offset,expectedRevision:''});revision=p.revision;members=p.members;kept=p.members.find(m=>m.fileId===keeper)??kept}
    catch(cause){fail(cause)}finally{busy=false}
  }
  async function cleanup():Promise<void>{
    const k=kept,f=members.find(x=>x.fileId===remove);
    if(!k||!f||!approved||!versionApproved)return;
    busy=true;error='';
    try{
      pending??={requestId:crypto.randomUUID(),keeper,remove,keeperRevision:k.sourceRevision,removeRevision:f.sourceRevision,expectedRevision:revision,confirmed:true,versionRemovalConfirmed:true,byteCompare};
      const op=await client.library.cleanupDuplicate(pending);
      message=`Exact-file retirement queued: ${op.id}. Originals are retained in source-local recovery. Open File recovery for progress, manifests and conditional undo. No space has been reclaimed.`;
      changed();onchanged();
    }catch(cause){fail(cause)}finally{busy=false}
  }
</script>
<details data-duplicate-review open>
  <summary>Duplicates and related editions</summary>
  <nav class="review-choices" aria-label="Related photo review">
    <button data-review-mode="exact" aria-pressed={mode==='exact'} onclick={()=>mode='exact'}>Exact copies</button>
    <button data-review-mode="similar" aria-pressed={mode==='similar'} onclick={()=>mode='similar'}>Similar photos</button>
    <button data-review-mode="versions" disabled={!client.canEdit&&!selected.length} onclick={onversions}>Versions</button>
  </nav>
  <details><summary>Exact copies, similar photos or versions?</summary><p>Exact copies have identical file content. Similar photos are suggestions to compare. Versions are editions you deliberately group; none of these decisions grants filesystem write access.</p></details>
  <div hidden={mode!=='exact'} data-exact-review>
  <h3>Exact content copies</h3>
  <p>Equal size and full SHA-256 group files, not photos. RAW/JPEG representations and v1/v2 remain distinct. A suggested keeper is not removal permission.</p>
  <button disabled={busy} onclick={()=>void load()}><Icon name="refresh"/>Refresh exact-copy groups</button>
  {#if busy}<p role="status">Reading the current review…</p>{/if}
  {#if loaded&&!busy&&!error&&!groups.length}<p>No exact-copy groups on this catalog page. Similar photos and RAW/JPEG pairs are reviewed separately.</p>{/if}
  {#each groups as g(g.sha256)}
    <button class="exact-group" disabled={busy} aria-pressed={hash===g.sha256} onclick={()=>void inspect(g.sha256)}><strong>{g.copies} identical file locations</strong> · {g.bytes} bytes per file <small>Same file content. No automatic removal.</small><span class="sr-only">SHA-256 {g.sha256}</span></button>
  {/each}
  {#if groupMore}<button disabled={busy} onclick={()=>void load(groups.at(-1)?.sha256)}><Icon name="next"/>Next exact groups</button>{/if}
  {#if hash}
    <p>Locations {offset+1}–{offset+members.length}.{#if kept}{' '}Chosen keeper: <strong>{kept.path}</strong>.{/if}</p>
    <details><summary>Exact-group identity &amp; keeper strategy</summary><p>SHA-256 {hash}. Keeper order: present, no extraction warnings, user preference, RAW availability, preserved metadata. Identical bytes have equal resolution; extraction warnings require review. Presence is revalidated at execution.</p>{#if kept}<p>Chosen keeper across location pages: {kept.path} · file {kept.fileId}</p>{/if}</details>
    <div class="duplicate-members">
      {#each members as m(m.fileId)}
        <article>
          <strong>{m.path}</strong>
          {#if m.status!=='present'||m.rootStatus!=='available'}<p role="status">Preview unavailable: {m.status} · source {m.rootStatus}. Reconnect or rescan this source before proceeding.</p>
          {:else if previewErrors.includes(m.fileId)}<p role="alert">Preview unavailable or changed. Reopen this exact group to retry; no substitute image is shown.</p>
          {:else}<img loading="lazy" src={`/api/v1/media/files/${encodeURIComponent(m.fileId)}/preview?revision=${encodeURIComponent(m.sourceRevision)}`} alt={`Exact copy: ${m.path}`} onerror={()=>previewErrors=[...new Set([...previewErrors,m.fileId])]}/>{/if}
          <p>{m.rootName} · {m.rootStatus} · {m.status}<br/>{m.format.toUpperCase()} · {m.width}×{m.height} · v{m.version}</p>
          <details><summary>File identity &amp; keeper evidence</summary><p>Photo {m.photoId} / version {m.versionId} / {m.role} · root {m.rootId} · file {m.fileId}</p>{#each m.reasons as reason}<p>{reason}</p>{/each}</details>
          <label><input type="radio" name="duplicate-keeper" value={m.fileId} bind:group={keeper} disabled={busy||m.status!=='present'||m.rootStatus!=='available'} onchange={()=>{changed();kept=m;keeper=m.fileId}}/> {client.isOwner?'Keep this file':'Comparison target'}</label>
          <label><input type="radio" name="duplicate-remove" value={m.fileId} bind:group={remove} disabled={busy||m.status!=='present'||m.rootStatus!=='available'||m.fileId===keeper} onchange={changed}/> {client.isOwner?'Review this exact copy for recovery-area retirement':'Comparison source'}</label>
        </article>
      {/each}
    </div>
    {#if offset>0}<button disabled={busy} onclick={()=>void inspect(hash,Math.max(0,offset-100))}><Icon name="previous"/>Previous locations</button>{/if}
    {#if more}<button disabled={busy} onclick={()=>void inspect(hash,offset+100)}><Icon name="next"/>Next locations</button>{/if}
    <button disabled={busy||!keeper||!remove||keeper===remove} onclick={()=>void compare()}>{client.isOwner?'Compare metadata before cleanup':'Compare metadata'}</button>
    {#if comparison}
      <h4>Photo-preferred metadata comparison (selected files retain their version/representation identities)</h4>
      <p>Source photo {comparison.source.photoId}: {comparison.source.description} → keeper photo {comparison.target.photoId}: {comparison.target.description}</p>
      {#if comparison.source.photoId===comparison.target.photoId}<p>These locations already share one photo's metadata. No merge is needed.</p>
      {:else}
        {#each comparison.source.fields as field(field.name)}
          {@const candidate=field.history.find(v=>v.accepted&&v.value===field.value)}
          <p><strong>{field.name}</strong>: source {field.value||field.issue||'unset'} → keeper {comparison.target.fields.find(f=>f.name===field.name)?.value||'unset'}</p>
          {#if client.canEdit && candidate}<label><input type="checkbox" value={candidate.id} bind:group={values} disabled={busy}/> Copy this source value, overriding keeper's effective {field.name}</label>{/if}
          {#if field.conflicts.length}<p>Conflicting source values: resolve them in Metadata before merging.</p>{/if}
        {/each}
        {#if client.canEdit}<label><input type="checkbox" bind:checked={mergeApproved} disabled={busy}/> Approve only selected metadata overrides; preserve both histories</label>
        <button disabled={busy||!mergeApproved||!values.length} onclick={()=>void merge()}>Merge selected metadata</button>{/if}
      {/if}
    {/if}
    {#if client.isOwner}<p>Cleanup requires current write approval for the removed file's root in the recovery panel, and current read access to the keeper. Both current files are fully hashed again. No permanent deletion or space reclamation occurs. Sidecars, comments, albums and metadata remain attached to their original photo; compare/export unique information first.</p>
    <label><input type="checkbox" bind:checked={byteCompare} onchange={()=>pending=null} disabled={busy}/> Also compare current files byte-for-byte</label>
    <label><input type="checkbox" bind:checked={approved} disabled={busy}/> Approve moving only the selected exact file into its source root's recovery area</label>
    <label><input type="checkbox" bind:checked={versionApproved} disabled={busy}/> Separately approve this file removal even if it belongs to an accepted version; version grouping alone never makes it disposable</label>
    <p>Unmanaged copies can be compared and organized in the catalog, but never retired. Import selected discoveries into managed storage first.</p>
    <button disabled={busy||!keeper||!remove||keeper===remove||!approved||!versionApproved||previewErrors.includes(keeper)||previewErrors.includes(remove)||members.find(x=>x.fileId===remove)?.rootKind!=='managed'} onclick={()=>void cleanup()}>Retire approved exact copy to recovery</button>
    {/if}
  {/if}
  </div>
  <div hidden={mode!=='similar'}><SimilarityReview {client} {selected} {onfailure}/></div>
  {#if client.isOwner}<button data-duplicate-recovery onclick={onrecovery}>Open File recovery</button>{/if}
  {#if message}<p role="status">{message}</p>{/if}
  {#if error}<p role="alert">{error} Refresh the review after a catalog/source conflict; never force a stale plan.</p>{/if}
</details>
<style>
  .review-choices{display:flex;flex-wrap:wrap;gap:.5rem;margin-block:1rem}
  .duplicate-members{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,260px),1fr));gap:1rem}
  article{border:1px solid var(--line);border-radius:12px;padding:1rem;overflow-wrap:anywhere}
  img{display:block;width:100%;height:220px;object-fit:contain;background:var(--surface-alt,#222);margin-block:.75rem}
  .exact-group{display:block;max-width:100%;text-align:left;margin-block:.6rem;overflow-wrap:anywhere}
  small{display:block;font-size:.75rem;opacity:.75}
</style>
