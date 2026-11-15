import {browserControls} from './controls.mjs';

export async function checkAnonymousAccess({evaluate},media){
  await evaluate(`(async()=>{
    if(document.querySelector('.production-library,[data-library-preferences],.production-viewer'))throw Error('Private interface survived loss of authority');
    const paths=['/api/v1/library/browse','/api/v1/statistics','/api/v1/users','/api/v1/access',${JSON.stringify(media??'/api/v1/library/photos/1/files')}];
    for(const path of paths){
      const response=await fetch(path,{cache:'no-store'});
      if(response.status!==401)throw Error('Anonymous read was not rejected by the server');
    }
    const response=await fetch('/api/v1/albums',{method:'POST',headers:{'Content-Type':'application/json'},body:'{}'});
    if(response.status!==401)throw Error('Anonymous mutation was not rejected by the server');
  })()`);
}

export async function checkRevokedAccess(context){
  const {call,evaluate,until,nextEvent,sessionId,account,fixture}=context;
  const {click}=browserControls(context);
  await until('!!document.querySelector(".thumbnail img")?.naturalWidth','authenticated media before revocation');
  const media=await evaluate(`(async()=>{
    const page=await fetch('/api/v1/library/browse?limit=1').then(response=>response.json()),item=page.items[0];
    if(!item?.fileId||!item.sourceRevision)throw Error('Authenticated media identity unavailable');
    const path='/api/v1/media/files/'+encodeURIComponent(item.fileId)+'/thumbnail?revision='+encodeURIComponent(item.sourceRevision);
    if(!(await fetch(path,{cache:'no-store'})).ok)throw Error('Authenticated media was not readable before revocation');
    return path;
  })()`);
  await click('[data-open-settings]');
  await until('!!document.querySelector("[data-statistics-total]")','authorized Settings before revocation');
  await call('Fetch.enable',{patterns:[{urlPattern:'*/api/v1/statistics',requestStage:'Response'}]},sessionId);
  let interception;
  try{
    const paused=nextEvent('Fetch.requestPaused',sessionId,params=>new URL(params.request.url).pathname==='/api/v1/statistics');
    await evaluate(`[...document.querySelectorAll('.statistics button')].find(button=>button.textContent==='Refresh statistics').click()`);
    interception=await paused;
    await evaluate(`(async()=>{
      const control=async(path,body)=>{
        const response=await fetch('/api/v1/'+path,{method:body?'POST':'GET',credentials:'omit',
          headers:{Authorization:'Bearer '+${JSON.stringify(fixture.controlToken)},...(body?{'Content-Type':'application/json'}:{})},
          ...(body?{body:JSON.stringify(body)}:{})});
        if(!response.ok)throw Error('Isolated revocation controller failed');
        return response.json();
      };
      const access=await control('access'),devices=access.devices.filter(device=>device.username===${JSON.stringify(account.username)});
      if(!devices.length)throw Error('Authenticated device was not recorded');
      for(const device of devices)await control('access/devices/revoke',{id:device.id});
    })()`);
    await until('!!document.querySelector(\'input[autocomplete="username"]\')&&!document.querySelector(".production-library")','server-revoked session returns to sign in');
    await call('Fetch.continueResponse',{requestId:interception.requestId},sessionId);
    interception=null;
    await call('Fetch.disable',{},sessionId);
    await evaluate('new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)))');
    await checkAnonymousAccess(context,media);
  }finally{
    if(interception)await call('Fetch.continueResponse',{requestId:interception.requestId},sessionId);
    await call('Fetch.disable',{},sessionId);
  }
}
