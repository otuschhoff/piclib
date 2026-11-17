import {browserControls} from './controls.mjs';
import {mkdir,writeFile} from 'node:fs/promises';
import {resolve} from 'node:path';

export async function checkTaskReview({call,evaluate,until,sessionId,role,fixture}){
  const {click,input,escape}=browserControls({call,evaluate,sessionId});
  await call('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false},sessionId);
  const api=(path,body,status=200)=>evaluate(`(async()=>{
    const {csrf}=await fetch('/api/v1/session').then(r=>r.json());
    const r=await fetch('/api/v1/'+${JSON.stringify(path)},{method:${JSON.stringify(body?'POST':'GET')},headers:{'Content-Type':'application/json','X-Piclib-CSRF':csrf},${body?'body:'+JSON.stringify(JSON.stringify(body)):''}});
    if(r.status!==${status})throw Error('Review HTTP '+r.status+' for '+${JSON.stringify(path)});
    return r.status===200?r.json():null;
  })()`);
  const button=async(text,scope='.workflow-sheet')=>{
    await until(`([...document.querySelector(${JSON.stringify(scope)}).querySelectorAll('button')].some(b=>b.textContent.trim()===${JSON.stringify(text)}&&!b.matches(':disabled')))`,'ready '+text);
    await evaluate(`(()=>{
      const b=[...document.querySelector(${JSON.stringify(scope)}).querySelectorAll('button')].find(b=>b.textContent.trim()===${JSON.stringify(text)});
      b.setAttribute('data-review-action','current');
    })()`);
    await click('[data-review-action="current"]');
    await evaluate(`document.querySelector('[data-review-action="current"]')?.removeAttribute('data-review-action')`);
  };
  const task=async(id)=>{
    if(!await evaluate('document.querySelector(".workflow-switcher").open'))await click('.workflow-switcher > summary');
    await click(`[data-open-task="${id}"]`);
    await until(`document.querySelector('[data-tool-section="${id}"]').hidden===false`,'focused task '+id);
    if(!await evaluate('document.querySelectorAll(".workflow-sheet > section:not([hidden])").length===1'))throw Error('Unrelated technical workflows remain visible');
  };
  const capture=async(name)=>{
    if(!process.env.PICLIB_GUI_EVIDENCE)return;
    await mkdir(process.env.PICLIB_GUI_EVIDENCE,{recursive:true});
    const {data}=await call('Page.captureScreenshot',{format:'png',captureBeyondViewport:false},sessionId);
    await writeFile(resolve(process.env.PICLIB_GUI_EVIDENCE,role+'-review-'+name+'.png'),Buffer.from(data,'base64'));
  };
  if(role==='owner'){
    const scan=await api('scans/start',{rootId:fixture.navigationRoot,requestKey:'p255-review-fixture'});
    await until(`fetch('/api/v1/scans').then(r=>r.json()).then(p=>p.scans.some(s=>s.id==='${scan.id}'&&s.state==='completed'&&s.cataloged===240))`,'real duplicate fixture scan',60000);
  }
  await until(`document.body.innerText.includes("${role==='viewer'?242:243} matching photos")&&!document.querySelector(".browse-status")`,'review inventory');
  const authority=p=>p.roots.map(({id,revision,active,kind,default:primary,forgotten})=>({id,revision,active,kind,primary,forgotten}));
  const writes=async()=>role==='viewer'?null:(await api('operations/roots')).roots.map(({root,writeApproved})=>({id:root.id,revision:root.revision,writeApproved}));
  const rootsBefore=authority(await api('roots')),writesBefore=await writes(),jobsBefore=(await api('jobs')).jobs.map(j=>j.id);
  await click('[data-open-duplicates]');
  await button('Refresh exact-copy groups');
  await until('!!document.querySelector(".exact-group")','actual exact group');
  await click('.exact-group');
  await until('document.querySelectorAll(".duplicate-members article").length===100','bounded exact comparison');
  await until('[...document.querySelectorAll(".duplicate-members img")].some(i=>i.naturalWidth>0)','actual exact preview');
  const keeper=await evaluate('document.querySelector(\'input[name="duplicate-keeper"]:checked\').value');
  await capture('exact-desktop');
  await button('Next locations');
  await until(`document.querySelector('[data-exact-review]').textContent.includes('file ${keeper}')&&document.querySelectorAll('.duplicate-members article').length===100`,'keeper retained across physical-location page');
  await button('Previous locations');
  await until(`!!document.querySelector('input[name="duplicate-keeper"][value="${keeper}"]:checked')`,'first location page');
  await task('advanced');
  if(role==='owner'){
    if(!await evaluate('!!document.querySelector("[data-tool-section=advanced]").textContent.includes("Apple library schemas")&&!!document.querySelector("[data-open-file-recovery]")'))throw Error('Advanced limitations/recovery missing');
    await click('[data-open-file-recovery]');
    await until('document.querySelector("[data-import-recovery]").open&&document.querySelector("[data-file-operations]").open&&!document.querySelector("[data-tool-section=sources]").hidden','actual recovery route');
  }else if(await evaluate('!!document.querySelector("[data-tool-section=advanced] .preservation")||!!document.querySelector("[data-tool-section=advanced] [data-open-file-recovery]")')&&role==='viewer')throw Error('Viewer received privileged recovery');
  await task('duplicates');
  if(!await evaluate(`document.querySelector('input[name="duplicate-keeper"]:checked')?.value==='${keeper}'`))throw Error('Task navigation discarded exact comparison state');
  await click('[data-review-mode="similar"]');
  if(role==='owner'){
    await button('Start / recheck similarity analysis');
    await until('document.querySelector("[aria-label=\\"Perceptual similarity review\\"]").textContent.includes("Page analyzed")','bounded explicit descriptor analysis');
  }else if(role==='viewer'&&await evaluate('!![...document.querySelectorAll("button")].find(b=>b.textContent==="Start / recheck similarity analysis")'))throw Error('Viewer received analysis mutation');
  await click('[data-close-tools]');
  await input('header.application-bar input[type=search]',role==='owner'?'two.jpg':'one.jpg');
  await until('document.querySelectorAll(".photo-button").length===1&&!document.querySelector(".browse-status")','exact comparison anchor');
  await click('.photo-button');
  await click('[data-open-duplicates]');
  await click('[data-review-mode="similar"]');
  if(role==='owner')await call('Network.setBlockedURLs',{urls:['*/api/v1/media/files/*/preview*']},sessionId);
  await button("Inspect selected picture's candidates");
  await until('!!document.querySelector(".similarity-comparison article")','indexed pair candidates');
  if(role==='owner'){
    await until('!!document.querySelector("[data-similarity-preview-error]")','honest unavailable comparison');
    if(!await evaluate('[...document.querySelectorAll(".similarity-comparison article button")].filter(b=>b.textContent==="Accept relationship suggestion").every(b=>b.disabled)'))throw Error('Unavailable comparison permitted acceptance');
    await call('Network.setBlockedURLs',{urls:[]},sessionId);
    await button('Retry comparison previews');
  }
  await evaluate('document.querySelector(".similarity-comparison article").scrollIntoView({block:"center"})');
  await until('!!document.querySelector(".similarity-comparison .anchor-preview")?.naturalWidth&&!!document.querySelector(".similarity-comparison article img")?.naturalWidth','side-by-side exact-source previews');
  if(role!=='viewer'){
    await button('Accept relationship suggestion','[aria-label="Perceptual similarity review"]');
    await until('document.querySelector("[aria-label=\\"Perceptual similarity review\\"]").textContent.includes("Review saved")','explicit pairwise review');
    await task('advanced');await task('duplicates');
    if(!await evaluate('document.querySelector("[aria-label=\\"Perceptual similarity review\\"]").textContent.includes("Review saved")'))throw Error('Similarity checkpoint lost on task switch');
  }
  await capture('similar-desktop');
  await call('Emulation.setDeviceMetricsOverride',{width:390,height:844,deviceScaleFactor:1,mobile:false},sessionId);
  for(const theme of ['light','dark']){
    await call('Emulation.setEmulatedMedia',{features:[{name:'prefers-color-scheme',value:theme}]},sessionId);
    if(!await evaluate('document.documentElement.scrollWidth<=innerWidth&&document.querySelector(".workflow-sheet").scrollWidth<=document.querySelector(".workflow-sheet").clientWidth+1'))throw Error('Narrow review overflows');
    await capture('similar-390-'+theme);
  }
  await call('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false},sessionId);
  await call('Emulation.setEmulatedMedia',{features:[{name:'prefers-color-scheme',value:'light'}]},sessionId);
  if(role!=='viewer'){
    await click('[data-close-tools]');
    await input('header.application-bar input[type=search]','nav-00');
    await until('document.querySelectorAll(".photo-button").length===10&&!document.querySelector(".browse-status")','group selection');
    await click('.photo-button');
    const first=await evaluate('document.querySelector(".photo-button").dataset.photoId'),modifier=await evaluate('navigator.platform.startsWith("Mac")?4:2');
    await click(`.photo-button:not([data-photo-id="${first}"])`,1,modifier);
    await until('document.querySelector("[data-selection-count]")?.dataset.selectionCount==="2"','two independent photos');
    await click('[data-open-duplicates]');await click('[data-review-mode="versions"]');
    await until('!document.querySelector("[data-tool-section=organize]").hidden','separate version task');
    await click('.group-versions > summary');
    await button('Load grouping choices');
    await until('document.querySelectorAll(".version-comparison img").length===2','visual version comparison');
    await button('Preview version grouping');
    await until('!!document.querySelector(".group-versions input[type=checkbox]")','actual grouping preview');
    await click('.group-versions input[type=checkbox]');
    await task('advanced');await task('organize');
    if(!await evaluate('document.querySelector(".group-versions input[type=checkbox]").checked'))throw Error('Task switch discarded exact grouping review');
    if(role==='owner'){
      const current=await api('library/photos/'+first+'/metadata');
      await api('library/photos/'+first+'/metadata',{expectedRevision:current.revision,expectedPolicyRevision:current.policyRevision,description:'Concurrent review fixture metadata',date:null,tags:null,rating:null,location:null,clear:[]});
      await button('Confirm catalog version grouping');
      await until('!!document.querySelector(".group-versions [role=alert]")&&!document.querySelector(".group-versions input[type=checkbox]")','stale catalog approval invalidated');
      if(await evaluate('!!document.querySelector(".production-notice")'))await click('.production-notice button');
      await button('Preview version grouping');
      await until('!!document.querySelector(".group-versions input[type=checkbox]")','fresh conflict preview');
      if(await evaluate('document.querySelector(".group-versions input[type=checkbox]").checked'))throw Error('Fresh preview inherited stale approval');
      await click('.group-versions input[type=checkbox]');
    }
    await button('Confirm catalog version grouping');
    await until('document.querySelector(".group-versions").textContent.includes("Grouped transactionally")','actual catalog grouping');
    if(role==='owner'){
      await button('Undo last grouping');
      await until('document.querySelector(".group-versions").textContent.includes("Original identities")','conditional grouping undo');
    }
    await click('[data-close-tools]');
    const failed=await api('jobs/verify',{rootId:fixture.initialRoot,paths:['explicitly-missing-review-fixture.jpg'],requestKey:'p255-review-'+role});
    await until(`fetch('/api/v1/jobs/${failed.id}').then(r=>r.json()).then(p=>['failed','completed_with_errors'].includes(p.job.state))`,'real failed job');
    await click('[data-open-activity]');
    await until(`!!document.querySelector('[data-job-id="${failed.id}"]')`,'Activity job row');
    if(await evaluate('document.querySelector("[data-integrity-tools]").open'))throw Error('Activity leads with technical verification');
    await click(`[data-job-id="${failed.id}"]`);
    await until('document.querySelector("[data-selected-job]")?.textContent.includes("intervention required")','actionable failed item evidence');
    const attempts=(await api('jobs/'+failed.id)).items[0].attempts;
    await button('Retry unfinished items','[data-selected-job]');
    await until(`fetch('/api/v1/jobs/${failed.id}').then(r=>r.json()).then(p=>p.items[0].attempts>${attempts}&&['failed','completed_with_errors'].includes(p.job.state))`,'real retry checkpoint');
    await click('[data-close-activity]');
    await click('[data-open-duplicates]');
    await click('[data-open-activity]');
    await until(`document.querySelector('[data-selected-job]')?.dataset.selectedJob==='${failed.id}'&&['failed','completed_with_errors'].includes(document.querySelector('[data-selected-job]').dataset.state)`,'selected durable job survives close/reopen');
    await capture('activity');
    await evaluate('document.querySelector("[data-selected-job]").scrollIntoView({block:"start"})');
    await capture('activity-outcomes');
    await call('Emulation.setDeviceMetricsOverride',{width:390,height:844,deviceScaleFactor:1,mobile:false},sessionId);
    for(const theme of ['light','dark']){
      await call('Emulation.setEmulatedMedia',{features:[{name:'prefers-color-scheme',value:theme}]},sessionId);
      if(!await evaluate('document.documentElement.scrollWidth<=innerWidth&&document.querySelector("[data-library-settings]").scrollWidth<=document.querySelector("[data-library-settings]").clientWidth+1'))throw Error('Narrow Activity overflows');
      if(!await evaluate('(()=>{const s=document.querySelector("[data-activity-status]"),r=s.getBoundingClientRect();return r.top>=0&&r.bottom<=innerHeight&&s.contains(document.elementFromPoint(r.x+r.width/2,r.y+r.height/2))})()'))throw Error('Activity collapse control is hidden while reading outcomes');
      await capture('activity-390-'+theme);
    }
    await escape();
    if(!await evaluate('!document.querySelector("[data-library-settings]").open&&!document.querySelector(".workflow-sheet").hidden'))throw Error('Escape did not close only the focused Activity panel');
    await call('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false},sessionId);
    await click('[data-close-tools]');
  }else{
    for(const path of ['duplicates/cleanup','duplicates/merge','editions/group/apply','duplicates/analyze','jobs/verify'])await api(path,{},403);
    if(await evaluate('!!document.querySelector("[data-open-activity]")||!!document.querySelector(".group-versions")'))throw Error('Viewer received editing task controls');
  }
  if(JSON.stringify(rootsBefore)!==JSON.stringify(authority(await api('roots')))||JSON.stringify(writesBefore)!==JSON.stringify(await writes()))throw Error('Catalog review altered source authorization or write consent');
  if(role==='viewer'&&JSON.stringify(jobsBefore)!==JSON.stringify((await api('jobs')).jobs.map(j=>j.id)))throw Error('Viewer review queued work');
  console.log('PASS related-photo tasks '+role+': visual exact/similar/version distinction, retained bounded review, recovery/advanced reachability, catalog-only authority and real Activity outcomes/retry');
}
