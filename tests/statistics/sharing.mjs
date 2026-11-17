import {request} from 'node:https';
import {request as httpRequest} from 'node:http';

export async function checkDesktopSharing({call,evaluate,until,click,sessionId,fixture,traffic}){
  if(!Number.isInteger(fixture.sharingPort)||fixture.sharingPort<1024||fixture.sharingPort>65534)throw Error('Invalid isolated sharing port pair');
  await until(`!!document.querySelector('[data-open-settings]')`,'trusted desktop bootstrap');
  await click('[data-open-settings]');
  await click('[data-settings-tab="server"]');
  await until(`!!document.querySelector('[data-start-sharing]:not(:disabled)')`,'sharing settings');
  if(!await evaluate(`(()=>{
    const root=document.querySelector('[data-remote-sharing]');
    const ids=[...root.querySelector('[data-sharing-interface]').options].map(x=>x.value);
    return root.querySelector('[data-sharing-port]').value==='4444'&&
      root.querySelector('[data-sharing-interface]').value==='localhost'&&ids.includes('all')&&ids.includes('localhost')&&
      ['http','https','force-https'].every(x=>root.querySelector('[data-sharing-'+x+']').checked)&&
      root.querySelector('[data-sharing-status]').textContent==='Sharing is off'&&
      root.textContent.includes('self-signed certificate')&&root.textContent.includes('does not change system trust settings');
  })()`))throw Error('Sharing defaults, interface choices or trust explanation are incorrect');
  for(const theme of ['light','dark']){
    await call('Emulation.setEmulatedMedia',{features:[{name:'prefers-color-scheme',value:theme}]},sessionId);
    await checkSharingStatus(evaluate,false);
  }
  if(traffic.some(x=>x.method==='POST'&&x.path==='/api/v1/desktop/browser/sharing'))throw Error('Opening sharing settings started or saved a listener');
  await click('[data-sharing-owner-setup]');
  await until(`!document.querySelector('[data-library-preferences]').open&&document.activeElement?.matches('input[autocomplete="new-password"]')`,'owner setup shortcut');
  await evaluate(`(()=>{
    const input=document.querySelector('[data-library-settings] input[autocomplete="new-password"]');
    input.value='Disposable-sharing-fixture-4444!';input.dispatchEvent(new Event('input',{bubbles:true}));
    input.closest('form').requestSubmit();
  })()`);
  await until(`!![...document.querySelectorAll('summary')].find(x=>x.textContent==='Change owner password')`,'isolated owner setup');
  await click('[data-open-settings]');await click('[data-settings-tab="server"]');
  await until(`!!document.querySelector('[data-start-sharing]:not(:disabled)')`,'sharing after owner setup');
  async function port(value){
    await evaluate(`(()=>{const input=document.querySelector('[data-sharing-port]');input.value=${JSON.stringify(String(value))};input.dispatchEvent(new Event('input',{bubbles:true}))})()`);
  }

  async function checkSharingStatus(evaluate,running){
    if(!await evaluate(`(()=>{
      const status=document.querySelector('[data-sharing-status]'),dot=status.querySelector('[data-sharing-dot]');
      if(!dot)return false;
      const color=getComputedStyle(status).color,channels=color.match(/[\\d.]+/g).map(Number),[red,green,blue]=channels;
      return ${running}?(green>red+15&&green>blue+10&&getComputedStyle(dot).backgroundColor===color&&dot.getBoundingClientRect().width>0):
        (red>green+15&&red>blue+15&&getComputedStyle(dot).backgroundColor===color&&dot.getBoundingClientRect().width>0);
    })()`))throw Error('Sharing status lacks the requested '+(running?'green':'red')+' text and dot');
  }
  await port(fixture.sharingPort);
  await click('[data-settings-tab="overview"]');await click('[data-settings-tab="server"]');
  await until(`!document.querySelector('[data-refresh-sharing]').disabled`,'sharing refresh');
  if(!await evaluate(`document.querySelector('[data-sharing-port]').value===${JSON.stringify(String(fixture.sharingPort))}`))throw Error('Switching tabs discarded the unsaved sharing draft');
  await click('[data-refresh-sharing]');
  await until(`!document.querySelector('[data-refresh-sharing]').disabled`,'interface refresh');
  if(!await evaluate(`document.querySelector('[data-sharing-port]').value===${JSON.stringify(String(fixture.sharingPort))}`))throw Error('Refreshing interfaces discarded the unsaved port');
  await click('[data-sharing-https]');
  if(!await evaluate(`!document.querySelector('[data-sharing-force-https]').checked&&document.querySelector('[data-sharing-force-https]').disabled`))throw Error('Disabling HTTPS did not clear the redirect requirement');
  await click('[data-sharing-https]');await click('[data-sharing-force-https]');
  await click('[data-save-sharing]');
  await until(`document.querySelector('[data-sharing-message]')?.textContent.includes('settings saved')`,'saving stopped settings');
  if(!await evaluate(`document.querySelector('[data-sharing-status]').textContent==='Sharing is off'&&document.querySelector('[data-save-sharing]').disabled`))throw Error('Save opened a listener or did not settle the draft');
  await call('Page.reload',{},sessionId);
  await until(`!!document.querySelector('[data-open-settings]')`,'desktop reload');
  await click('[data-open-settings]');await click('[data-settings-tab="server"]');
  await until(`!!document.querySelector('[data-start-sharing]:not(:disabled)')`,'persisted sharing settings');
  if(!await evaluate(`document.querySelector('[data-sharing-port]').value===${JSON.stringify(String(fixture.sharingPort))}`))throw Error('Saved sharing settings did not survive reload');
  await checkRemoteConfirmation({evaluate,until,click});
  await click('[data-start-sharing]');
  await until(`!!document.querySelector('[data-stop-sharing]:not(:disabled)')&&!!document.querySelector('[data-sharing-https-url]')`,'dual protocol sharing');
  const links=await evaluate(`({http:document.querySelector('[data-sharing-http-url]').href,https:document.querySelector('[data-sharing-https-url]').href})`);
  for(const [scheme,value] of Object.entries(links)){
    const url=new URL(value);
    if(url.protocol!==scheme+':'||!['localhost','127.0.0.1','[::1]'].includes(url.hostname)||Number(url.port)!==fixture.sharingPort+(scheme==='https'?1:0))throw Error('Sharing advertised the wrong isolated address');
  }

  async function checkRemoteConfirmation({evaluate,until,click}){
    await evaluate(`(()=>{
      const originalFetch=window.fetch,originalConfirm=window.confirm;
      window.__sharingAttempts=[];window.__nativeSharingConfirms=0;
      window.confirm=()=>{window.__nativeSharingConfirms++;return false};
      window.__restoreSharingTransport=()=>{window.fetch=originalFetch;window.confirm=originalConfirm};
      window.fetch=async(input,init)=>{
        const path=new URL(typeof input==='string'?input:input.url,location.href).pathname;
        if(path!=='/api/v1/desktop/browser/sharing')return originalFetch(input,init);
        if(init?.method==='POST'){
          const command=JSON.parse(init.body);
          if(command.config.interfaceId==='adapter-test'){
            window.__sharingAttempts.push(command);
            return new Response(JSON.stringify({error:'Isolated LAN start blocked',code:'invalid'}),{status:400,headers:{'Content-Type':'application/json'}});
          }
        }
        const response=await originalFetch(input,init);
        if(!init?.method||init.method==='GET'){
          const body=await response.json();
          body.interfaces.push({id:'adapter-test',label:'Wi-Fi (test0: 192.0.2.1)'});
          return new Response(JSON.stringify(body),{status:response.status,headers:response.headers});
        }
        return response;
      };
    })()`);
    try{
      await click('[data-refresh-sharing]');
      await until(`!!document.querySelector('[data-sharing-interface] option[value="adapter-test"]')&&!document.querySelector('[data-refresh-sharing]').disabled`,'synthetic remote interface');
      await evaluate(`(()=>{const input=document.querySelector('[data-sharing-interface]');input.value='adapter-test';input.dispatchEvent(new Event('change',{bubbles:true}))})()`);
      await click('[data-start-sharing]');
      await until(`!!document.querySelector('[data-sharing-confirmation]')`,'in-page sharing consent with native dialogs unavailable');
      if(!await evaluate(`window.__sharingAttempts.length===0&&document.querySelector('[data-sharing-interface]').matches(':disabled')`))throw Error('Remote sharing was submitted before consent or left editable during confirmation');
      await click('[data-cancel-sharing]');
      if(!await evaluate(`!document.querySelector('[data-sharing-confirmation]')&&window.__sharingAttempts.length===0`))throw Error('Cancel did not dismiss sharing consent without starting');
      await click('[data-start-sharing]');await click('[data-confirm-sharing]');
      await until(`document.querySelector('[data-remote-sharing] [role=alert]')?.textContent.includes('Isolated LAN start blocked')`,'explicit remote start failure');
      if(!await evaluate(`window.__sharingAttempts.length===1&&window.__sharingAttempts[0].confirmRemote&&!window.__sharingAttempts[0].confirmInsecureHTTP`))throw Error('Remote start did not send the exact confirmed command');
      await click('[data-sharing-force-https]');await click('[data-start-sharing]');
      if(!await evaluate(`document.querySelector('[data-confirm-sharing]').disabled&&!document.querySelector('[data-approve-insecure-sharing]').checked`))throw Error('Unencrypted sharing did not require separate approval');
      await click('[data-approve-insecure-sharing]');await click('[data-confirm-sharing]');
      await until(`window.__sharingAttempts.length===2&&!document.querySelector('[data-start-sharing]').disabled`,'explicit insecure HTTP consent');
      if(!await evaluate(`window.__sharingAttempts[1].confirmInsecureHTTP&&window.__nativeSharingConfirms===0`))throw Error('Insecure approval was lost or a native confirmation was used');
      await evaluate(`(()=>{const input=document.querySelector('[data-sharing-interface]');input.value='localhost';input.dispatchEvent(new Event('change',{bubbles:true}))})()`);
      await click('[data-sharing-force-https]');
    }finally{await evaluate(`window.__restoreSharingTransport()`)}
    await click('[data-refresh-sharing]');
    await until(`!document.querySelector('[data-refresh-sharing]').disabled`,'restored real sharing transport');
  }
  const response=await fetch(links.http+'some/path?acceptance=1',{redirect:'manual'});
  if(![301,302,307,308].includes(response.status)||response.headers.get('location')!==links.https+'some/path?acceptance=1')throw Error('HTTP did not redirect to the equivalent HTTPS path/query');
  const cert=await evaluate(`fetch('/api/v1/desktop/browser/sharing/certificate').then(async response=>{if(!response.ok)throw Error('Public certificate unavailable');return response.text()})`);
  if(!cert.includes('BEGIN CERTIFICATE')||cert.includes('PRIVATE KEY'))throw Error('Certificate download is not public-only PEM');
  await new Promise((resolve,reject)=>{
    const req=request(links.https,{ca:cert,timeout:5000},response=>{
      if(response.headers['strict-transport-security']){response.resume();reject(Error('HSTS would upgrade HTTP to the wrong port in dual-port sharing'));return}
      let html='';response.setEncoding('utf8');response.on('data',data=>html+=data);
      response.on('end',()=>response.statusCode===200&&html.includes('<title>Piclib</title>')?resolve():reject(Error('HTTPS did not serve the application')));
    });
    req.on('timeout',()=>req.destroy(Error('Isolated HTTPS request timed out')));
    req.on('error',reject);req.end();
  });
  if(!await evaluate(`!!document.querySelector('[data-sharing-fingerprint]')?.textContent`))throw Error('Certificate fingerprint is missing');
  for(const theme of ['light','dark']){
    await call('Emulation.setEmulatedMedia',{features:[{name:'prefers-color-scheme',value:theme}]},sessionId);
    await call('Emulation.setDeviceMetricsOverride',{width:390,height:844,deviceScaleFactor:1,mobile:false},sessionId);
    await checkSharingStatus(evaluate,true);
    if(!await evaluate(`(()=>{
      const root=document.querySelector('[data-remote-sharing]'),dialog=root.closest('dialog');
      return root.scrollWidth<=root.clientWidth+1&&dialog.scrollWidth<=dialog.clientWidth+1&&
        [...root.querySelectorAll('button')].filter(x=>x.offsetWidth).every(x=>x.getBoundingClientRect().right<=innerWidth);
    })()`))throw Error('Narrow '+theme+' sharing settings overflow');
  }
  await click('[data-stop-sharing]');
  await until(`!!document.querySelector('[data-start-sharing]:not(:disabled)')&&document.querySelector('[data-sharing-status]').textContent==='Sharing is off'`,'stopping both sharing ports');
  await checkSharingStatus(evaluate,false);
  for(const address of Object.values(links)){
    await new Promise((resolve,reject)=>{
      const req=(address.startsWith('https:')?request:httpRequest)(address,{ca:cert,timeout:2000},response=>{
        response.resume();reject(Error('Stopped sharing port still accepts connections'));
      });
      req.on('timeout',()=>req.destroy(Error('Stopped sharing port did not refuse connections')));
      req.on('error',cause=>cause.code==='ECONNREFUSED'?resolve():reject(cause));req.end();
    });
  }
  console.log('Desktop sharing: defaults, draft retention, persistence, HTTP redirects, trusted TLS, certificate download, narrow themes and stop passed');
}
