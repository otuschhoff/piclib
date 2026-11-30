import {browserControls} from './controls.mjs';
import {checkPhotoVariants} from './variants.mjs';

export async function checkPhotoPrivacy({call,evaluate,until,nextEvent,sessionId,role,root,traffic,fixture,known}){
  const {click,key,input}=browserControls({call,evaluate,sessionId});
  async function api(path,body){
    return evaluate(`(async()=>{
      const {csrf}=await fetch('/api/v1/session').then(response=>response.json());
      const response=await fetch('/api/v1/'+${JSON.stringify(path)},{method:${JSON.stringify(body?'POST':'GET')},headers:{'Content-Type':'application/json','X-Piclib-CSRF':csrf},${body?'body:'+JSON.stringify(JSON.stringify(body)):''}});
      if(!response.ok)throw Error('Privacy fixture request failed: '+${JSON.stringify(path)}+' HTTP '+response.status);
      return response.json();
    })()`);
  }
  async function rightClick(selector){
    const point=await evaluate(`(()=>{
      const element=document.querySelector(${JSON.stringify(selector)});if(!element)throw Error('Missing context-menu target');
      element.scrollIntoView({block:'center'});
      const rect=element.getBoundingClientRect(),x=rect.x+rect.width/2,y=rect.y+rect.height/2;
      if(!element.contains(document.elementFromPoint(x,y)))throw Error('Context-menu target is covered: '+${JSON.stringify(selector)});
      return {x,y};
    })()`);
    for(const type of ['mousePressed','mouseReleased'])await call('Input.dispatchMouseEvent',{type,...point,button:'right',clickCount:1},sessionId);
    await until('!!document.querySelector(\'[role="menu"][aria-label="Photo actions"]\')','photo context menu');
  }
  async function checkPrivacyIcons(scope){
    for(const theme of ['light','dark']){
      await call('Emulation.setEmulatedMedia',{features:[{name:'prefers-color-scheme',value:theme}]},sessionId);
      const icons=await evaluate(`(()=>{
        const scope=document.querySelector(${JSON.stringify(scope)});
        return ['private','public'].map(action=>{
          const icon=scope.querySelector('.privacy-action-'+action+' .icon');
          return {action,name:icon?.dataset.icon,color:icon?getComputedStyle(icon).color.match(/[\\d.]+/g).map(Number):[]};
        });
      })()`);
      for(const icon of icons){
        const [r,g,b]=icon.color;
        if(icon.action==='private'&&(icon.name!=='lock'||!(r>g*1.2&&r>b*1.15)))throw Error('Make private icon is not a reddish lock in '+theme);
        if(icon.action==='public'&&(icon.name!=='unlock'||!(g>r*1.2&&g>b*1.1)))throw Error('Make public icon is not a greenish open lock in '+theme);
      }
    }
    await call('Emulation.setEmulatedMedia',{features:[{name:'prefers-color-scheme',value:'light'}]},sessionId);
  }
  if(role==='owner'){
    await checkPhotoVariants({call,evaluate,until,nextEvent,sessionId,role,root,traffic});
    await click('[data-clear-browse-filters]');
    await until(`document.body.innerText.includes('243 matching photos')&&!document.querySelector('.browse-status')`,'unfiltered privacy fixture');
    const page=await api('library/browse?coalesce=true&sort=date&direction=desc');
    const tile=page.items.find(photo=>photo.coalesced);
    const raw=tile?.variants.find(photo=>photo.format==='orf');
    const publicPage=await api('library/browse?q=two.jpg&coalesce=true');
    const publicPhoto=publicPage.items.find(photo=>photo.path==='two.jpg');
    if(!tile||!raw||!publicPhoto)throw Error('Privacy fixture identities missing');
    const before=await api('library');
    await rightClick(`.photo-button[data-photo-id="${tile.id}"]`);
    await click('[data-photo-menu-visibility]');
    await checkPrivacyIcons('.photo-context-menu');
    await click('[data-photo-privacy="private"]');
    await until(`!!document.querySelector('.photo-button[data-photo-id="${tile.id}"] [data-photo-private]')`,'overview lock badge');
    for(const photo of [tile,raw])if(!(await api('library/photos/'+photo.id)).private)throw Error('Combined privacy left a variant public');
    const after=await api('library');
    if(BigInt(after.privacyRevision)<=BigInt(before.privacyRevision))throw Error('Privacy invalidation revision did not advance');
    await click(`.photo-button[data-photo-id="${tile.id}"]`,2);
    await until(`document.querySelector('.production-viewer')?.dataset.previewState==='ready'`,'private owner preview');
    const strip=`[data-viewer-thumbnail="${tile.id}"]`;
    await until(`!!document.querySelector('${strip} [data-photo-private]')`,'filmstrip lock badge');
    const badge=await evaluate(`(()=>{
      const button=document.querySelector('${strip}'),badge=button.querySelector('[data-photo-private]'),r=badge.getBoundingClientRect(),b=button.getBoundingClientRect();
      return {label:button.getAttribute('aria-label'),visible:r.width>=14&&r.height>=14&&r.left>=b.left&&r.right<=b.right&&r.top>=b.top&&r.bottom<=b.bottom};
    })()`);
    if(!badge.visible||!badge.label.includes('owner only'))throw Error('Private filmstrip indicator is clipped or inaccessible');
    await rightClick(strip);
    await key('Escape','Escape',27);
    if(!await evaluate(`!!document.querySelector('.production-viewer')&&!document.querySelector('[role="menu"][aria-label="Photo actions"]')&&document.activeElement?.dataset.viewerThumbnail===${JSON.stringify(tile.id)}`))throw Error('Closing a filmstrip menu closed the viewer or lost focus');
    await rightClick(strip);
    await click('[data-photo-menu-visibility]');
    await click('[data-photo-privacy="public"]');
    await until(`!document.querySelector('${strip} [data-photo-private]')`,'public filmstrip has no lock');
    for(const photo of [tile,raw])if((await api('library/photos/'+photo.id)).private)throw Error('Make public did not update both variants');
    await click('[data-close-viewer]');
    await until(`!!document.querySelector('.photo-button[data-photo-id="${tile.id}"] img')&&!document.querySelector('.browse-status')`,'refreshed public grid before keyboard menu');
    const otherID=await evaluate(`[...document.querySelectorAll('.photo-button')].find(button=>button.dataset.photoId!==${JSON.stringify(tile.id)}).dataset.photoId`);
    const other=page.items.find(photo=>photo.id===otherID);
    if(!other)throw Error('Missing second bulk-privacy fixture');
    await click(`.photo-button[data-photo-id="${tile.id}"]`);
    await click(`.photo-button[data-photo-id="${other.id}"]`,1,4);
    await until(`document.querySelector('[data-selection-count]')?.dataset.selectionCount==='2'`,'two-picture privacy selection');
    await checkPrivacyIcons('.selection-actions');
    await rightClick(`.photo-button[data-photo-id="${tile.id}"]`);
    await click('[data-photo-menu-visibility]');
    if(!await evaluate(`document.querySelector('[data-photo-privacy="private"]').textContent.includes('2 selected')`))throw Error('Bulk privacy menu does not disclose its selection scope');
    await click('[data-photo-privacy="private"]');
    await until(`!!document.querySelector('.photo-button[data-photo-id="${tile.id}"] [data-photo-private]')`,'bulk privacy response');
    for(const photo of [tile,raw,other])if(!(await api('library/photos/'+photo.id)).private)throw Error('Bulk privacy left a selected picture or JPEG/ORF variant public');
    await click('.selection-actions button');
    await until(`document.querySelector('.production-viewer')?.dataset.previewState==='ready'`,'selected pictures in filmstrip');
    await rightClick(strip);
    await click('[data-photo-menu-visibility]');
    await click('[data-photo-privacy="public"]');
    await until(`!document.querySelector('${strip} [data-photo-private]')`,'bulk public response');
    for(const photo of [tile,raw,other])if((await api('library/photos/'+photo.id)).private)throw Error('Bulk Make public left a selected picture or variant private');
    await click('[data-close-viewer]');
    await until(`!!document.querySelector('.photo-button[data-photo-id="${tile.id}"] img')&&!document.querySelector('.browse-status')`,'restored bulk pictures');
    await click('[data-selection-privacy="private"]');
    await until(`!!document.querySelector('.photo-button[data-photo-id="${tile.id}"] [data-photo-private]')`,'selection-bar private response');
    for(const photo of [tile,raw,other])if(!(await api('library/photos/'+photo.id)).private)throw Error('Selection-bar privacy left a selected picture public');
    await until(`!!document.querySelector('.photo-button[data-photo-id="${tile.id}"]')&&!document.querySelector('.browse-status')`,'bulk selection-bar refresh');
    await click('[data-selection-privacy="public"]');
    await until(`!!document.querySelector('.photo-button[data-photo-id="${tile.id}"]')&&!document.querySelector('.photo-button[data-photo-id="${tile.id}"] [data-photo-private]')`,'selection-bar public response');
    for(const photo of [tile,raw,other])if((await api('library/photos/'+photo.id)).private)throw Error('Selection-bar Make public left a selected picture private');
    await click('[data-clear-photo-selection]');
    await evaluate(`document.querySelector('.photo-button[data-photo-id="${tile.id}"]').focus()`);
    await key('F10','F10',121,8);
    await until('!!document.querySelector(\'[role="menu"][aria-label="Photo actions"]\')','keyboard photo menu');
    await key('Escape','Escape',27);
    if(!await evaluate(`!document.querySelector('[role="menu"][aria-label="Photo actions"]')&&document.activeElement?.dataset.photoId===${JSON.stringify(tile.id)}`))throw Error('Escape did not restore thumbnail focus');

    // Keep a second, read-only browser open while the owner revokes visibility.
    const {browserContextId}=await call('Target.createBrowserContext');
    try{
      const {targetId}=await call('Target.createTarget',{url:fixture.url,browserContextId});
      const peer=await call('Target.attachToTarget',{targetId,flatten:true});
      async function peerEvaluate(expression){
        const result=await call('Runtime.evaluate',{expression,awaitPromise:true,returnByValue:true},peer.sessionId);
        if(result.exceptionDetails)throw Error(result.result?.description??'Peer privacy assertion failed');
        return result.result.value;
      }
      async function peerUntil(expression){
        const deadline=Date.now()+15000;
        while(!await peerEvaluate(expression)){
          if(Date.now()>deadline)throw Error('Live non-owner privacy invalidation timed out');
          await new Promise(resolve=>setTimeout(resolve,50));
        }
      }
      const viewer=fixture.navigationAccounts.find(account=>account.role==='viewer');
      await peerUntil(`!!document.querySelector('[data-password-sign-in]')`);
      await peerEvaluate(`document.querySelector('[data-password-sign-in]').click()`);
      await peerUntil(`!!document.querySelector('input[autocomplete="username"]')`);
      await peerEvaluate(`(()=>{
        const name=document.querySelector('input[autocomplete="username"]'),password=document.querySelector('input[autocomplete="current-password"]');
        name.value=${JSON.stringify(viewer.username)};name.dispatchEvent(new Event('input',{bubbles:true}));
        password.value=${JSON.stringify(viewer.password)};password.dispatchEvent(new Event('input',{bubbles:true}));
        name.closest('form').requestSubmit();
      })()`);
      await peerUntil(`!!document.querySelector('.photo-button[data-photo-id="${tile.id}"] img')`);
      await peerEvaluate(`document.querySelector('.photo-button[data-photo-id="${tile.id}"]').dispatchEvent(new MouseEvent('dblclick',{bubbles:true}))`);
      await peerUntil(`document.querySelector('.production-viewer')?.dataset.previewState==='ready'`);
      const current=await Promise.all([tile,raw].map(photo=>api('library/photos/'+photo.id)));
      await api('library/photos/privacy',{photos:current.map(({id,revision})=>({id,revision})),private:true});
      await peerUntil(`!document.querySelector('.production-viewer')&&!document.querySelector('.photo-button[data-photo-id="${tile.id}"]')&&document.body.innerText.includes('242 matching photos')`);
    }finally{await call('Target.disposeBrowserContext',{browserContextId})}
    console.log('PHOTO_PRIVACY '+JSON.stringify({role,jpeg:tile.id,raw:raw.id,liveInvalidation:true}));
    return {tile,raw,publicPhoto,total:page.total};
  }
  if(!known)throw Error('Missing owner-created privacy fixture');
  const {tile,raw,publicPhoto,total}=known;
  await until(`document.body.innerText.includes('${total-1} matching photos')&&!document.querySelector('.browse-status')`,'private pictures excluded from non-owner overview');
  const page=await api('library/browse?coalesce=true');
  if(page.total!==total-1||page.items.some(photo=>[photo,...photo.variants].some(member=>[tile.id,raw.id].includes(member.id))))throw Error('Non-owner browse leaked a private variant');
  for(const photo of [tile,raw]){
    const paths=[
      'library/photos/'+photo.id,'library/photos/'+photo.id+'/files','library/photos/'+photo.id+'/metadata',
      'library/photos/'+photo.id+'/tags','library/photos/'+photo.id+'/pairs',
      'annotations/photos/'+photo.id,'editions/photos/'+photo.id,'people/photos/'+photo.id,
      ...['thumbnail','preview','original'].map(kind=>'media/files/'+photo.fileId+'/'+kind+'?revision='+encodeURIComponent(photo.sourceRevision)),
    ];
    for(const path of paths){
      const status=await evaluate(`fetch('/api/v1/'+${JSON.stringify(path)}).then(response=>response.status)`);
      if(![403,404].includes(status))throw Error(role+' could access private route '+path+' HTTP '+status);
    }
  }
  const mutation=await evaluate(`(async()=>{
    const {csrf}=await fetch('/api/v1/session').then(response=>response.json());
    return (await fetch('/api/v1/library/photos/privacy',{method:'POST',headers:{'Content-Type':'application/json','X-Piclib-CSRF':csrf},body:${JSON.stringify(JSON.stringify({photos:[{id:publicPhoto.id,revision:publicPhoto.revision}],private:true}))}})).status;
  })()`);
  if(mutation!==403)throw Error(role+' could change picture privacy');
  await input('.global-search input','two.jpg');
  const opener=`.photo-button[data-photo-id="${publicPhoto.id}"]`;
  await until(`!!document.querySelector('${opener}')`,'public picture remains available');
  if(role==='editor'){
    await rightClick(opener);
    if(!await evaluate(`!!document.querySelector('[data-photo-menu-labels]')&&!document.querySelector('[data-photo-menu-visibility]')`))throw Error('Editor menu did not limit actions to labels');
    const tag=await api('tags',{label:'Browser context label'});
    await click('[data-photo-menu-labels]');
    await input('[data-context-label-search]',tag.label);
    const row=`[data-context-label="${tag.id}"][aria-disabled="false"]`;
    for(const assigned of [false,true]){
      await until(`!!document.querySelector('${row}[aria-checked="${assigned}"]')`,'context label membership');
      await click(row);
      await until(`!!document.querySelector('${row}[aria-checked="${!assigned}"]')`,'context label change');
      const metadata=await api('library/photos/'+publicPhoto.id+'/metadata');
      if(metadata.tags.includes(tag.label)===assigned)throw Error('Context label toggle was not persisted');
    }
    await key('Escape','Escape',27);
    await key('Escape','Escape',27);
  }else if(!await evaluate(`(()=>{
      const event=new MouseEvent('contextmenu',{bubbles:true,cancelable:true});
      document.querySelector('${opener}').dispatchEvent(event);
      return !event.defaultPrevented&&!document.querySelector('[role="menu"][aria-label="Photo actions"]');
    })()`))throw Error('Viewer received photo editing actions');
  await click(opener,2);
  await until(`document.querySelector('.production-viewer')?.dataset.previewState==='ready'`,'public picture remains viewable');
  if(await evaluate(`!!document.querySelector('[data-viewer-privacy]')||!!document.querySelector('[data-photo-private]')`))throw Error('Non-owner received a privacy control or private filmstrip member');
  if(role==='editor'){
    const metadata=await api('library/photos/'+publicPhoto.id+'/metadata');
    await api('library/photos/'+publicPhoto.id+'/metadata',{expectedRevision:metadata.revision,expectedPolicyRevision:metadata.policyRevision,description:'Public picture edited while private photos exist'});
  }
  console.log('PHOTO_PRIVACY '+JSON.stringify({role,hiddenVariants:2,publicBrowsing:true}));
  return known;
}
