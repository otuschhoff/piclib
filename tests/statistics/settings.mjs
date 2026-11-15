import {mkdir,writeFile} from 'node:fs/promises';
import {isAbsolute,resolve} from 'node:path';
import {browserControls} from './controls.mjs';
import {checkAccessibility} from './accessibility.mjs';

async function frame({call,evaluate,sessionId},width,height,theme){
  await call('Emulation.setDeviceMetricsOverride',{width,height,deviceScaleFactor:1,mobile:false},sessionId);
  await call('Emulation.setEmulatedMedia',{features:[{name:'prefers-color-scheme',value:theme}]},sessionId);
  await evaluate('new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)))');
}
async function capture({call,evaluate,sessionId,role},name){
  const directory=process.env.PICLIB_GUI_EVIDENCE;
  if(!directory)return;
  if(!isAbsolute(directory))throw Error('Settings evidence directory must be absolute');
  if(await evaluate('[...document.querySelectorAll(\'input[type="password"]\')].some(input=>!!input.value)||!!document.querySelector(\'output[aria-label="New secret token"]\')'))throw Error('Refusing to capture a Settings credential');
  await mkdir(directory,{recursive:true});
  const {data}=await call('Page.captureScreenshot',{format:'png',captureBeyondViewport:false},sessionId);
  await writeFile(resolve(directory,role+'-'+name+'.png'),Buffer.from(data,'base64'));
}
export async function checkSignIn(context){
  const {evaluate}=context;
  for(const [width,height,theme] of [[1440,900,'light'],[390,844,'dark']]){
    await frame(context,width,height,theme);
    if(await evaluate('document.documentElement.scrollWidth>innerWidth||!!document.querySelector("header input[type=search]")||!!document.querySelector("nav[aria-label=\\"Library views\\"]")'))throw Error('Sign-in contains obsolete browsing controls or page overflow');
    await checkAccessibility(context);
    await capture(context,`signin-${width}-${theme}`);
  }
  await frame(context,1440,900,'light');
}
export async function checkUnreadSettings(context){
  const {call,evaluate,until,sessionId,traffic}=context,{click}=browserControls(context);
  await evaluate(`(()=>{const discovery=document.querySelector('[data-discovery]');if(discovery)discovery.open=false;return new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)))})()`);
  const start=traffic.length;
  await call('Network.setBlockedURLs',{urls:['*/api/v1/statistics']},sessionId);
  try{
    await click('[data-open-settings]');
    await until('!!document.querySelector(".statistics [role=alert]")','explicit initial cached-statistics failure');
    if(!await evaluate('document.querySelector(".statistics").textContent.includes("No totals are assumed")&&!document.querySelector("[data-statistics-total]")&&!document.querySelector(".statistics").textContent.includes("No complete statistics snapshot has been published")'))throw Error('An unavailable cached read was presented as zero or unpublished accounting');
    const unexpected=traffic.slice(start).filter(request=>request.method==='POST'||/^\/api\/v1\/(drive|access|users|operations\/roots)/.test(request.path));
    if(unexpected.length)throw Error('Opening Settings eagerly initialized private administration or mutation: '+JSON.stringify(unexpected));
  }finally{await call('Network.setBlockedURLs',{urls:[]},sessionId)}
  await evaluate(`[...document.querySelectorAll('.statistics button')].find(button=>button.textContent==='Refresh statistics').click()`);
  await until('!!document.querySelector("[data-statistics-total]")&&!document.querySelector(".statistics [role=alert]")','explicit cached-statistics retry');
  await click('[data-close-settings]');
}
export async function checkSettings(context){
  const {call,evaluate,until,nextEvent,sessionId,role,traffic}=context;
  const {click,key,input,select}=browserControls(context);
  async function button(scope,text){
    await until(`!![...document.querySelectorAll(${JSON.stringify(scope+' button')})].find(button=>button.textContent===${JSON.stringify(text)}&&!button.matches(':disabled'))`,'available Settings action '+text);
    await evaluate(`(()=>{document.querySelector('[data-settings-acceptance-action]')?.removeAttribute('data-settings-acceptance-action');[...document.querySelectorAll(${JSON.stringify(scope+' button')})].find(button=>button.textContent===${JSON.stringify(text)}).setAttribute('data-settings-acceptance-action','')})()`);
    try{await click('[data-settings-acceptance-action]')}catch(cause){
      const state=await evaluate(`(()=>{const node=document.querySelector('[data-settings-acceptance-action]'),r=node.getBoundingClientRect();return {details:node.closest('details').open,rect:{x:r.x,y:r.y,width:r.width,height:r.height},hit:document.elementFromPoint(r.x+r.width/2,r.y+r.height/2)?.tagName,dialog:node.closest('dialog').open}})()`);
      throw Error('Settings action '+text+' is not reachable: '+JSON.stringify(state),{cause});
    }
  }
  const metrics=[];
  await frame(context,1440,900,'light');
  await click('[data-open-settings]');
  await click('[data-settings-tab="overview"]');
  if(!await evaluate('(()=>{const dialog=document.querySelector("[data-library-preferences]");dialog.dispatchEvent(new Event("close"));return new Promise(resolve=>requestAnimationFrame(()=>resolve(dialog.open)))})()'))throw Error('An obsolete native close event closed the current Settings sheet');
  await until('!!document.querySelector("[data-statistics-total]")','retained Overview');
  await evaluate('document.querySelector("#settings-panel").scrollTop=0');
  const totalTop=await evaluate('document.querySelector("[data-statistics-total]").getBoundingClientRect().top');
  await click('[data-close-settings]');
  await call('Fetch.enable',{patterns:[{urlPattern:'*/api/v1/statistics',requestStage:'Response'}]},sessionId);
  let statisticsReply;
  try{
    const paused=nextEvent('Fetch.requestPaused',sessionId);
    await click('[data-open-settings]');
    statisticsReply=await paused;
    if(!await evaluate(`(()=>{
      const total=document.querySelector('[data-statistics-total]');
      return total&&Math.abs(total.getBoundingClientRect().top-(${totalTop}))<1&&!document.querySelector('.statistics').textContent.includes('Reading the cached overview');
    })()`))throw Error('Reopening Settings shifted or blanked retained totals during refresh');
    await call('Fetch.continueResponse',{requestId:statisticsReply.requestId},sessionId);statisticsReply=null;
  }finally{
    if(statisticsReply)await call('Fetch.continueResponse',{requestId:statisticsReply.requestId},sessionId);
    await call('Fetch.disable',{},sessionId);
  }
  if(await evaluate('!!document.querySelector("[data-statistics-category]")'))throw Error('Overview still leads with full technical accounting tables');
  const year=await evaluate('document.querySelector("[data-statistics-year]").value');
  if(!await evaluate('document.querySelectorAll("[data-year-summary]").length>0'))throw Error('Overview has no useful per-year summary');
  if(role==='owner'){
    await click('[data-settings-tab="users"]');
    await until('document.querySelectorAll(\'[aria-label="User settings"] li\').length>=3','explicit owner user read');
    await input('[aria-label="User settings"] input[autocomplete="off"]','unsaved-fixture-user');
    await input('[aria-label="User settings"] input[type="password"]','Unsaved-fixture-password-1');
    await click('[aria-label="Remote access settings"]>summary');
    await until('document.querySelectorAll(\'[aria-label="Remote access settings"] select\')[0]?.options.length>=4','explicit owner token-principal choices');
    const principal=await evaluate('[...document.querySelector(\'[aria-label="Remote access settings"] select\').options].find(option=>option.textContent.startsWith("statistics-viewer ")).value');
    await select('[aria-label="Remote access settings"] select',principal);
    await input('[aria-label="Remote access settings"] input[maxlength="128"]','Disposable Settings fixture');
    await button('[aria-label="Remote access settings"]','Issue token (show once)');
    await until('!!document.querySelector(\'output[aria-label="New secret token"]\')?.textContent','explicit show-once token receipt');
    await click('[data-settings-tab="drive"]');
    await until('!!document.querySelector("[data-drive-connection-state]")','explicit recorded Drive status');
    if(await evaluate('!!document.querySelector(\'output[aria-label="New secret token"]\')'))throw Error('Leaving Users retained a show-once credential');
    await click('[data-settings-tab="users"]');
    if(!await evaluate('document.querySelector(\'[aria-label="User settings"] input[autocomplete="off"]\').value==="unsaved-fixture-user"&&document.querySelector(\'[aria-label="User settings"] input[type="password"]\').value===""'))throw Error('Switching Settings sections lost the account draft or retained a password');
    await input('[aria-label="User settings"] input[type="password"]','Unsaved-fixture-password-2');
    await click('[data-close-settings]');
    await click('[data-open-settings]');
    await click('[data-settings-tab="users"]');
    if(!await evaluate('document.querySelector(\'[aria-label="User settings"] input[autocomplete="off"]\').value==="unsaved-fixture-user"&&document.querySelector(\'[aria-label="User settings"] input[type="password"]\').value===""&&!document.querySelector(\'output[aria-label="New secret token"]\')'))throw Error('Closing Settings lost the nonsecret draft or retained a credential');
    await button('[aria-label="Remote access settings"]','Revoke token Disposable Settings fixture');
    await until('!![...document.querySelectorAll(\'[aria-label="Remote access settings"] button\')].find(button=>button.textContent==="Revoke token Disposable Settings fixture"&&button.disabled)','owned acceptance token revocation');
    await click('[data-settings-tab="drive"]');
    await call('Network.setBlockedURLs',{urls:['*/api/v1/drive/status']},sessionId);
    try{
      await button('[data-drive-settings]','Refresh Drive status');
      await until('!!document.querySelector("[data-drive-settings] [role=alert]")','explicit Drive read failure');
    }finally{await call('Network.setBlockedURLs',{urls:[]},sessionId)}
    await button('[data-drive-settings]','Refresh Drive status');
    await until('!document.querySelector("[data-drive-settings] [role=alert]")','Drive explicit retry');
    const endpoint=await evaluate('location.origin')+'/api/v1/drive/status',start=traffic.length;
    await call('Fetch.enable',{patterns:[{urlPattern:endpoint,requestStage:'Response'}]},sessionId);
    try{
      const paused=nextEvent('Fetch.requestPaused',sessionId,params=>params.request.url===endpoint);
      await button('[data-drive-settings]','Refresh Drive status');
      const interception=await paused;
      const response=await call('Fetch.getResponseBody',{requestId:interception.requestId},sessionId);
      const status=JSON.parse(response.base64Encoded?Buffer.from(response.body,'base64').toString('utf8'):response.body);
      if(status.configured||status.connected)throw Error('Configured Drive consent test requires the owned offline fixture');
      status.configured=true;status.warnings=[];
      await call('Fetch.fulfillRequest',{requestId:interception.requestId,responseCode:200,responseHeaders:[{name:'Content-Type',value:'application/json'}],body:Buffer.from(JSON.stringify(status)).toString('base64')},sessionId);
      await until('!!document.querySelector("[data-drive-settings] input[type=checkbox]")','owned configured-status presentation stub');
      await click('[data-drive-settings] input[type=checkbox]');
      if(!await evaluate('[...document.querySelectorAll("[data-drive-settings] button")].some(button=>button.textContent==="Connect Google Drive in system browser"&&!button.matches(":disabled"))'))throw Error('Explicit Drive connection consent was not represented');
      await click('[data-settings-tab="users"]');
      if(!await evaluate('!document.querySelector("[data-drive-settings] input[type=checkbox]").checked&&[...document.querySelectorAll("[data-drive-settings] button")].some(button=>button.textContent==="Connect Google Drive in system browser"&&button.matches(":disabled"))'))throw Error('Leaving Drive retained a provider-connection approval');
      if(traffic.slice(start).some(request=>request.path.startsWith('/api/v1/drive')&&request.method==='POST'))throw Error('Checking or clearing Drive consent contacted the provider');
    }finally{await call('Fetch.disable',{},sessionId)}
  }else{
    const start=traffic.length;
    for(const tab of ['users','drive','server']){
      await click('[data-settings-tab="'+tab+'"]');
      if(!await evaluate('!!document.querySelector(".settings-restricted")&&!document.querySelector("[data-drive-settings]")&&!document.querySelector(\'[aria-label="Remote access settings"]\')&&!document.querySelector(\'[aria-label="User settings"]\')'))throw Error('Restricted Settings has private administration controls');
    }
    if(traffic.slice(start).some(request=>/^\/api\/v1\/(drive|access|users|operations\/roots)/.test(request.path)))throw Error('Restricted Settings performed owner-private reads');
  }
  if(role!=='viewer'){
    await click('[data-settings-tab="tags"]');
    await input('[data-tag-create-label]','Unsaved Settings tag');
    await click('[data-settings-tab="server"]');
    await click('[data-settings-tab="tags"]');
    if(!await evaluate('document.querySelector("[data-tag-create-label]").value==="Unsaved Settings tag"'))throw Error('Switching Settings sections discarded the tag draft');
    await click('[data-close-settings]');
    await click('[data-open-settings]');
    await click('[data-settings-tab="tags"]');
    if(!await evaluate('document.querySelector("[data-tag-create-label]").value==="Unsaved Settings tag"'))throw Error('Closing Settings discarded the nonsecret tag draft');
  }
  await click('[data-settings-tab="storage"]');
  await until('document.querySelectorAll("[data-statistics-category]").length===11','complete Storage category accounting');
  if(await evaluate('document.querySelector("[data-statistics-year]").value')!==year)throw Error('Switching Settings models lost the capture-year filter');
  await until('!!document.querySelector(".records")&&document.querySelectorAll("[data-statistics-record]").length===3','retained contributor intent after cached generation refresh');
  await call('Network.setBlockedURLs',{urls:['*/api/v1/statistics']},sessionId);
  const previous=await evaluate('document.querySelector("[data-statistics-total]").textContent');
  try{
    await button('.statistics','Refresh statistics');
    await until('!!document.querySelector(".statistics [role=alert]")','retained published snapshot on refresh failure');
    if(await evaluate('document.querySelector("[data-statistics-total]").textContent')!==previous)throw Error('Failed refresh replaced prior published accounting');
  }finally{await call('Network.setBlockedURLs',{urls:[]},sessionId)}
  await button('.statistics','Refresh statistics');
  await until('!document.querySelector(".statistics [role=alert]")&&document.querySelector(".statistics").getAttribute("aria-busy")==="false"','published statistics explicit retry');
  if(await evaluate('!!document.querySelector(".production-notice")'))await click('.production-notice button');
  if(role==='owner'){
    await click('[data-statistics-maintenance]>summary');
    if(!await evaluate('document.querySelector("[data-statistics-rebuild]").matches(":disabled")'))throw Error('Owner rebuild did not require a separate confirmation');
    const generation=await evaluate('document.querySelector("[data-statistics-generation]").dataset.statisticsGeneration');
    await click('[data-statistics-maintenance] input[type=checkbox]');
    await button('.statistics','Rebuild statistics');
    await until(`document.querySelector('[data-statistics-generation]')?.dataset.statisticsGeneration!==${JSON.stringify(generation)}&&!document.querySelector('[data-statistics-rebuild]').matches(':enabled')`,'explicit owner rebuild publishes complete replacement');
    await click('[data-statistics-maintenance]>summary');
  }
  for(const [width,height,theme] of [[1440,900,'light'],[1440,900,'dark'],[390,844,'light'],[390,844,'dark']]){
    await frame(context,width,height,theme);
    for(const tab of ['overview','storage']){
      await click('[data-settings-tab="'+tab+'"]');
      await until('!document.querySelector(".statistics")?.getAttribute("aria-busy")?.includes("true")','settled Settings render');
      await evaluate('document.querySelector("[data-library-preferences] [role=tabpanel]").scrollTop=0');
      const layout=await evaluate(`(()=>{
        const dialog=document.querySelector('[data-library-preferences]'),r=dialog.getBoundingClientRect(),panel=dialog.querySelector('[role=tabpanel]'),button=document.querySelector('[data-close-settings]'),close=button.getBoundingClientRect();
        return {pageWidth:document.documentElement.scrollWidth,dialogWidth:r.width,dialogHeight:r.height,innerWidth:dialog.clientWidth,scrollWidth:dialog.scrollWidth,closeBottom:close.bottom,
          contentWidth:panel.clientWidth,contentScrollWidth:panel.scrollWidth,
          selectedBackground:getComputedStyle(document.querySelector('[role=tab][aria-selected=true]')).backgroundColor,surface:getComputedStyle(dialog).backgroundColor};
      })()`);
      if(layout.pageWidth>width||layout.dialogWidth>width||layout.dialogHeight>height||layout.scrollWidth>layout.innerWidth+1||layout.contentScrollWidth>layout.contentWidth+1||layout.closeBottom>height||layout.selectedBackground===layout.surface)throw Error('Settings light/dark/narrow layout failed: '+JSON.stringify(layout));
      metrics.push({width,height,theme,tab,...layout});
      await capture(context,`settings-${tab}-${width}-${theme}`);
      if(tab==='storage'&&width===390){
        await evaluate('(()=>{const table=document.querySelector(\'[aria-label="Photo payload accounting"]\');table.scrollIntoView({block:"start"});table.focus()})()');
        await key('ArrowRight','ArrowRight',39);
        await until('document.querySelector(\'[aria-label="Photo payload accounting"]\').scrollLeft>0','keyboard horizontal Storage table navigation');
        await capture(context,`settings-categories-${width}-${theme}`);
      }
    }
  }
  await evaluate('(()=>{const panel=document.querySelector("[data-library-preferences] [role=tabpanel]");panel.scrollTop=panel.scrollHeight})()');
  await click('[data-close-settings]');
  if(!await evaluate('document.activeElement?.matches("[data-open-settings]")'))throw Error('Closing a scrolled narrow Settings sheet did not restore its opener');
  await frame(context,1440,900,'light');
  if(process.env.PICLIB_GUI_EVIDENCE)await writeFile(resolve(process.env.PICLIB_GUI_EVIDENCE,role+'-settings-layout.json'),JSON.stringify(metrics,null,2));
  console.log('PASS summary-first Settings, no automatic private reads, exact Storage, retained nonsecret drafts and cleared approvals ('+role+')');
}
