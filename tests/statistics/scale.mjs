import {browserControls} from './controls.mjs';

export async function checkProductionScale(context){
  const {call,evaluate,until,sessionId,fixture,loginMilliseconds}=context;
  const {click}=browserControls(context);
  await until(`document.querySelector('.workspace-heading p')?.textContent.includes((${fixture.scale}).toLocaleString()+' matching photos')&&!document.querySelector('.browse-status')`,'exact large production catalog, not prototype fixtures');
  if(loginMilliseconds>3000)throw Error('Existing-catalog usable navigation exceeds 3s: '+loginMilliseconds+'ms');
  await call('Emulation.setDeviceMetricsOverride',{width:2560,height:1600,deviceScaleFactor:1,mobile:false},sessionId);
  await evaluate(`(()=>{const input=document.querySelector('input[aria-label="Thumbnail size"]');input.value='120';input.dispatchEvent(new Event('input',{bubbles:true}))})()`);
  const ready=`(()=>{
    const viewport=document.querySelector('.grid-viewport').getBoundingClientRect();
    const images=[...document.querySelectorAll('.grid-viewport .thumbnail img')].filter(image=>{const box=image.getBoundingClientRect();return box.top>=viewport.top&&box.bottom<=viewport.bottom});
    return images.length>=100&&images.slice(0,100).every(image=>image.complete&&image.naturalWidth>0);
  })()`;
  await until(ready,'100 real production thumbnails decoded');
  const warm=await evaluate(`(async()=>{
    const grid=document.querySelector('.grid-viewport');
    const samples=[];
    for(let index=0;index<20;index++){
      grid.scrollTop=grid.clientHeight;
      await new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)));
      const start=performance.now();grid.scrollTop=0;
      await new Promise(resolve=>requestAnimationFrame(resolve));
      while(!${ready})await new Promise(resolve=>requestAnimationFrame(resolve));
      samples.push(performance.now()-start);
    }
    samples.sort((a,b)=>a-b);return {samples:samples.length,p50:samples[9],p95:samples[18],p99:samples[19]};
  })()`);
  if(warm.p95>1000)throw Error('100 warm visible production thumbnails exceed 1s p95: '+JSON.stringify(warm));
  await click('[data-toggle-filters]');
  await until('!!document.querySelector("[data-date-from]")&&!document.querySelector(".browse-filters").hidden','unified date filtering controls');
  await click('[aria-label="Close filters"]');
  const session=await evaluate('fetch("/api/v1/session").then(response=>response.json())');
  const job=await evaluate(`fetch('/api/v1/scans/start',{method:'POST',headers:{'Content-Type':'application/json','X-Piclib-CSRF':${JSON.stringify(session.csrf)}},body:JSON.stringify({rootId:${JSON.stringify(fixture.initialRoot)},requestKey:'p257-scale-analysis',forceHash:true})}).then(async response=>{if(!response.ok)throw Error('Background scan was not accepted: '+response.status);return response.json()})`);
  let measurements;
  try{
    await until(`fetch('/api/v1/scans').then(response=>response.json()).then(data=>data.scans.some(scan=>scan.id===${JSON.stringify(job.id)}&&BigInt(scan.discovered)>0n))`,'real background source analysis makes progress');
    const before=await evaluate(`fetch('/api/v1/scans').then(response=>response.json()).then(data=>data.scans.find(scan=>scan.id===${JSON.stringify(job.id)}).discovered)`);
    measurements=await evaluate(`new Promise(resolve=>{
      const grid=document.querySelector('.grid-viewport'),frames=[];let previous=performance.now(),maximumCells=0;
      function frame(now){
        frames.push(now-previous);previous=now;maximumCells=Math.max(maximumCells,document.querySelectorAll('.photo-button').length);
        grid.scrollTop+=24;
        if(frames.length<120)requestAnimationFrame(frame);else{
          frames.sort((a,b)=>a-b);resolve({samples:frames.length,p50:frames[59],p95:frames[113],p99:frames[118],maximumCells});
        }
      }requestAnimationFrame(frame);
    })`);
    const after=await evaluate(`fetch('/api/v1/scans').then(response=>response.json()).then(data=>data.scans.find(scan=>scan.id===${JSON.stringify(job.id)}).discovered)`);
    if(after<=before)throw Error('Background inventory did not advance while production frames were measured');
    measurements.sourceProgress={before,after};
    console.log('Production frame samples: '+JSON.stringify(measurements));
  }finally{
    console.log('Analysis outcome: '+JSON.stringify(await evaluate(`fetch('/api/v1/scans').then(response=>response.json()).then(data=>data.scans.map(scan=>({id:scan.id,state:scan.state,discovered:scan.discovered,error:scan.error})))`)));
    const cancelled=await evaluate(`(async()=>{
      let id=${JSON.stringify(job.id)};
      const current=await fetch('/api/v1/jobs').then(response=>response.json()).then(data=>data.jobs.find(job=>job.id===id));
      if(!current)throw Error('Background analysis job disappeared');
      if(['completed','completed_with_errors','failed'].includes(current.state)){
        const response=await fetch('/api/v1/scans/start',{method:'POST',headers:{'Content-Type':'application/json','X-Piclib-CSRF':${JSON.stringify(session.csrf)}},body:JSON.stringify({rootId:${JSON.stringify(fixture.initialRoot)},requestKey:'p257-scale-cancel-probe',forceHash:true})});
        if(!response.ok)throw Error('Fresh cancellation probe was not accepted');
        id=(await response.json()).id;
      }
      const start=performance.now();let lastState='';
      while(performance.now()-start<1000){
        const jobs=await fetch('/api/v1/jobs').then(response=>response.json()),job=jobs.jobs.find(row=>row.id===id);
        if(!job)throw Error('Background job disappeared');
        lastState=job.state;
        const response=await fetch('/api/v1/jobs/'+encodeURIComponent(job.id)+'/cancel',{method:'POST',headers:{'Content-Type':'application/json','X-Piclib-CSRF':${JSON.stringify(session.csrf)}},body:JSON.stringify({expectedRevision:job.revision})});
        if(response.ok)return {milliseconds:performance.now()-start,id};
        if(response.status!==409)throw Error('Cooperative cancellation failed: '+response.status);
      }
      throw Error('Cooperative cancellation could not obtain a current revision within 1s; state='+lastState);
    })()`);
    if(cancelled.milliseconds>1000)throw Error('Cooperative cancellation acknowledgement exceeds 1s: '+cancelled.milliseconds+'ms');
    await until(`fetch('/api/v1/jobs').then(response=>response.json()).then(data=>data.jobs.some(job=>job.id===${JSON.stringify(cancelled.id)}&&['cancelled','completed','completed_with_errors','failed'].includes(job.state)))`,'background worker settles before idle RSS sampling');
    console.log('Cooperative cancellation acknowledgement: '+cancelled.milliseconds.toFixed(2)+'ms');
  }
  if(measurements.p95>33||measurements.maximumCells>600)throw Error('Production timeline rendering budget failed: '+JSON.stringify(measurements));
  console.log(JSON.stringify({scope:'Production UI and physical sources; indexed observations seeded, not an ingestion throughput or codec-mixture benchmark',photos:fixture.scale,files:fixture.scale*1.5,viewport:'2560x1600, size120',loginMilliseconds,warm100Milliseconds:warm,...measurements,engine:await evaluate('navigator.userAgent')}));
}
