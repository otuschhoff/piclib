import type {Client} from './api';

export async function checkNativeRemoteAccess(client:Client):Promise<void>{
  if(!client.session.smoke||client.session.role!=='desktop'||!client.isOwner)return;
  let stage='checking browser availability',stopped=false;
  const deadline=Date.now()+15000;
  function active(){if(stopped)throw Error('Native access check stopped')}
  function progress(description:string){
    active();stage=description;
    if(typeof document!=='undefined')document.documentElement?.setAttribute('data-native-access-check',description);
    console.info('PICLIB_ACCESS_CHECK '+description);
  }
  let timer:ReturnType<typeof setTimeout>|undefined;
  const timeout=new Promise<never>((_,reject)=>{timer=setTimeout(()=>reject(Error('Native access check timed out: '+stage)),15000)});
  try{await Promise.race([runNativeRemoteAccess(client,deadline,active,progress),timeout])}
  finally{stopped=true;clearTimeout(timer)}
}

async function runNativeRemoteAccess(client:Client,deadline:number,active:()=>void,progress:(description:string)=>void):Promise<void>{
  if(!(await client.state()).browser.running)return;
  active();
  const wait=(ms:number)=>new Promise(resolve=>setTimeout(resolve,ms));
  async function until(test:()=>boolean,description:string){
    progress(description);
    while(Date.now()<deadline){active();if(test())return;await wait(30)}
    // Never include DOM text: the trusted prompt and show-once output contain secrets.
    throw Error('Native access check timed out: '+description);
  }
  const fixtureLabel='Phase 20 native acceptance browser';
  const prompt=()=>[...document.querySelectorAll<HTMLElement>('[aria-label="Pending browser connection"]')].find(element=>element.querySelector('[data-connection-label]')?.textContent===fixtureLabel);
  function button(scope:Element,text:string){
    active();
    const found=[...scope.querySelectorAll<HTMLButtonElement>('button')].find(element=>element.innerText===text);
    if(!found||found.disabled||found.matches(':disabled'))throw Error('Native access check: unavailable control '+text);
    found.click();
  }
  function control(scope:Element,label:string){
    return [...scope.querySelectorAll('label')].find(item=>item.textContent?.startsWith(label))?.querySelector<HTMLInputElement|HTMLSelectElement>('input,select');
  }
  function field(scope:Element,label:string,value:string){
    active();
    const element=control(scope,label);
    if(!element||element.disabled||element.matches(':disabled'))throw Error('Native access check: unavailable field '+label);
    element.value=value;element.dispatchEvent(new Event(element.tagName==='SELECT'?'change':'input',{bubbles:true}));
  }
  await until(()=>!!prompt(),'waiting for the exact acceptance browser prompt');
  const pending=prompt()!;
  if(!/^\d{2}$/.test(pending.querySelector('strong')?.textContent??''))throw Error('Native access check: trusted matching number not displayed');
  if(!pending.textContent?.includes('Phishing warning:')||!pending.textContent.includes('Unverified browser label:')||!pending.querySelector('[data-connection-origin]')?.textContent)throw Error('Native access check: unverified-origin warning missing');
  const initialSelects=[...pending.querySelectorAll('select')];
  if(initialSelects.length!==2||initialSelects.some(element=>element.value!==''))throw Error('Native access check: approval identity/role must start unselected');
  field(pending,'Approve as principal','1');
  await until(()=>[...pending.querySelectorAll('select')].some(element=>[...element.options].some(option=>option.value==='viewer')),'waiting for permitted role choices');
  field(pending,'Approved role','viewer');
  await until(()=>[...pending.querySelectorAll<HTMLButtonElement>('button')].some(element=>element.innerText==='Approve connection'&&!element.disabled),'waiting for explicit approval controls');
  button(pending,'Approve connection');
  await until(()=>!prompt(),'waiting for browser enrollment to consume approval');

  const runtime=document.querySelector<HTMLDetailsElement>('details[data-library-settings]');
  const settings=document.querySelector<HTMLDetailsElement>('details[aria-label="Remote access settings"]');
  if(!runtime||!settings)throw Error('Native access check: owner access Settings missing');
  const wasOpen=runtime.open;
  runtime.open=true;settings.open=true;
  const label='Phase 20 native acceptance show-once '+Date.now();
  try{
    const enabled=(text:string)=>[...settings.querySelectorAll<HTMLButtonElement>('button')].some(element=>element.innerText===text&&!element.disabled&&!element.matches(':disabled'));
    const noSecret=()=>!settings.querySelector('output[aria-label="New secret token"]');
    const checkError=()=>{
      if(settings.querySelector('[role="alert"]'))throw Error('Native access check: Settings reported an error');
    }
    async function settingsUntil(test:()=>boolean,description:string){await until(()=>{checkError();return test()},description)}
    await settingsUntil(()=>[...settings.querySelectorAll('select')].some(element=>[...element.options].some(option=>option.value==='1')),'waiting for owner principal choices');
    if(!settings.textContent?.includes('Absolute remote session lifetime')||!settings.querySelector('input[min="3600"][max="7776000"]'))throw Error('Native access check: lifetime policy controls missing');
    await settingsUntil(()=>{const element=control(settings,'Token principal');return !!element&&!element.disabled&&!element.matches(':disabled')},'waiting for token form readiness');
    field(settings,'Token principal','1');
    await settingsUntil(()=>[...settings.querySelectorAll('select')].some(element=>[...element.options].some(option=>option.value==='viewer')),'waiting for token role ceiling');
    field(settings,'Token role ceiling','viewer');field(settings,'Token scope','enroll');field(settings,'Token/device label',label);
    await settingsUntil(()=>enabled('Issue token (show once)'),'waiting for token issue controls');
    button(settings,'Issue token (show once)');
    const secretVisible=()=>!!settings.querySelector('output[aria-label="New secret token"]')?.textContent;
    await settingsUntil(secretVisible,'waiting for show-once issue result');
    button(settings,'Close and forget token');
    await settingsUntil(noSecret,'clearing the issue secret');
    await settingsUntil(()=>enabled('Rotate token '+label),'waiting for token rotation controls');
    button(settings,'Rotate token '+label);
    await settingsUntil(secretVisible,'waiting for show-once rotation result');
    settings.open=false;
    await settingsUntil(noSecret,'clearing the rotation secret when Settings closes');
    settings.open=true;
    await settingsUntil(()=>enabled('Revoke token '+label),'waiting for token revocation controls');
    button(settings,'Revoke token '+label);
    await settingsUntil(()=>[...settings.querySelectorAll('li')].some(element=>element.textContent?.includes(label)&&element.textContent.includes('revoked')),'revoking the smoke credential');
    progress('complete');
  }finally{
    const close=[...settings.querySelectorAll<HTMLButtonElement>('button')].find(element=>element.innerText==='Close and forget token');
    close?.click();settings.open=false;runtime.open=wasOpen;
  }
}
