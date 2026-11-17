import {browserControls} from './controls.mjs';

export async function checkThumbnailCongestion({call,evaluate,until,sessionId,role,fixture}){
  const {input,select}=browserControls({call,evaluate,sessionId});
  const control=new URL(fixture.thumbnailControl);
  if(control.origin!==new URL(fixture.url).origin||!control.pathname.startsWith('/thumbnail-congestion-'))throw Error('Congestion control must use the isolated fixture proxy');
  async function command(action){
    const response=await fetch(control.href+action,{method:action?'POST':'GET',signal:AbortSignal.timeout(3000)});
    if(!response.ok)throw Error('Congestion control HTTP '+response.status);
    return action?null:response.json();
  }
  async function held(){
    const deadline=Date.now()+5000;
    do{
      const state=await command('');
      if(state.active>=4)return state;
      if(Date.now()>deadline)throw Error('Did not start enough stalled thumbnail transfers: '+JSON.stringify({state,view:await evaluate(`({top:document.querySelector('.grid-viewport')?.scrollTop,titles:[...document.querySelectorAll('.photo-title')].slice(0,8).map(x=>x.textContent),images:document.querySelectorAll('.photo-button img').length,status:document.querySelector('.browse-status')?.textContent})`)}));
      await new Promise(resolve=>setTimeout(resolve,25));
    }while(true);
  }
  if(role==='owner'){
    const job=await evaluate(`(async()=>{
      const {csrf}=await fetch('/api/v1/session').then(response=>response.json());
      const response=await fetch('/api/v1/scans/start',{method:'POST',headers:{'Content-Type':'application/json','X-Piclib-CSRF':csrf},body:JSON.stringify({rootId:${JSON.stringify(fixture.navigationRoot)},requestKey:'thumbnail-congestion'})});
      if(!response.ok)throw Error('Congestion fixture scan HTTP '+response.status);
      return response.json();
    })()`);
    await until(`fetch('/api/v1/scans').then(response=>response.json()).then(data=>{const job=data.scans.find(job=>job.id===${JSON.stringify(job.id)});if(job&&['failed','completed_with_errors'].includes(job.state))throw Error('Congestion fixture scan failed');return job?.state==='completed'&&job.cataloged===240})`,'congestion fixture scan',60000);
  }
  await command('/hold');
  try{
    // Start with an empty in-memory image pool so read-ahead cannot satisfy the
    // congestion window from thumbnails fetched before the gate was installed.
    await evaluate('window.__congestionReloadPending=true');
    await call('Page.reload',{},sessionId);
    await until('!window.__congestionReloadPending&&!!document.querySelector(".production-library")','fresh authenticated congestion window');
    await input('header.application-bar input[type=search]','nav-');
    await until('document.body.innerText.includes("240 matching photos")&&!document.querySelector(".browse-status")','congestion fixture browsing');
    await select('.browse-options label:first-child select','name');
    await select('.browse-options label:nth-of-type(2) select','asc');
    await evaluate(`document.querySelector('[data-library-view="List"]').click()`);
    await until(`document.querySelector('[data-library-view="List"]')?.getAttribute('aria-pressed')==='true'&&[...document.querySelectorAll('.photo-title')].some(element=>element.textContent==='nav-000')`,'initial congestion window');
    await evaluate(`document.querySelector('.grid-viewport').scrollTop=100*96`);
    const beforeRefresh=await held();
    const start=Date.now();
    await evaluate(`(()=>{
      const original=window.fetch;
      const evidence={complete:false,offsets:[],restore:()=>{window.fetch=original}};
      window.thumbnailCongestionCheck=evidence;
      window.fetch=function(input,init){
        const url=new URL(typeof input==='string'?input:input instanceof URL?input.href:input.url,location.href);
        return original.call(globalThis,input,init).then(async response=>{
          if(url.pathname==='/api/v1/library/browse'){await response.clone().json();evidence.complete=true;evidence.offsets.push(Number(url.searchParams.get('at')))}
          return response;
        });
      };
      document.querySelector('[aria-label="Refresh photos"]').click();
    })()`);
    try{
      await until(`window.thumbnailCongestionCheck.complete&&[...document.querySelectorAll('.photo-title')].some(element=>element.textContent==='nav-100')&&!document.querySelector('.browse-status')`,'library refresh while thumbnail connections are held',3000);
    }catch(cause){
      throw Error('Library page was starved by slow thumbnails: '+JSON.stringify(await command('')),{cause});
    }
    let state=await command('');
    if(state.pages<=beforeRefresh.pages||state.canceled<=beforeRefresh.canceled)throw Error('Page priority did not release stalled thumbnail connections: '+JSON.stringify({beforeRefresh,state}));
    if(await evaluate(`!!document.querySelector('.production-notice[role=alert],.photo-workspace [role=alert]')`))throw Error('Congested scrolling displayed a browsing failure');
    console.log('PASS '+role+' library page under thumbnail congestion in '+(Date.now()-start)+'ms '+JSON.stringify(state));
    const boundary=await evaluate(`198-2*Math.ceil(document.querySelector('.grid-viewport').clientHeight/96)`);
    await evaluate(`document.querySelector('.grid-viewport').scrollTop=${boundary}*96`);
    await held();
    await evaluate(`window.thumbnailCongestionCheck.offsets.length=0;document.querySelector('.grid-viewport').scrollTop=${boundary+1}*96`);
    await until(`window.thumbnailCongestionCheck.offsets.includes(200)`,'adjacent catalog page during one-row scrolling with stalled thumbnails',3000);
    if(await evaluate(`!!document.querySelector('.production-notice[role=alert],.photo-workspace [role=alert]')`))throw Error('Slow congested scrolling displayed a browsing failure');
    console.log('PASS '+role+' adjacent page during slow congested scrolling');
  }finally{
    await command('/release');
    await evaluate(`if(window.thumbnailCongestionCheck){window.thumbnailCongestionCheck.restore();delete window.thumbnailCongestionCheck}`);
  }
  await until(`(()=>{
    const buttons=[...document.querySelectorAll('.photo-button')];
    return buttons.length>0&&buttons.every(button=>{const image=button.querySelector('img');return image?.complete&&image.naturalWidth>0});
  })()`,'thumbnails resume after congested page loading');
}
