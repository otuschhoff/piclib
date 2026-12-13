<script lang="ts">
  import Icon from './Icon.svelte';
  import {APIError,type Client} from './api';
  import type {ExactGroupDTO,ExactSummaryDTO,ExactMemberDTO,DuplicateComparison,DuplicateCleanupCommand,BatchCleanupPreviewDTO,BatchDuplicateCleanupCommand,BrowseItem,RootDTO} from './contracts';
  import SimilarityReview from './SimilarityReview.svelte';
  let {client,onfailure,onchanged,onrecovery=()=>{},onversions=()=>{},selected=[]}:{client:Client;onfailure:(cause:unknown)=>void;onchanged:()=>void;onrecovery?:()=>void;onversions?:()=>void;selected?:BrowseItem[]}=$props();
  let mode=$state('exact'),loaded=$state(false),previewErrors=$state<string[]>([]);
  let groups=$state<ExactGroupDTO[]>([]),summary=$state<ExactSummaryDTO|null>(null),members=$state<ExactMemberDTO[]>([]),revision=$state(''),hash=$state(''),offset=$state(0),groupOffset=$state(0),more=$state(false),groupMore=$state(false);
  let sort=$state<'reclaimable_desc'|'copies_desc'|'sha256_asc'>('reclaimable_desc'),managedOnly=$state(false),rootId=$state(''),pathPrefix=$state(''),minMB=$state('');
  let roots=$state<RootDTO[]>([]);
  let busy=$state(false),error=$state(''),message=$state(''),keeper=$state(''),remove=$state(''),approved=$state(false),versionApproved=$state(false),byteCompare=$state(true);
  let comparison=$state<DuplicateComparison|null>(null),values=$state<string[]>([]),mergeApproved=$state(false);
  let kept=$state<ExactMemberDTO|null>(null);
  let pending:DuplicateCleanupCommand|null=null;
  let batchStrategy=$state<'score'|'prefer_root'|'prefer_prefix'|'shortest_path'>('score'),batchPreferredRoot=$state(''),batchPreferredPrefix=$state(''),batchAllowVersions=$state(false),batchConsolidate=$state(true),batchMode=$state<'retire'|'clone'>('retire');
  let batchPreview=$state<BatchCleanupPreviewDTO|null>(null),batchApproved=$state(false),batchVersionApproved=$state(false),batchByteCompare=$state(true);
  let batchPending:BatchDuplicateCleanupCommand|null=null;
  function fail(cause:unknown):void{if(cause instanceof APIError&&[403,409,410].includes(cause.status)){changed();clearBatch()}error=cause instanceof Error?cause.message:String(cause);onfailure(cause)}
  function changed():void{approved=false;versionApproved=false;comparison=null;values=[];mergeApproved=false;pending=null}
  function clearBatch():void{batchPreview=null;batchApproved=false;batchVersionApproved=false;batchPending=null}
  function formatBytes(raw:string):string{
    const n=Number(raw);if(!Number.isFinite(n)||n<0)return raw+' B';
    if(n<1024)return `${n} B`;
    const units=['KiB','MiB','GiB','TiB'];let v=n/1024,u=0;
    while(v>=1024&&u<units.length-1){v/=1024;u++}
    return `${v.toFixed(v>=100?0:v>=10?1:2)} ${units[u]}`;
  }
  function minBytesValue():string{
    const t=minMB.trim();if(!t)return '';
    const n=Number(t);if(!Number.isFinite(n)||n<=0)return '';
    return String(Math.floor(n*1024*1024));
  }
  async function loadRoots():Promise<void>{
    if(roots.length)return;
    try{roots=(await client.library.roots()).roots}catch{}
  }
  async function load(after='',nextOffset=0):Promise<void>{
    busy=true;error='';changed();clearBatch();members=[];hash='';keeper='';remove='';kept=null;previewErrors=[];
    try{
      void loadRoots();
      const useAfter=sort==='sha256_asc'?after:'';
      const reqOffset=sort==='sha256_asc'?0:nextOffset;
      const p=await client.library.exactCopies({after:useAfter,sha256:'',offset:reqOffset,expectedRevision:(useAfter||reqOffset>0)?revision:'',sort,managedOnly,rootId,pathPrefix:pathPrefix.trim(),minBytes:minBytesValue()});
      groups=p.groups;summary=p.summary;revision=p.revision;groupMore=p.more;groupOffset=reqOffset;loaded=true;
    }
    catch(cause){fail(cause)}finally{busy=false}
  }
  async function inspect(selected:string,at=0):Promise<void>{
    busy=true;error='';changed();previewErrors=[];
    try{const p=await client.library.exactCopies({after:'',sha256:selected,offset:at,expectedRevision:revision,sort:'',managedOnly:false,rootId:'',pathPrefix:'',minBytes:''});hash=selected;offset=at;members=p.members;revision=p.revision;more=p.more;remove='';if(at===0){kept=p.members.find(m=>m.status==='present'&&m.rootStatus==='available')??null;keeper=kept?.fileId??''}}
    catch(cause){fail(cause)}finally{busy=false}
  }
  async function compare():Promise<void>{
    busy=true;error='';values=[];mergeApproved=false;comparison=null;
    try{comparison=await client.library.compareDuplicates({sourceFile:remove,targetFile:keeper})}
    catch(cause){fail(cause)}finally{busy=false}
  }
  async function merge():Promise<void>{
    if(!comparison||!mergeApproved||!values.length)return;busy=true;error='';
    try{await client.library.mergeDuplicateMetadata({source:comparison.source.photoId,target:comparison.target.photoId,sourceRevision:comparison.source.revision,targetRevision:comparison.target.revision,values,confirmed:true});message='Selected metadata copied as explicit catalog overrides. Both histories remain; embedded bytes and comments were not modified.';changed();onchanged();const p=await client.library.exactCopies({after:'',sha256:hash,offset,expectedRevision:'',sort:'',managedOnly:false,rootId:'',pathPrefix:'',minBytes:''});revision=p.revision;members=p.members;kept=p.members.find(m=>m.fileId===keeper)??kept}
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
  async function previewBatch():Promise<void>{
    busy=true;error='';message='';clearBatch();
    try{
      void loadRoots();
      batchPreview=await client.library.previewBatchCleanup({
        strategy:batchStrategy,
        preferredRootId:batchStrategy==='prefer_root'?batchPreferredRoot:'',
        preferredPrefix:batchStrategy==='prefer_prefix'?batchPreferredPrefix.trim():'',
        allowVersionRemoval:batchAllowVersions,
        consolidateNonConflicting:batchConsolidate,
        hashes:[],
        sort,
        managedOnly,
        rootId,
        pathPrefix:pathPrefix.trim(),
        minBytes:minBytesValue(),
        maxGroups:200,
        maxFiles:500
      });
      revision=batchPreview.revision;
    }catch(cause){fail(cause)}finally{busy=false}
  }
  async function runBatchCleanup():Promise<void>{
    if(!batchPreview||!batchPreview.items.length||!batchApproved)return;
    if(batchMode==='retire'&&!batchVersionApproved)return;
    busy=true;error='';
    try{
      batchPending??={
        requestId:crypto.randomUUID(),
        expectedRevision:batchPreview.revision,
        items:batchPreview.items.map(item=>({keeper:item.keeper,keeperRevision:item.keeperRevision,remove:item.remove,removeRevision:item.removeRevision})),
        consolidateNonConflicting:batchMode==='retire'&&batchConsolidate,
        confirmed:true,
        versionRemovalConfirmed:batchMode==='retire'?batchVersionApproved:true,
        byteCompare:batchByteCompare
      };
      if(batchMode==='clone'){
        const res=await client.library.cloneDeduplicate(batchPending);
        message=`APFS clone deduplication complete (${res.id}): ${res.clonedCount} cloned in place (${formatBytes(res.reclaimedBytes)} freed immediately while keeping all paths), ${res.failedCount} skipped/failed.`;
      }else{
        const op=await client.library.batchCleanupDuplicates(batchPending);
        message=`Batch exact-file retirement queued (${batchPreview.items.length} files): ${op.id}. Originals are retained in source-local recovery. Open File recovery for progress, manifests and conditional undo. No space has been reclaimed yet.`;
      }
      clearBatch();onchanged();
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
  <fieldset class="exact-filters" disabled={busy}>
    <legend>Rank and filter exact-copy groups</legend>
    <label>Sort by
      <select bind:value={sort} onchange={()=>void load()}>
        <option value="reclaimable_desc">Largest space savings</option>
        <option value="copies_desc">Most copies</option>
        <option value="sha256_asc">Hash order</option>
      </select>
    </label>
    <label><input type="checkbox" bind:checked={managedOnly} onchange={()=>void load()}/> Managed actionable only</label>
    {#if roots.length}
      <label>Root
        <select bind:value={rootId} onchange={()=>void load()}>
          <option value="">All roots</option>
          {#each roots as r(r.id)}<option value={r.id}>{r.name} ({r.kind})</option>{/each}
        </select>
      </label>
    {/if}
    <label>Folder prefix <input type="text" bind:value={pathPrefix} placeholder="e.g. Imports/2024"/></label>
    <label>Min file size (MiB) <input type="number" min="0" step="0.5" bind:value={minMB} placeholder="0"/></label>
    <button disabled={busy} onclick={()=>void load()}><Icon name="refresh"/>Refresh exact-copy groups</button>
  </fieldset>
  {#if summary && loaded}
    <p class="exact-summary" data-exact-summary><strong>{summary.totalGroups}</strong> exact-copy groups · <strong>{summary.totalExtraCopies}</strong> extra copies · <strong>{formatBytes(summary.totalReclaimableBytes)}</strong> total duplicate bytes · <strong>{formatBytes(summary.actionableManagedBytes)}</strong> actionable in managed roots.</p>
  {/if}
  {#if client.isOwner}
    <details data-batch-cleanup-planner>
      <summary>Batch cleanup planner (preview before queuing)</summary>
      <p>Build a verified multi-file retirement plan using the current filters. Copies with differing metadata, extraction warnings, unmanaged roots, or hard-linked inodes are automatically skipped for manual inspection.</p>
      <fieldset disabled={busy}>
        <legend>Keeper selection rule</legend>
        <label>Rule
          <select bind:value={batchStrategy} onchange={clearBatch}>
            <option value="score">Highest keeper score</option>
            <option value="prefer_root">Prefer specific root</option>
            <option value="prefer_prefix">Prefer folder prefix</option>
            <option value="shortest_path">Shortest relative path</option>
          </select>
        </label>
        {#if batchStrategy==='prefer_root'}
          <label>Preferred root
            <select bind:value={batchPreferredRoot} onchange={clearBatch}>
              <option value="">Select root…</option>
              {#each roots as r(r.id)}<option value={r.id}>{r.name} ({r.kind})</option>{/each}
            </select>
          </label>
        {/if}
        {#if batchStrategy==='prefer_prefix'}
          <label>Preferred folder prefix <input type="text" bind:value={batchPreferredPrefix} oninput={clearBatch} placeholder="e.g. Archive"/></label>
        {/if}
        <label><input type="checkbox" bind:checked={batchConsolidate} onchange={clearBatch}/> Automatically copy missing metadata, tags, and album memberships to the keeper when there are no conflicts (conflicting groups stay skipped for manual review)</label>
        <label><input type="checkbox" bind:checked={batchAllowVersions} onchange={clearBatch}/> Include copies belonging to multi-version photos (requires separate version-removal approval)</label>
        <button disabled={busy||(batchStrategy==='prefer_root'&&!batchPreferredRoot)||(batchStrategy==='prefer_prefix'&&!batchPreferredPrefix.trim())} onclick={()=>void previewBatch()}>Preview batch retirement plan</button>
      </fieldset>
      {#if batchPreview}
        <div data-batch-cleanup-preview>
          <p><strong>{batchPreview.items.length}</strong> files planned for recovery-area retirement ({formatBytes(batchPreview.totalReclaimableBytes)}) across {batchPreview.totalGroupsExamined} groups · <strong>{batchPreview.skipped.length}</strong> skipped.{#if batchPreview.truncated}{' '}Preview reached the per-batch limit; run additional batches after this one completes.{/if}</p>
          {#if batchPreview.items.length}
            <ul class="batch-items">
              {#each batchPreview.items as item(item.remove)}
                <li>Retire <strong>{item.removePath}</strong> ({item.removeRootName}) · keep <strong>{item.keeperPath}</strong> ({item.keeperRootName}) · {formatBytes(item.bytes)}{#if item.consolidationSummary}{' '}· <em>consolidate: {item.consolidationSummary}</em>{/if}</li>
              {/each}
            </ul>
            <label>Action mode
              <select bind:value={batchMode} onchange={()=>{batchPending=null;batchApproved=false}} disabled={busy}>
                <option value="retire">Retire duplicate copies to root-local recovery (reversible)</option>
                <option value="clone">Deduplicate in place (APFS clone — keeps both paths, frees space immediately)</option>
              </select>
            </label>
            <label><input type="checkbox" bind:checked={batchByteCompare} onchange={()=>batchPending=null} disabled={busy}/> Compare each keeper and retired copy byte-for-byte in a single streaming pass</label>
            {#if batchMode==='clone'}
              <label><input type="checkbox" bind:checked={batchApproved} disabled={busy}/> Approve replacing these {batchPreview.items.length} same-volume managed copies with verified APFS copy-on-write clones (all file paths remain intact)</label>
              <button disabled={busy||!batchApproved} onclick={()=>void runBatchCleanup()}>Deduplicate in place (APFS clone)</button>
            {:else}
              <label><input type="checkbox" bind:checked={batchApproved} disabled={busy}/> Approve moving these {batchPreview.items.length} verified exact files into their managed roots' recovery areas</label>
              <label><input type="checkbox" bind:checked={batchVersionApproved} disabled={busy}/> Separately approve retirement even for accepted version files</label>
              <button disabled={busy||!batchApproved||!batchVersionApproved} onclick={()=>void runBatchCleanup()}>Queue batch retirement to recovery</button>
            {/if}
          {:else}
            <p>No managed exact copies qualify under the current rule and safety checks.</p>
          {/if}
          {#if batchPreview.skipped.length}
            <details data-batch-cleanup-skipped>
              <summary>Skipped copies ({batchPreview.skipped.length})</summary>
              <ul>
                {#each batchPreview.skipped as s(s.fileId+':'+s.reason)}
                  <li><strong>{s.path}</strong> ({s.rootName}) — <code>{s.reason}</code>: {s.detail}</li>
                {/each}
              </ul>
            </details>
          {/if}
        </div>
      {/if}
    </details>
  {/if}
  {#if busy}<p role="status">Reading the current review…</p>{/if}
  {#if loaded&&!busy&&!error&&!groups.length}<p>No exact-copy groups on this catalog page. Similar photos and RAW/JPEG pairs are reviewed separately.</p>{/if}
  {#each groups as g(g.sha256)}
    <button class="exact-group" disabled={busy} aria-pressed={hash===g.sha256} onclick={()=>void inspect(g.sha256)}><strong>{g.copies} identical file locations</strong> · {formatBytes(g.bytes)} per file · <strong>{formatBytes(g.reclaimableBytes)}</strong> duplicate bytes <small>{g.actionableCopies > 0 ? `${g.actionableCopies} actionable managed copy(s)` : 'Read-only / unavailable copies'} · Same file content. No automatic removal.</small><span class="sr-only">SHA-256 {g.sha256}</span></button>
  {/each}
  {#if sort!=='sha256_asc' && groupOffset>0}<button disabled={busy} onclick={()=>void load('',Math.max(0,groupOffset-50))}><Icon name="previous"/>Previous exact groups</button>{/if}
  {#if groupMore}<button disabled={busy} onclick={()=>void load(sort==='sha256_asc'?(groups.at(-1)?.sha256??''):'',groupOffset+50)}><Icon name="next"/>Next exact groups</button>{/if}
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
  .exact-filters{display:flex;flex-wrap:wrap;gap:.65rem;align-items:end;margin-block:.75rem;padding:.75rem;border:1px solid var(--line);border-radius:10px}
  .exact-filters label{display:flex;flex-direction:column;gap:.2rem;font-size:.9rem}
  .exact-summary{margin-block:.6rem;padding:.5rem .75rem;border-radius:8px;background:var(--surface-alt,#222)}
  .batch-items{max-height:14rem;overflow:auto;padding-left:1.2rem;margin-block:.5rem}
  .duplicate-members{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,260px),1fr));gap:1rem}
  article{border:1px solid var(--line);border-radius:12px;padding:1rem;overflow-wrap:anywhere}
  img{display:block;width:100%;height:220px;object-fit:contain;background:var(--surface-alt,#222);margin-block:.75rem}
  .exact-group{display:block;max-width:100%;text-align:left;margin-block:.6rem;overflow-wrap:anywhere}
  small{display:block;font-size:.75rem;opacity:.75}
</style>
