<script lang="ts">
  import {onMount} from 'svelte';
  import type {Client} from './api';
  import type {AIStatusDTO, AIReviewDTO, AIReviewFaceDTO, BrowseItem, PersonDTO} from './contracts';
  import {aiEraseWarnings, aiFaceState, aiQueueCommand, aiSettingsCommand, selectedAIFiles} from './faceAI';
  let {client, selected=[], people=[], revision=0, oninspect, onchanged, onfailure}:{
    client:Client; selected?:BrowseItem[]; people?:PersonDTO[]; revision?:number;
    oninspect:(face:AIReviewFaceDTO)=>Promise<boolean>; onchanged:()=>void; onfailure:(cause:unknown)=>void;
  }=$props();
  let status=$state<AIStatusDTO|null>(null), review=$state<AIReviewDTO|null>(null);
  let enabled=$state(false), recognition=$state(false), downloadConsent=$state(false), biometricConsent=$state(false);
  let detectionConsent=$state(false), downloadRecognition=$state(false);
  let busy=$state(false), error=$state(''), message=$state(''), inspected=$state(''), after=$state('');
  let mounted=false, loading=false;
  let pending:{requestId:string;files:string[]}|null=null;
  const files=$derived(selectedAIFiles(selected));
  function fail(cause:unknown):void {if(mounted){error=String(cause);onfailure(cause)}}
  async function load():Promise<void>{
    if(!mounted||loading||busy)return;loading=true;
    try{
      const next=await client.library.aiStatus();
      if(!mounted)return;
      if(!status||status.revision!==next.revision){enabled=next.enabled;recognition=next.recognition;detectionConsent=false;biometricConsent=false;downloadConsent=false;review=null;inspected=''}
      status=next;
    }catch(cause){fail(cause)}finally{loading=false}
  }
  async function run(work:()=>Promise<void>):Promise<void>{
    if(busy)return;busy=true;error='';message='';
    try{await work();if(mounted)onchanged()}
    catch(cause){fail(cause);review=null;inspected='';status=null}
    finally{busy=false;await load()}
  }
  async function settings(action:string):Promise<void>{
    if(!status)return;
    let destructiveConsent=false;
    if(aiEraseWarnings[action]){
      destructiveConsent=confirm(aiEraseWarnings[action]+'\nBackups, key copies, WAL and SSD storage cannot guarantee forensic deletion.');
      if(!destructiveConsent)return;
    }
    const command=aiSettingsCommand(status,action,enabled,recognition,{downloadConsent,detectionConsent,biometricConsent,downloadRecognition,destructiveConsent});
    await run(async()=>{
      const next=await client.library.aiSettings(command);
      if(!mounted)return;
      status=next;enabled=next.enabled;recognition=next.recognition;downloadConsent=false;detectionConsent=false;biometricConsent=false;
      review=null;inspected='';after='';
      message=action==='download'?'Model download completed in this request. Detection and recognition settings were not enabled by this download.':`AI settings updated: ${action}.`;
    });
  }
  async function queue():Promise<void>{
    if(!status?.ready||!status.enabled||!files.length||files.length>200)return;
    const key=files.join(',');
    if(!pending||pending.files.join(',')!==key)pending=aiQueueCommand(files,crypto.randomUUID());
    const command=pending;
    await run(async()=>{
      const result=await client.library.aiQueue(command);pending=null;
      if(mounted)message=`Queued ${result.jobs.length} local face AI job(s). Open Job center for progress, cancel and retry.`;
    });
  }
  async function loadReview(cursor=''):Promise<void>{
    await run(async()=>{
      const next=await client.library.aiReview(cursor);
      if(mounted){review=next;after=cursor;inspected=''}
    });
  }
  async function decide(face:AIReviewFaceDTO,state:'confirmed'|'ignored'|'not_face'):Promise<void>{
    if(inspected!==face.id)return;
    if(state==='confirmed'&&!confirm(`Confirm suggested identity ${identity(face.person)} for this inspected face? Similarity is not proof of identity.`))return;
    await run(async()=>{
      await client.library.saveFace(aiFaceState(face,state));
      review=await client.library.aiReview(after);inspected='';
      message='Native face state saved without changing the region. Undo is in Recent reversible people changes.';
    });
  }
  async function inspect(face:AIReviewFaceDTO):Promise<void>{
    if(busy)return;busy=true;error='';inspected='';
    try{
      if(await oninspect(face))inspected=face.id;
      else error='The matching source and region could not be inspected, or are stale/offline. Reload suggestions or use the manual region editor before confirming.';
    }catch(cause){fail(cause)}finally{busy=false}
  }
  function identity(id:string):string{return people.find(person=>person.id===id)?.name??`Person ${id}`}
  $effect(()=>{revision;if(mounted)void load()});
  onMount(()=>{mounted=true;void load();return()=>{mounted=false}});
</script>
<details>
  <summary>Optional local face AI</summary>
  <p>Disabled by default. Manual people remains usable without models or AI. Real CPU models currently require macOS ARM64. Only explicitly selected source files are processed; no library-wide scan or photo upload.</p>
  {#if error}<p role="alert">{error}</p>{/if}
  {#if message}<p role="status">{message}</p>{/if}
  <button disabled={busy} onclick={()=>void load()}>Refresh AI status</button>
  {#if status}
    <p role="status">Detection {status.enabled?'enabled':'disabled'} · recognition {status.recognition?'enabled':'disabled'} · models {status.ready?'ready':'not ready'} · profile {status.profile||'unavailable'} · revision {status.revision}</p>
    <p>{status.analyses} analyses · {status.faces} faces · {status.embeddings} encrypted embeddings</p>
    {#if status.problem}<p role="alert">{status.problem}</p>{/if}
  {:else}<p>AI status unavailable. Manual annotations are still available.</p>{/if}
  <h3>1. Explicit model download permission</h3>
  <p>Download contacts model hosts. Downloading does not enable detection or recognition. Licenses and notices:
    <a href="https://github.com/opencv/opencv_zoo/tree/main/models/face_detection_yunet" target="_blank" rel="noreferrer">YuNet (MIT)</a>,
    <a href="https://github.com/opencv/opencv_zoo/tree/main/models/face_recognition_sface" target="_blank" rel="noreferrer">SFace (Apache 2.0)</a>,
    <a href="https://github.com/microsoft/onnxruntime/blob/main/LICENSE" target="_blank" rel="noreferrer">ONNX Runtime (MIT)</a> and
    <a href="https://github.com/microsoft/onnxruntime/blob/main/ThirdPartyNotices.txt" target="_blank" rel="noreferrer">third-party notices</a>.
  </p>
  <label><input type="checkbox" bind:checked={downloadRecognition} disabled={busy} onchange={()=>{downloadConsent=false}}/> Include SFace recognizer assets in this download (does not enable recognition).</label>
  <label><input type="checkbox" bind:checked={downloadConsent} disabled={busy}/> I have reviewed these licenses and consent to downloading the selected models and runtime.</label>
  <button disabled={busy||!status||!downloadConsent} onclick={()=>void settings('download')}>Download face models</button>
  <p>Downloads finish within this HTTP request, not in Job center. Job center progress, cancel and retry apply only to analysis jobs.</p>
  <h3>2. Detection and separate biometric consent</h3>
  <label><input type="checkbox" bind:checked={enabled} disabled={busy} onchange={()=>{detectionConsent=false;if(!enabled){recognition=false;biometricConsent=false}}}/> Enable local face detection</label>
  <label><input type="checkbox" bind:checked={detectionConsent} disabled={busy||!enabled}/> I explicitly consent to processing these subjects for local face detection.</label>
  <label><input type="checkbox" bind:checked={recognition} disabled={busy||!enabled} onchange={()=>{biometricConsent=false}}/> Enable identity suggestions using encrypted biometric embeddings</label>
  <label><input type="checkbox" bind:checked={biometricConsent} disabled={busy||!enabled||!recognition}/> I explicitly consent to biometric recognition and local encrypted embedding storage for these subjects.</label>
  <button disabled={busy||!status||(enabled&&!detectionConsent)||(recognition&&(!enabled||!biometricConsent))} onclick={()=>void settings('configure')}>Save AI settings</button>
  <h3>3. Analyze selected sources only</h3>
  <p>{files.length} selected source files; maximum 200 per request. Selection does not expand to other representations or the whole catalog. Source revision changes require reanalysis.</p>
  <button disabled={busy||!status?.ready||!status.enabled||files.length===0||files.length>200} onclick={()=>void queue()}>Analyze selected files</button>
  <p>AI work appears in the existing Job center, including progress, cancel and retry controls.</p>
  <h3>Review suggestions — never automatic assignments</h3>
  <p>Inspect each source and its face boxes in Selected picture regions before confirming. Regions belong to a representation and source revision; crop, orientation, preview basis and stale-source limitations apply. Manual edits and conservative undo remain available below.</p>
  <p>Calibration: 204/204 controlled, consented adult research images; held-out 51/51 correct matches and 0/2550 negative matches. These are not population guarantees. Similarity threshold 0.5; identity margin 0.08. Scores are similarity, not identity probabilities.</p>
  <button disabled={busy||!status?.enabled||!status.recognition} onclick={()=>void loadReview()}>Load face suggestions</button>
  {#if review}
    {#if review.galleryLimited}<p role="status">Recognition gallery is limited; missing suggestions do not establish that a person is unknown.</p>{/if}
    {#if !review.faces.length}<p>No pending face suggestions in this window.</p>{/if}
    {#each review.faces as face(face.id)}
      <article>
        <p>Face {face.id} · photo {face.photoId} · source {face.fileId} · revision {face.sourceRevision}</p>
        <p>{face.person?`Suggested: ${identity(face.person)} · similarity ${face.score.toFixed(3)}`:'Unknown identity — use the manual editor to name or assign.'}</p>
        <button disabled={busy} onclick={()=>void inspect(face)}>Inspect photo and face boxes</button>
        <button disabled={busy||inspected!==face.id||!face.person} onclick={()=>void decide(face,'confirmed')}>Confirm suggested identity</button>
        <button disabled={busy||inspected!==face.id} onclick={()=>void decide(face,'ignored')}>Ignore suggestion</button>
        <button disabled={busy||inspected!==face.id} onclick={()=>void decide(face,'not_face')}>Not a face</button>
      </article>
    {/each}
    <h4>Unknown similarity clusters</h4>
    <p>Clusters are review hints, not identities. Inspect member faces above; create or choose a person in the manual editor. No bulk autoassign.</p>
    {#each review.clusters as cluster,i}<p>Cluster {i+1}: {cluster.faces.join(', ')}</p>{/each}
    <button disabled={busy||!after} onclick={()=>void loadReview()}>First suggestions</button>
    <button disabled={busy||!review.more||!review.nextAfter} onclick={()=>void loadReview(review?.nextAfter)}>Next suggestions</button>
  {/if}
  <h3>Disable and erase controls</h3>
  <p>Erasing embeddings disables AI but retains native people, face annotations and their history. Erase all deletes ALL native people, faces and people history, including manually created ones, never photos. Removing models disables AI but retains encrypted embeddings and annotations.</p>
  <p>Backups, key copies, WAL and SSD storage cannot guarantee forensic deletion. The encryption key is external to the SQLite backup; protect key copies separately. None of these actions deletes photos.</p>
  {#each [['erase-embeddings','Erase embeddings'],['erase-all','Erase ALL people, faces and history'],['remove-models','Remove models']] as [action,label]}
    <button disabled={busy||!status} onclick={()=>void settings(action!)}>{label}</button>
  {/each}
</details>
<style>
  details{padding:1rem;border:1px solid #526477;border-radius:.5rem}label{display:block;margin:.5rem 0}article{padding:.5rem;border-bottom:1px solid #526477}button{margin:.2rem}
</style>
