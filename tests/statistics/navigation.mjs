import {browserControls,checkIconButtons,checkThumbnailCaptions} from './controls.mjs';

export async function checkShellNavigation({call,evaluate,until,nextEvent,sessionId,role,root,traffic}){
  const {click,input,select,escape}=browserControls({call,evaluate,sessionId});
  await call('Emulation.setDeviceMetricsOverride',{width:1440,height:900,deviceScaleFactor:1,mobile:false},sessionId);
  const search='header.application-bar input[type=search]';
  async function api(path,body){
    return evaluate(`(async()=>{
      const {csrf}=await fetch('/api/v1/session').then(response=>response.json());
      const response=await fetch('/api/v1/'+${JSON.stringify(path)},{method:${JSON.stringify(body?'POST':'GET')},headers:{'Content-Type':'application/json','X-Piclib-CSRF':csrf},${body?'body:'+JSON.stringify(JSON.stringify(body)):''}});
      if(!response.ok)throw Error('Navigation fixture request failed: '+${JSON.stringify(path)}+' HTTP '+response.status);
      return response.json();
    })()`);
  }
  async function expectCount(count){await until(`document.body.innerText.includes("${count} matching photos")&&!document.querySelector(".browse-status")`,'navigation result count '+count)}
  async function view(name){await click(`[data-library-view="${name}"]`);await until(`document.querySelector('[data-library-view="${name}"]')?.getAttribute("aria-pressed")==="true"&&!document.querySelector(".browse-status")`,'view '+name)}
  await until(`(()=>{
    const sort=document.querySelector('.browse-options label:first-child select');
    const order=document.querySelector('.browse-options label:nth-of-type(2) select');
    return sort?.value==='date'&&sort.selectedOptions[0]?.textContent==='Date taken'&&order?.value==='desc'&&order.selectedOptions[0]?.textContent==='Newest';
  })()`,'Date taken and Newest defaults');
  for(const width of [390,1440]){
    await call('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false},sessionId);
    await checkIconButtons(evaluate,'.photo-app');
    if(!await evaluate(`[...document.querySelectorAll('.library-views button')].every(button=>button.querySelector('svg[aria-hidden="true"]')&&button.textContent.trim()===button.dataset.libraryView)`))throw Error('View navigation lost its text labels or decorative icons');
    if(!await evaluate('document.documentElement.scrollWidth<=innerWidth'))throw Error('Icon toolbar overflowed the page');
  }
  if(role==='owner'){
    const scan=await api('scans/start',{rootId:root,requestKey:'p252-owned-navigation'});
    await until(`fetch('/api/v1/scans').then(response=>response.json()).then(data=>{const scan=data.scans.find(scan=>scan.id===${JSON.stringify(scan.id)});if(scan&&['failed','completed_with_errors'].includes(scan.state))throw Error('Owned navigation scan failed');return scan?.state==='completed'&&scan.cataloged===240})`,'actual authorized navigation scan',60000);
  }
  await input(search,'nav-');
  await expectCount(240);
  await click('[data-toggle-filters]');
  await select('.browse-filters select',root);
  await select('.browse-filters label:nth-of-type(2) select','jpeg');
  await escape();
  await expectCount(240);
  await select('.browse-options label:first-child select','name');
  await select('.browse-options label:nth-of-type(2) select','asc');
  await until('!!document.querySelector(".photo-button")&&!document.querySelector(".browse-status")','rendered sorted first window');
  await click('.photo-button');
  await until('document.querySelector("[data-selection-count]").dataset.selectionCount==="1"','single-photo selection before modifier click');
  const firstSelected=await evaluate('document.querySelector(".photo-cell[aria-selected=true] .photo-button").dataset.photoId');
  const modifier=await evaluate('navigator.platform.startsWith("Mac")?4:2');
  await click('.photo-button:not([data-photo-id="'+firstSelected+'"])',1,modifier);
  await until('document.querySelector("[data-selection-count]").dataset.selectionCount==="2"','stable explicit selection');
  const selection=await evaluate('[...document.querySelectorAll(".photo-cell[aria-selected=true] .photo-button")].map(button=>button.dataset.photoId).sort()');
  await view('List');
  for(const index of [100,0,100,0]){
    await evaluate(`document.querySelector('.grid-viewport').scrollTop=${index}*96`);
    await until(`[...document.querySelectorAll('.photo-caption')].some(element=>element.textContent.includes(${JSON.stringify('nav-'+String(index).padStart(3,'0')+'.jpg')}))`,'rapid scroll window '+index);
  }
  await until(`(()=>{
    const buttons=[...document.querySelectorAll('.photo-button')];
    return buttons.length>0&&buttons.every(button=>{const image=button.querySelector('img');return image?.complete&&image.naturalWidth>0});
  })()`,'decoded thumbnails after rapid scroll-away and scroll-back');
  if(await evaluate(`!!document.querySelector('.production-notice[role=alert],.photo-workspace [role=alert]')`))throw Error('Rapid scrolling reported a browsing or thumbnail error');
  await evaluate(`(()=>{
    const original=window.fetch;
    const evidence={pages:[],restore:()=>{window.fetch=original}};
    window.thumbnailReadaheadCheck=evidence;
    window.fetch=function(input,init){
      const url=new URL(typeof input==='string'?input:input instanceof URL?input.href:input.url,location.href);
      const page=url.pathname==='/api/v1/library/browse'?{offset:Number(url.searchParams.get('at')),data:null,error:''}:null;
      if(page)evidence.pages.push(page);
      return original.call(globalThis,input,init).then(response=>{
        if(page)void response.clone().json().then(data=>{page.data=data}).catch(cause=>{page.error=String(cause)});
        return response;
      });
    };
    const grid=document.querySelector('.grid-viewport');
    grid.scrollTop=(200-Math.ceil(grid.clientHeight/96)-3)*96;
  })()`);
  try{
    await until(`window.thumbnailReadaheadCheck.pages.some(page=>page.offset===200&&page.data?.items?.some(item=>item.path.endsWith('nav-200.jpg')))`,'prefetched next catalog page before viewport reaches it');
    const adjacent=await evaluate(`window.thumbnailReadaheadCheck.pages.find(page=>page.offset===200&&page.data?.items)?.data.items.find(item=>item.path.endsWith('nav-200.jpg'))`);
    const thumbnailRequests=()=>traffic.filter(entry=>{
      const url=new URL(entry.url);
      return url.pathname==='/api/v1/media/files/'+encodeURIComponent(adjacent.fileId)+'/thumbnail'&&url.searchParams.get('revision')===adjacent.sourceRevision;
    });
    if(await evaluate(`!!document.querySelector('[data-photo-id="${adjacent.id}"]')`))throw Error('Readahead check accidentally mounted the target photo before scrolling');
    const deadline=Date.now()+15000;
    while(!thumbnailRequests().some(entry=>entry.complete&&[200,304].includes(entry.status))){
      if(Date.now()>deadline)throw Error('Adjacent thumbnail did not complete outside mounted cells: '+JSON.stringify(thumbnailRequests().map(({status,complete})=>({status,complete}))));
      await new Promise(resolve=>setTimeout(resolve,50));
    }
    const before=thumbnailRequests().length;
    await evaluate('document.querySelector(".grid-viewport").scrollTop=200*96');
    await until(`(()=>{
      const image=document.querySelector('[data-photo-id="${adjacent.id}"] img');
      return image?.complete&&image.naturalWidth>0&&image.src.startsWith('blob:');
    })()`,'prefetched photo decoded when entering the viewport');
    const after=thumbnailRequests().length;
    if(before<1||after!==before)throw Error('Moving the viewport fetched a prefetched thumbnail again: '+JSON.stringify({before,after}));
  }finally{
    await evaluate('window.thumbnailReadaheadCheck.restore();delete window.thumbnailReadaheadCheck');
  }
  await evaluate('document.querySelector(".grid-viewport").scrollTop=215*96');
  await until('[...document.querySelectorAll(".photo-caption")].some(element=>element.textContent.includes("nav-215.jpg"))','actual second browse window beyond 200 records');
  const listTop=await evaluate('document.querySelector(".grid-viewport").scrollTop');
  if(role==='owner'){
    await until('document.querySelectorAll(".photo-button img").length===document.querySelectorAll(".photo-button").length&&document.querySelectorAll(".photo-button img").length>0&&[...document.querySelectorAll(".photo-button img")].every(image=>image.complete&&image.naturalWidth>0)','decoded second-page photos before scan refresh');
    await evaluate(`(()=>{
      const grid=document.querySelector('.grid-viewport');
      window.scanRefreshCheck={removed:0,top:grid.scrollTop,buttons:[...grid.querySelectorAll('.photo-button')],images:[...grid.querySelectorAll('img')].map(image=>image.src)};
      window.scanRefreshObserver=new MutationObserver(records=>{
        for(const record of records)for(const node of record.removedNodes)if(node instanceof Element&&(node.matches('.photo-button,img')||node.querySelector('.photo-button,img')))window.scanRefreshCheck.removed++;
      });
      window.scanRefreshObserver.observe(grid,{childList:true,subtree:true});
    })()`);
    await call('Fetch.enable',{patterns:[{urlPattern:'*/api/v1/library/browse?*',requestStage:'Response'}]},sessionId);
    let interception;
    try{
      const paused=nextEvent('Fetch.requestPaused',sessionId);
      const scan=await api('scans/start',{rootId:root,forceHash:true,requestKey:'scan-refresh-stability'});
      interception=await paused;
      await evaluate('new Promise(resolve=>setTimeout(resolve,1850))');
      const stable=await evaluate(`(()=>{
        const check=window.scanRefreshCheck,grid=document.querySelector('.grid-viewport');
        return {removed:check.removed,connected:check.buttons.every(button=>button.isConnected),top:grid.scrollTop,expectedTop:check.top,images:[...grid.querySelectorAll('img')].length,expectedImages:check.images.length,sameImages:JSON.stringify([...grid.querySelectorAll('img')].map(image=>image.src))===JSON.stringify(check.images),loading:!!document.querySelector('.browse-status'),message:document.querySelector('.photo-workspace [role=status]')?.textContent};
      })()`);
      if(stable.removed||!stable.connected||stable.top!==stable.expectedTop||!stable.sameImages||stable.loading)throw Error('Background scan refresh blanked or replaced the displayed second-page photos: '+JSON.stringify(stable));
      await call('Fetch.continueResponse',{requestId:interception.requestId},sessionId);interception=null;
      await call('Fetch.disable',{},sessionId);
      await call('Network.setBlockedURLs',{urls:['*/api/v1/library/browse?*']},sessionId);
      await click('[aria-label="Refresh photos"]');
      await until('!!document.querySelector(".photo-workspace [role=alert]")','explicit background refresh failure');
      const retained=await evaluate(`({
        connected:window.scanRefreshCheck.buttons.every(button=>button.isConnected),
        top:document.querySelector(".grid-viewport").scrollTop,
        expectedTop:window.scanRefreshCheck.top
      })`);
      if(!retained.connected||retained.top!==retained.expectedTop)throw Error('Failed refresh discarded displayed photos or scroll: '+JSON.stringify(retained));
      await call('Network.setBlockedURLs',{urls:[]},sessionId);
      await evaluate(`[...document.querySelectorAll('.photo-workspace button')].find(button=>button.textContent==='Retry library').click()`);
      await until('!document.querySelector(".photo-workspace [role=alert]")&&!document.querySelector(".photo-workspace").textContent.includes("Photo refresh failed")','retained-photo refresh recovery');
      if(await evaluate('!!document.querySelector(".production-notice button")'))await click('.production-notice button');
      await click('[data-open-activity]');
      await until(`!!document.querySelector('[data-job-center] [data-scan-run="${scan.id}"]')`,'Activity exposes per-file scan progress');
      if(await evaluate(`document.querySelector('[data-job-id="${scan.id}"]').closest('li').textContent.includes('1 total')`))throw Error('Activity used the single job-item count as scan file progress');
      await click('[data-close-activity]');
    }finally{
      await evaluate('window.scanRefreshObserver?.disconnect()');
      if(interception)await call('Fetch.continueResponse',{requestId:interception.requestId},sessionId);
      await call('Fetch.disable',{},sessionId);
      await call('Network.setBlockedURLs',{urls:[]},sessionId);
    }
  }
  for(const name of ['Grid','Timeline','Map','People','Folders','Compare','List']){
    await view(name);
    await expectCount(240);
    await until('!!document.querySelector(".grid-viewport .photo-caption")','rendered thumbnail captions for '+name);
    await checkThumbnailCaptions(evaluate,name!=='List');
    if(!await evaluate(`document.querySelector(${JSON.stringify(search)}).value==="nav-"&&!!document.querySelector('[data-filter-chip="source"]')&&!!document.querySelector('[data-filter-chip="format"]')&&document.querySelector('[data-selection-count]').dataset.selectionCount==="2"`))throw Error('View change lost compatible search/source/format or selection');
  }
  await until(`Math.abs(document.querySelector(".grid-viewport").scrollTop-${listTop})<1&&[...document.querySelectorAll(".photo-caption")].some(element=>element.textContent.includes("nav-215.jpg"))`,'logical scroll and decoded records restored beyond the first page');
  await view('Grid');
  await evaluate('document.querySelector(".grid-viewport").scrollTop=20*parseFloat(document.querySelector(".photo-row").style.height)');
  await until('[...document.querySelectorAll(".photo-caption")].some(element=>element.textContent.includes("nav-120.jpg"))','grid logical anchor before resize');
  const firstVisible=`(()=>{const viewport=document.querySelector('.grid-viewport').getBoundingClientRect();return [...document.querySelectorAll('.photo-button')].find(button=>button.getBoundingClientRect().bottom>viewport.top+1)?.dataset.photoId})()`;
  const anchor=await evaluate(firstVisible);
  for(const width of [1024,1440]){
    await call('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false},sessionId);
    await until(`(${firstVisible})===${JSON.stringify(anchor)}`,'logical photo anchor after column-count resize');
  }
  await evaluate(`for(const view of ['Map','Grid','List'])document.querySelector('[data-library-view="'+view+'"]').click()`);
  await until(`document.querySelector('[data-library-view="List"]').getAttribute('aria-pressed')==='true'&&Math.abs(document.querySelector('.grid-viewport').scrollTop-${listTop})<1&&[...document.querySelectorAll('.photo-caption')].some(element=>element.textContent.includes('nav-215.jpg'))`,'rapid view switches cannot overwrite the final saved window');
  await input(search,'nav-00');
  await expectCount(10);
  await view('Grid');await view('List');
  if(await evaluate('document.querySelector(".grid-viewport").scrollTop')!==0)throw Error('An old query resurrected an unrelated scroll position');
  await input(search,'nav-');
  await expectCount(240);
  await click('[data-filter-chip="format"]');
  if(!await evaluate('!!document.querySelector(\'[data-filter-chip="source"]\')&&!!document.querySelector(\'[data-filter-chip="search"]\')'))throw Error('Removing one filter discarded independent conditions');
  const albums=await api('albums');
  let album=albums.albums.find(album=>album.name==='Navigation album');
  if(role==='owner'){
    const folder=await api('albums',{id:'',parentId:'',kind:'folder',name:'Navigation folder',description:'',rule:{search:'',format:'',year:'',minRating:null},position:0,expectedRevision:'',action:'save',photos:[]});
    album=await api('albums',{id:'',parentId:folder.id,kind:'manual',name:'Navigation album',description:'Owned navigation acceptance',rule:{search:'',format:'',year:'',minRating:null},position:0,expectedRevision:'',action:'save',photos:[]});
    await api('albums',{id:album.id,parentId:album.parentId,kind:album.kind,name:album.name,description:album.description,rule:album.rule,position:album.position,expectedRevision:album.revision,action:'add',photos:selection});
  }
  if(!album)throw Error('Owned navigation album missing');
  await until(`!!document.querySelector('[data-album-id="${album.id}"]')`,'live album sidebar refresh');
  await click(`[data-album-folder="${album.parentId}"]`);
  await until(`!document.querySelector('[data-album-id="${album.id}"]')`,'album folder collapses for '+role);
  await click(`[data-album-folder="${album.parentId}"]`);
  await until(`!!document.querySelector('[data-album-id="${album.id}"]')`,'album folder expands for '+role);
  await click(`[data-album-id="${album.id}"]`);
  await expectCount(2);
  if(!await evaluate('document.querySelector("[data-browse-scope]").textContent==="Navigation album"&&document.querySelector(".search-scope").textContent.includes("this album")'))throw Error('Album search scope is ambiguous');
  await input(search,'no-owned-match');
  await expectCount(0);
  if(await evaluate('!!document.querySelector(".empty-grid [data-add-photos]")||!!document.querySelector(".empty-grid button.primary:not([data-empty-clear-filters])")'))throw Error('No-match results incorrectly invite intake');
  await click('[data-empty-clear-filters]');
  await expectCount(2);
  if(!await evaluate('document.querySelector("[data-browse-scope]").textContent==="Navigation album"&&!document.querySelector("[data-filter-chip]")&&document.querySelector("[data-selection-count]").dataset.selectionCount==="2"'))throw Error('Filter recovery lost album scope or stable selection');
  await view('Folders');await expectCount(2);await view('Grid');
  await click('.scope-reset');await expectCount(243);
  if(role!=='viewer'){
    if(role==='owner'){
      const failed=await api('jobs/verify',{rootId:root,paths:['explicitly-missing-owned-fixture.jpg'],requestKey:'p252-owned-failure'});
      await until(`fetch('/api/v1/jobs/${failed.id}').then(response=>response.json()).then(data=>data.job.state==='failed'||data.job.state==='completed_with_errors')`,'explicit verification failure receipt');
    }
    await until('document.querySelector("[data-activity-status]").textContent.includes("need attention")','compact authoritative failed-job status');
    await click('[data-activity-status]');
    await until('document.querySelector("[data-library-settings]").open&&!!document.querySelector("[data-job-center]")','real activity panel');
    await call('Network.setBlockedURLs',{urls:['*/api/v1/jobs*']},sessionId);
    await until('document.querySelector("[data-activity-status]").textContent.includes("Activity unavailable")','failed activity observation is not a zero');
    await call('Network.setBlockedURLs',{urls:[]},sessionId);
    await until('document.querySelector("[data-activity-status]").textContent.includes("need attention")','activity recovers from transport failure');
    await escape();
    await until('!document.querySelector("[data-library-settings]").open','Escape closes activity');
  }else if(await evaluate('!!document.querySelector("[data-job-center]")||!!document.querySelector("[data-activity-status] small")'))throw Error('Viewer received editor activity controls or stale summary');
  console.log('PASS production shell '+role+': 243 real generated files, second-page scroll restoration, seven views, retained selections/scopes, chips/no-match recovery and bounded activity');
}
