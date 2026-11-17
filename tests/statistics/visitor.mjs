export async function checkVisitorLogin({call,evaluate,until,fixture}){
  const remote=new URL(fixture.visitorURL);
  if(remote.protocol!=='http:'||remote.hostname!=='127.0.0.1'||remote.hash||remote.search||remote.username||remote.password)throw Error('Visitor fixtures must use an isolated loopback listener');
  const password='Disposable-visitor-owner-2026!';
  async function type(page,selector,value){
    await page.evaluate(`(()=>{const input=document.querySelector(${JSON.stringify(selector)});if(!input)throw Error('Expected fixture input');input.value=${JSON.stringify(value)};input.dispatchEvent(new Event('input',{bubbles:true}));input.dispatchEvent(new Event('change',{bubbles:true}))})()`);
  }
  async function click(page,selector){
    await page.until(`!!document.querySelector(${JSON.stringify(selector)})&&!document.querySelector(${JSON.stringify(selector)}).matches(':disabled')`,'enabled fixture control');
    await page.evaluate(`document.querySelector(${JSON.stringify(selector)}).click()`);
  }
  const desktop={evaluate,until};
  await until(`!!document.querySelector('input[autocomplete="new-password"]')`,'desktop owner setup');
  await type(desktop,'input[autocomplete="new-password"]',password);
  await evaluate(`document.querySelector('input[autocomplete="new-password"]').closest('form').requestSubmit()`);
  await until(`!![...document.querySelectorAll('summary')].find(x=>x.textContent==='Change owner password')`,'configured fixture owner');
  const contexts=[];
  async function browser(){
    const {browserContextId}=await call('Target.createBrowserContext');contexts.push(browserContextId);
    const {targetId}=await call('Target.createTarget',{url:remote.href,browserContextId});
    const {sessionId}=await call('Target.attachToTarget',{targetId,flatten:true});
    const page={sessionId,browserContextId};
    page.evaluate=async expression=>{
      const result=await call('Runtime.evaluate',{expression,awaitPromise:true,returnByValue:true},sessionId);
      if(result.exceptionDetails)throw Error('Visitor browser assertion: '+(result.result?.description??result.exceptionDetails.text));
      return result.result.value;
    };
    page.until=async(expression,label)=>{
      const deadline=Date.now()+15000;
      while(!await page.evaluate(expression)){
        if(Date.now()>deadline){
          const diagnostic=await page.evaluate(`({login:!!document.querySelector('[data-visitor-login]'),heading:[...document.querySelectorAll('h2')].map(x=>x.textContent),alerts:[...document.querySelectorAll('[role=alert]')].map(x=>x.textContent),status:[...document.querySelectorAll('[data-visitor-login] [role=status]')].map(x=>x.textContent),pinLength:document.querySelector('[data-visitor-pin]')?.value.length,pinValid:document.querySelector('[data-visitor-pin]')?.validity.valid})`);
          throw Error('Visitor browser timed out: '+label+' '+JSON.stringify(diagnostic));
        }
        await new Promise(resolve=>setTimeout(resolve,50));
      }
    };
    await page.until(`!!document.querySelector('[data-visitor-name]')`,'clean name prompt');
    if(!await page.evaluate(`document.querySelectorAll('[data-visitor-login] input').length===1&&!document.querySelector('[data-library-settings],select,input[type=password]')`))throw Error('Default visitor screen still contains authentication clutter');
    return page;
  }
  async function request(page,name){
    await type(page,'[data-visitor-name]',name);await click(page,'[data-request-access]');
    await page.until(`document.querySelector('[data-visitor-login] [role=status]')?.textContent.includes('notified')`,'pending owner approval');
  }
  async function approve(owner,name,role='viewer'){
    await owner.until(`!![...document.querySelectorAll('[data-visitor-request]')].find(x=>x.textContent.includes(${JSON.stringify(name)}))`,'owner request prompt');
    if(!await owner.evaluate(`!document.querySelector('[data-visitor-request] output')&&document.querySelector('[data-visitor-role]').value==='viewer'`))throw Error('PIN was revealed before approval or access did not default to Viewer');
    if(role!=='viewer')await type(owner,'[data-visitor-role]',role);
    await click(owner,'[data-approve-visitor]');
    await owner.until(`!!document.querySelector('[data-visitor-request] output')?.textContent`,'owner-only four-digit PIN');
    const pin=await owner.evaluate(`document.querySelector('[data-visitor-request] output').textContent`);
    if(!/^[0-9]{4}$/.test(pin))throw Error('Approved PIN does not contain exactly four digits');
    return pin;
  }
  async function answer(page,pin){
    await page.until(`!!document.querySelector('[data-visitor-pin]')&&!document.querySelector('[data-visitor-pin]').disabled`,'PIN entry');
    await type(page,'[data-visitor-pin]',pin);
    if(!await page.evaluate(`document.querySelector('[data-visitor-pin]').checkValidity()`))throw Error('Four decimal digits must be valid in the PIN form');
    await click(page,'[data-submit-visitor-pin]');
  }
  async function checkAccess(page,role){
    await page.until(`!document.querySelector('[data-visitor-login]')&&!!document.querySelector('[data-library-settings]')`,'cookie grants authenticated access');
    const result=await page.evaluate(`(async()=>{const caps=await fetch('/api/v1/capabilities').then(x=>x.json()),session=await fetch('/api/v1/session').then(x=>x.json());return {role:caps.accessRole,expiresAt:session.expiresAt}})()`);
    if(result.role!==role||Number(result.expiresAt)<Date.now()/1000+2591900||Number(result.expiresAt)>Date.now()/1000+2592010)throw Error('Approved role or 30-day absolute expiry is wrong');
    const {cookies}=await call('Storage.getCookies',{browserContextId:page.browserContextId});
    if(!cookies.some(cookie=>cookie.httpOnly&&cookie.expires>Date.now()/1000+2591900))throw Error('No persistent HttpOnly 30-day ticket was issued');
    await call('Page.reload',{},page.sessionId);
    await page.until(`!document.querySelector('[data-visitor-login]')&&!!document.querySelector('[data-library-settings]')`,'existing ticket skips name/PIN after reload');
  }
  try{
    const viewer=await browser();
    for(const theme of ['light','dark']){
      await call('Emulation.setEmulatedMedia',{features:[{name:'prefers-color-scheme',value:theme}]},viewer.sessionId);
      await call('Emulation.setDeviceMetricsOverride',{width:390,height:844,deviceScaleFactor:1,mobile:false},viewer.sessionId);
      if(!await viewer.evaluate(`document.documentElement.scrollWidth<=innerWidth&&document.querySelector('[data-visitor-login]').getBoundingClientRect().right<=innerWidth`))throw Error('Simple login overflows narrow '+theme+' screen');
    }
    await request(viewer,'Alex Example');
    const pin=await approve(desktop,'Alex Example');
    await answer(viewer,pin==='0000'?'1111':'0000');
    await viewer.until(`document.querySelector('[data-visitor-login] [role=alert]')?.textContent.includes('2 tries remaining')`,'first wrong PIN leaves two tries');
    await answer(viewer,pin==='2222'?'3333':'2222');
    await viewer.until(`document.querySelector('[data-visitor-login] [role=alert]')?.textContent.includes('1 try remaining')`,'second wrong PIN leaves one try');
    await answer(viewer,pin);await checkAccess(viewer,'viewer');
    await until(`!document.querySelector('[data-visitor-approvals]')?.open`,'consumed owner prompt closes');

    const owner=await browser();
    await click(owner,'[data-password-sign-in]');
    await type(owner,'input[autocomplete="username"]','owner');
    await type(owner,'input[autocomplete="current-password"]',password);
    await owner.evaluate(`document.querySelector('input[autocomplete="username"]').closest('form').requestSubmit()`);
    await owner.until(`!document.querySelector('[data-visitor-login]')&&!!document.querySelector('[data-visitor-approvals]')`,'owner browser can administer approvals');

    const editor=await browser();await request(editor,'Chris Example');
    const lockedPin=await approve(owner,'Chris Example','editor'),wrong=lockedPin==='9999'?'8888':'9999';
    for(let attempts=2;attempts>=0;attempts--){
      await answer(editor,wrong);
      await editor.until(attempts?`document.querySelector('[data-visitor-login] [role=alert]')?.textContent.includes(${JSON.stringify(String(attempts)+' '+(attempts===1?'try':'tries')+' remaining')})`:`document.querySelector('[data-visitor-login] [role=status]')?.textContent.includes('Three incorrect PINs')`,'bounded PIN attempts');
    }
    if(await editor.evaluate(`!!document.querySelector('[data-visitor-pin]')`))throw Error('Locked request still accepts another PIN');
    await click(editor,'[data-cancel-visitor]');
    await editor.until(`!!document.querySelector('[data-visitor-name]')`,'explicit process restart');
    await owner.until(`!document.querySelector('[data-visitor-approvals]')?.open`,'locked approval removed');
    await request(editor,'Chris Example');
    const finalPin=await approve(owner,'Chris Example','editor');
    await answer(editor,finalPin);await checkAccess(editor,'editor');
    console.log('Visitor login: clean name screen, desktop/browser owner approval, private four-digit PIN, 3 attempts, explicit restart, Viewer/Editor roles and persistent 30-day cookies pass');
  }finally{for(const browserContextId of contexts)await call('Target.disposeBrowserContext',{browserContextId})}
}
