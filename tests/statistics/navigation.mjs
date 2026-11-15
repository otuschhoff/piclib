import {browserControls} from './controls.mjs';

export async function checkShellNavigation({call,evaluate,until,sessionId,role,root}){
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
  if(role==='owner'){
    const scan=await api('scans/start',{rootId:root,requestKey:'p252-owned-navigation'});
    await until(`fetch('/api/v1/scans').then(response=>response.json()).then(data=>{const scan=data.scans.find(scan=>scan.id===${JSON.stringify(scan.id)});if(scan&&['failed','completed_with_errors'].includes(scan.state))throw Error('Owned navigation scan failed');return scan?.state==='completed'&&scan.cataloged===240})`,'actual authorized navigation scan');
  }
  await input(search,'nav-');
  await expectCount(240);
  await click('[data-toggle-filters]');
  await select('.browse-filters select',root);
  await select('.browse-filters label:nth-of-type(2) select','jpeg');
  await escape();
  await expectCount(240);
  await select('.browse-options label:first-child select','name');
  await until('!!document.querySelector(".photo-button")&&!document.querySelector(".browse-status")','rendered sorted first window');
  await click('.photo-button');
  const modifier=await evaluate('navigator.platform.startsWith("Mac")?4:2');
  await click('.photo-button:not([data-photo-id="'+await evaluate('document.querySelector(".photo-button").dataset.photoId')+'"])',1,modifier);
  await until('document.querySelector("[data-selection-count]").dataset.selectionCount==="2"','stable explicit selection');
  const selection=await evaluate('[...document.querySelectorAll(".photo-cell[aria-selected=true] .photo-button")].map(button=>button.dataset.photoId).sort()');
  await view('List');
  await evaluate('document.querySelector(".grid-viewport").scrollTop=215*96');
  await until('[...document.querySelectorAll(".photo-caption")].some(element=>element.textContent.includes("nav-215.jpg"))','actual second browse window beyond 200 records');
  const listTop=await evaluate('document.querySelector(".grid-viewport").scrollTop');
  for(const name of ['Grid','Timeline','Map','People','Folders','Compare','List']){
    await view(name);
    await expectCount(240);
    if(!await evaluate(`document.querySelector(${JSON.stringify(search)}).value==="nav-"&&!!document.querySelector('[data-filter-chip="source"]')&&!!document.querySelector('[data-filter-chip="format"]')&&document.querySelector('[data-selection-count]').dataset.selectionCount==="2"`))throw Error('View change lost compatible search/source/format or selection');
  }
  await until(`Math.abs(document.querySelector(".grid-viewport").scrollTop-${listTop})<1&&[...document.querySelectorAll(".photo-caption")].some(element=>element.textContent.includes("nav-215.jpg"))`,'logical scroll and decoded records restored beyond the first page');
  await view('Grid');
  await evaluate('document.querySelector(".grid-viewport").scrollTop=20*242');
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
