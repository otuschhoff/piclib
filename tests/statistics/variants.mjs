import {browserControls,checkThumbnailCaptions} from './controls.mjs';

export async function checkPhotoVariants({call,evaluate,until,nextEvent,sessionId,role,root,traffic}){
  const {click,input}=browserControls({call,evaluate,sessionId});
  await call('Page.enable',{},sessionId);
  await call('Emulation.setDeviceMetricsOverride',{width:1440,height:1000,deviceScaleFactor:1,mobile:false},sessionId);
  async function api(path,body){
    return evaluate(`(async()=>{
      const {csrf}=await fetch('/api/v1/session').then(response=>response.json());
      const response=await fetch('/api/v1/'+${JSON.stringify(path)},{method:${JSON.stringify(body?'POST':'GET')},headers:{'Content-Type':'application/json','X-Piclib-CSRF':csrf},${body?'body:'+JSON.stringify(JSON.stringify(body)):''}});
      if(!response.ok)throw Error('Variant fixture request failed: '+${JSON.stringify(path)}+' HTTP '+response.status);
      return response.json();
    })()`);
  }
  if(role==='owner'){
    const scan=await api('scans/start',{rootId:root,requestKey:'display-variants-cross-source'});
    await until(`fetch('/api/v1/scans').then(response=>response.json()).then(data=>{const scan=data.scans.find(scan=>scan.id===${JSON.stringify(scan.id)});if(scan&&['failed','completed_with_errors'].includes(scan.state))throw Error('Variant fixture scan failed');return scan?.state==='completed'&&scan.cataloged===241})`,'licensed cross-source RAW fixture scan',30000);
    const all=await api('library/browse?q=one.&sort=name&direction=asc');
    if(all.items.length!==2)throw Error('Expected independent JPEG and licensed ORF records');
    for(const photo of all.items){
      const metadata=await api('library/photos/'+photo.id+'/metadata');
      await api('library/photos/'+photo.id+'/metadata',{
        expectedRevision:metadata.revision,expectedPolicyRevision:metadata.policyRevision,
        date:{original:'2020-01-02T03:04:05',local:'2020-01-02T03:04:05',precision:'second',offsetMinutes:0,zone:'',ambiguity:''},
      });
    }
  }
  const grouped=await api('library/browse?coalesce=true&sort=date&direction=desc');
  const tile=grouped.items.find(photo=>photo.coalesced);
  if(grouped.total!==243||!tile||tile.format!=='jpeg'||tile.variants.length!==2)throw Error('Display association or count is incorrect');
  const raw=tile.variants.find(photo=>photo.format==='orf');
  if(!raw||raw.rootId===tile.rootId||raw.id===tile.id)throw Error('Cross-source independent RAW identity missing');
  await until(`document.body.innerText.includes('243 matching photos')&&!!document.querySelector('.photo-button[data-photo-id="${tile.id}"] img')&&!document.querySelector('.browse-status')`,'JPEG-preferred combined tile');
  const opener='.photo-button[data-photo-id="'+tile.id+'"]';
  const caption=await evaluate(`(()=>{
    const button=document.querySelector(${JSON.stringify(opener)});
    return {name:button.querySelector('.photo-title').textContent,type:button.querySelector('.photo-type').textContent,title:button.title};
  })()`);
  if(caption.name!=='one'||caption.type!=='JPEG+ORF'||!caption.title.includes('one.jpg'))throw Error('Combined caption does not preserve filename/type/full-name tooltip');
  await checkThumbnailCaptions(evaluate);
  if(!traffic.some(request=>request.path==='/api/v1/media/files/'+tile.fileId+'/thumbnail'&&request.status===200))throw Error('JPEG did not supply the combined thumbnail');
  if(role!=='owner'&&traffic.some(request=>request.path==='/api/v1/media/files/'+raw.fileId+'/thumbnail'))throw Error('Combined tile fetched the RAW thumbnail instead of the JPEG');
  await click(opener,2);
  const ready=id=>`document.querySelector('.production-viewer')?.dataset.viewerFile===${JSON.stringify(id)}&&document.querySelector('.production-viewer')?.dataset.previewState==='ready'`;
  await until(ready(tile.fileId),'JPEG default preview');
  const strip=await evaluate('[...document.querySelectorAll("[data-viewer-thumbnail]")].map(button=>button.dataset.viewerThumbnail)');
  await click('[data-viewer-variant="orf"]');
  await until(ready(raw.fileId),'actual licensed ORF preview');
  if(!await evaluate(`document.querySelector('.production-viewer').dataset.viewerPhoto===${JSON.stringify(raw.id)}&&document.querySelector('[data-photo-overview]').textContent.includes('one.ORF')&&document.querySelector('.viewer-inspector a[download]').getAttribute('href').includes('/files/'+${JSON.stringify(raw.fileId)}+'/original')`))throw Error('RAW preview did not switch inspector/download identities');
  if(JSON.stringify(await evaluate('[...document.querySelectorAll("[data-viewer-thumbnail]")].map(button=>button.dataset.viewerThumbnail)'))!==JSON.stringify(strip))throw Error('Switching variants changed the filmstrip');
  if(!await evaluate(`document.querySelector('[data-viewer-thumbnail="${tile.id}"]').getAttribute('aria-pressed')==='true'&&!document.querySelector('[data-viewer-thumbnail="${raw.id}"]')`))throw Error('RAW added a phantom navigation stop');
  await input('[data-viewer-search]','one.ORF');
  await until(`document.body.innerText.includes('1 matching photos')&&!!document.querySelector('.photo-button[data-photo-id="${raw.id}"]')&&!document.querySelector('.browse-status')`,'background filter exposes only the active RAW variant');
  if(!await evaluate(ready(raw.fileId))||JSON.stringify(await evaluate('[...document.querySelectorAll("[data-viewer-thumbnail]")].map(button=>button.dataset.viewerThumbnail)'))!==JSON.stringify(strip))throw Error('Filtered RAW refresh changed the active source or opening filmstrip identity');
  await input('[data-viewer-search]','');
  await until(`document.body.innerText.includes('243 matching photos')&&!document.querySelector('.browse-status')`,'restored combined overview behind RAW viewer');
  if(role!=='viewer'){
    await click('.comments-panel>summary');
    await click('[data-comment-source]');
    await input('.comments-panel textarea','Unsaved '+role+' RAW draft');
    for(const accept of [false,true]){
      const opening=nextEvent('Page.javascriptDialogOpening',sessionId),clicked=click('[data-viewer-variant="jpeg"]');
      const dialog=await opening;
      if(dialog.type!=='confirm')throw Error('Variant switch did not guard the draft');
      await call('Page.handleJavaScriptDialog',{accept},sessionId);
      await clicked;
      if(!accept&&!await evaluate(`document.querySelector('.production-viewer').dataset.viewerFile===${JSON.stringify(raw.fileId)}&&document.querySelector('.comments-panel textarea').value===${JSON.stringify('Unsaved '+role+' RAW draft')}`))throw Error('Canceled switch lost the RAW source/draft');
    }
  }else await click('[data-viewer-variant="jpeg"]');
  await until(ready(tile.fileId),'return to JPEG exact source');
  await click('[data-viewer-next]');
  await until(`document.querySelector('.production-viewer')?.dataset.viewerPhoto!==${JSON.stringify(tile.id)}&&document.querySelector('.production-viewer')?.dataset.previewState==='ready'`,'next distinct picture');
  await click('[data-viewer-previous]');
  await until(ready(tile.fileId),'previous returns to JPEG tile, not a second RAW stop');
  await click('[data-close-viewer]');
  await click('[data-toggle-filters]');
  await click('[data-advanced-filters]');
  await browserControls({call,evaluate,sessionId}).filterSection('files');
  await browserControls({call,evaluate,sessionId}).select('[data-format-filter]','orf');
  await until(`document.body.innerText.includes('1 matching photos')&&!!document.querySelector('.photo-button[data-photo-id="${raw.id}"]')&&!document.querySelector('.browse-status')`,'RAW-only filtered standalone tile');
  if(!await evaluate(`document.querySelector('.photo-title').textContent==='one'&&document.querySelector('.photo-type').textContent==='ORF'`))throw Error('Format filter retained a combined caption');
  console.log('PHOTO_VARIANTS '+JSON.stringify({role,jpeg:tile.id,raw:raw.id,tiles:grouped.total,filmstrip:strip.length}));
}
