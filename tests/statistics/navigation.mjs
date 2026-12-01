import {browserControls,checkIconButtons,checkThumbnailCaptions,scrollGridTo,gridGeometry} from './controls.mjs';

export async function checkShellNavigation({call,evaluate,until,nextEvent,sessionId,role,root,traffic}){
  const {click,input,select,key,escape,filterSection}=browserControls({call,evaluate,sessionId});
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
  const widthDivider='[aria-label="Resize library sidebar"]';
  const sidebarWidth='document.querySelector(".library-sidebar").offsetWidth';
  async function dragDivider(selector,dx,dy){
    const point=await evaluate(`(()=>{
      const divider=document.querySelector(${JSON.stringify(selector)});
      divider.scrollIntoView({block:'center',inline:'nearest'});
      const rect=divider.getBoundingClientRect();
      const x=Math.round(rect.x+rect.width/2),y=Math.round(rect.y+rect.height/2);
      if(document.elementFromPoint(x,y)!==divider)throw Error('Divider cannot be dragged: '+${JSON.stringify(selector)});
      return {x,y};
    })()`);
    const target={x:point.x+dx,y:point.y+dy};
    await call('Input.dispatchMouseEvent',{type:'mousePressed',...point,button:'left',buttons:1,clickCount:1},sessionId);
    await call('Input.dispatchMouseEvent',{type:'mouseMoved',...target,button:'left',buttons:1},sessionId);
    await call('Input.dispatchMouseEvent',{type:'mouseReleased',...target,button:'left',clickCount:1},sessionId);
  }
  await until(`(()=>{
    const sort=document.querySelector('.browse-options label:first-child select');
    const order=document.querySelector('.browse-options label:nth-of-type(2) select');
    return sort?.value==='date'&&sort.selectedOptions[0]?.textContent==='Date taken'&&order?.value==='desc'&&order.selectedOptions[0]?.textContent==='Newest';
  })()`,'Date taken and Newest defaults');
  for(const width of [390,1440]){
    await call('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false},sessionId);
    await checkIconButtons(evaluate,'.photo-app');
    if(await evaluate(`!!document.querySelector('[data-library-view],.library-views')`))throw Error('Separate browsing modes were reintroduced');
    if(!await evaluate('document.documentElement.scrollWidth<=innerWidth'))throw Error('Icon toolbar overflowed the page');
    if(width===390)await click('.sidebar-toggle');
    await until(`${sidebarWidth}===${width===390?230:204}`,'default responsive sidebar width');
    await dragDivider(widthDivider,40,0);
    await until(`${sidebarWidth}===${width===390?270:244}`,'drag sidebar wider');
    await key('ArrowLeft','ArrowLeft',37);
    await until(`${sidebarWidth}===${width===390?260:234}`,'keyboard sidebar width decrease');
    await dragDivider(widthDivider,-30,0);
    await until(`${sidebarWidth}===${width===390?230:204}`,'restore sidebar width');
    await key('Home','Home',36);
    await until(`${sidebarWidth}===164`,'minimum sidebar width');
    if(!await evaluate(`(()=>{
      const group=document.querySelector('[data-sidebar-labels] [aria-label="Label order"]');
      const [name,count]=group.querySelectorAll('button');
      const a=name.getBoundingClientRect(),b=count.getBoundingClientRect();
      return a.width>0&&b.width>0&&a.top===b.top&&Math.abs(a.right-b.left)<1
        &&b.right<=group.closest('.library-sidebar').getBoundingClientRect().right
        &&[name,count].every(button=>getComputedStyle(button).whiteSpace==='nowrap');
    })()`))throw Error('Label sort segments split or overflowed at minimum sidebar width');
    await dragDivider(widthDivider,width===390?66:40,0);
    await until(`${sidebarWidth}===${width===390?230:204}`,'restore sidebar after label sort layout check');
    if(width===390)await click('.sidebar-toggle');
  }
  if(role==='owner'){
    const scan=await api('scans/start',{rootId:root,requestKey:'p252-owned-navigation'});
    await until(`fetch('/api/v1/scans').then(response=>response.json()).then(data=>{const scan=data.scans.find(scan=>scan.id===${JSON.stringify(scan.id)});if(scan&&['failed','completed_with_errors'].includes(scan.state))throw Error('Owned navigation scan failed');return scan?.state==='completed'&&scan.cataloged===240})`,'actual authorized navigation scan',60000);
  }
  await input(search,'nav-');
  await expectCount(240);
  const stage='.library-grid-stage';
  const grid=`document.querySelector('.grid-viewport')`;
  const hasEdge=edge=>`document.querySelector('${stage}').classList.contains('photos-${edge}')`;
  const blurred=selector=>`(getComputedStyle(document.querySelector('${selector}')).backdropFilter!=='none')`;
  const bottomFade=`(getComputedStyle(document.querySelector('${stage}'),'::after').content!=='none')`;
  const header='.library-grid-header';
  for(const width of [1440,390]){
    await call('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false},sessionId);
    await until(`!${hasEdge('above')}&&${hasEdge('below')}&&!${blurred(header)}&&${bottomFade}
      &&document.querySelector('.photo-button')?.getBoundingClientRect().top>=document.querySelector('${header}').getBoundingClientRect().bottom-1`,'first row clears the grid header and bottom fade hints at more photos');
    await click('.photo-button');
    await until(`document.querySelector(".selection-actions").dataset.selectionCount==='1'&&${blurred('.selection-actions')}`,'selection bar overlays continuing photos');
    await evaluate(`${grid}.scrollTop=document.querySelector('${header}').offsetHeight`);
    await until(`(()=>{
      if(!${hasEdge('above')}||!${hasEdge('below')}||!${blurred(header)}||!${blurred('.selection-actions')})return false;
      const heading=document.querySelector('.workspace-heading');
      const photo=document.querySelector('.photo-button')?.getBoundingClientRect();
      return heading.closest('${header}')&&photo&&photo.top<heading.querySelector('h2').getBoundingClientRect().top
        &&photo.bottom>heading.querySelector('p').getBoundingClientRect().bottom;
    })()`,'photos scroll behind the translucent heading and photo count');
    await evaluate(`${grid}.scrollTop=${grid}.scrollHeight`);
    await until(`(()=>{
      if(${hasEdge('below')}||${blurred('.selection-actions')}||!${blurred(header)})return false;
      const lastRow=[...document.querySelectorAll('.photo-row')].at(-1);
      const last=lastRow?.querySelector('.photo-button')?.getBoundingClientRect();
      const footer=document.querySelector('.selection-actions').getBoundingClientRect();
      return last&&lastRow.offsetTop+lastRow.offsetHeight===lastRow.parentElement.offsetHeight
        &&last.bottom<=footer.top+1&&last.bottom>=footer.top-16;
    })()`,'last row fully clears the selection bar').catch(async error=>{
      const state=await evaluate(`(()=>{
        const grid=${grid},footer=document.querySelector('.selection-actions'),last=[...grid.querySelectorAll('.photo-button')].at(-1);
        return {width:innerWidth,top:grid.scrollTop,height:grid.clientHeight,scrollHeight:grid.scrollHeight,padding:getComputedStyle(grid).paddingBottom,
          gridBottom:grid.getBoundingClientRect().bottom,footerTop:footer.getBoundingClientRect().top,lastBottom:last?.getBoundingClientRect().bottom,
          lastPath:last?.title,edge:${hasEdge('below')}};
      })()`);
      throw new Error(error.message+' '+JSON.stringify(state),{cause:error});
    });
    await click('[data-clear-photo-selection]');
    await until(`document.querySelector('.selection-actions').hidden&&parseFloat(getComputedStyle(${grid}).paddingBottom)===0`,'selection bar clears its viewport inset');
    await evaluate(`${grid}.scrollTop=${grid}.scrollHeight`);
    await until(`!${hasEdge('below')}&&!${bottomFade}`,'no bottom fade at the end of the unselected grid');
    await evaluate(`${grid}.scrollTop=0`);
    await until(`!${hasEdge('above')}&&${hasEdge('below')}`,'return to the top without selection');
  }
  await call('Emulation.setDeviceMetricsOverride',{width:1440,height:900,deviceScaleFactor:1,mobile:false},sessionId);
  console.log('PASS grid overlays: first and last rows clear the controls, with translucent bars between them on desktop and narrow layouts');
  if(role==='owner'){
    const first=await api('library/browse?q=nav-&sort=date&direction=desc&coalesce=true&limit=200');
    const second=await api('library/browse?q=nav-&sort=date&direction=desc&coalesce=true&at=200&limit=200');
    const result=[...first.items,...second.items];
    const thumb=index=>`[data-viewer-thumbnail="${result[index].id}"]`;
    const active=index=>`document.querySelector('.production-viewer')?.dataset.viewerPhoto===${JSON.stringify(result[index].id)}`;
    const gridPhoto=`.photo-button[data-photo-id="${result[0].id}"]`;
    await until(`!!document.querySelector(${JSON.stringify(gridPhoto)})`,'first filtered photo');
    await click(gridPhoto,2);
    await until(active(0),'viewer opens first filtered photo');
    await until('document.querySelector("[data-viewer-previous]").disabled','only the true start disables Previous');
    for(let i=1;i<=27;i++){
      await key('ArrowRight','ArrowRight',39);
      await until(active(i),'continuous keyboard result '+i);
    }
    let checkedWarmThumbnail=false;
    for(let attempt=0;attempt<24;attempt++){
      const last=await evaluate('document.querySelector(".filmstrip [data-viewer-thumbnail]:last-child")?.dataset.viewerThumbnail');
      if(last===result[239].id)break;
      if(last===result[191].id){
        const ahead=result[200],selector=`.filmstrip ${thumb(200)}`;
        const thumbnailRequests=()=>traffic.filter(entry=>{
          const url=new URL(entry.url);
          return url.pathname===`/api/v1/media/files/${encodeURIComponent(ahead.fileId)}/thumbnail`
            &&url.searchParams.get('revision')===ahead.sourceRevision;
        });
        if(await evaluate(`!!document.querySelector(${JSON.stringify(selector)})`))throw Error('Lookahead thumbnail was already mounted');
        const deadline=Date.now()+10000;
        while(!thumbnailRequests().some(entry=>entry.complete&&[200,304].includes(entry.status))){
          if(Date.now()>deadline)throw Error('Filmstrip did not hydrate a thumbnail on the next page before it was mounted');
          await new Promise(resolve=>setTimeout(resolve,30));
        }
        checkedWarmThumbnail=true;
      }
      await evaluate('(async()=>{await new Promise(resolve=>requestAnimationFrame(resolve));const strip=document.querySelector(".filmstrip");strip.scrollLeft=strip.scrollWidth-strip.clientWidth-140;strip.dispatchEvent(new Event("scroll"))})()');
      await until(`(()=>{
        const error=document.querySelector('.viewer-visual [role="alert"]');
        if(error)throw Error(error.textContent);
        const strip=document.querySelector('.filmstrip');
        return strip.getAttribute('aria-busy')==='false'&&strip.querySelector('[data-viewer-thumbnail]:last-child')?.dataset.viewerThumbnail!==${JSON.stringify(last)};
      })()`,'filmstrip extends before the scroll edge '+attempt);
    }
    if(!checkedWarmThumbnail)throw Error('Filmstrip did not exercise the lookahead window before crossing the page boundary');
    await until(`!!document.querySelector(${JSON.stringify(thumb(239))})`,'actual final thumbnail across browse pages');
    if(!await evaluate(`${active(27)}&&document.querySelectorAll(".filmstrip [data-viewer-thumbnail]").length<=48`))throw Error('Scrolling selected a photo or expanded the rendered filmstrip without a bound');
    await click(thumb(239));
    await until(`${active(239)}&&document.querySelector("[data-viewer-next]").disabled`,'only the true end disables Next');
    await evaluate('document.querySelector("[data-close-viewer]").focus()');
    await key('ArrowLeft','ArrowLeft',37);
    await until(active(238),'keyboard navigation reverses at the end');
    for(let i=237;i>=199;i--){
      await key('ArrowLeft','ArrowLeft',37);
      await until(active(i),'backward keyboard result '+i);
    }
    await escape();
    await until('!document.querySelector(".production-viewer[open]")','close continuous viewer');
    console.log('PASS continuous filmstrip: keyboard and horizontal scrolling across 240 filtered photos and both browse pages');
  }
  for(const name of ['albums','labels','places','people']){
    const section=`[data-sidebar-section="${name}"]`;
    const toggle=section+' button[aria-controls]';
    const isOpen=await evaluate(`document.querySelector(${JSON.stringify(toggle)}).getAttribute('aria-expanded')==='true'`);
    if(!isOpen)await click(toggle);
    const divider=section+' [role=separator]';
    const height=`document.getElementById(document.querySelector(${JSON.stringify(divider)}).getAttribute('aria-controls')).offsetHeight`;
    if(name==='places')await until(`!!document.querySelector('${section} select[aria-label="Country"]:enabled')`,'places done loading before resize');
    const before=await evaluate(height);
    await dragDivider(divider,0,40);
    await until(`${height}===${before+40}`,'drag to resize '+name);
    await key('ArrowUp','ArrowUp',38);
    await until(`${height}===${before+30}`,'keyboard resize '+name);
    await click(toggle);
    await until(`document.querySelector(${JSON.stringify(toggle)}).getAttribute('aria-expanded')==='false'`,'collapse '+name);
    await click(toggle);
    await until(`${height}===${before+30}`,'reopen at resized height '+name);
    if(!isOpen)await click(toggle);
  }
  await expectCount(240);
  if(role==='owner'){
    const {items:[photo]}=await api('library/browse?q=nav-&limit=1');
    const path='library/photos/'+encodeURIComponent(photo.id)+'/metadata';
    const metadata=await api(path);
    await api(path,{expectedRevision:metadata.revision,expectedPolicyRevision:metadata.policyRevision,
      location:{latitude:51.5,longitude:-0.1,altitude:null,place:'Navigation beach',country:'Navigation country',
        city:'Navigation city',placeProvider:'',placeAttribution:''}});
    const places='[data-sidebar-section="places"]';
    await click(places+' button[aria-controls]');
    for(const [label,value] of [['Country','Navigation country'],['City','Navigation city'],['Place','Navigation beach']]){
      const field=places+` select[aria-label="${label}"]`;
      await until(`Array.from(document.querySelector(${JSON.stringify(field+':enabled')})?.options??[]).some(option=>option.value===${JSON.stringify(value)})`,'available '+label);
      await select(field,value);
      await expectCount(1);
    }
    await click(places+' button[aria-controls]');
    await expectCount(1);
    await click('[data-filter-chip="country"]');
    await expectCount(240);
    if(await evaluate(`!!document.querySelector('[data-filter-chip="city"],[data-filter-chip="place"]')`))throw Error('Country removal retained dependent filters');
  }
  await click('[data-toggle-filters]');
  await filterSection('source');
  await select('[data-source-filter]',root);
  await click('[data-advanced-filters]');
  await filterSection('files');
  await select('[data-format-filter]','jpeg');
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
  for(const index of [100,0,100,0]){
    await scrollGridTo(evaluate,index);
    await until(`[...document.querySelectorAll('.photo-title')].some(element=>element.textContent===${JSON.stringify('nav-'+String(index).padStart(3,'0'))})`,'rapid scroll window '+index);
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
    const geometry=${gridGeometry};
    grid.scrollTop=(Math.floor(200/geometry.columns)-Math.ceil(grid.clientHeight/geometry.rowHeight)-3)*geometry.rowHeight;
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
    await scrollGridTo(evaluate,200);
    await until(`(()=>{
      const image=document.querySelector('[data-photo-id="${adjacent.id}"] img');
      return image?.complete&&image.naturalWidth>0&&image.src.startsWith('blob:');
    })()`,'prefetched photo decoded when entering the viewport');
    const after=thumbnailRequests().length;
    if(before<1||after!==before)throw Error('Moving the viewport fetched a prefetched thumbnail again: '+JSON.stringify({before,after}));
  }finally{
    await evaluate('window.thumbnailReadaheadCheck.restore();delete window.thumbnailReadaheadCheck');
  }
  await scrollGridTo(evaluate,215);
  await until('[...document.querySelectorAll(".photo-title")].some(element=>element.textContent==="nav-215")','actual second browse window beyond 200 records');
  if(role==='owner'){
    await until('document.querySelectorAll(".photo-button img").length===document.querySelectorAll(".photo-button").length&&document.querySelectorAll(".photo-button img").length>0&&[...document.querySelectorAll(".photo-button img")].every(image=>image.complete&&image.naturalWidth>0)','decoded second-page photos before scan refresh');
    await evaluate(`(()=>{
      const grid=document.querySelector('.grid-viewport');
      const viewport=grid.getBoundingClientRect();
      const buttons=[...grid.querySelectorAll('.photo-button')].filter(button=>{const box=button.getBoundingClientRect();return box.bottom>viewport.top&&box.top<viewport.bottom});
      window.scanRefreshCheck={removed:0,top:grid.scrollTop,buttons,images:buttons.map(button=>button.querySelector('img').src),nodes:buttons.flatMap(button=>[button,button.querySelector('img')])};
      window.scanRefreshObserver=new MutationObserver(records=>{
        for(const record of records)for(const node of record.removedNodes)if(node instanceof Element&&window.scanRefreshCheck.nodes.some(original=>node===original||node.contains(original)))window.scanRefreshCheck.removed++;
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
        return {removed:check.removed,connected:check.buttons.every(button=>button.isConnected),top:grid.scrollTop,expectedTop:check.top,images:check.buttons.filter(button=>button.querySelector('img')).length,expectedImages:check.images.length,sameImages:JSON.stringify(check.buttons.map(button=>button.querySelector('img')?.src))===JSON.stringify(check.images),loading:!!document.querySelector('.browse-status'),message:document.querySelector('.photo-workspace [role=status]')?.textContent};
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
  for(const size of [200,140,180]){
    await evaluate(`(()=>{const field=document.querySelector('[aria-label="Thumbnail size"]');field.value=${JSON.stringify(String(size))};field.dispatchEvent(new Event('input',{bubbles:true}))})()`);
    await expectCount(240);
    await until('!!document.querySelector(".grid-viewport .photo-caption")','rendered thumbnail captions at size '+size);
    await checkThumbnailCaptions(evaluate);
    if(!await evaluate(`document.querySelector(${JSON.stringify(search)}).value==="nav-"&&!!document.querySelector('[data-filter-chip="source"]')&&!!document.querySelector('[data-filter-chip="format"]')&&document.querySelector('[data-selection-count]').dataset.selectionCount==="2"`))throw Error('Grid resize lost compatible search/source/format or selection');
  }
  await until(`[...document.querySelectorAll(".photo-title")].some(element=>element.textContent==="nav-215")`,'same second-page neighborhood after sequential column-count changes');
  const viewerTop=await evaluate('document.querySelector(".grid-viewport").scrollTop');
  await click('.selection-actions button');
  await until('!!document.querySelector(".production-viewer[open]")','single-photo mode');
  await escape();
  await until(`!document.querySelector(".production-viewer[open]")&&Math.abs(document.querySelector(".grid-viewport").scrollTop-${viewerTop})<1`,'single-photo return retains grid position');
  await scrollGridTo(evaluate,120);
  await until('[...document.querySelectorAll(".photo-title")].some(element=>element.textContent==="nav-120")','grid logical anchor before resize');
  const firstVisible=`(()=>{const viewport=document.querySelector('.grid-viewport').getBoundingClientRect();return [...document.querySelectorAll('.photo-button')].find(button=>button.getBoundingClientRect().bottom>viewport.top+1)?.dataset.photoId})()`;
  const anchor=await evaluate(firstVisible);
  for(const width of [1024,1440]){
    await call('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false},sessionId);
    await until(`(${firstVisible})===${JSON.stringify(anchor)}`,'logical photo anchor after column-count resize');
  }
  await evaluate(`for(const size of [120,240,180]){const field=document.querySelector('[aria-label="Thumbnail size"]');field.value=String(size);field.dispatchEvent(new Event('input',{bubbles:true}))}`);
  await until(`(${firstVisible})===${JSON.stringify(anchor)}`,'rapid size changes retain the final logical grid anchor');
  await input(search,'nav-00');
  await expectCount(10);
  if(await evaluate('document.querySelector(".grid-viewport").scrollTop')!==0)throw Error('An old query resurrected an unrelated scroll position');
  await input(search,'nav-');
  await expectCount(240);
  await click('[data-filter-chip="format"]');
  if(!await evaluate('!!document.querySelector(\'[data-filter-chip="source"]\')&&!!document.querySelector(\'[data-filter-chip="search"]\')'))throw Error('Removing one filter discarded independent conditions');
  const albums=await api('albums');
  let album=albums.albums.find(album=>album.name==='Navigation album');
  if(role==='owner'){
    const folder=await api('albums',{id:'',parentId:'',kind:'folder',name:'Navigation folder',description:'',rule:{search:'',format:'',year:'',minRating:null},position:0,expectedRevision:'',action:'save',photos:[]});
    await click('[data-create-album]');
    await input('[data-album-name]','Navigation album');
    await until(`!!document.querySelector('[data-album-parent] option[value="${folder.id}"]')`,'create dialog parent folder');
    await select('[data-album-parent]',folder.id);
    await click('[data-save-album]');
    await until(`!document.querySelector('.album-dialog').open`,'create album using sidebar plus');
    album=(await api('albums')).albums.find(a=>a.name==='Navigation album');
    if(!album||album.parentId!==folder.id)throw Error('Created album was not saved to the chosen folder');
    await api('albums',{id:album.id,parentId:album.parentId,kind:album.kind,name:album.name,description:album.description,rule:album.rule,position:album.position,expectedRevision:album.revision,action:'add',photos:selection});
    await api('tags',{label:'Sidebar acceptance label'});
    await api('tags',{label:'Sidebar acceptance second label'});
  }
  if(!album)throw Error('Owned navigation album missing');
  await until(`!!document.querySelector('[data-album-id="${album.id}"]')`,'live album sidebar refresh');
  await click(`[data-album-folder="${album.parentId}"]`);
  await until(`!document.querySelector('[data-album-id="${album.id}"]')`,'album folder collapses for '+role);
  await click(`[data-album-folder="${album.parentId}"]`);
  await until(`!!document.querySelector('[data-album-id="${album.id}"]')`,'album folder expands for '+role);
  await click(`[data-album-id="${album.id}"]`);
  await expectCount(2);
  await click(`[data-album-folder="${album.parentId}"]`);
  await until(`!document.querySelector('[data-album-id="${album.id}"]')&&!!document.querySelector('[data-workspace-album-options]')`,'collapsing folder preserves active album options');
  await call('Emulation.setDeviceMetricsOverride',{width:390,height:900,deviceScaleFactor:1,mobile:false},sessionId);
  await click('[data-workspace-album-options]');
  await until(`!!document.querySelector('.album-dialog[open] [data-album-photo-count]')`,'album options reachable with sidebar hidden');
  await until(`document.querySelector('[data-album-photo-count]')?.textContent==='2'`,'album information shows independent photo count');
  await call('Emulation.setDeviceMetricsOverride',{width:1440,height:900,deviceScaleFactor:1,mobile:false},sessionId);
  if(role==='viewer'){
    if(await evaluate(`!!document.querySelector('[data-create-album],[data-edit-album]')`))throw Error('Viewer received album editing controls');
  }else if(role==='owner'){
    await click('[data-edit-album]');
    await input('[data-album-description]','Edited from album options');
    await click('[data-save-album]');
    await until(`document.querySelector('.album-dialog dl')?.textContent.includes('Edited from album options')`,'updated album details');
  }
  await escape();
  await until(`!document.querySelector('.album-dialog').open`,'album options close with Escape');
  await click(`[data-album-folder="${album.parentId}"]`);
  await until(`!!document.querySelector('[data-album-options="${album.id}"]')`,'expanded active album retains its sidebar gear');
  await until(`!!document.querySelector('[data-sidebar-labels] [data-tag-search]')`,'sidebar label search opens');
  await input('[data-sidebar-labels] [data-tag-search]','Sidebar acceptance label');
  const labelRow='[data-sidebar-labels] [data-sidebar-label]';
  await until(`document.querySelector('${labelRow}:enabled span')?.textContent==='Sidebar acceptance label'`,'sidebar label search');
  const firstLabel=`${labelRow}[title="Sidebar acceptance label"]`,secondLabel=`${labelRow}[title="Sidebar acceptance second label"]`;
  await input('[data-sidebar-labels] [data-tag-search]','Sidebar acceptance');
  await until(`!!document.querySelector('${firstLabel}:enabled')&&!!document.querySelector('${secondLabel}:enabled')`,'sidebar label rows');
  if(!await evaluate(`(()=>{
    const first=document.querySelector('${firstLabel}'),second=document.querySelector('${secondLabel}');
    const a=first.getBoundingClientRect(),b=second.getBoundingClientRect();
    return !!first.querySelector('[data-icon="tags"]')&&a.x===b.x&&a.width===b.width&&a.bottom<=b.top;
  })()`))throw Error('Labels must each occupy a full row with a tag pictogram');
  await click(firstLabel);
  await expectCount(0);
  await click(secondLabel);
  await until(`document.querySelector('${firstLabel}').getAttribute('aria-pressed')==='true'&&document.querySelector('${secondLabel}').getAttribute('aria-pressed')==='true'`,'adding a label preserves the existing sidebar filter');
  await click(firstLabel);
  await expectCount(0);
  await click(secondLabel);
  await expectCount(2);
  if(await evaluate(`!!document.querySelector('${labelRow}[aria-pressed="true"]')`))throw Error('Label rows did not clear their active state');
  if(!await evaluate('document.querySelector("[data-browse-scope]").textContent==="Navigation album"&&document.querySelector(".search-scope").textContent.includes("Filtered by albums")'))throw Error('Album search scope is ambiguous');
  await input(search,'no-owned-match');
  await expectCount(0);
  if(await evaluate('!!document.querySelector(".empty-grid [data-add-photos]")||!!document.querySelector(".empty-grid button.primary:not([data-empty-clear-filters])")'))throw Error('No-match results incorrectly invite intake');
  await click('[data-empty-clear-filters]');
  await expectCount(243);
  if(!await evaluate('document.querySelector("[data-browse-scope]").textContent==="All photos"&&!document.querySelector("[data-filter-chip]")&&document.querySelector("[data-selection-count]").dataset.selectionCount==="2"'))throw Error('Clear all filters did not clear album scope or lost stable selection');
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
  console.log('PASS production shell '+role+': 243 real generated files, second-page grid/viewer return, responsive and rapid sizing, retained selections/scopes, chips/no-match recovery and bounded activity');
}
