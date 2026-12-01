import {mkdir,writeFile} from 'node:fs/promises';
import {resolve,isAbsolute} from 'node:path';
import {browserControls,checkIconButtons,checkThumbnailCaptions} from './controls.mjs';
import {checkAccessibility} from './accessibility.mjs';

export async function checkPhotoFirstLayout({call,evaluate,until,sessionId,role}){
  const directory=process.env.PICLIB_GUI_EVIDENCE;
  if(directory&&!isAbsolute(directory))throw Error('GUI evidence directory must be absolute');
  if(directory)await mkdir(directory,{recursive:true});
  const report={role,engine:await evaluate('navigator.userAgent'),screens:[]};
  const {click,escape}=browserControls({call,evaluate,sessionId});
  async function searchShortcut(){
    await call('Input.dispatchKeyEvent',{type:'keyDown',key:'k',code:'KeyK',windowsVirtualKeyCode:75,modifiers:2},sessionId);
    await call('Input.dispatchKeyEvent',{type:'keyUp',key:'k',code:'KeyK',windowsVirtualKeyCode:75,modifiers:2},sessionId);
  }
  async function capture(name){
    if(!directory)return;
    if(await evaluate('[...document.querySelectorAll(\'input[type="password"]\')].some(input=>!!input.value)'))throw Error('Refusing to capture a populated credential form');
    const {data}=await call('Page.captureScreenshot',{format:'png',captureBeyondViewport:false},sessionId);
    await writeFile(resolve(directory,role+'-'+name+'.png'),Buffer.from(data,'base64'));
  }
  async function frame(width,height,theme){
    await call('Emulation.setDeviceMetricsOverride',{width,height,deviceScaleFactor:1,mobile:false},sessionId);
    await call('Emulation.setEmulatedMedia',{features:[{name:'prefers-color-scheme',value:theme}]},sessionId);
    await evaluate('new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)))');
  }
  for(const [width,height,theme] of [[1440,900,'light'],[1024,768,'dark'],[390,844,'light'],[390,844,'dark']]){
    await frame(width,height,theme);
    if(await evaluate('document.querySelector("[data-selection-count]").dataset.selectionCount!=="0"'))await click('[data-clear-photo-selection]');
    await until('document.querySelector(".selection-actions").hidden','default unselected layout');
    await until('[...document.querySelectorAll(".thumbnail img")].length===3&&[...document.querySelectorAll(".thumbnail img")].every(image=>image.naturalWidth>0)','rendered generated-fixture photos');
    const metrics=await evaluate(`(()=>{
      const rect=selector=>{const r=document.querySelector(selector).getBoundingClientRect();return {x:r.x,y:r.y,width:r.width,height:r.height,bottom:r.bottom}};
      return {viewport:{width:innerWidth,height:innerHeight},grid:rect('.grid-viewport'),header:rect('.application-bar'),activity:rect('.production-runtime'),
        pageWidth:document.documentElement.scrollWidth,pageHeight:document.documentElement.scrollHeight,
        toolsHidden:document.querySelector('.workflow-sheet').hidden,filtersHidden:document.querySelector('.browse-filters').hidden,
        viewCount:document.querySelectorAll('.library-views button').length,
        administrativeForms:document.querySelectorAll('.photo-workspace>form').length};
    })()`);
    const ratio=metrics.grid.height/(height-metrics.header.bottom);
    if(metrics.pageWidth>width||metrics.pageHeight>height+1||!metrics.toolsHidden||!metrics.filtersHidden||metrics.viewCount!==0||metrics.administrativeForms)throw Error('Photo-first shell layout failed: '+JSON.stringify(metrics));
    if(width>=1024&&ratio<.7)throw Error('Photo grid is less than 70% of remaining height: '+JSON.stringify(metrics));
    if(width===390&&metrics.grid.bottom>metrics.activity.y)throw Error('Compact Activity overlaps the narrow photo grid: '+JSON.stringify(metrics));
    report.screens.push({width,height,theme,gridRatio:ratio,...metrics});
    await checkAccessibility({call,evaluate,sessionId});
    await checkIconButtons(evaluate,'.photo-app');
    await checkThumbnailCaptions(evaluate);
    if(width===1440){
      report.frameBaseline=await evaluate(`new Promise(resolve=>{
        const samples=[];let previous=performance.now();
        function frame(now){samples.push(now-previous);previous=now;if(samples.length<60)requestAnimationFrame(frame);else{
          samples.sort((a,b)=>a-b);resolve({scope:'Three generated photos, not section-13 large-library certification',frames:samples.length,p95Milliseconds:samples[Math.ceil(samples.length*.95)-1],mountedCells:document.querySelectorAll('.photo-button').length});
        }}requestAnimationFrame(frame);
      })`);
      await searchShortcut();
      if(!await evaluate('document.activeElement?.matches("header.application-bar input[type=search]")'))throw Error('Global-search shortcut failed');
    }
    await capture(`grid-${width}-${theme}`);
    if(width===390){
      await click('.sidebar-toggle');
      if(!await evaluate('document.querySelector(".production-library").classList.contains("sidebar-open")'))throw Error('Mobile sidebar did not open');
      await click('.sidebar-toggle');
    }
    await until('!!document.querySelector(".photo-button")&&!document.querySelector(".browse-status")','settled photo window after layout capture');
    const captionPoint=await evaluate('(()=>{const rect=document.querySelector(".photo-caption").getBoundingClientRect();return {x:rect.x+rect.width/2,y:rect.y+rect.height/2}})()');
    for(const type of ['mousePressed','mouseReleased'])await call('Input.dispatchMouseEvent',{type,...captionPoint,button:'left',clickCount:1},sessionId);
    await until('document.querySelector("[data-selection-count]")?.dataset.selectionCount==="1"','contextual selection actions');
    if(await evaluate('document.querySelector(".selection-actions").hidden'))throw Error('Selected-photo actions remain hidden');
    const selectedRatio=await evaluate('(innerHeight-document.querySelector(".application-bar").getBoundingClientRect().bottom)>0?document.querySelector(".grid-viewport").getBoundingClientRect().height/(innerHeight-document.querySelector(".application-bar").getBoundingClientRect().bottom):0');
    report.screens[report.screens.length-1].selectedGridRatio=selectedRatio;
    if(width>=1024&&selectedRatio<.7)throw Error('Selected-photo actions reduce desktop grid below 70%');
    if(width===390&&!await evaluate('(()=>{const top=document.querySelector(".production-runtime").getBoundingClientRect().top;return [...document.querySelectorAll(".selection-actions button")].every(button=>button.getBoundingClientRect().bottom<=top)})()'))throw Error('Compact Activity overlaps narrow selected-photo actions');
    await click('[data-clear-photo-selection]');
    await until('document.querySelector(".selection-actions")?.hidden','selection bar closes');
    await click('.photo-button',2);
    await until('document.querySelector(".production-viewer[open]")?.dataset.previewState==="ready"&&!!document.querySelector(".production-viewer[open] .viewer-image")?.naturalWidth','ready image-first viewer');
    await checkIconButtons(evaluate,'.production-viewer');
    await until(`(()=>{
      const strip=document.querySelector('.filmstrip').getBoundingClientRect();
      const active=document.querySelector('.filmstrip [aria-pressed=true]').getBoundingClientRect();
      return Math.abs(strip.left+strip.width/2-active.left-active.width/2)<=1;
    })()`,'active thumbnail centered at viewport width '+width);
    await until('document.querySelector("[data-photo-overview] dd:nth-of-type(3)").textContent==="Camera not recorded"','honest empty camera information');
    await until('(()=>{const pan=document.querySelector(".viewer-pan"),image=document.querySelector(".viewer-image");return pan.scrollWidth<=pan.clientWidth+1&&pan.scrollHeight<=pan.clientHeight+1})()','entire fitted preview, without cropped portrait/landscape content');
    await click('.filmstrip button[aria-pressed=true]');
    await until('(()=>{const pan=document.querySelector(".viewer-pan");return pan.scrollWidth<=pan.clientWidth+1&&pan.scrollHeight<=pan.clientHeight+1})()','reselecting the same cached representation retains Fit geometry');
    const fitScale=await evaluate(`(()=>{
      const image=document.querySelector('.viewer-image'),pan=document.querySelector('.viewer-pan');
      return Math.min(pan.clientWidth/image.naturalWidth,pan.clientHeight/image.naturalHeight);
    })()`);
    const filmstripTop=await evaluate('document.querySelector(".filmstrip").getBoundingClientRect().top');
    await click('[data-viewer-zoom="in"]');
    await until(`(()=>{
      const image=document.querySelector('.viewer-image'),scale=${fitScale}*1.5;
      return document.querySelector('.viewer-zoom-level')?.textContent==='150%'&&image.getBoundingClientRect().width===Math.floor(image.naturalWidth*scale);
    })()`,'zoom relative to fitted preview with exact pixel rounding');
    if(!await evaluate(`Math.abs(document.querySelector('.filmstrip').getBoundingClientRect().top-${filmstripTop})<1`))throw Error('Filmstrip shifted vertically on zoom at viewport width '+width);
    await click('[data-viewer-zoom="fit"]');
    await until('(()=>{const pan=document.querySelector(".viewer-pan");return pan.scrollWidth<=pan.clientWidth+1&&pan.scrollHeight<=pan.clientHeight+1})()','Fit restores full image after zoom');
    const viewer=await evaluate(`(()=>{
      const img=document.querySelector('.viewer-pan').getBoundingClientRect();
      const dialog=document.querySelector('.production-viewer').getBoundingClientRect();
      return {imageHeight:img.height,width:dialog.width,height:dialog.height,overflow:document.querySelector('.viewer-body').scrollWidth>dialog.width,inspector:!document.querySelector('.viewer-inspector').hidden};
    })()`);
    if(viewer.width>width||viewer.height>height||viewer.imageHeight<100||viewer.overflow||!viewer.inspector)throw Error('Viewer layout failed: '+JSON.stringify(viewer));
    await capture(`viewer-${width}-${theme}`);
    await click('[data-viewer-info]');
    if(!await evaluate('document.querySelector(".viewer-inspector").hidden'))throw Error('Viewer inspector did not hide');
    await until('(()=>{const pan=document.querySelector(".viewer-pan");return pan.scrollWidth<=pan.clientWidth+1&&pan.scrollHeight<=pan.clientHeight+1})()','refitted image after inspector toggle');
    await capture(`viewer-canvas-${width}-${theme}`);
    await click('[data-viewer-info]');
    await searchShortcut();
    if(!await evaluate('document.activeElement?.matches("[data-viewer-search]")'))throw Error('Global search is not keyboard-reachable within the viewer');
    await escape();
    await until('!document.querySelector(".production-viewer[open]")','Escape closes viewer');
    if(!await evaluate('document.activeElement?.classList.contains("photo-button")'))throw Error('Closing viewer did not restore photo focus: '+await evaluate('document.activeElement?.className'));
  }
  await frame(1440,900,'light');
  await click('[data-toggle-filters]');
  if(await evaluate('document.querySelector(".browse-filters").hidden'))throw Error('Photo filters did not open');
  await capture('filters');
  await escape();
  await until('document.querySelector(".browse-filters").hidden','Escape closes filter panel');
  if(!await evaluate('document.activeElement?.matches("[data-toggle-filters]")'))throw Error('Closing filters did not restore focus');
  if(role!=='viewer'){
    await click('[data-add-photos]');
    await until('!document.querySelector(".workflow-sheet").hidden','real source workflow entry');
    if(!await evaluate('!!document.querySelector(".workflow-sheet [data-discovery]")'))throw Error('Existing discovery workflow was stranded');
    if(!await evaluate('(()=>{const r=document.querySelector("[data-close-tools]").getBoundingClientRect();return r.top>=0&&r.bottom<=innerHeight})()'))throw Error('Opening a workflow scrolled its Close action out of sight');
    await capture('sources');
    await click('[data-close-tools]');
    if(!await evaluate('document.activeElement?.matches("[data-add-photos]")'))throw Error('Closing tools did not restore originating action focus');
  }else if(await evaluate('!!document.querySelector("[data-add-photos]")'))throw Error('Viewer received an Add photos action');
  if(directory)await writeFile(resolve(directory,role+'-layout.json'),JSON.stringify(report,null,2)+'\n');
  console.log('PASS photo-first production shell/viewer, four responsive/theme cases and contextual workflow reachability ('+role+')');
}
