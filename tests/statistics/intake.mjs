import {browserControls} from './controls.mjs';
import {mkdir,writeFile} from 'node:fs/promises';
import {resolve} from 'node:path';

export async function checkGuidedIntake({call,evaluate,until,nextEvent,sessionId,role,fixture,traffic}){
  const {click,input,select}=browserControls({call,evaluate,sessionId});
  await call('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false},sessionId);
  const read=path=>evaluate(`fetch('/api/v1/'+${JSON.stringify(path)}).then(async response=>{if(!response.ok)throw Error('Intake read HTTP '+response.status);return response.json()})`);
  const consent=async(prefix,scope='[data-discovery]')=>{
    const selector=await evaluate(`(()=>{
      const field=[...document.querySelector(${JSON.stringify(scope)}).querySelectorAll('label')].find(label=>label.textContent.trim().startsWith(${JSON.stringify(prefix)}))?.querySelector('input[type=checkbox]');
      if(!field)throw Error('Intake consent unavailable');
      field.setAttribute('data-intake-consent','current');return '[data-intake-consent="current"]';
    })()`);
    await evaluate(`(()=>{
      const field=document.querySelector('[data-intake-consent="current"]');
      for(let parent=field?.parentElement;parent;parent=parent.parentElement)if(parent instanceof HTMLDetailsElement)parent.open=true;
    })()`);
    await click(selector);
    await evaluate(`document.querySelector(${JSON.stringify(selector)}).removeAttribute('data-intake-consent')`);
  };
  const button=async(text,scope='[data-discovery]')=>{
    await until(`([...document.querySelector(${JSON.stringify(scope)}).querySelectorAll('button')].some(button=>button.textContent.trim()===${JSON.stringify(text)}&&!button.matches(':disabled')))`,'enabled '+text);
    await evaluate(`(()=>{
      const button=[...document.querySelector(${JSON.stringify(scope)}).querySelectorAll('button')].find(button=>button.textContent.trim()===${JSON.stringify(text)});
      for(let parent=button.parentElement;parent;parent=parent.parentElement)if(parent instanceof HTMLDetailsElement)parent.open=true;
      button.setAttribute('data-intake-action','current');
    })()`);
    await click('[data-intake-action="current"]');
    await evaluate(`document.querySelector('[data-intake-action="current"]')?.removeAttribute('data-intake-action')`);
  };
  const labelInput=async(label,value,scope='[data-discovery]')=>{
    await evaluate(`(()=>{
      const field=[...document.querySelector(${JSON.stringify(scope)}).querySelectorAll('label')].find(label=>label.textContent.trim().startsWith(${JSON.stringify(label)}))?.querySelector('input');
      if(!field)throw Error('Missing intake input');field.setAttribute('data-intake-input','current');
    })()`);
    await until('!document.querySelector(\'[data-intake-input="current"]\').matches(":disabled")','editable intake input');
    await input('[data-intake-input="current"]',value);
    await evaluate(`document.querySelector('[data-intake-input="current"]').removeAttribute('data-intake-input')`);
  };
  const selectField=async(label,value)=>{
    await evaluate(`(()=>{
      const field=[...document.querySelector('[data-file-operations]').querySelectorAll('label')].find(label=>label.textContent.trim().startsWith(${JSON.stringify(label)}))?.querySelector('select');
      if(!field)throw Error('Missing copy select');field.setAttribute('data-intake-select','current');
    })()`);
    await select('[data-intake-select="current"]',value);
    await evaluate(`document.querySelector('[data-intake-select="current"]').removeAttribute('data-intake-select')`);
  };
  const capture=async(name)=>{
    if(!process.env.PICLIB_GUI_EVIDENCE)return;
    await mkdir(process.env.PICLIB_GUI_EVIDENCE,{recursive:true});
    const {data}=await call('Page.captureScreenshot',{format:'png',captureBeyondViewport:false},sessionId);
    await writeFile(resolve(process.env.PICLIB_GUI_EVIDENCE,role+'-intake-'+name+'.png'),Buffer.from(data,'base64'));
  };
  await click('[data-open-settings]');
  await click('[data-settings-tab="performance"]');
  if(role==='owner'){
    await until('!!document.querySelector("[data-thumbnail-fetch-workers]")&&!document.querySelector("[data-refresh-thumbnail-settings]").matches(":disabled")','persisted thumbnail settings');
    for(const field of ['fetch','generate']){
      for(const invalid of ['0','129']){
        await input(`[data-thumbnail-${field}-workers]`,invalid);
        if(!await evaluate('document.querySelector("[data-save-thumbnail-settings]").matches(":disabled")'))throw Error('Invalid thumbnail '+field+' concurrency can be submitted');
      }
      await input(`[data-thumbnail-${field}-workers]`,'128');
    }
    await click('[data-save-thumbnail-settings]');
    await until('document.querySelector("[data-thumbnail-settings] [role=status]")?.textContent.includes("Saved 128 concurrent fetches and 128 generation workers")','maximum thumbnail concurrency saved');
    const thumbnails=await read('settings/thumbnails');
    if(thumbnails.fetchWorkers!==128||thumbnails.generateWorkers!==128)throw Error('Independent thumbnail limits did not persist');
    const thumbnailChanged=await evaluate(`(async()=>{
      const current=await fetch('/api/v1/settings/thumbnails').then(r=>r.json());
      const session=await fetch('/api/v1/session').then(r=>r.json());
      return (await fetch('/api/v1/settings/thumbnails',{method:'POST',headers:{'Content-Type':'application/json','X-Piclib-CSRF':session.csrf},body:JSON.stringify({fetchWorkers:32,generateWorkers:8,expectedRevision:current.revision})})).status;
    })()`);
    if(thumbnailChanged!==200)throw Error('Concurrent thumbnail settings update failed');
    await input('[data-thumbnail-fetch-workers]','64');
    await click('[data-save-thumbnail-settings]');
    await until('!!document.querySelector("[data-thumbnail-settings] [role=alert]")','stale thumbnail settings rejection');
    await click('[data-refresh-thumbnail-settings]');
    await until('document.querySelector("[data-thumbnail-fetch-workers]")?.value==="32"&&document.querySelector("[data-thumbnail-generate-workers]")?.value==="8"&&!document.querySelector("[data-refresh-thumbnail-settings]").matches(":disabled")','reload latest thumbnail configuration');
    await input('[data-thumbnail-fetch-workers]','64');
    await input('[data-thumbnail-generate-workers]','16');
    await click('[data-save-thumbnail-settings]');
    await until('document.querySelector("[data-thumbnail-settings] [role=status]")?.textContent.includes("Saved 64 concurrent fetches and 16 generation workers")','restore raised thumbnail defaults');
    await until('!!document.querySelector("[data-scan-workers]")&&!document.querySelector("[data-refresh-scan-settings]").matches(":disabled")','persisted scan worker settings');
    await capture('thumbnail-performance');
    await input('[data-scan-workers]','0');
    if(!await evaluate('document.querySelector("[data-save-scan-settings]").matches(":disabled")'))throw Error('Invalid scan concurrency can be submitted');
    await input('[data-scan-workers]','129');
    if(!await evaluate('document.querySelector("[data-save-scan-settings]").matches(":disabled")'))throw Error('Scan concurrency above 128 can be submitted');
    if(!await evaluate('document.querySelector("[data-scan-workers]").max==="128"'))throw Error('Scan settings do not advertise the 128-worker ceiling');
    await input('[data-scan-workers]','128');
    await click('[data-save-scan-settings]');
    await until('document.querySelector("[data-scan-settings] [role=status]")?.textContent.includes("Saved 128 scan workers")','maximum scan concurrency saved');
    if((await read('settings/scanning')).workers!==128)throw Error('Maximum scan concurrency did not persist behind the GUI');
    const changed=await evaluate(`(async()=>{
      const current=await fetch('/api/v1/settings/scanning').then(r=>r.json());
      const session=await fetch('/api/v1/session').then(r=>r.json());
      return (await fetch('/api/v1/settings/scanning',{method:'POST',headers:{'Content-Type':'application/json','X-Piclib-CSRF':session.csrf},body:JSON.stringify({workers:3,expectedRevision:current.revision})})).status;
    })()`);
    if(changed!==200)throw Error('Concurrent owner settings update failed');
    await input('[data-scan-workers]','4');
    await click('[data-save-scan-settings]');
    await until('!!document.querySelector("[data-scan-settings] [role=alert]")','stale scan settings rejection');
    await click('[data-refresh-scan-settings]');
    await until('document.querySelector("[data-scan-workers]")?.value==="3"&&!document.querySelector("[data-refresh-scan-settings]").matches(":disabled")','reload latest worker configuration');
    await input('[data-scan-workers]','2');
    await click('[data-save-scan-settings]');
    await until('document.querySelector("[data-scan-settings] [role=status]")?.textContent.includes("Saved 2 scan workers")','restore chosen concurrency');
  }else{
    await until('document.querySelector("#settings-panel")?.textContent.includes("Only the owner can change scan performance")','role-scoped scan settings');
    if(await evaluate('!!document.querySelector("[data-scan-workers]")'))throw Error('Non-owner received worker controls');
    const statuses=await evaluate(`(async()=>{
      const session=await fetch('/api/v1/session').then(r=>r.json());
      const read=await fetch('/api/v1/settings/scanning');
      const write=await fetch('/api/v1/settings/scanning',{method:'POST',headers:{'Content-Type':'application/json','X-Piclib-CSRF':session.csrf},body:JSON.stringify({workers:1,expectedRevision:'1'})});
      return [read.status,write.status];
    })()`);
    if(statuses.some(status=>status!==403))throw Error('Non-owner changed scan configuration: '+statuses);
    if(await evaluate('!!document.querySelector("[data-thumbnail-fetch-workers]")||!!document.querySelector("[data-thumbnail-generate-workers]")'))throw Error('Non-owner received thumbnail mutation controls');
    const thumbnailStatuses=await evaluate(`(async()=>{
      const session=await fetch('/api/v1/session').then(r=>r.json());
      const policy=await fetch('/api/v1/settings/thumbnails');
      const write=await fetch('/api/v1/settings/thumbnails',{method:'POST',headers:{'Content-Type':'application/json','X-Piclib-CSRF':session.csrf},body:JSON.stringify({fetchWorkers:1,generateWorkers:1,expectedRevision:'1'})});
      return [policy.status,write.status];
    })()`);
    if(thumbnailStatuses[0]!==200||thumbnailStatuses[1]!==403)throw Error('Thumbnail fetch policy or mutation authority was incorrect: '+thumbnailStatuses);
  }
  await click('[data-close-settings]');
  const beforeJobs=(await read('jobs')).jobs.length;
  if(role==='viewer'){
    if(await evaluate('!!document.querySelector("[data-add-photos]")||!!document.querySelector("[data-discovery]")'))throw Error('Viewer received mutation intake');
    const denied=await evaluate(`(async()=>{
      const session=await fetch('/api/v1/session').then(r=>r.json());
      const statuses=[];
      for(const path of ['scans/start','roots/manage','operations/approval','uploads']){
        const response=await fetch('/api/v1/'+path,{method:'POST',headers:{'Content-Type':'application/json','X-Piclib-CSRF':session.csrf},body:'{}'});statuses.push(response.status);
      }
      return statuses;
    })()`);
    if(denied.some(status=>status!==403))throw Error('Viewer intake authority was not denied: '+denied);
    if((await read('jobs')).jobs.length!==beforeJobs)throw Error('Denied viewer queued intake');
    console.log('PASS guided intake viewer: no mutation controls, direct scan/root/write/upload denials and no queued jobs');
    return;
  }
  if(role==='owner'){
    await until('document.querySelector(".empty-grid")?.textContent.includes("Welcome to your photo library")','new-library Add photos');
    await call('Network.setBlockedURLs',{urls:['*/api/v1/operations/roots']},sessionId);
    await click('.empty-grid button');
  }else await click('[data-add-photos]');
  await until('document.querySelector("[data-discovery]")?.open','guided Add photos');
  if(role==='owner'){
    await until('document.querySelector("[data-discovery] [role=alert]")?.textContent.includes("Storage availability is unknown")','honest source-read failure');
    if(await evaluate('!!document.querySelector("[data-no-managed-storage]")'))throw Error('Failed source read became an empty-storage success');
    await until('!!document.querySelector("[data-retry-intake-sources]")&&!document.querySelector("[data-retry-intake-sources]").matches(":disabled")','settled failed source refresh');
    await call('Network.setBlockedURLs',{urls:[]},sessionId);
    await click('[data-retry-intake-sources]');
    await until('!document.querySelector("[data-discovery] [role=alert]")','authorized source-read retry');
    await click('.production-notice button');
    if((await read('scans')).scans.some(run=>run.rootId===fixture.initialRoot))throw Error('Fresh-source repair fixture unexpectedly has scan history');
    await click('[data-open-device-repairs]');
    await until(`document.querySelector('[data-discovery]')?.dataset.sourceWorkspace==='repair'&&document.activeElement?.matches('[data-repair-heading]')`,'focused repair workflow without prior scan history');
    if(!await evaluate(`(()=>{
      const heading=document.querySelector('[data-repair-heading]'),box=heading.getBoundingClientRect(),chrome=document.querySelector('.sheet-chrome').getBoundingClientRect();
      return box.top>=chrome.bottom&&box.bottom<=innerHeight&&document.querySelector('[data-source-manager]').hidden;
    })()`))throw Error('Repair destination is offscreen, obscured or mixed with source management');
    await select('[data-repair-source]',fixture.initialRoot);
    await until(`!!document.querySelector('[data-device-repair="${fixture.initialRoot}"]')`,'single-source verification controls');
    if(await evaluate('document.querySelectorAll("[data-device-repair]").length!==1'))throw Error('Repair workflow expanded multiple sources');
    await capture('repair');
    if(!await evaluate(`document.querySelector('[data-device-repair="${fixture.initialRoot}"] [data-start-device-repair]').matches(':disabled')`))throw Error('Opening repair controls bypassed confirmation');
    await click('[data-back-source-workspace]');
    await click('[data-back-source-workspace]');
  }
  if((await read('jobs')).jobs.length!==beforeJobs)throw Error('Opening intake queued work');
  if(await evaluate('!!document.querySelector("[data-intake-step^=scan-]")'))throw Error('Opening intake chose a scan implicitly');
  await capture('choices');
  await click('[data-add-flow="copy"]');
  await until('!!document.querySelector("[data-intake-step=copy-select]")','explicit copy setup');
  if(role==='owner'){
    await until('!!document.querySelector("[data-no-managed-storage]")','honest missing managed storage');
    if((await read('roots')).roots.some(root=>root.kind==='managed'))throw Error('Choosing copy converted a root');
    await click('[data-manage-sources]');
    await until('document.querySelector("[data-source-manager]")?.open','source manager opened from copy flow');
    await call('Fetch.enable',{patterns:[{urlPattern:'*/api/v1/scans/start',requestStage:'Response'}]},sessionId);
    let response;
    try{
      const paused=nextEvent('Fetch.requestPaused',sessionId);
      await button('Discover / rescan photos',`[data-discovery-root="${fixture.initialRoot}"]`);
      response=await paused;
      if(!await evaluate(`(()=>{
        const row=document.querySelector('[data-discovery-root="${fixture.initialRoot}"]');
        return row.textContent.includes('Starting scan')&&[...row.querySelectorAll('button')].find(button=>button.textContent.startsWith('Discover / rescan')).matches(':disabled');
      })()`))throw Error('Source manager scan has no immediate pending feedback or permits duplicate submission');
      await call('Fetch.continueResponse',{requestId:response.requestId},sessionId);response=null;
    }finally{
      if(response)await call('Fetch.continueResponse',{requestId:response.requestId},sessionId);
      await call('Fetch.disable',{},sessionId);
    }
    await until('!!document.querySelector("[data-intake-step=scan-progress]")','explicit scan progress');
    await until(`!!document.querySelector('[data-discovery-root="${fixture.initialRoot}"] [data-scan-run]')`,'source manager per-file scan progress');
    if(await evaluate('!!document.querySelector(\'input[placeholder="/absolute/photo/folder"]\')'))throw Error('Browser exposes desktop root path authority');
    await click('[data-close-tools]');
    await until('(document.querySelector(".production-library")?.textContent??"").includes("3 matching photos")','read-only scan results');
    if((await read('roots')).roots.some(root=>root.kind==='managed'))throw Error('Scanning required managed conversion');
    await click('[data-add-photos]');
    await until('!!document.querySelector("[data-intake-step=scan-progress]")','retained scan step after close');
    await click('[data-manage-sources]');
    await until('document.querySelector("[data-source-manager]")?.open','source management');
    await until(`!!document.querySelector('[data-discovery-root="${fixture.initialRoot}"] [data-scan-run]')`,'durable source scan progress after reopening');
    await consent('I approve the selected directory role change');
    await button('Use guided-managed as managed destination');
    await until(`document.querySelector('[data-discovery-root="${fixture.managedRoot}"]')?.textContent.includes('Default managed destination')`,'explicit managed role');
    const root=(await read('operations/roots')).roots.find(item=>item.root.id===fixture.managedRoot);
    if(root.writeApproved)throw Error('Role conversion granted writes');
    await capture('sources');
    await click('[data-back-source-workspace]');
  }else{
    await click('[data-add-flow="scan"]');
    if(await evaluate('!!document.querySelector("[data-open-device-repairs]")||!!document.querySelector("[data-device-repair]")'))throw Error('Editor received owner-only identity repair controls');
    if(await evaluate('!!document.querySelector("[data-special-intake]")||!!document.querySelector(\'input[placeholder="/absolute/photo/folder"]\')'))throw Error('Editor received source/collection ownership');
    await until(`!!document.querySelector('[data-scan-source] option[value="${fixture.initialRoot}"]')`,'editor authorized source options');
    await select('[data-scan-source]',fixture.initialRoot);
    await click('[data-start-guided-scan]');
    await until('!!document.querySelector("[data-intake-step=scan-progress]")','editor authorized scan');
  }
  await until('document.querySelector("[data-intake-job]")?.dataset.state==="completed"','durable scan completion before copy commands');
  if(role==='owner'){
    const scanId=await evaluate('document.querySelector("[data-intake-job] [data-scan-run]").dataset.scanRun');
    const history=await read('scans');
    if(!history.scans.some(run=>run.id===scanId))throw Error('Scan speed fixture has no recorded scan');
    await evaluate(`(()=>{
      const original=globalThis.fetch,started=performance.now(),history=${JSON.stringify(history)};
      globalThis.__restoreScanSpeedFetch=()=>{globalThis.fetch=original;delete globalThis.__restoreScanSpeedFetch};
      globalThis.fetch=(input,init)=>{
        const url=input instanceof Request?input.url:input;
        if(new URL(url,location.href).pathname!=='/api/v1/scans')return original.call(globalThis,input,init);
        const completed=Math.min(900,Math.floor((performance.now()-started)/1000)*10);
        return Promise.resolve(Response.json({...history,scans:history.scans.map(run=>run.id===${JSON.stringify(scanId)}?
          {...run,state:'inventory',inventoryComplete:false,discovered:1000,pending:1000-completed,ready:completed,cataloged:0,unchanged:0,review:0,failed:0,ignored:0}:run)}));
      };
      globalThis.__notifyScanSpeed=()=>{
        const stream=window.__piclibEventStreams[0],state=window.__piclibLastState;
        stream.dispatchEvent(new MessageEvent('state',{data:JSON.stringify({...state,catalogRevision:state.catalogRevision+1})}));
      };
      globalThis.__notifyScanSpeed();
    })()`);
    try{
      await until(`document.querySelector('[data-intake-job] [data-scan-run]')?.dataset.scanPhase==='inventory'`,'event-driven scan speed baseline');
      await new Promise(resolve=>setTimeout(resolve,1200));
      await evaluate('globalThis.__notifyScanSpeed()');
      await until(`(()=>{
        const text=document.querySelector('[data-intake-job] [data-scan-speed]')?.textContent??'';
        const match=text.match(/Scan speed: ([0-9]+\\.[0-9]) files\\/s \\(smoothed\\)/);
        return !!match&&Number(match[1])>0;
      })()`,'active positive smoothed scan speed');
    }finally{await evaluate('globalThis.__restoreScanSpeedFetch();globalThis.__notifyScanSpeed();delete globalThis.__notifyScanSpeed')}
    await until(`document.querySelector('[data-intake-job] [data-scan-run="${scanId}"]')?.dataset.scanPhase==="completed"&&!document.querySelector('[data-intake-job] [data-scan-speed]')`,'terminal scan hides live throughput');
    const currentHistory=await read('scans');
    if(currentHistory.scans.find(run=>run.id===scanId)?.review!==0)throw Error('Successful-scan repair fixture unexpectedly has review outcomes');
    await click('[data-open-device-repairs]');
    await until('!!document.querySelector("[data-repair-source]")','repair workflow after successful scan');
    await select('[data-repair-source]',fixture.initialRoot);
    await until(`!!document.querySelector('[data-device-repair="${fixture.initialRoot}"]')`,'owner legacy-device repair offer after successful scan');
    const repair=`[data-device-repair="${fixture.initialRoot}"]`;
    if(!await evaluate(`document.querySelector('${repair} [data-start-device-repair]').matches(':disabled')`))throw Error('Device repair can start without explicit confirmation');
    await click(repair+' [data-approve-device-repair]');
    await until(`!document.querySelector('${repair} [data-start-device-repair]').matches(':disabled')`,'explicit owner device-repair approval');
    await click(repair+' [data-start-device-repair]');
    await until(`(()=>{
      const job=document.querySelector('[data-intake-job]'),scan=job?.querySelector('[data-scan-run]');
      return job?.dataset.state==='completed'&&!!scan&&scan.dataset.scanRun!==${JSON.stringify(scanId)};
    })()`,'real approved forced-hash repair job completes');
    await until(`!!document.querySelector('${repair}')&&!document.querySelector('${repair} [data-approve-device-repair]').checked&&document.querySelector('${repair} [data-start-device-repair]').matches(':disabled')`,'successful repair retains controls but clears approval');
  }
  await click('[data-close-tools]');
  await until('!!document.querySelector(".photo-button")&&!document.querySelector(".browse-status")','settled source photos');
  const photo=(await read('library/browse?root='+encodeURIComponent(fixture.initialRoot)+'&sort=name&direction=asc')).items[0]?.id;
  if(!photo)throw Error('Expected generated original source photo');
  await click(`.photo-button[data-photo-id="${photo}"]`);
  const original=(await read('library/photos/'+photo+'/files')).files.filter(file=>file.rootId===fixture.initialRoot)[0];
  if(!original)throw Error('Expected generated original');
  await click('[data-add-photos]');
  await until('!document.querySelector(\'[data-add-flow="copy"]\').matches(":disabled")','settled scan command before switching flow');
  await click('[data-add-flow="copy"]');
  await until(`!![...document.querySelectorAll('[data-intake-step="copy-select"] label')].find(label=>label.textContent.includes(${JSON.stringify(original.path)}))`,'exact physical source selection');
  await select('[data-import-destination]',fixture.managedRoot);
  if(role==='owner'){
    await consent('I separately approve verified publications');
    await call('Fetch.enable',{patterns:[{urlPattern:'*/api/v1/operations/roots',requestStage:'Response'}]},sessionId);
    let response;
    try{
      response=await nextEvent('Fetch.requestPaused',sessionId);
      await button('Approve managed destination writes');
      await until('(document.querySelector("[data-discovery]")?.textContent??"").includes("Managed write consent saved.")','write approval accepted before source refresh');
      if(!await evaluate(`[...document.querySelectorAll('[data-discovery] button')].find(button=>button.textContent==='Preview import of selected discoveries').matches(':disabled')`))throw Error('Write approval released controls before the in-flight source refresh settled');
      await call('Fetch.continueResponse',{requestId:response.requestId},sessionId);response=null;
    }finally{
      if(response)await call('Fetch.continueResponse',{requestId:response.requestId},sessionId);
      await call('Fetch.disable',{},sessionId);
    }
  }
  await labelInput('Managed import folder','Guided-'+role);
  await button('Preview import of selected discoveries');
  await until('!!document.querySelector(\'[aria-label="Managed import preview"]\')','exact copy preview');
  await consent('I approve these exact copies/reuses');
  if(role==='owner'){
    await click('[data-file-operations] > summary');
    await click('[data-write-consent] > summary');
    await until(`!![...document.querySelectorAll('[data-write-consent] label')].find(label=>label.textContent.includes('guided-managed'))`,'destination consent controls');
    await consent('Allow verified publications and conditional recovery writes in guided-managed','[data-write-consent]');
    await until('!document.querySelector(\'[aria-label="Managed import preview"]\')','revoked destination consent invalidates plan');
    await until('!document.querySelector("[data-write-consent] input:checked")','revoked write consent reflected');
    await consent('Allow verified publications and conditional recovery writes in guided-managed','[data-write-consent]');
    await until('!!document.querySelector("[data-write-consent] input:checked")&&!document.querySelector("[data-write-consent] fieldset").disabled','restored separate write consent');
    await until('!!document.querySelector(\'[data-destination-consent="approved"]\')','fresh guided destination consent observation');
    await click('[data-file-operations] > summary');
  }
  await labelInput('Managed import folder','Guided-revised-'+role);
  if(await evaluate('!!document.querySelector(\'[aria-label="Managed import preview"]\')'))throw Error('Changed destination retained old approval');
  await button('Preview import of selected discoveries');
  await until('!!document.querySelector(\'[aria-label="Managed import preview"]\')','fresh revised preview');
  if(await evaluate('document.querySelector(\'[aria-label="Managed import preview"] input\').checked'))throw Error('Old consent survived fresh plan');
  await consent('I approve these exact copies/reuses');
  await button('Import selected discoveries into managed storage');
  await until('!!document.querySelector("[data-intake-step=copy-progress]")','submitted copy step');
  await click('[data-close-tools]');
  await click('[data-add-photos]');
  await until('!!document.querySelector(\'[aria-label="Current intake job"][data-state="completed"]\')','persistent actor-scoped copy progress');
  const copied=(await read('library/photos/'+photo+'/files')).files;
  if(!copied.some(file=>file.id===original.id)||!copied.some(file=>file.rootId===fixture.managedRoot&&file.sha256===original.sha256))throw Error('Managed copy lost identity, source or bytes');
  if(role==='editor'&&traffic.some(request=>request.path==='/api/v1/operations'&&request.method==='GET'))throw Error('Editor progress polled owner-only operations');
  await click('[data-file-operations] > summary');
  const beforeStaging=(await read('library/browse')).total;
  const filePicker=await call('DOM.getDocument',{},sessionId);
  const {nodeId}=await call('DOM.querySelector',{nodeId:filePicker.root.nodeId,selector:'[data-file-operations] input[type=file]'},sessionId);
  await call('DOM.setFileInputFiles',{nodeId,files:[fixture.sourceFile]},sessionId);
  const beforeStage=traffic.filter(request=>request.path.startsWith('/api/v1/uploads')&&request.method==='POST').length;
  if(await evaluate('!!document.querySelector(\'[aria-label="Verified import preview"]\')'))throw Error('File choice prepared a copy automatically');
  await button('Stage or resume selected file','[data-file-operations]');
  await until('document.querySelector("[data-file-operations]")?.textContent.includes("Staging verified:")','explicit private file staging');
  if((await read('library/browse')).total!==beforeStaging)throw Error('Private staging imported photos without approval');
  if(traffic.filter(request=>request.path.startsWith('/api/v1/uploads')&&request.method==='POST').length<=beforeStage)throw Error('Staging did not use real upload API');
  await click('[data-close-tools]');
  await click('[data-add-photos]');
  if(!await evaluate('document.querySelector(\'[data-file-operations] input[placeholder="Blank creates a new session"]\').value.length>0'))throw Error('Closing lost staged resume identity');
  await selectField('Destination root',fixture.managedRoot);
  await labelInput('Destination folder','Uploaded-'+role,'[data-file-operations]');
  await button('Inspect / prepare verified copy preview','[data-file-operations]');
  await until('!!document.querySelector(\'[aria-label="Verified import preview"]\')','actual staged-file inspection');
  if(await evaluate('!!document.querySelector(\'[aria-label="Verified import preview"] input[type=checkbox]\')'))throw Error('Inspect-only decision allowed a copy');
  await selectField('Explicit import decision','separate');
  await button('Inspect / prepare verified copy preview','[data-file-operations]');
  await until('!!document.querySelector(\'[aria-label="Verified import preview"] input[type=checkbox]\')','separate staged-file copy plan');
  await consent('I approve copying these verified bytes','[data-file-operations]');
  await button('Approve verified import copy','[data-file-operations]');
  await until('document.querySelector("[data-file-operations]")?.textContent.includes("Verified copy queued:")','explicit staged-file copy submission');
  await until(`(async()=>{const result=await fetch('/api/v1/library/browse').then(r=>r.json());return result.total===${beforeStaging+1}})()`,'finished staged-file copy, not just queued success');
  await until('!!document.querySelector(\'[aria-label="Current file import job"][data-state="completed"]\')','current staged-file job progress for this actor');
  if(role==='owner'){
    await click('[data-special-intake] > summary');
    if(!await evaluate('!!document.querySelector("[data-special-intake] [data-collections]")&&!!document.querySelector("[data-special-intake] [data-archives]")'))throw Error('Supported special intake was stranded');
  }
  await call('Emulation.setDeviceMetricsOverride',{width:390,height:844,deviceScaleFactor:1,mobile:false},sessionId);
  await until('document.documentElement.scrollWidth<=innerWidth','narrow intake without page overflow');
  if(!await evaluate('document.querySelector(".workflow-sheet").getBoundingClientRect().bottom<=document.querySelector(".production-runtime").getBoundingClientRect().top'))throw Error('Activity overlaps narrow intake controls');
  await evaluate('document.querySelector(\'[data-tool-section="sources"]\').scrollIntoView({block:"start"})');
  for(const colorScheme of ['light','dark']){
    await call('Emulation.setEmulatedMedia',{features:[{name:'prefers-color-scheme',value:colorScheme}]},sessionId);
    await capture('390-'+colorScheme);
  }
  console.log('PASS guided intake '+role+': explicit scan, retained steps, separate destination consent, changed-plan invalidation, identity-preserving exact copies, actual staged-file inspection/copy/resume, role-scoped progress and narrow layout');
}
