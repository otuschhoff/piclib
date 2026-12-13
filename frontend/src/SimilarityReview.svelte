<script lang="ts">
  import {tick} from 'svelte';
  import {APIError,type Client} from './api';
  import {parseSimilarityAnalysisDTO,type BrowseItem,type SimilarityAnalysisDTO,type SimilarityFailureDTO,type SimilarityCandidatesDTO,type SimilarityCandidateDTO,type SimilarityJobDTO,type SimilarityClustersDTO,type SimilarityClusterMemberDTO} from './contracts';
  let {client,selected,onfailure}:{client:Client;selected:BrowseItem[];onfailure:(cause:unknown)=>void}=$props();
  let busy=$state(false),error=$state(''),message=$state(''),cursor=$state(''),more=$state(true),attempted=$state(0),stored=$state(0),recipe=$state('');
  let failures=$state<SimilarityFailureDTO[]>([]),page=$state<SimilarityCandidatesDTO|null>(null),previewErrors=$state<string[]>([]);
  let anchorPath=$state(''),previewAttempt=$state(0);
  let readyPreviews=$state<string[]>([]);
  let jobState=$state<SimilarityJobDTO|null>(null);
  let clusterPage=$state<SimilarityClustersDTO|null>(null),clusterOffset=$state(0),clusterConfirm=$state<Record<string,boolean>>({});
  let panel:HTMLElement;
  function fail(cause:unknown):void{error=cause instanceof Error?cause.message:String(cause);onfailure(cause)}
  function formatBytes(raw:string):string{
    const n=Number(raw);if(!Number.isFinite(n)||n<0)return raw+' B';
    if(n<1024)return `${n} B`;
    const units=['KiB','MiB','GiB','TiB'];let v=n/1024,u=0;
    while(v>=1024&&u<units.length-1){v/=1024;u++}
    return `${v.toFixed(v>=100?0:v>=10?1:2)} ${units[u]}`;
  }
  async function controlJob(action:'start'|'status'|'cancel'):Promise<void>{
    busy=true;error='';
    try{
      jobState=await client.library.similarityJob({action});
      recipe=jobState.recipe;
      if(action==='start')message='Background similarity scan started. Check status or open the near-duplicate queue once completed.';
      else if(action==='cancel')message='Background similarity scan cancellation requested.';
    }catch(cause){fail(cause)}finally{busy=false}
  }
  async function loadClusters(nextOffset=0,rebuild=false):Promise<void>{
    busy=true;error='';clusterConfirm={};
    try{
      clusterPage=await client.library.similarityClusters({offset:nextOffset,limit:10,rebuild});
      clusterOffset=nextOffset;recipe=clusterPage.recipe;
    }catch(cause){fail(cause)}finally{busy=false}
  }
  async function retireLowerRes(keeper:SimilarityClusterMemberDTO,remove:SimilarityClusterMemberDTO):Promise<void>{
    if(!clusterPage||!clusterConfirm[remove.fileId])return;
    busy=true;error='';
    try{
      const op=await client.library.cleanupSimilar({
        requestId:crypto.randomUUID(),
        keeper:keeper.fileId,
        remove:remove.fileId,
        keeperRevision:keeper.sourceRevision,
        removeRevision:remove.sourceRevision,
        expectedRevision:clusterPage.revision,
        confirmed:true,
        versionRemovalConfirmed:true
      });
      message=`Lower-resolution copy retirement queued (${op.id}). Original retained in root-local recovery; open File recovery for undo or guarded purge.`;
      clusterConfirm={...clusterConfirm,[remove.fileId]:false};
      await loadClusters(clusterOffset,false);
    }catch(cause){fail(cause)}finally{busy=false}
  }
  async function rejectClusterPair(keeper:SimilarityClusterMemberDTO,other:SimilarityClusterMemberDTO):Promise<void>{
    if(!keeper.candidateRevision||!other.candidateRevision)return;
    busy=true;error='';
    try{
      await client.library.reviewSimilarity({fileA:keeper.fileId,fileB:other.fileId,revisionA:keeper.candidateRevision,revisionB:other.candidateRevision,decision:'rejected',expectedRevision:'0'});
      message='Marked as not a duplicate. Refreshing near-duplicate clusters.';
      await loadClusters(clusterOffset,true);
    }catch(cause){fail(cause)}finally{busy=false}
  }
  function progress(p:SimilarityAnalysisDTO):void{
    recipe=p.recipe;cursor=p.nextCursor;more=p.more;attempted+=p.attempted;stored+=p.stored;failures=[...failures,...p.failures].slice(-128);
  }
  async function analyze(restart=false):Promise<void>{
    if(restart){cursor='';more=true;attempted=0;stored=0;failures=[];page=null}
    busy=true;error='';message='';
    try{progress(await client.library.analyzeSimilarity({after:cursor,limit:8}));message=more?'Page analyzed. Continue when ready; no analysis runs automatically.':'Reached the end of currently eligible files. Restart to retry failures or detect earlier source changes.'}
    catch(cause){
      if(cause instanceof APIError&&cause.progress!==undefined){
        try{progress(parseSimilarityAnalysisDTO(cause.progress))}catch(invalid){fail(invalid);busy=false;return}
      }
      fail(cause);
    }finally{busy=false}
  }
  async function candidates(next=false):Promise<void>{
    const file=next?page?.fileId:selected[0]?.fileId;
    if(!file)return;busy=true;error='';
    const path=next?anchorPath:(selected[0]?.path??file);
    try{page=await client.library.similarityCandidates({fileId:file,after:next?(page?.nextCursor??''):'',limit:6});anchorPath=path;previewErrors=[];readyPreviews=[];message='';previewAttempt++}
    catch(cause){fail(cause)}finally{busy=false}
  }
  async function review(c:SimilarityCandidateDTO,decision:'accepted'|'rejected'):Promise<void>{
    if(!page)return;busy=true;error='';
    try{
      const state=await client.library.reviewSimilarity({fileA:page.fileId,fileB:c.fileId,revisionA:c.sourceRevision,revisionB:c.candidateRevision,decision,expectedRevision:c.reviewRevision});
      page={...page,candidates:page.candidates.map(item=>item.fileId===c.fileId?{...item,reviewState:state.state,decision:state.decision,reviewRevision:state.revision}:item)};
      message='Review saved. Relationships are pairwise, not transitive, and never permit removal or automatically group versions.';
    }catch(cause){fail(cause)}finally{busy=false}
  }
  function media(file:string,revision:string):string{return `/api/v1/media/files/${encodeURIComponent(file)}/preview?revision=${encodeURIComponent(revision)}`}
  function previewResult(file:string,attempt:number,ok:boolean):void{
    if(attempt!==previewAttempt)return;
    if(ok)readyPreviews=[...new Set([...readyPreviews,file])];else previewErrors=[...new Set([...previewErrors,file])];
  }
  async function retryPreviews():Promise<void>{
    previewErrors=[];readyPreviews=[];previewAttempt++;await tick();
    if(document.activeElement===document.body)panel.querySelector<HTMLElement>('h3')?.focus();
  }
</script>
<section aria-label="Perceptual similarity review" bind:this={panel}>
  <h3 tabindex="-1">Similar photo comparison</h3>
  <details data-similarity-analysis open={!page}><summary>Analyze files &amp; choose a comparison source</summary>
  <p>Analysis is local, explicit and bounded. Scores are suggestions, not identity, capture proof or permission to remove anything. Bursts can resemble recompressed pictures; compare originals and metadata.</p>
  {#if client.canEdit}<button disabled={busy} onclick={()=>void analyze(true)}>Start / recheck similarity analysis</button>
  <button disabled={busy||!more} onclick={()=>void analyze()}>Analyze next bounded page</button>
  <button disabled={busy||jobState?.running} onclick={()=>void controlJob('start')}>Run background similarity scan</button>
  {#if jobState?.running}<button disabled={busy} onclick={()=>void controlJob('cancel')}>Cancel background scan</button>{/if}
  <button disabled={busy} onclick={()=>void controlJob('status')}>Refresh scan status</button>
  {/if}
  {#if jobState}<p data-similarity-job-status>Background scan: <strong>{jobState.state}</strong> · {jobState.attempted} attempted · {jobState.stored} stored · {jobState.clusters} near-duplicate clusters · {jobState.failures} failures{#if jobState.error} · {jobState.error}{/if}</p>{/if}
  <p>{attempted} attempted · {stored} descriptors stored. One page at a time; stop by not requesting another page.</p>
  <details data-similarity-clusters>
    <summary>Near-duplicate &amp; lower-res review queue (ranked by space savings)</summary>
    <p>Shows non-exact resized/recompressed and near-identical clusters ranked by reclaimable bytes. Always compare previews side-by-side; retirement moves only the explicitly approved copy into root-local recovery.</p>
    <button disabled={busy} onclick={()=>void loadClusters(0,false)}>Load near-duplicate queue</button>
    {#if client.canEdit}<button disabled={busy} onclick={()=>void loadClusters(0,true)}>Rebuild &amp; load clusters</button>{/if}
    {#if clusterPage}
      {#if !clusterPage.clusters.length}<p>No near-duplicate or lower-resolution clusters found for the current analysis recipe.</p>{/if}
      {#each clusterPage.clusters as cluster(cluster.clusterId)}
        {@const keeper=cluster.members.find(m=>m.isHighestRes)??cluster.members[0]}
        {#if keeper}
          <article class="cluster-card">
            <h4>{cluster.kind.replaceAll('_',' ')} · {cluster.memberCount} files · {formatBytes(cluster.reclaimableBytes)} potential savings</h4>
            <div class="similarity-comparison">
              <figure>
                <figcaption>Highest-resolution keeper · <strong>{keeper.path}</strong> ({keeper.rootName})<br/>{keeper.format.toUpperCase()} · {keeper.width}×{keeper.height} · {formatBytes(keeper.bytes)}</figcaption>
                <img loading="lazy" src={media(keeper.fileId,keeper.sourceRevision)} alt={`Keeper: ${keeper.path}`}/>
              </figure>
              <div>
                {#each cluster.members.filter(m=>m.fileId!==keeper.fileId) as other(other.fileId)}
                  <article>
                    <p><strong>{other.path}</strong> ({other.rootName} · {other.rootKind})<br/>{other.format.toUpperCase()} · {other.width}×{other.height} · {formatBytes(other.bytes)}</p>
                    <img loading="lazy" src={media(other.fileId,other.sourceRevision)} alt={`Near-duplicate: ${other.path}`}/>
                    {#if client.canEdit}<button disabled={busy} onclick={()=>void rejectClusterPair(keeper,other)}>Not a duplicate (reject)</button>{/if}
                    {#if client.isOwner && other.rootKind==='managed'}
                      <label><input type="checkbox" checked={!!clusterConfirm[other.fileId]} onchange={e=>{clusterConfirm={...clusterConfirm,[other.fileId]:e.currentTarget.checked}}} disabled={busy}/> Approve retiring this lower-resolution copy to recovery (keep {keeper.path})</label>
                      <button disabled={busy||!clusterConfirm[other.fileId]} onclick={()=>void retireLowerRes(keeper,other)}>Retire lower-res copy to recovery</button>
                    {:else if other.rootKind!=='managed'}
                      <p><small>Unmanaged copy (read-only; cannot be retired).</small></p>
                    {/if}
                  </article>
                {/each}
              </div>
            </div>
          </article>
        {/if}
      {/each}
      {#if clusterOffset>0}<button disabled={busy} onclick={()=>void loadClusters(Math.max(0,clusterOffset-10),false)}>Previous clusters</button>{/if}
      {#if clusterPage.more}<button disabled={busy} onclick={()=>void loadClusters(clusterOffset+10,false)}>Next clusters</button>{/if}
    {/if}
  </details>
  <details><summary>Analysis method &amp; recipe</summary><p>Versioned orientation-normalized pixels, a perceptual hash and RGB/aspect evidence. {recipe}</p></details>
  {#if failures.length}<p role="alert">Analysis failures (latest 128; restart to retry):</p><ul data-analysis-failures>{#each failures as f,i(i)}<li>File {f.fileId}: {f.error}</li>{/each}</ul>{/if}
  <p>Select a picture in the library grid to inspect indexed candidates. Candidate pages use stable file-ID cursors, not global score order; empty pages can still have more.</p>
  {#if selected[0]}<p data-similarity-anchor-choice>Selected anchor: {selected[0].path} · file {selected[0].fileId}</p>{/if}
  <button disabled={busy||!selected[0]?.fileId} onclick={()=>void candidates()}>Inspect selected picture's candidates</button>
  </details>
  {#if previewErrors.length}<p role="alert" data-similarity-preview-error>Unavailable or changed previews: {previewErrors.join(', ')}. Recheck source authorization and rescan/reanalyze; do not accept stale evidence. <button disabled={busy} onclick={()=>void retryPreviews()}>Retry comparison previews</button></p>{/if}
  {#if page}
    {@const anchor=page}
    <h4>Comparing against {anchorPath}</h4>
    <p>Acceptance records only this pair. It does not merge versions, discard a burst frame, authorize cleanup, or infer relationships with other candidates. Use explicit version grouping separately.</p>
    <details><summary>Analysis coverage &amp; recipe</summary><p>Anchor file {page.fileId} · {page.examined} indexed IDs examined / {page.reranked} reranked in this page · recipe {page.recipe}</p></details>
    {#key page.fileId+':'+previewAttempt}
    {@const attempt=previewAttempt}
    <div class="similarity-comparison">
    <figure><figcaption>Comparison source · {anchorPath}</figcaption>
    {#if previewErrors.includes(anchor.fileId)}<p>Source preview unavailable.</p>{:else}<img class="anchor-preview" src={media(anchor.fileId,anchor.mediaRevision)} alt="Selected source for visual comparison" onload={()=>previewResult(anchor.fileId,attempt,true)} onerror={()=>previewResult(anchor.fileId,attempt,false)}/>{/if}</figure>
    <div>
    {#each page.candidates as c(c.fileId)}
      <article>
        <h4>{c.path} · {c.kind.replaceAll('_',' ')}</h4>
        <p>{c.format.toUpperCase()} · {c.width}×{c.height} · v{c.versionNumber}</p>
        {#if previewErrors.includes(c.fileId)}<p>Candidate preview unavailable.</p>{:else}<img loading="lazy" src={media(c.fileId,c.mediaRevision)} alt={c.path} onload={()=>previewResult(c.fileId,attempt,true)} onerror={()=>previewResult(c.fileId,attempt,false)}/>{/if}
        <p>Review: {c.reviewState.replaceAll('_',' ')}{c.reviewState==='stale'?` (historical decision: ${c.decision})`:''}.</p>
        <details><summary>Source identity &amp; similarity evidence</summary><p>Photo {c.photoId} / version {c.versionId} / representation {c.representationId} · root {c.rootId} · {c.role}</p><p>Hash distance {c.hashDistance}; normalized RGB distance {c.pixelDistance.toFixed(5)}; relative aspect distance {c.aspectDistance.toFixed(5)}</p><p>Evidence: {c.evidence.join(', ')}.</p></details>
        {#if client.canEdit}<button disabled={busy||!readyPreviews.includes(c.fileId)||!readyPreviews.includes(page.fileId)||previewErrors.includes(c.fileId)||previewErrors.includes(page.fileId)} onclick={()=>void review(c,'accepted')}>Accept relationship suggestion</button>
        <button disabled={busy} onclick={()=>void review(c,'rejected')}>Reject relationship suggestion</button>{/if}
      </article>
    {/each}
    </div></div>
    {/key}
    {#if page.more}<button disabled={busy} onclick={()=>void candidates(true)}>Next indexed candidate page</button>{/if}
    {#if !page.candidates.length}<p>No matches in this bounded page. This is not a whole-library exhaustive similarity result.</p>{/if}
  {/if}
  {#if message}<p role="status">{message}</p>{/if}
  {#if error}<p role="alert" data-similarity-request-error>{error} Progress is retained when the server reports an interrupted page; continue or restart explicitly.</p>{/if}
</section>
<style>
  .similarity-comparison{display:grid;grid-template-columns:minmax(0,1fr) minmax(0,1fr);gap:1rem}
  figure{margin:0;align-self:start;position:sticky;top:0;overflow-wrap:anywhere}
  img{display:block;width:100%;height:230px;object-fit:contain;background:var(--surface-alt,#222)}
  article{border:1px solid var(--line);border-radius:12px;padding:1rem;margin:0 0 1rem;overflow-wrap:anywhere}
  @media(max-width:600px){.similarity-comparison{grid-template-columns:minmax(0,1fr)}figure{position:static}}
</style>
