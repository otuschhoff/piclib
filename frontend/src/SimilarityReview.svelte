<script lang="ts">
  import {APIError,type Client} from './api';
  import {parseSimilarityAnalysisDTO,type BrowseItem,type SimilarityAnalysisDTO,type SimilarityFailureDTO,type SimilarityCandidatesDTO,type SimilarityCandidateDTO} from './contracts';
  let {client,selected,onfailure}:{client:Client;selected:BrowseItem[];onfailure:(cause:unknown)=>void}=$props();
  let busy=$state(false),error=$state(''),message=$state(''),cursor=$state(''),more=$state(true),attempted=$state(0),stored=$state(0),recipe=$state('');
  let failures=$state<SimilarityFailureDTO[]>([]),page=$state<SimilarityCandidatesDTO|null>(null),previewErrors=$state<string[]>([]);
  function fail(cause:unknown):void{error=cause instanceof Error?cause.message:String(cause);onfailure(cause)}
  function progress(p:SimilarityAnalysisDTO):void{
    recipe=p.recipe;cursor=p.nextCursor;more=p.more;attempted+=p.attempted;stored+=p.stored;failures=[...failures,...p.failures].slice(-128);
  }
  async function analyze(restart=false):Promise<void>{
    if(restart){cursor='';more=true;attempted=0;stored=0;failures=[];page=null}
    busy=true;error='';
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
    if(!file)return;busy=true;error='';previewErrors=[];
    try{page=await client.library.similarityCandidates({fileId:file,after:next?(page?.nextCursor??''):'',limit:6})}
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
  function previewFailed(file:string):void{previewErrors=[...new Set([...previewErrors,file])]}
</script>
<section aria-label="Perceptual similarity review">
  <h3>Lower-resolution editions and visually similar pictures</h3>
  <p>Analysis is local, explicit and bounded. It uses versioned orientation-normalized pixels, a perceptual hash and RGB/aspect evidence. Scores are suggestions, not identity, capture proof or permission to remove anything. Bursts can resemble recompressed pictures; compare originals and metadata.</p>
  {#if client.canEdit}<button disabled={busy} onclick={()=>void analyze(true)}>Start / recheck similarity analysis</button>
  <button disabled={busy||!more} onclick={()=>void analyze()}>Analyze next bounded page</button>
  {/if}
  <p>{attempted} attempted · {stored} descriptors stored. One page at a time; stop by not requesting another page. {recipe}</p>
  {#if failures.length}<p role="alert">Analysis failures (latest 128; restart to retry):</p><ul data-analysis-failures>{#each failures as f,i(i)}<li>File {f.fileId}: {f.error}</li>{/each}</ul>{/if}
  <p>Select a picture in the library grid to inspect indexed candidates. Candidate pages use stable file-ID cursors, not global score order; empty pages can still have more.</p>
  {#if selected[0]}<p data-similarity-anchor-choice>Selected anchor: {selected[0].path} · file {selected[0].fileId}</p>{/if}
  <button disabled={busy||!selected[0]?.fileId} onclick={()=>void candidates()}>Inspect selected picture's candidates</button>
  {#if page}
    <p>Anchor file {page.fileId} · {page.examined} indexed IDs examined / {page.reranked} reranked in this page · recipe {page.recipe}</p>
    <img class="anchor-preview" src={media(page.fileId,page.mediaRevision)} alt="Selected source for visual comparison" onerror={()=>previewFailed(page!.fileId)}/>
    {#each page.candidates as c(c.fileId)}
      <article>
        <h4>{c.path} · {c.kind}</h4>
        <p>Photo {c.photoId} / v{c.versionNumber} ({c.versionId}) / representation {c.representationId} · root {c.rootId} · {c.format.toUpperCase()} {c.role} · {c.width}×{c.height}</p>
        <img loading="lazy" src={media(c.fileId,c.mediaRevision)} alt={c.path} onerror={()=>previewFailed(c.fileId)}/>
        <p>Hash distance {c.hashDistance}; normalized RGB distance {c.pixelDistance.toFixed(5)}; relative aspect distance {c.aspectDistance.toFixed(5)}</p>
        <p>Evidence: {c.evidence.join(', ')}. State: {c.reviewState}{c.reviewState==='stale'?` (historical decision: ${c.decision})`:''}.</p>
        {#if client.canEdit}<button disabled={busy||previewErrors.includes(c.fileId)||previewErrors.includes(page.fileId)} onclick={()=>void review(c,'accepted')}>Accept relationship suggestion</button>
        <button disabled={busy} onclick={()=>void review(c,'rejected')}>Reject relationship suggestion</button>{/if}
        <p>Acceptance records only this pair. It does not merge versions, discard a burst frame, authorize cleanup, or infer relationships with other candidates. Use explicit version grouping separately.</p>
      </article>
    {/each}
    {#if page.more}<button disabled={busy} onclick={()=>void candidates(true)}>Next indexed candidate page</button>{/if}
    {#if !page.candidates.length}<p>No matches in this bounded page. This is not a whole-library exhaustive similarity result.</p>{/if}
  {/if}
  {#if previewErrors.length}<p role="alert" data-similarity-preview-error>Unavailable or changed previews: {previewErrors.join(', ')}. Recheck source authorization and rescan/reanalyze; do not accept stale evidence.</p>{/if}
  {#if message}<p role="status">{message}</p>{/if}
  {#if error}<p role="alert" data-similarity-request-error>{error} Progress is retained when the server reports an interrupted page; continue or restart explicitly.</p>{/if}
</section>
<style>
  img{max-width:260px;max-height:200px;object-fit:contain}
  article{border:1px solid #888;padding:0.7rem;margin:0.6rem 0;overflow-wrap:anywhere}
</style>
