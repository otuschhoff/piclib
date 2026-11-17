export async function checkEventRefresh({evaluate,until,role,traffic,fixture}){
  const pause=ms=>new Promise(resolve=>setTimeout(resolve,ms));
  const metadata=()=>traffic.filter(item=>item.path.startsWith('/api/v1/')&&!item.path.startsWith('/api/v1/media/')&&item.path!=='/api/v1/events');
  await until(`!!window.__piclibLastState&&window.__piclibEventStreams.length===1`,'one authenticated event stream');
  await until(`document.querySelectorAll('.photo-button img').length>0&&[...document.querySelectorAll('.photo-button')].every(button=>button.querySelector('img')?.complete)`,'settled initial thumbnails');
  let observed=metadata().length,quiet=Date.now();
  const deadline=Date.now()+15000;
  while(Date.now()-quiet<2500){
    await pause(100);
    const current=metadata().length;
    if(current!==observed){observed=current;quiet=Date.now()}
    if(Date.now()>deadline)throw Error('Event fixture never became idle: '+JSON.stringify(metadata().slice(-15)));
  }
  const idleStart=metadata().length;
  // Cross a real 15-second SSE heartbeat, not just the former UI poll period.
  await pause(16200);
  const idleReads=metadata().slice(idleStart);
  if(idleReads.length)throw Error('Idle '+role+' generated catalog HTTP requests: '+JSON.stringify(idleReads));

  const burstStart=metadata().length;
  await evaluate(`(()=>{
    const stream=window.__piclibEventStreams[0],state=window.__piclibLastState;
    for(let index=1;index<=100;index++)stream.dispatchEvent(new MessageEvent('state',{data:JSON.stringify({...state,catalogRevision:state.catalogRevision+index})}));
  })()`);
  await until(`window.__piclibLastState.catalogRevision>=100`,'delivered invalidation burst');
  await pause(1000);
  const burst=metadata().slice(burstStart);
  for(const path of ['/api/v1/state','/api/v1/capabilities','/api/v1/library']){
    const count=burst.filter(item=>item.path===path).length;
    if(count!==1)throw Error('100-event burst did not coalesce to one '+path+' read: '+JSON.stringify(burst));
  }
  const runtimeStart=metadata().length;
  await evaluate(`(()=>{
    const stream=window.__piclibEventStreams[0],state=window.__piclibLastState;
    stream.dispatchEvent(new MessageEvent('state',{data:JSON.stringify({...state,revision:state.revision+1})}));
  })()`);
  await pause(500);
  if(metadata().length!==runtimeStart)throw Error('Runtime-only state caused a catalog refresh');

  await evaluate(`(()=>{
    const original=window.fetch;
    window.__piclibRefreshAttempts=0;
    window.__piclibRestoreFetch=()=>{window.fetch=original};
    window.fetch=function(input,init){
      const path=new URL(input instanceof Request?input.url:input,location.href).pathname;
      if(path==='/api/v1/capabilities'&&++window.__piclibRefreshAttempts===1){
        return Promise.resolve(Response.json({error:'Controlled refresh failure',code:'busy'},{status:503}));
      }
      return original.call(this,input,init);
    };
    const state=window.__piclibLastState;
    window.__piclibEventStreams[0].dispatchEvent(new MessageEvent('state',{data:JSON.stringify({...state,catalogRevision:state.catalogRevision+1})}));
  })()`);
  try{
    await until(`document.querySelector('[data-event-retry]')&&!document.querySelector('[data-event-retry]').disabled`,'explicit failed-refresh retry');
    await pause(250);
    if(await evaluate('window.__piclibRefreshAttempts')!==1)throw Error('Failed refresh retried without an event or user action');
    await evaluate(`document.querySelector('[data-event-retry]').click()`);
    await until(`window.__piclibRefreshAttempts===2&&!document.querySelector('.production-notice[role=alert]')`,'manual event refresh recovery');
  }finally{
    await evaluate('window.__piclibRestoreFetch()');
  }

  const opens=await evaluate('window.__piclibEventOpens');
  const reconnectStart=metadata().length;
  const control=new URL(fixture.eventControl);
  if(control.origin!==new URL(fixture.url).origin||!control.pathname.startsWith('/event-disconnect-'))throw Error('Event control must use the isolated fixture proxy');
  const disconnected=await fetch(control,{method:'POST',signal:AbortSignal.timeout(3000)});
  if(!disconnected.ok)throw Error('Event disconnect control HTTP '+disconnected.status);
  await until(`window.__piclibEventOpens>${opens}`,'SSE reconnect');
  await until(`!document.querySelector('.production-notice[role=alert]')`,'recovered connection without stale errors');
  await pause(500);
  const reconnect=metadata().slice(reconnectStart);
  if(!reconnect.some(item=>item.path==='/api/v1/capabilities')||!reconnect.some(item=>item.path==='/api/v1/library'))throw Error('Reconnect did not revalidate the authoritative catalog and role');
  console.log(JSON.stringify({scenario:'events',role,idleMilliseconds:16200,idleCatalogReads:idleReads.length,burstEvents:100,burstStateReads:burst.filter(item=>item.path==='/api/v1/state').length,manualRetry:true,reconnected:true}));
}
