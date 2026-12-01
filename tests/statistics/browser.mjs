import {readFile} from 'node:fs/promises';
import {checkBrowserTags} from './tags.mjs';
import {checkPhotoFirstLayout} from './layout.mjs';
import {checkShellNavigation} from './navigation.mjs';
import {checkPhotoViewer} from './viewer.mjs';
import {checkGuidedIntake} from './intake.mjs';
import {checkTaskReview} from './review.mjs';
import {checkSettings,checkSignIn,checkUnreadSettings} from './settings.mjs';
import {checkAnonymousAccess,checkRevokedAccess} from './access.mjs';
import {checkProductionScale} from './scale.mjs';
import {checkThumbnailCongestion} from './congestion.mjs';
import {checkPhotoVariants} from './variants.mjs';
import {checkPhotoPrivacy} from './privacy.mjs';
import {checkDesktopSharing} from './sharing.mjs';
import {checkVisitorLogin} from './visitor.mjs';
import {checkEventRefresh} from './events.mjs';
import {checkUnifiedFilters} from './filters.mjs';

const fixture=JSON.parse(await readFile(process.argv[2],'utf8'));
if(!['settings','navigation','viewer','variants','privacy','intake','review','access','scale','congestion','sharing','visitor','events','filters','tags'].includes(fixture.scenario))throw Error('Unknown isolated browser scenario');
const target=new URL(fixture.url);
if(target.protocol!=='http:'||target.hostname!=='127.0.0.1'||target.username||target.password||target.search||target.hash)throw Error('Browser fixtures must target an isolated loopback runtime');
let entry=fixture.url;
if(['sharing','visitor'].includes(fixture.scenario)){
  const desktop=new URL(fixture.desktopURL);
  if(desktop.origin!==target.origin||desktop.pathname!==target.pathname||desktop.search||!/^#desktop=[A-Za-z0-9_-]+$/.test(desktop.hash))throw Error('Desktop sharing fixture must use its isolated loopback bootstrap');
  entry=desktop.href;
}
const port=(await readFile(process.argv[3]+'/DevToolsActivePort','utf8')).split('\n')[0];
if(!/^\d+$/.test(port))throw Error('Invalid isolated Chrome debugger port');
const info=await fetch('http://127.0.0.1:'+port+'/json/version').then(response=>response.json());
const socket=new WebSocket(info.webSocketDebuggerUrl);
await new Promise((resolve,reject)=>{socket.addEventListener('open',resolve,{once:true});socket.addEventListener('error',reject,{once:true})});
let sequence=0;
const pending=new Map();
const requests=new Map();
const mediaScenario=['navigation','viewer','variants','privacy','filters'].includes(fixture.scenario);
socket.addEventListener('message',event=>{
  const message=JSON.parse(event.data);
  if(message.method==='Network.requestWillBeSent'){
    const entries=requests.get(message.sessionId);
    if(entries)entries.push({method:message.params.request.method,path:new URL(message.params.request.url).pathname,
      ...(mediaScenario?{url:message.params.request.url,requestId:message.params.requestId,status:0,complete:false}:{})});
  }
  if(mediaScenario&&['Network.responseReceived','Network.loadingFinished'].includes(message.method)){
    const entry=requests.get(message.sessionId)?.findLast(entry=>entry.requestId===message.params.requestId);
    if(entry){
      if(message.method==='Network.responseReceived')entry.status=message.params.response.status;
      else entry.complete=true;
    }
  }
  const item=pending.get(message.id);
  if(!item)return;
  pending.delete(message.id);clearTimeout(item.timer);
  if(message.error)item.reject(Error('Chrome protocol failed: '+message.error.message));
  else item.resolve(message.result);
});
function call(method,params={},sessionId){
  const id=++sequence;
  return new Promise((resolve,reject)=>{
    const timer=setTimeout(()=>{pending.delete(id);reject(Error('Chrome protocol timed out: '+method))},15000);
    pending.set(id,{resolve,reject,timer});
    socket.send(JSON.stringify({id,method,params,...(sessionId?{sessionId}:{})}));
  });
}
const pause=ms=>new Promise(resolve=>setTimeout(resolve,ms));
function nextEvent(method,sessionId,accept=()=>true){
  return new Promise((resolve,reject)=>{
    const timer=setTimeout(()=>{socket.removeEventListener('message',listen);reject(Error('Chrome event timed out: '+method))},15000);
    function listen(event){
      const message=JSON.parse(event.data);
      if(message.method===method&&message.sessionId===sessionId&&accept(message.params)){
        clearTimeout(timer);socket.removeEventListener('message',listen);resolve(message.params);
      }
    }
    socket.addEventListener('message',listen);
  });
}
async function withOSMTileFixture(sessionId,run){
  const tiles=[],responses=[];
  let unreachable=false;
  function intercept(event){
    const message=JSON.parse(event.data);
    if(message.method!=='Fetch.requestPaused'||message.sessionId!==sessionId)return;
    const {requestId,request}=message.params;
    if(!request.url.startsWith('https://tile.openstreetmap.org/'))return;
    const headers=Object.fromEntries(Object.entries(request.headers).map(([name,value])=>[name.toLowerCase(),value]));
    tiles.push({url:request.url,headers});
    responses.push(unreachable ? call('Fetch.failRequest',{requestId,errorReason:'InternetDisconnected'},sessionId)
      : call('Fetch.fulfillRequest',{requestId,responseCode:200,responseHeaders:[
      {name:'Content-Type',value:'image/png'},{name:'Access-Control-Allow-Origin',value:'*'},
    ],body:'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jR1sAAAAASUVORK5CYII='},sessionId));
  }
  socket.addEventListener('message',intercept);
  try{
    await call('Fetch.enable',{patterns:[{urlPattern:'https://tile.openstreetmap.org/*'}]},sessionId);
    await run(tiles,value=>{unreachable=value});
  }finally{
    socket.removeEventListener('message',intercept);
    await Promise.all(responses);
    await call('Fetch.disable',{},sessionId);
  }
}
function completedRequest(url,sessionId){
  return new Promise((resolve,reject)=>{
    let id;
    const timer=setTimeout(()=>{socket.removeEventListener('message',listen);reject(Error('Owned browser request did not complete'))},15000);
    function listen(event){
      const message=JSON.parse(event.data);
      if(message.sessionId!==sessionId)return;
      if(message.method==='Network.requestWillBeSent'&&message.params.request.url===url)id=message.params.requestId;
      if(id&&message.method==='Network.loadingFinished'&&message.params.requestId===id){
        clearTimeout(timer);socket.removeEventListener('message',listen);resolve();
      }
    }
    socket.addEventListener('message',listen);
  });
}
const reports=[];
let privacyFixture;
let filterFixture;
try{
  for(const account of fixture.navigationAccounts){
    const {browserContextId}=await call('Target.createBrowserContext');
    try{
      const {targetId}=await call('Target.createTarget',{url:entry,browserContextId});
      const {sessionId}=await call('Target.attachToTarget',{targetId,flatten:true});
      const traffic=[];requests.set(sessionId,traffic);
      await call('Network.enable',{},sessionId);
      async function evaluate(expression){
        const result=await call('Runtime.evaluate',{expression,awaitPromise:true,returnByValue:true},sessionId);
        if(result.exceptionDetails)throw Error('Browser assertion failed: '+(result.result?.description??result.exceptionDetails.text));
        return result.result.value;
      }
      async function until(expression,label,timeout=15000){
        const deadline=Date.now()+timeout;
        while(!await evaluate(expression)){
          if(Date.now()>deadline){
            const detail=await evaluate(`(()=>{
              const sheet=document.querySelector('[data-library-preferences]');
              return {open:sheet?.open,tab:document.querySelector('[role="tab"][aria-selected="true"]')?.getAttribute('data-settings-tab'),browseHeading:document.querySelector('.workspace-heading p')?.textContent,browseStatus:document.querySelector('.browse-status')?.textContent,browseErrors:[...document.querySelectorAll('.production-notice,.photo-workspace [role=alert]')].map(node=>node.textContent),statisticsAlerts:[...document.querySelectorAll('.statistics [role="alert"]')].map(node=>node.textContent),statisticsStatus:[...document.querySelectorAll('.statistics [role="status"]')].map(node=>node.textContent),tagAlerts:[...document.querySelectorAll('[data-tag-manager] [role="alert"]')].map(node=>node.textContent),intakeAlerts:[...document.querySelectorAll('[data-discovery] [role="alert"]')].map(node=>node.textContent),intakeStatus:[...document.querySelectorAll('[data-discovery] [role="status"]')].map(node=>node.textContent),intakeSteps:[...document.querySelectorAll('[data-intake-step]')].map(node=>node.dataset.intakeStep)};
            })()`);
            const review=await evaluate(`({alerts:[...document.querySelectorAll('[data-duplicate-review] [role=alert],.group-versions [role=alert]')].map(x=>x.textContent),group:[...document.querySelectorAll('.group-versions [role=status]')].map(x=>x.textContent)})`);
            const sharing=fixture.scenario==='sharing'?await evaluate(`({alerts:[...document.querySelectorAll('[data-remote-sharing] [role=alert]')].map(x=>x.textContent),status:document.querySelector('[data-sharing-status]')?.textContent})`):undefined;
            throw Error('Browser acceptance timed out: '+label+' '+JSON.stringify(detail)+' review '+JSON.stringify(review)+(sharing?' sharing '+JSON.stringify(sharing):''));
          }
          await pause(50);
        }
      }
      async function click(selector){
        await evaluate(`(()=>{const button=document.querySelector(${JSON.stringify(selector)});if(!button||button.disabled)throw Error('Expected enabled browser control');button.click()})()`);
      }
      if(fixture.scenario==='sharing'){
        await checkDesktopSharing({call,evaluate,until,click,sessionId,fixture,traffic});
        continue;
      }
      if(fixture.scenario==='visitor'){
        await checkVisitorLogin({call,evaluate,until,click,sessionId,fixture});
        continue;
      }
      await until('!!document.querySelector("[data-visitor-login]")','simple visitor login');
      if(fixture.scenario==='access')await checkAnonymousAccess({evaluate});
      if(fixture.scenario==='settings')await checkSignIn({call,evaluate,sessionId,role:account.role});
      await click('[data-password-sign-in]');
      await until('!!document.querySelector(\'input[autocomplete="username"]\')','explicit password login');
      if(['events','intake'].includes(fixture.scenario))await evaluate(`(()=>{
        const Native=window.EventSource;
        window.__piclibEventStreams=[];window.__piclibEventOpens=0;
        window.EventSource=class extends Native{
          constructor(url,options){
            super(url,options);
            if(new URL(url,location.href).pathname==='/api/v1/events'){
              window.__piclibEventStreams.push(this);
              this.addEventListener('open',()=>window.__piclibEventOpens++);
              this.addEventListener('state',event=>window.__piclibLastState=JSON.parse(event.data));
            }
          }
        };
      })()`);
      const loginStart=Date.now();
      await evaluate(`(()=>{
        const username=document.querySelector('input[autocomplete="username"]');
        const password=document.querySelector('input[autocomplete="current-password"]');
        if(!username||!password)throw Error('Password login unavailable');
        username.value=${JSON.stringify(account.username)};username.dispatchEvent(new Event('input',{bubbles:true}));
        password.value=${JSON.stringify(account.password)};password.dispatchEvent(new Event('input',{bubbles:true}));
        username.closest('form').requestSubmit();
      })()`);
      await until('!!document.querySelector(".production-library")','production photo browsing');
      if(fixture.scenario==='events'){
        await checkEventRefresh({evaluate,until,role:account.role,traffic,fixture});
        continue;
      }
      if(fixture.scenario==='filters'){
        filterFixture=await checkUnifiedFilters({call,evaluate,until,sessionId,role:account.role,fixture,known:filterFixture,traffic});
        continue;
      }
      if(fixture.scenario==='tags'){
        if(account.role!=='editor')await checkBrowserTags({evaluate,until,click,role:account.role});
        continue;
      }
      if(fixture.scenario==='congestion'){
        await checkThumbnailCongestion({call,evaluate,until,sessionId,role:account.role,fixture});
        continue;
      }
      if(fixture.scenario==='scale'){
        await checkProductionScale({call,evaluate,until,sessionId,fixture,loginMilliseconds:Date.now()-loginStart});
        continue;
      }
      if(fixture.scenario==='access'){
        await checkRevokedAccess({call,evaluate,until,nextEvent,sessionId,account,fixture});
        continue;
      }
      if(fixture.scenario==='navigation'){
        await checkShellNavigation({call,evaluate,until,nextEvent,sessionId,role:account.role,root:fixture.navigationRoot,traffic});
        continue;
      }
      if(fixture.scenario==='viewer'){
        await checkPhotoViewer({call,evaluate,until,nextEvent,sessionId,role:account.role,traffic,
          withOSMTiles:run=>withOSMTileFixture(sessionId,run)});
        continue;
      }
      if(fixture.scenario==='variants'){
        await checkPhotoVariants({call,evaluate,until,nextEvent,sessionId,role:account.role,root:fixture.navigationRoot,traffic});
        continue;
      }
      if(fixture.scenario==='privacy'){
        privacyFixture=await checkPhotoPrivacy({call,evaluate,until,nextEvent,sessionId,role:account.role,root:fixture.navigationRoot,traffic,fixture,known:privacyFixture});
        continue;
      }
      if(fixture.scenario==='intake'){
        await checkGuidedIntake({call,evaluate,until,nextEvent,sessionId,role:account.role,fixture,traffic});
        continue;
      }
      if(fixture.scenario==='review'){
        await checkTaskReview({call,evaluate,until,sessionId,role:account.role,fixture});
        continue;
      }
      await checkPhotoFirstLayout({call,evaluate,until,click,sessionId,role:account.role});
      if(account.role==='owner')await checkUnreadSettings({call,evaluate,until,sessionId,traffic});
      const before=await evaluate('fetch("/api/v1/jobs").then(response=>response.json()).then(data=>data.jobs.map(job=>job.id).sort())');
      const requestStart=traffic.length;
      await click('[data-open-settings]');
      await until('!!document.querySelector("[data-library-preferences]")?.open&&!!document.querySelector("[data-statistics-total]")','published statistics');
      const after=await evaluate('fetch("/api/v1/jobs").then(response=>response.json()).then(data=>data.jobs.map(job=>job.id).sort())');
      if(JSON.stringify(before)!==JSON.stringify(after))throw Error('Opening Settings unexpectedly queued a job');
      if(traffic.slice(requestStart).some(request=>request.path.startsWith('/api/v1/drive')||request.path==='/api/v1/operations/roots'||request.method==='POST'))throw Error('Opening Overview unexpectedly contacted private administration or mutation endpoints');
      const metrics=await evaluate(`(()=>{
        const row=document.querySelector('[data-statistics-total]');
        const value=key=>row.querySelector('[data-statistic-metric="'+key+'"]').getAttribute('data-value');
        return {files:value('files'),photos:value('photos'),bytes:value('bytes'),text:row.textContent};
      })()`);
      for(const key of ['files','photos','bytes'])if(metrics[key]!==fixture.expected[key])throw Error('Browser statistics oracle mismatch: '+key);
      if(!metrics.text.includes(BigInt(fixture.expected.bytes).toLocaleString('en-US')+' B'))throw Error('Exact byte units were not visibly rendered');
      await evaluate('document.querySelector(\'[data-settings-tab="overview"]\').focus()');
      await call('Input.dispatchKeyEvent',{type:'keyDown',key:'ArrowRight',code:'ArrowRight',windowsVirtualKeyCode:39},sessionId);
      await call('Input.dispatchKeyEvent',{type:'keyUp',key:'ArrowRight',code:'ArrowRight',windowsVirtualKeyCode:39},sessionId);
      await until('document.activeElement?.getAttribute("data-settings-tab")==="storage"&&document.activeElement?.getAttribute("aria-selected")==="true"','real browser keyboard tab navigation');
      await evaluate(`(()=>{const search=document.querySelector('input[type="search"]');search.value='one.jpg';search.dispatchEvent(new Event('input',{bubbles:true}))})()`);
      await until('document.body.innerText.includes("1 matching photos")','browsing while Settings stays open');
      if(!await evaluate('document.querySelector("[data-library-preferences]").open'))throw Error('Background browse refresh closed Settings');
      await click('[data-settings-tab="storage"]');
      await until('!!document.querySelector("[data-statistics-year]")','Storage year filter');
      await evaluate(`(()=>{
        const select=document.querySelector('[data-statistics-year]');
        const unknown=[...select.options].find(option=>option.textContent.includes('Unknown'));
        if(!unknown)throw Error('Unknown capture-date bucket missing');
        select.value=unknown.value;select.dispatchEvent(new Event('change',{bubbles:true}));
      })()`);
      await click('[data-statistics-total] [data-statistics-drill]');
      await until('document.querySelectorAll("[data-statistics-record]").length===3','exact contributing records');
      await until('document.activeElement?.matches(".records")','exact contributor focus after Show files');
      const records=await evaluate('[...document.querySelectorAll("[data-statistics-record]")].map(row=>({photo:row.dataset.photoId,bytes:row.dataset.bytes}))');
      if(new Set(records.map(record=>record.photo)).size!==3||records.reduce((sum,record)=>sum+BigInt(record.bytes),0n).toString()!==fixture.expected.bytes)throw Error('Browser drill-down does not reconcile to exact totals');
      if(account.role!=='owner'){
        if(await evaluate('!!document.querySelector("[data-statistics-rebuild]")&&!document.querySelector("[data-statistics-rebuild]").disabled'))throw Error('Viewer received enabled rebuild administration');
        const status=await evaluate(`(async()=>{
          const {csrf}=await fetch('/api/v1/session').then(response=>response.json());
          return (await fetch('/api/v1/statistics/rebuild',{method:'POST',headers:{'Content-Type':'application/json','X-Piclib-CSRF':csrf},body:'{"confirmed":true}'})).status;
        })()`);
        if(status!==403)throw Error('Viewer rebuild request was not forbidden');
        for(const tab of ['users','drive','server']){
          await click('[data-settings-tab="'+tab+'"]');
          if(await evaluate('!!document.querySelector("[aria-label=\\"Remote access settings\\"]")||!!document.querySelector("[data-drive-settings]")||!!document.querySelector("[data-library-preferences] input[type=\\"password\\"]")'))throw Error('Viewer received private administration controls');
        }
        await click('[data-settings-tab="storage"]');
        await until('!!document.querySelector("[data-statistics-total]")','viewer storage remount');
        await click('[data-statistics-total] [data-statistics-drill]');
        await until('document.querySelectorAll("[data-statistics-record]").length===3','viewer exact contributor records');
      }
      await click('[data-statistics-record] [data-statistics-open-photo]');
      await until('!!document.querySelector(".production-viewer[open] .viewer-image")?.naturalWidth','exact contributing photo viewer');
      if(await evaluate('document.querySelector("[data-library-preferences]").open'))throw Error('Opening an exact contributor did not settle the Settings action');
      await click('.production-viewer[open] button[data-close-viewer]');
      if(account.role==='owner'){
        await click('[data-open-settings]');
        await until('!!document.querySelector("[data-statistics-total]")','reopened owner statistics');
        await click('[data-statistics-total] [data-statistics-drill]');
        await until('document.querySelectorAll("[data-statistics-record]").length===3','owner request-race contributors');
        const delayed=await evaluate('[...document.querySelectorAll("[data-statistics-record]")].find(row=>row.textContent.includes("two.jpg"))?.dataset.photoId');
        if(!delayed)throw Error('Owned second-photo contributor was not available for the request-order test');
        const photoURL=fixture.url+'/api/v1/library/photos/'+encodeURIComponent(delayed);
        await call('Fetch.enable',{patterns:[{urlPattern:photoURL,requestStage:'Response'}]},sessionId);
        try{
          const paused=nextEvent('Fetch.requestPaused',sessionId,params=>params.request.url===photoURL);
          const filesFinished=completedRequest(photoURL+'/files',sessionId);
          await evaluate(`[...document.querySelectorAll('[data-statistics-record]')].find(row=>row.dataset.photoId===${JSON.stringify(delayed)}).querySelector('[data-statistics-open-photo]').click()`);
          const interception=await paused;
          await evaluate(`document.querySelector('.photo-button').dispatchEvent(new MouseEvent('dblclick',{bubbles:true}))`);
          await until('document.querySelector(".production-viewer[open] .viewer-image")?.naturalWidth>0&&document.querySelector(".production-viewer[open] .viewer-image")?.alt.endsWith("one.jpg")','newer direct viewer choice');
          const finished=nextEvent('Network.loadingFinished',sessionId,params=>params.requestId===interception.networkId);
          await call('Fetch.continueResponse',{requestId:interception.requestId},sessionId);
          await Promise.all([finished,filesFinished]);
          await evaluate('new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)))');
          if(!await evaluate('document.querySelector(".production-viewer[open] .viewer-image")?.alt.endsWith("one.jpg")'))throw Error('An obsolete contributor response overwrote the newer viewer choice');
          await click('.production-viewer[open] button[data-close-viewer]');
        }finally{await call('Fetch.disable',{},sessionId)}
      }
      reports.push({role:account.role,files:metrics.files,photos:metrics.photos,bytes:metrics.bytes,records:records.length,engine:await evaluate('navigator.userAgent')});
      await checkSettings({call,evaluate,until,nextEvent,sessionId,role:account.role,traffic});
      if(account.role!=='editor')await checkBrowserTags({evaluate,until,click,role:account.role});
    }finally{await call('Target.disposeBrowserContext',{browserContextId})}
  }
  if(fixture.scenario==='scale')console.log('PASS isolated Chrome physical production scale');
  else if(fixture.scenario==='sharing')console.log('PASS isolated Chrome trusted-desktop sharing');
  else if(fixture.scenario==='visitor')console.log('PASS isolated Chrome visitor PIN authentication');
  else if(fixture.scenario!=='settings')console.log('PASS isolated Chrome owner/editor/viewer production '+fixture.scenario);
  else{
    console.log('PASS real isolated Chrome Settings, exact totals/year contributors, retained drafts, credential clearing, keyboard tables, light/dark/narrow layouts and three-role authorization');
    console.log(JSON.stringify(reports));
  }
}finally{await call('Browser.close');socket.close()}
