import {browserControls,checkIconButtons} from './controls.mjs';

export async function checkPhotoViewer({call,evaluate,until,nextEvent,sessionId,role,traffic,withOSMTiles}){
  const {click,input,key,escape,select}=browserControls({call,evaluate,sessionId});
  await call('Page.enable',{},sessionId);
  await call('Emulation.setDeviceMetricsOverride',{width:1440,height:900,deviceScaleFactor:1,mobile:false},sessionId);
  await call('Network.setCacheDisabled',{cacheDisabled:true},sessionId);
  async function api(path,body,expected=0){
    return evaluate(`(async()=>{
      const {csrf}=await fetch('/api/v1/session').then(response=>response.json());
      const response=await fetch('/api/v1/'+${JSON.stringify(path)},{method:${JSON.stringify(body?'POST':'GET')},headers:{'Content-Type':'application/json','X-Piclib-CSRF':csrf},${body?'body:'+JSON.stringify(JSON.stringify(body)):''}});
      if(${expected?`response.status!==${expected}`:'!response.ok'})throw Error('Viewer fixture request failed: '+${JSON.stringify(path)}+' HTTP '+response.status);
      return ${expected?'response.status':'response.json()'};
    })()`);
  }
  async function confirmation(action,accept){
    const opening=nextEvent('Page.javascriptDialogOpening',sessionId);
    const clicked=click(action);
    const dialog=await opening;
    if(dialog.type!=='confirm')throw Error('Expected an explicit discard confirmation');
    await call('Page.handleJavaScriptDialog',{accept},sessionId);
    await clicked;
  }
  async function disclosure(selector){
    if(!await evaluate(`document.querySelector(${JSON.stringify(selector)}).open`))await click(selector+'>summary');
  }
  if(role==='owner'){
    const sidebar='.library-sidebar';
    const geometry=`(()=>{const sidebar=document.querySelector('${sidebar}');if(!sidebar)return null;const sources=sidebar.querySelector('[data-open-tools]').getBoundingClientRect();const duplicates=sidebar.querySelector('[data-open-duplicates]').getBoundingClientRect();return {size:sources.height,spacing:duplicates.top-sources.bottom}})()`;
    await click('[data-open-settings]');
    await click('[data-settings-tab="appearance"]');
    await select('[data-sidebar-item-size]','44');
    await select('[data-sidebar-item-spacing]','6');
    await until(`JSON.stringify(${geometry})==='{"size":44,"spacing":6}'`,'appearance updates actual sidebar row size and spacing');
    await call('Page.reload',{},sessionId);
    await until(`!!document.querySelector('${sidebar}')`,'library after appearance reload');
    await until(`JSON.stringify(${geometry})==='{"size":44,"spacing":6}'`,'appearance survives browser reload');
    await click('[data-open-settings]');
    await click('[data-settings-tab="appearance"]');
    await click('[data-reset-sidebar-appearance]');
    await until(`JSON.stringify(${geometry})==='{"size":32,"spacing":2}'`,'reset appearance restores compact defaults');
    await click('[data-close-settings]');
    const divider='[aria-label="Resize library sidebar"]';
    await click(divider);await key('Home','Home',36);
    await until(`document.querySelector('${sidebar}').offsetWidth===164`,'sidebar at minimum width');
    const headerLayout=`(()=>{
      const sidebar=document.querySelector('${sidebar}'), labels=sidebar.querySelector('[data-sidebar-section="labels"]');
      const group=labels.querySelector('[aria-label="Label order"]'), [first,last]=group.querySelectorAll('button');
      const a=first.getBoundingClientRect(), b=last.getBoundingClientRect();
      const heading=labels.querySelector('.section-toggle');
      const title=heading.querySelector('span').getBoundingClientRect(), order=group.getBoundingClientRect();
      const labelAdd=labels.querySelector('[data-create-sidebar-label]').getBoundingClientRect();
      const albumAdd=sidebar.querySelector('[data-create-album]').getBoundingClientRect();
      const albumTitle=sidebar.querySelector('[data-sidebar-section="albums"] .section-toggle span').getBoundingClientRect();
      const allPhotos=sidebar.querySelector('.albums-panel > .sidebar-nav-row span').getBoundingClientRect();
      const edge=sidebar.getBoundingClientRect().left;
      return {overflow:sidebar.scrollWidth-sidebar.clientWidth,topDelta:a.top-b.top,gap:b.left-a.right,
        groupOverhang:order.right-sidebar.getBoundingClientRect().right,sortHeight:a.height,
        headingHeight:heading.getBoundingClientRect().height,headingGap:Math.max(order.left-title.right,order.top-title.bottom),
        titleInset:title.left-edge,albumInset:albumTitle.left-edge,rowInset:allPhotos.left-edge,
        plusDelta:labelAdd.left-albumAdd.left,plusRightDelta:labelAdd.right-albumAdd.right,sortToPlus:labelAdd.left-order.right};
    })()`;
    const narrow=await evaluate(headerLayout);
    if(narrow.overflow>0||narrow.topDelta!==0||Math.abs(narrow.gap)>1||narrow.groupOverhang>0||narrow.headingHeight>32||narrow.sortHeight!==24||narrow.headingGap<6)throw Error('Label controls clipped, crowded or too tall at the minimum sidebar width: '+JSON.stringify(narrow));
    for(let i=0;i<4;i++)await key('ArrowRight','ArrowRight',39);
    await until(`document.querySelector('${sidebar}').offsetWidth===204`,'sidebar at default width');
    for(const layout of [narrow,await evaluate(headerLayout)]){
      if(layout.titleInset>6||layout.albumInset!==layout.titleInset||layout.rowInset>24||Math.abs(layout.plusDelta)>.5||Math.abs(layout.plusRightDelta)>.5||layout.sortToPlus<6)throw Error('Sidebar text is inset or create buttons are misaligned: '+JSON.stringify(layout));
    }
  }
  if(role!=='viewer'){
    const add='[data-create-sidebar-label]',name=role+' sidebar label';
    const section='[data-sidebar-section="labels"] .section-toggle';
    await click(section);
    await click(add);
    await until('document.activeElement?.matches("[data-sidebar-label-name]")','new label dialog focuses the name field');
    await input('[data-sidebar-label-name]',name);
    await escape();
    await until(`!document.querySelector('[data-create-label-dialog]').open&&document.activeElement?.matches('${add}')`,'cancel returns focus to the Labels plus');
    await click(add);
    if(await evaluate('document.querySelector("[data-sidebar-label-name]").value'))throw Error('Cancelled label draft was retained');
    await input('[data-sidebar-label-name]',name);
    await click('[data-save-sidebar-label]');
    await until(`!!document.querySelector('[data-sidebar-label][title="${name}"][aria-pressed="false"]:enabled')`,'sidebar shows new label without applying a filter');
    if(await evaluate('document.querySelector("[data-create-label-dialog]").open'))throw Error('Successful label creation left the dialog open');
  }else if(await evaluate('!!document.querySelector("[data-create-sidebar-label]")'))throw Error('Viewer received sidebar label creation controls');
  const browse=await api('library/browse?sort=name&direction=asc');
  if(role==='owner'){
    const photos=browse.items.slice(0,2);
    const editions=await Promise.all(photos.map(photo=>api('editions/photos/'+photo.id)));
    const versions=editions.flatMap(result=>result.editions);
    const command={photos:photos.map(photo=>photo.id),retained:photos[0].id,metadataPhoto:photos[0].id,preferred:editions[0].photo.preferredVersion,order:versions.map(version=>version.id),titles:versions.map(version=>({id:version.id,title:version.title})),expectedCatalogRevision:'',confirm:false};
    const preview=await api('editions/group/preview',command);
    await api('editions/group/apply',{...command,expectedCatalogRevision:preview.catalogRevision,confirm:true});
  }
  const current=await api('library/browse?sort=name&direction=asc');
  const candidates=await Promise.all(current.items.map(async photo=>({photo,files:(await api('library/photos/'+photo.id+'/files')).files})));
  const target=candidates.find(candidate=>candidate.files.length===2);
  if(!target||current.total!==2)throw Error('Owned two-source version fixture is not available');
  const {photo,files}=target;
  const search='header.application-bar input[type=search]';
  await input(search,'jpg');
  await until('document.body.innerText.includes("2 matching photos")&&!document.querySelector(".browse-status")','scoped viewer library');
  if(role!=='viewer'){
    const command={id:'',parentId:'',kind:'manual',name:role+' removal test',description:'',rule:{search:'',format:'',year:'',minRating:null},position:0,expectedRevision:'',action:'save',photos:[]};
    const album=await api('albums',command);
    await api('albums',{...command,id:album.id,expectedRevision:album.revision,action:'add',photos:[photo.id]});
    const savedAlbum=(await api('albums')).albums.find(a=>a.id===album.id);
    const row=`[data-album-id="${album.id}"]`,remove='.album-dialog [data-remove-album]';
    await until(`document.querySelector('${row}')?.dataset.albumRevision===${JSON.stringify(savedAlbum.revision)}`,'current temporary album in navigation');
    await click(row);
    await click(`[data-album-options="${album.id}"]`);
    await click(remove);
    await click('.album-dialog [data-cancel-removal]');
    if(!(await api('albums')).albums.some(a=>a.id===album.id))throw Error('Cancel removed the album');
    await click(remove);
    await click('.album-dialog [data-confirm-removal]');
    await until(`!document.querySelector('${row}')&&!document.querySelector('.album-dialog').open`,'album removed from navigation');
    if((await api('albums')).albums.some(a=>a.id===album.id))throw Error('Album removal did not persist');
    await until('document.body.innerText.includes("2 matching photos")&&!document.querySelector(".browse-status")','removing active album returns to its unchanged photo library');
  }
  const opener='.photo-button[data-photo-id="'+photo.id+'"]';
  const neighbor=current.items.find(item=>item.id!==photo.id);
  await until(`!!document.querySelector('${opener}')`,'target photo rendered after refreshing the grid');
  await click(opener);
  const before=await evaluate('({top:document.querySelector(".grid-viewport").scrollTop,selection:document.querySelector("[data-selection-count]").dataset.selectionCount})');
  const openingTraffic=traffic.length;
  await click(opener,2);
  const ready='document.querySelector(".production-viewer")?.dataset.previewState==="ready"';
  await until(ready,'exact source preview');
  await checkIconButtons(evaluate,'.production-viewer');
  const toolbarAligned=`(()=>{
    const row=document.querySelector('.viewer-controls');
    const buttons=[...row.querySelectorAll('button')];
    return buttons.length===${role==='viewer'?5:8}&&buttons.every(button=>Math.abs(button.getBoundingClientRect().top-buttons[0].getBoundingClientRect().top)<1);
  })()`;
  const headerAligned=`(()=>{
    const header=document.querySelector('.viewer-header');
    const tools=header.querySelectorAll('.viewer-controls button');
    const search=header.querySelector('.viewer-search').getBoundingClientRect();
    const actions=header.querySelector('.viewer-header-actions');
    const right=actions.getBoundingClientRect();
    const buttons=[...actions.querySelectorAll('button')];
    const compact=buttons.filter(button=>button.matches('[data-viewer-privacy],[data-catalog-change]'));
    return right.left>=search.right&&right.right<=header.getBoundingClientRect().right
      &&[...tools,...buttons].every(button=>Math.abs(button.getBoundingClientRect().top-tools[0].getBoundingClientRect().top)<1)
      &&compact.length===${role==='owner'?3:role==='editor'?2:0}
      &&compact.every(button=>button.textContent.trim()===''&&button.getAttribute('aria-label')&&button.title&&button.querySelector('svg'));
  })()`;
  const fillsWindow=`(()=>{
    const viewer=document.querySelector('.production-viewer[open]');
    const rect=viewer.getBoundingClientRect();
    return Math.max(Math.abs(rect.top),Math.abs(rect.left),Math.abs(rect.right-innerWidth),Math.abs(rect.bottom-innerHeight))<=1
      &&document.fullscreenElement===null;
  })()`;
  if(!await evaluate(toolbarAligned))throw Error('Viewer controls did not share one row');
  if(!await evaluate(headerAligned))throw Error('Viewer toolbar and compact right actions are not aligned in the header');
  if(!await evaluate(fillsWindow))throw Error('Photo viewer does not fill the app window');
  await call('Emulation.setDeviceMetricsOverride',{width:1920,height:1080,deviceScaleFactor:1,mobile:false},sessionId);
  if(!await evaluate(fillsWindow))throw Error('Photo viewer is capped on a wide window');
  await call('Emulation.setDeviceMetricsOverride',{width:390,height:900,deviceScaleFactor:1,mobile:false},sessionId);
  if(!await evaluate(toolbarAligned))throw Error('Viewer controls wrapped on a narrow screen');
  if(!await evaluate(fillsWindow))throw Error('Photo viewer does not fill the narrow app window');
  await call('Emulation.setDeviceMetricsOverride',{width:1440,height:900,deviceScaleFactor:1,mobile:false},sessionId);
  const warmed=()=>traffic.slice(openingTraffic).some(entry=>entry.path===`/api/v1/media/files/${neighbor.fileId}/preview`&&entry.status===200);
  for(let i=0;i<80&&!warmed();i++)await new Promise(resolve=>setTimeout(resolve,100));
  if(!warmed()||traffic.slice(openingTraffic).some(entry=>entry.path.endsWith('/original')))throw Error('Viewer did not warm the neighbor preview without downloading originals');
  if(!await evaluate(`(()=>{
    const controls={'[data-close-viewer]':'Close viewer','[data-viewer-info]':'Toggle photo information','[data-viewer-previous]':'Previous photo','[data-viewer-next]':'Next photo','[data-viewer-zoom="out"]':'Zoom out','[data-viewer-zoom="in"]':'Zoom in','[data-viewer-zoom="fit"]':'Fit preview'};
    return Object.entries(controls).every(([selector,label])=>document.querySelector(selector)?.getAttribute('aria-label')===label);
  })()`))throw Error('Icon-only viewer controls lost their accessible names');
  const openingStrip=await evaluate('[...document.querySelectorAll("[data-viewer-thumbnail]")].map(button=>button.dataset.viewerThumbnail)');
  await until('document.querySelector("[data-photo-overview]").textContent.includes("Unknown capture date")','authoritative common photo information');
  if(!await evaluate('!document.querySelector("[data-viewer-advanced]").open&&!document.querySelector(".viewer-inspector").innerText.split(/\\s+/).includes('+JSON.stringify(photo.id)+')'))throw Error('Default inspector exposes administrative identity instead of common information');
  if(role==='viewer'){
    if(await evaluate('!!document.querySelector("[data-photo-location-edit]")'))throw Error('Viewer role received a location edit control');
  }else await withOSMTiles(async (tiles,setTileFailure)=>{
    const metadataPath='library/photos/'+photo.id+'/metadata';
    const oldLocation=(await api(metadataPath)).location;
    const [city,latitude,longitude]=oldLocation?.place?.includes('Ludwigsburg')?['Paris',48.86,2.35]:['Ludwigsburg',48.89731,9.19161];
    const placeResult=`[...document.querySelectorAll("[data-photo-location-result]")].find(b=>b.textContent.includes(${JSON.stringify(city)}))`;
    await until('!!document.querySelector("[data-photo-location-edit]:enabled")','photo location edit available');
    await click('[data-photo-location-edit]');
    await until('!!document.querySelector("[data-photo-location][open]")','photo location map opens independently');
    const tileLoaded=zoom=>`[...document.querySelectorAll('[data-photo-location] .osm-tiles img')].some(image=>image.naturalWidth>0&&new URL(image.src).pathname.startsWith('/${zoom}/'))`;
    await until(`document.querySelector('[data-osm-streets][aria-pressed=true]')&&(${tileLoaded(oldLocation?.latitude!=null?14:1)})`,'OpenStreetMap loads by default');
    await input('[data-photo-location-search]',city);
    await until(`!!(${placeResult})`,'offline place search result');
    await evaluate(`(${placeResult}).click()`);
    await until(tileLoaded(14),'OpenStreetMap loads street tiles for the selected city');
    if(!tiles.length||tiles.some(({url,headers})=>!/^https:\/\/tile\.openstreetmap\.org\/\d+\/\d+\/\d+\.png$/.test(url)||
      !/^http:\/\/127\.0\.0\.1:\d+\/$/.test(headers.referer)||headers.cookie))throw Error('Unexpected OpenStreetMap request URL, referrer or credentials');
    if(!await evaluate(`!!document.querySelector('[data-photo-location] a[href="https://www.openstreetmap.org/copyright"]')?.getClientRects().length`))throw Error('OpenStreetMap attribution is not visible');
    const map='[data-photo-location] svg[role="button"]';
    const coordinates='[...document.querySelectorAll("[data-photo-location] input[type=number]")].map(input=>input.value).join(",")';
    const selectedCoordinates=await evaluate(coordinates);
    const pinX=`document.querySelector('[data-map-pin]').transform.baseVal.getItem(0).matrix.e`;
    const markerAboveTiles=`(()=>{
      const marker=document.querySelector('[data-map-pin] path'),tiles=document.querySelector('.osm-tiles');
      const {width,height}=marker.getBoundingClientRect();
      return width>=22&&height>=30&&
        Number(getComputedStyle(marker.ownerSVGElement).zIndex)>Number(getComputedStyle(tiles).zIndex);
    })()`;
    if(!await evaluate(markerAboveTiles))throw Error('The location marker is not visible above the street tiles');
    const pointer=await evaluate(`(()=>{
      const {x,y,width,height}=document.querySelector('${map}').getBoundingClientRect();
      return {x:Math.round(x+width/2+64),y:Math.round(y+height/2)};
    })()`);
    const startingPinX=await evaluate(pinX);
    await call('Input.dispatchMouseEvent',{type:'mouseWheel',...pointer,deltaX:0,deltaY:-100},sessionId);
    await until(tileLoaded(15),'wheel zoom requests the next tile level');
    if(Math.abs(await evaluate(pinX)-startingPinX+64)>1)throw Error('Map wheel zoom did not anchor to the pointer');
    await call('Input.dispatchMouseEvent',{type:'mousePressed',...pointer,button:'left',clickCount:1},sessionId);
    await call('Input.dispatchMouseEvent',{type:'mouseMoved',x:pointer.x+80,y:pointer.y,buttons:1},sessionId);
    await until(`Math.abs((${pinX})-${startingPinX+16})<1`,'pointer drag pans the map before release');
    await call('Input.dispatchMouseEvent',{type:'mouseReleased',x:pointer.x+80,y:pointer.y,button:'left',clickCount:1},sessionId);
    if(await evaluate(coordinates)!==selectedCoordinates)throw Error('Map zoom or drag changed the pin coordinates');
    for(const clickCount of [1,2]){
      await call('Input.dispatchMouseEvent',{type:'mousePressed',...pointer,button:'left',clickCount},sessionId);
      await call('Input.dispatchMouseEvent',{type:'mouseReleased',...pointer,button:'left',clickCount},sessionId);
    }
    await until(tileLoaded(16),'double-click zooms in again');
    await new Promise(resolve=>setTimeout(resolve,400));
    if(await evaluate(coordinates)!==selectedCoordinates)throw Error('Double-click zoom moved the pin');
    await call('Input.dispatchMouseEvent',{type:'mousePressed',...pointer,button:'left',clickCount:1},sessionId);
    await call('Input.dispatchMouseEvent',{type:'mouseReleased',...pointer,button:'left',clickCount:1},sessionId);
    await until(`${coordinates}!==${JSON.stringify(selectedCoordinates)}&&Math.abs((${pinX})-${startingPinX+64})<1`,'single click places a visible marker at the pointer');
    await evaluate(`document.querySelector(${JSON.stringify(map)}).focus()`);
    await key('-','Minus',189);
    await key('ArrowRight','ArrowRight',39);
    await key('Enter','Enter',13);
    await until(`${coordinates}!==${JSON.stringify(selectedCoordinates)}&&!!document.querySelector("[data-photo-location] svg circle")`,'map zoom, pan and center pin update the draft coordinates');
    await escape();
    await until('!document.querySelector("[data-photo-location][open]")&&!!document.querySelector(".production-viewer[open]")','closing the map does not close the viewer');
    if(JSON.stringify((await api(metadataPath)).location)!==JSON.stringify(oldLocation))throw Error('Cancelling the map changed the saved photo location');
    setTileFailure(true);
    await click('[data-photo-location-edit]');
    await until(`document.querySelector('[data-offline-map]')?.textContent.includes('OpenStreetMap tiles could not be reached')&&
      !document.querySelector('[data-photo-location] .osm-tiles img')`,'unreachable tiles trigger the offline fallback');
    await input('[data-photo-location-search]',city);
    await until(`!!(${placeResult})`,'offline place result after reopening map');
    await evaluate(`(${placeResult}).click()`);
    setTileFailure(false);
    await evaluate(`window.dispatchEvent(new Event('online'))`);
    await until(tileLoaded(14),'street map recovers after reconnecting');
    const preset=`Viewer fixture ${role} studio`;
    await click('[data-photo-location] details > summary');
    await input('[data-named-place-name]',preset);
    await click('[data-add-named-place]');
    await until(`document.querySelector('[data-named-places]').value===${JSON.stringify(preset)}`,'location preset is saved');
    if(JSON.stringify((await api(metadataPath)).location)!==JSON.stringify(oldLocation))throw Error('Saving a preset changed photo metadata');
    await escape();
    await until('!document.querySelector("[data-photo-location][open]")','close picker before reusing a preset');
    await click('[data-photo-location-edit]');
    await until(`!![...document.querySelector('[data-named-places]').options].find(option=>option.value===${JSON.stringify(preset)})`,'saved location is offered when reopening the picker');
    await select('[data-named-places]',preset);
    await click('[data-use-named-place]');
    await until('!!document.querySelector("[data-photo-location-save]:enabled")','selected place ready to save');
    await click('[data-photo-location-save]');
    await until('!document.querySelector("[data-photo-location][open]")','successful save closes the location picker');
    const location=(await api(metadataPath)).location;
    if(location?.place!==preset||Math.abs(location.latitude-latitude)>.2||Math.abs(location.longitude-longitude)>.2)throw Error('Preset name and coordinates did not persist on the photo');
    await until(`document.querySelector('[data-photo-location-label]')?.textContent===${JSON.stringify(preset)}`,'viewer shows the human-readable preset name');
    await evaluate('document.querySelector(".viewer-pan").focus()');
    console.log(JSON.stringify({scenario:'viewer-location',role,city,streets:true,pinSaved:true,namedPlace:preset}));
  });
  const rotationPath='library/files/'+photo.fileId+'/rotation';
  const rotationBefore=await api(rotationPath);
  if(role==='viewer'){
    if(await evaluate('!!document.querySelector("[data-viewer-rotate]")'))throw Error('Viewer role received rotation mutation controls');
    await api(rotationPath,{expectedRevision:rotationBefore.photoRevision,sourceRevision:rotationBefore.sourceRevision,clockwise:true},403);
  }else{
    await until('!!document.querySelector(\'[data-viewer-rotate="right"]:enabled\')','catalog rotation controls');
    const imageBefore=await evaluate('({src:document.querySelector(".viewer-image").src,width:document.querySelector(".viewer-image").naturalWidth,height:document.querySelector(".viewer-image").naturalHeight})');
    await click('[data-viewer-rotate="right"]');
    await until(`${ready}&&!document.querySelector('[data-viewer-rotate="left"]').disabled&&document.querySelector('.viewer-image').naturalHeight===${imageBefore.width}&&document.querySelector('.viewer-image').naturalWidth===${imageBefore.height}`,'saved clockwise rotation with refreshed preview geometry');
    const rotated=await api(rotationPath);
    if(rotated.sourceRevision===rotationBefore.sourceRevision||rotated.orientation===rotationBefore.orientation)throw Error('Rotation did not persist or invalidate derivative identity');
    if(!await evaluate('document.querySelector(".viewer-image").src!=='+JSON.stringify(imageBefore.src)))throw Error('Rotated photo retained its old preview URL');
    if(!await evaluate('document.querySelector("[data-viewer-commit-rotation]").disabled'))throw Error('Reference source bypassed managed-write approval');
    await until(`${ready}&&!document.querySelector('[data-viewer-rotate="left"]').disabled`,'inverse rotation available after catalog refresh');
    await click('[data-viewer-rotate="left"]');
    await until(`${ready}&&!document.querySelector('[data-viewer-rotate="right"]').disabled&&document.querySelector('.viewer-image').naturalWidth===${imageBefore.width}&&document.querySelector('.viewer-image').naturalHeight===${imageBefore.height}`,'counterclockwise rotation preserves original geometry');
    const restored=await api(rotationPath);
    if(restored.orientation!==rotationBefore.orientation)throw Error('Inverse rotation did not restore the catalog orientation');
  }
  const nextPhoto=neighbor;
  const forward=openingStrip.indexOf(nextPhoto.id)>openingStrip.indexOf(photo.id);
  const navigate=(towardsNeighbor)=>forward===towardsNeighbor?key('ArrowRight','ArrowRight',39):key('ArrowLeft','ArrowLeft',37);
  const centeredThumb=`(()=>{
    const strip=document.querySelector('.filmstrip'),thumb=strip.querySelector('[aria-pressed=true]');
    const a=strip.getBoundingClientRect(),b=thumb.getBoundingClientRect();
    return Math.abs(a.left+a.width/2-b.left-b.width/2)<=1;
  })()`;
  await until(centeredThumb,'active opening thumbnail centered in the filmstrip');
  if(!await evaluate(`!document.querySelector('.preview-scale')&&!document.querySelector('.viewer-zoom-level')&&document.querySelector('.viewer-inspector').lastElementChild?.textContent.includes('History')&&!document.querySelector('.viewer-inspector').textContent.includes('Catalog edits leave originals unchanged.')`))throw Error('Viewer retained obsolete text or placed History above another inspector block');
  await evaluate('window.__p253OldImage=document.querySelector(".viewer-image")');
  await call('Network.setBlockedURLs',{urls:['*/api/v1/media/files/'+nextPhoto.fileId+'/preview*']},sessionId);
  await navigate(true);
  await until('document.querySelector(".production-viewer").dataset.previewState==="error"','actual blocked source preview on first navigation');
  await until(centeredThumb,'active thumbnail remains centered after keyboard navigation');
  if(!await evaluate('[...document.querySelectorAll("[data-viewer-zoom]")].every(button=>button.disabled)'))throw Error('Unavailable preview exposes nonfunctional zoom actions');
  await evaluate('window.__p253OldImage.dispatchEvent(new Event("load"));window.__p253FailedImage=document.querySelector(".viewer-image")');
  if(!await evaluate(`document.querySelector(".production-viewer").dataset.viewerPhoto===${JSON.stringify(nextPhoto.id)}&&document.querySelector(".production-viewer").dataset.previewState==="error"&&document.querySelector(".viewer-image").style.visibility==="hidden"`))throw Error('Late image completion substituted a stale preview');
  await click('.filmstrip button[aria-pressed=true]');
  if(!await evaluate('document.querySelector(".production-viewer").dataset.previewState==="error"'))throw Error('Reselecting a failed source silently erased its error');
  await call('Network.setBlockedURLs',{urls:[]},sessionId);
  await click('[data-retry-preview]');
  await until(ready,'explicit preview retry');
  await evaluate('window.__p253FailedImage.dispatchEvent(new Event("error"));delete window.__p253OldImage;delete window.__p253FailedImage');
  if(!await evaluate(ready))throw Error('An obsolete retry event replaced the recovered preview');
  if(!await evaluate(`document.querySelector("[data-viewer-${forward?'next':'previous'}]").disabled`))throw Error('Viewer boundary did not disable the navigation control');
  await navigate(false);
  await until(`document.querySelector(".production-viewer").dataset.viewerPhoto===${JSON.stringify(photo.id)}&&${ready}`,'keyboard previous photo');
  await click(`[data-viewer-thumbnail="${nextPhoto.id}"]`);
  await until(`document.querySelector(".production-viewer").dataset.viewerPhoto===${JSON.stringify(nextPhoto.id)}&&${ready}&&${centeredThumb}`,'clicking a thumbnail opens and centers that photo');
  await click(`[data-viewer-thumbnail="${photo.id}"]`);
  await until(`document.querySelector(".production-viewer").dataset.viewerPhoto===${JSON.stringify(photo.id)}&&${ready}&&${centeredThumb}`,'return to the opening thumbnail');
  if(role==='owner'){
    const pointer=await evaluate(`(()=>{
      const {x,y,width,height}=document.querySelector('.viewer-pan').getBoundingClientRect();
      return {x:Math.round(x+width/2),y:Math.round(y+height/2)};
    })()`);
    const fit='!document.querySelector(".viewer-zoom-level")';
    const zoomed='parseInt(document.querySelector(".viewer-zoom-level")?.textContent)>100';
    await call('Input.dispatchMouseEvent',{type:'mouseWheel',...pointer,deltaX:0,deltaY:-100},sessionId);
    await until(zoomed,'wheel zooms the photo');
    await click('[data-viewer-zoom="fit"]');
    for(const count of [1,2])for(const type of ['mousePressed','mouseReleased']){
      await call('Input.dispatchMouseEvent',{type,...pointer,button:'left',clickCount:count},sessionId);
    }
    await until('document.querySelector(".viewer-zoom-level")?.textContent==="200%"','double-click zooms to 200%');
    await click('[data-viewer-zoom="fit"]');
    await call('Emulation.setTouchEmulationEnabled',{enabled:true,maxTouchPoints:2},sessionId);
    const fingers=offset=>[-offset,offset].map((x,id)=>({x:pointer.x+x,y:pointer.y,id}));
    await call('Input.dispatchTouchEvent',{type:'touchStart',touchPoints:fingers(35)},sessionId);
    await call('Input.dispatchTouchEvent',{type:'touchMove',touchPoints:fingers(80)},sessionId);
    await call('Input.dispatchTouchEvent',{type:'touchEnd',touchPoints:[]},sessionId);
    await until(`(${zoomed})&&document.querySelector('.production-viewer').dataset.viewerPhoto===${JSON.stringify(photo.id)}`,'pinch zooms without navigating');
    await click('[data-viewer-zoom="fit"]');
    const touch=async(type,offset=0)=>call('Input.dispatchTouchEvent',{type,touchPoints:type==='touchEnd'?[]:[{...pointer,x:pointer.x+offset}]},sessionId);
    for(let i=0;i<2;i++){await touch('touchStart');await touch('touchEnd')}
    await until('document.querySelector(".viewer-zoom-level")?.textContent==="200%"','double-tap zooms to 200%');
    await click('[data-viewer-zoom="fit"]');
    await until(fit,'fit before swipe');
    await touch('touchStart');
    await touch('touchMove',forward?-110:110);
    await touch('touchEnd');
    await until(`document.querySelector('.production-viewer').dataset.viewerPhoto===${JSON.stringify(nextPhoto.id)}&&${ready}`,'fitted horizontal swipe navigates');
    await call('Emulation.setTouchEmulationEnabled',{enabled:false},sessionId);
    await click(`[data-viewer-thumbnail="${photo.id}"]`);
    await until(`document.querySelector('.production-viewer').dataset.viewerPhoto===${JSON.stringify(photo.id)}&&${ready}`,'return from swipe');
    console.log('PASS viewer gestures: wheel, double-click, pinch, double-tap and fitted swipe');
  }
  const fittedViewport=await evaluate(`(()=>{
    const viewport=document.querySelector('.viewer-pan'),pan=viewport.getBoundingClientRect();
    const image=document.querySelector('.viewer-image');
    const actions=document.querySelector('.viewer-controls').getBoundingClientRect();
    const strip=document.querySelector('.filmstrip').getBoundingClientRect();
    if(actions.bottom>pan.top+1||strip.top<pan.bottom-1)throw Error('Fit mode must keep the controls clear of the picture');
    return {top:pan.top,bottom:pan.bottom,scale:Math.min(viewport.clientWidth/image.naturalWidth,viewport.clientHeight/image.naturalHeight)};
  })()`);
  const expectedSize=zoom=>`(()=>{
    const image=document.querySelector('.viewer-image'),scale=${fittedViewport.scale}*${zoom};
    return Math.abs(image.width-Math.floor(image.naturalWidth*scale))<=1
      &&Math.abs(image.height-Math.floor(image.naturalHeight*scale))<=1;
  })()`;
  const wheelPoint=await evaluate(`(()=>{
    const rect=document.querySelector('.viewer-pan').getBoundingClientRect();
    return {x:Math.round(rect.left+rect.width/2),y:Math.round(rect.top+rect.height/2)};
  })()`);
  for(const [delta,exponent,label] of [[-10,.04,'104%'],[20,-.04,'96%']]){
    await call('Input.dispatchMouseEvent',{type:'mouseWheel',...wheelPoint,deltaX:0,deltaY:delta},sessionId);
    await until(`document.querySelector('.viewer-zoom-level')?.textContent==='${label}'&&${expectedSize(Math.exp(exponent))}`,
      'photo dimensions stay proportional across Fit at '+label);
  }
  await click('[data-viewer-zoom="fit"]');
  await until(`!document.querySelector('.viewer-zoom-level')&&${expectedSize(1)}`,'Fit returns to its original scale');
  console.log('PASS viewer zoom scale: small wheel steps on both sides of Fit use the same baseline');
  await key('=','Equal',187);
  await until('document.querySelector(".viewer-zoom-level")?.textContent==="150%"','keyboard zoom level over the preview');
  for(let i=0;i<8;i++)await key('=','Equal',187);
  if(!await evaluate('document.querySelector(".viewer-zoom-level")?.textContent==="800%"&&document.querySelector(\'[data-viewer-zoom="in"]\').disabled'))throw Error('Preview zoom exceeded its upper bound');
  await until('!!document.querySelector(".viewer-overview")','zoom overview');
  await until(`(()=>{
    const stage=document.querySelector('.viewer-stage'),pan=document.querySelector('.viewer-pan');
    const strip=stage.querySelector('.filmstrip'),toolbar=document.querySelector('.viewer-header');
    const overview=stage.querySelector('.viewer-overview'),image=stage.querySelector('.viewer-image');
    const [a,b,c,d,e,f]=[stage,pan,toolbar,strip,overview,image].map(el=>el.getBoundingClientRect());
    return b.top<a.top&&Math.abs(a.bottom-b.bottom)<1&&b.bottom>${fittedViewport.bottom}
      &&b.top<${fittedViewport.top}&&b.top<c.bottom&&f.top<c.bottom&&f.bottom>c.bottom
      &&getComputedStyle(toolbar).backdropFilter!=='none'&&d.bottom<=b.bottom&&e.bottom<d.top&&f.bottom>d.top
      &&getComputedStyle(strip).backgroundImage.startsWith('linear-gradient')&&${centeredThumb};
  })()`,'translucent header and filmstrip overlay the expanded zoom viewport');
  await until(expectedSize(8),'800% preview uses the original Fit scale before drag');
  const scrollbarVisible=`selector=>Number(getComputedStyle(document.querySelector(selector)).opacity)>.95`;
  const horizontalRail='.viewer-scrollbar.horizontal';
  const verticalRail='.viewer-scrollbar:not(.horizontal)';
  await evaluate('document.querySelector(".viewer-overview").focus()');
  await key('Enter','Enter',13);
  await until(`[...document.querySelectorAll('.viewer-scrollbar')].length===2&&[...document.querySelectorAll('.viewer-scrollbar')].every(rail=>Number(getComputedStyle(rail).opacity)<.05)`,'overlay scrollbars hide while idle');
  const railPoint=await evaluate(`(()=>{
    const rect=document.querySelector('${horizontalRail}').getBoundingClientRect();
    return {x:Math.round(rect.left+rect.width/2),y:Math.round(rect.top+rect.height/2)};
  })()`);
  await call('Input.dispatchMouseEvent',{type:'mouseMoved',...railPoint},sessionId);
  await until(`(${scrollbarVisible})('${horizontalRail}')`,'hover reveals the horizontal scrollbar').catch(async error=>{
    const state=await evaluate(`(()=>{
      const rail=document.querySelector('${horizontalRail}');
      return {point:${JSON.stringify(railPoint)},rail:rail.getBoundingClientRect().toJSON(),
        hit:document.elementFromPoint(${railPoint.x},${railPoint.y})?.outerHTML.slice(0,200),
        hover:rail.matches(':hover'),opacity:getComputedStyle(rail).opacity,hoverDevice:matchMedia('(hover:hover)').matches};
    })()`);
    throw new Error(error.message+' '+JSON.stringify(state),{cause:error});
  });
  await call('Input.dispatchMouseEvent',{type:'mousePressed',...railPoint,button:'left',buttons:1,clickCount:1},sessionId);
  await call('Input.dispatchMouseEvent',{type:'mouseMoved',x:railPoint.x+65,y:railPoint.y,button:'left',buttons:1,clickCount:1},sessionId);
  await call('Input.dispatchMouseEvent',{type:'mouseReleased',x:railPoint.x+65,y:railPoint.y,button:'left',clickCount:1},sessionId);
  await until(`(()=>{
    const pan=document.querySelector('.viewer-pan'),rail=document.querySelector('${horizontalRail}');
    return pan.scrollLeft>Number(rail.max)*.52&&Math.abs(pan.scrollLeft-rail.valueAsNumber)<2;
  })()`,'dragging the horizontal overlay scrollbar pans the photo').catch(async error=>{
    const state=await evaluate(`(()=>{
      const rail=document.querySelector('${horizontalRail}'),pan=document.querySelector('.viewer-pan');
      return {value:rail.valueAsNumber,max:rail.max,left:pan.scrollLeft,point:${JSON.stringify(railPoint)}};
    })()`);
    throw new Error(error.message+' '+JSON.stringify(state),{cause:error});
  });
  await evaluate(`document.querySelector('${verticalRail}').focus()`);
  await key('End','End',35);
  await until(`(()=>{
    const pan=document.querySelector('.viewer-pan'),rail=document.querySelector('${verticalRail}');
    return pan.scrollTop>0&&Math.abs(pan.scrollTop-Number(rail.max))<2;
  })()`,'vertical overlay scrollbar supports keyboard panning');
  await evaluate('document.querySelector(".viewer-overview").focus()');
  await key('Enter','Enter',13);
  const panBefore=await evaluate(`(()=>{
    const pan=document.querySelector('.viewer-pan'),rect=pan.getBoundingClientRect();
    if(pan.offsetWidth!==pan.clientWidth||pan.offsetHeight!==pan.clientHeight)throw Error('Overlay scrollbars took space from the preview');
    if(document.querySelector('.viewer-image').draggable)throw Error('Native image dragging competes with panning');
    return {x:rect.x+pan.clientWidth/2,y:rect.y+pan.clientHeight/2,left:pan.scrollLeft,top:pan.scrollTop,overview:document.querySelector('.viewer-overview-window').style.left};
  })()`);
  await call('Input.dispatchMouseEvent',{type:'mouseMoved',x:panBefore.x,y:panBefore.y},sessionId);
  await call('Input.dispatchMouseEvent',{type:'mousePressed',x:panBefore.x,y:panBefore.y,button:'left',buttons:1,clickCount:1},sessionId);
  await call('Input.dispatchMouseEvent',{type:'mouseMoved',x:panBefore.x+80,y:panBefore.y+60,button:'left',buttons:1},sessionId);
  await call('Input.dispatchMouseEvent',{type:'mouseReleased',x:panBefore.x+80,y:panBefore.y+60,button:'left',clickCount:1},sessionId);
  const panAfter=await evaluate(`(()=>{
    const pan=document.querySelector('.viewer-pan'),rect=pan.getBoundingClientRect();
    return {left:pan.scrollLeft,top:pan.scrollTop,width:pan.clientWidth,height:pan.clientHeight,rect:{x:rect.x,y:rect.y},panning:pan.classList.contains('panning'),overview:document.querySelector('.viewer-overview-window').style.left,hit:document.elementFromPoint(${panBefore.x},${panBefore.y})?.outerHTML.slice(0,200)};
  })()`);
  await until(`(()=>{
    const pan=document.querySelector('.viewer-pan');
    return Math.abs(pan.scrollLeft-(${panBefore.left}-80))<=6&&Math.abs(pan.scrollTop-(${panBefore.top}-60))<=6&&!pan.classList.contains('panning')&&document.querySelector('.viewer-overview-window').style.left!==${JSON.stringify(panBefore.overview)};
  })()`,'drag-to-pan and live overview '+JSON.stringify({panBefore,panAfter}));
  const beforeTouch=await evaluate('({left:document.querySelector(".viewer-pan").scrollLeft,top:document.querySelector(".viewer-pan").scrollTop})');
  await call('Emulation.setTouchEmulationEnabled',{enabled:true,maxTouchPoints:1},sessionId);
  await call('Input.dispatchTouchEvent',{type:'touchStart',touchPoints:[{x:panBefore.x,y:panBefore.y,id:1}]},sessionId);
  await call('Input.dispatchTouchEvent',{type:'touchMove',touchPoints:[{x:panBefore.x+40,y:panBefore.y+30,id:1}]},sessionId);
  await call('Input.dispatchTouchEvent',{type:'touchCancel',touchPoints:[]},sessionId);
  await until(`(()=>{
    const pan=document.querySelector('.viewer-pan');
    return Math.abs(pan.scrollLeft-(${beforeTouch.left}-40))<2&&Math.abs(pan.scrollTop-(${beforeTouch.top}-30))<2&&!pan.classList.contains('panning');
  })()`,'touch panning and cancelled-pointer cleanup');
  await call('Emulation.setTouchEmulationEnabled',{enabled:false},sessionId);
  await evaluate('document.querySelector(".viewer-pan").focus({preventScroll:true})');
  const beforeKeyboard=await evaluate('document.querySelector(".viewer-pan").scrollLeft');
  await key('ArrowRight','ArrowRight',39,8);
  if(!await evaluate(`Math.abs(document.querySelector('.viewer-pan').scrollLeft-(${beforeKeyboard}+64))<2&&document.querySelector('.production-viewer').dataset.viewerPhoto===${JSON.stringify(photo.id)}`))throw Error('Shift-arrow panning navigated away or did not move the preview');
  const beforeWheel=await evaluate('document.querySelector(".viewer-pan").scrollTop');
  await call('Input.dispatchMouseEvent',{type:'mouseWheel',x:panBefore.x,y:panBefore.y,deltaX:70,deltaY:90,modifiers:1},sessionId);
  await until(`document.querySelector('.viewer-pan').scrollTop>${beforeWheel}+20&&document.querySelector('.viewer-zoom-level').textContent==='800%'`,'Alt+wheel pans without zooming');
  const overviewCorner=await evaluate(`(()=>{
    const rect=document.querySelector('.viewer-overview').getBoundingClientRect();
    return {x:rect.right-3,y:rect.bottom-3};
  })()`);
  for(const type of ['mousePressed','mouseReleased'])await call('Input.dispatchMouseEvent',{type,...overviewCorner,button:'left',clickCount:1},sessionId);
  await until(`(()=>{
    const pan=document.querySelector('.viewer-pan'),rect=document.querySelector('.viewer-overview-window');
    return Math.abs(pan.scrollLeft-(pan.scrollWidth-pan.clientWidth))<2&&Math.abs(pan.scrollTop-(pan.scrollHeight-pan.clientHeight))<2&&Math.abs(parseFloat(rect.style.left)+parseFloat(rect.style.width)-100)<.1;
  })()`,'overview navigation reaches bottom-right image edge');
  await evaluate(`(()=>{
    const pan=document.querySelector('.viewer-pan'),image=document.querySelector('.viewer-image');
    pan.scrollLeft=image.width*.6-pan.clientWidth/2;pan.scrollTop=image.height*.6-pan.clientHeight/2;
  })()`);
  await until(`(()=>{
    const rect=document.querySelector('.viewer-overview-window');
    return Math.abs((parseFloat(rect.style.left)+parseFloat(rect.style.width)/2)/100-.6)<.003;
  })()`,'scrolled viewport reflected in overview');
  await click('[data-viewer-zoom="out"]');
  await until(`(()=>{
    const pan=document.querySelector('.viewer-pan'),image=document.querySelector('.viewer-image');
    return Math.abs((pan.scrollLeft+pan.clientWidth/2)/image.width-.6)<.003&&Math.abs((pan.scrollTop+pan.clientHeight/2)/image.height-.6)<.003;
  })()`,'zoom preserves the viewed image center');
  const beforeResize=await evaluate('document.querySelector(".viewer-pan").clientWidth');
  await click('[data-viewer-info]');
  await until(`(()=>{
    const pan=document.querySelector('.viewer-pan'),image=document.querySelector('.viewer-image');
    return pan.clientWidth>${beforeResize}&&Math.abs((pan.scrollLeft+pan.clientWidth/2)/image.width-.6)<.003;
  })()`,'inspector resize preserves the viewed image center').catch(async error=>{
    const state=await evaluate(`(()=>{
      const pan=document.querySelector('.viewer-pan'),image=document.querySelector('.viewer-image');
      return {width:pan.clientWidth,left:pan.scrollLeft,imageWidth:image.width,hidden:document.querySelector('.viewer-inspector').hidden};
    })()`);
    throw new Error(error.message+' '+JSON.stringify({beforeResize,...state}),{cause:error});
  });
  await click('[data-viewer-info]');
  const divider='[aria-label="Resize photo inspector"]';
  const inspectorWidth=await evaluate('document.querySelector(".viewer-inspector").offsetWidth');
  const handle=await evaluate(`(()=>{
    const r=document.querySelector(${JSON.stringify(divider)}).getBoundingClientRect();
    return {x:r.x+r.width/2,y:r.y+r.height/2};
  })()`);
  const wider={x:handle.x-40,y:handle.y};
  await call('Input.dispatchMouseEvent',{type:'mousePressed',...handle,button:'left',buttons:1,clickCount:1},sessionId);
  await call('Input.dispatchMouseEvent',{type:'mouseMoved',...wider,button:'left',buttons:1},sessionId);
  await call('Input.dispatchMouseEvent',{type:'mouseReleased',...wider,button:'left',clickCount:1},sessionId);
  await until(`document.querySelector(".viewer-inspector").offsetWidth===${inspectorWidth+40}`,'drag to widen photo inspector');
  await click(divider);
  for(let i=0;i<4;i++)await key('ArrowRight','ArrowRight',39);
  await until(`document.querySelector(".viewer-inspector").offsetWidth===${inspectorWidth}`,'restore photo inspector width');
  for(let i=0;i<12;i++)await key('-','Minus',189);
  if(!await evaluate('document.querySelector(".viewer-zoom-level")?.textContent==="25%"&&document.querySelector(\'[data-viewer-zoom="out"]\').disabled'))throw Error('Preview zoom exceeded its lower bound');
  await key('0','Digit0',48);
  await until(`!document.querySelector('.viewer-overview,.viewer-scrollbar')
    &&document.querySelector('.viewer-pan').scrollLeft===0&&document.querySelector('.viewer-pan').scrollTop===0
    &&getComputedStyle(document.querySelector('.viewer-header')).backdropFilter==='none'`,'Fit clears the overlay, scrollbars, and overview');
  console.log('PASS viewer overlays: translucent zoom toolbar, on-demand draggable scrollbars, keyboard panning, and no scrollbar gutters');
  await key('i','KeyI',73);
  if(!await evaluate('document.querySelector(".viewer-inspector").hidden'))throw Error('Info keyboard shortcut did not hide inspector');
  await key('i','KeyI',73);
  const description='[data-photo-description]';
  await until(`!!document.querySelector('${description} [data-edit-description]:enabled')`,'description is editable by '+role);
  await click(`${description} [data-edit-description]`);
  await click(`${description} [data-description-source]`);
  await input(`${description} textarea`,'**'+role+' photo description**');
  await click(`${description} [data-save-description]`);
  await until(`document.querySelector('${description} [data-description-copy] strong')?.textContent===${JSON.stringify(role+' photo description')}`,'persisted Markdown description');
  await until(`document.querySelector('.viewer-header h2')?.textContent===${JSON.stringify(role+' photo description')}`,'heading uses the readable caption');
  await disclosure('[data-photo-history]');
  await until('!!document.querySelector("[data-restore-description=before]:enabled")','description history is restorable by '+role);
  const historyEvent=await evaluate('document.querySelector("[data-restore-description=before]").closest("[data-photo-history-event]").dataset.photoHistoryEvent');
  const historyRow=`[data-photo-history-event="${historyEvent}"]`;
  await click(`${historyRow} [data-restore-description=before]`);
  await until(`!document.querySelector('${description} [data-description-copy]')?.textContent.includes(${JSON.stringify(role+' photo description')})`,'restore previous description');
  await until(`!!document.querySelector('${historyRow} [data-restore-description=after]:enabled')`,'description history refreshed');
  await click(`${historyRow} [data-restore-description=after]`);
  await until(`document.querySelector('${description} [data-description-copy] strong')?.textContent===${JSON.stringify(role+' photo description')}`,'restore later description');
  await until(`document.querySelector('.viewer-header h2')?.textContent===${JSON.stringify(role+' photo description')}`,'heading follows description history');
  await click('[data-photo-history-toggle]');
  if(role==='viewer'){
    const path='library/photos/'+photo.id+'/description';
    await click(`${description} [data-edit-description]`);
    await click(`${description} [data-description-source]`);
    await input(`${description} textarea`,'*Retained description draft*');
    const saved=await api(path);
    await api(path,{source:'**Concurrent description**',expectedRevision:saved.revision});
    await click(`${description} [data-save-description]`);
    await until('!!document.querySelector("[data-reapply-description]:enabled")','description conflict offers explicit reapply');
    if(!await evaluate(`document.querySelector('${description} textarea').value==='*Retained description draft*'&&document.querySelector('.viewer-header h2').textContent==='Concurrent description'`))throw Error('Description conflict did not retain the draft and refresh the heading');
    await click('[data-reapply-description]');
    await click(`${description} [data-save-description]`);
    await until(`document.querySelector('${description} [data-description-copy] em')?.textContent==='Retained description draft'`,'save reapplied description draft');
  }
  await disclosure('.comments-panel');
  if(role!=='viewer'){
    const source='**'+role+' expedition** ![blocked](https://example.test/not-loaded.png)';
    await select('.comments-panel form select:nth-of-type(1)','');
    if(!await evaluate(`(()=>{
      const tools=[...document.querySelectorAll('.format-tools button')];
      return tools.length===10&&tools.every(button=>{
        const {width,height}=button.getBoundingClientRect();
        return width===26&&height===26&&button.getAttribute('aria-label')===button.title
          &&!!button.querySelector('svg[aria-hidden="true"]');
      });
    })()
    `))throw Error('Comment formatting buttons must remain compact, labeled icon controls');
    await click('.format-tools [aria-label="Bold"]');
    await until(`document.querySelector('.format-tools [aria-label="Bold"]').getAttribute('aria-pressed')==='true'`,'active comment formatting');
    await call('Input.insertText',{text:'Visual draft'},sessionId);
    await until('document.querySelector(".ProseMirror strong")?.textContent==="Visual draft"','typing with visual formatting');
    await click('[data-comment-source]');
    if(await evaluate('!!document.querySelector(".format-tools")'))throw Error('Visual formatting controls should not appear in source mode');
    await until('/^(\\*\\*|__)Visual draft(\\*\\*|__)$/.test(document.querySelector(".comments-panel textarea").value)','visual formatting produces Markdown source');
    await input('.comments-panel textarea',source);
    await key('ArrowRight','ArrowRight',39);
    if(!await evaluate(`document.querySelector(".production-viewer").dataset.viewerPhoto===${JSON.stringify(photo.id)}`))throw Error('Typing in comments navigated away');
    await click('[data-viewer-info]');await click('[data-viewer-info]');
    if(!await evaluate(`document.querySelector(".comments-panel textarea").value===${JSON.stringify(source)}`))throw Error('Inspector toggle lost a comment draft');
    await confirmation('[data-close-viewer]',false);
    await click('.editor-modes button:first-child');
    await until('!!document.querySelector(".ProseMirror strong")','formatted Markdown in the visual editor');
    if(await evaluate('!!document.querySelector(".ProseMirror img[src]")||!document.querySelector(".ProseMirror").textContent.includes("[Image blocked: blocked]")'))throw Error('Visual editor did not replace Markdown image with an inert placeholder');
    await click('[data-comment-source]');
    if(!await evaluate(`document.querySelector(".comments-panel textarea").value===${JSON.stringify(source)}`))throw Error('Switching editing modes altered the source');
    await click('[data-save-comment]');
    await until('document.querySelector(".comments-panel").textContent.includes("Comment saved to catalog.")','explicit comment save');
    const list=await api('annotations/photos/'+photo.id),saved=list.comments.find(comment=>comment.source===source);
    if(!saved||saved.format!=='markdown')throw Error('Saved Markdown comment was not authoritative');
    await click('[data-comment-id="'+saved.id+'"] button');
    await click('[data-comment-source]');
    await input('.comments-panel textarea',role+' retained comment');
    await api('annotations/save',{id:saved.id,photoId:photo.id,versionId:saved.versionId,source:role+' concurrent comment',format:'markdown',expectedRevision:saved.revision,action:'edit'});
    await click('[data-save-comment]');
    await until('!!document.querySelector("[data-reapply-comment]")','comment conflict preserves draft');
    await disclosure('.comments-panel>details');
    await click('[data-refresh-comments]');
    await until(`document.querySelector('[data-comment-id="${saved.id}"]').textContent.includes(${JSON.stringify(role+' concurrent comment')})`,'authoritative conflicting comment');
    await click('[data-reapply-comment]');await click('[data-save-comment]');
    await until('document.querySelector(".ProseMirror")?.textContent===""&&!document.querySelector("[data-reapply-comment]")','explicit comment conflict reapplication');
    const row=`[data-comment-id="${saved.id}"]`;
    await click(`${row} [data-delete-comment]`);
    await click(`${row} [data-cancel-removal]`);
    if((await api('annotations/photos/'+photo.id)).comments.find(c=>c.id===saved.id)?.deleted!==false)throw Error('Cancel deleted the comment');
    await click(`${row} [data-delete-comment]`);
    if(role==='owner'){
      await evaluate(`(()=>{
        const fetch=window.fetch;
        window.__resumePhotoGrid=()=>{window.fetch=fetch};
        window.fetch=(input,init)=>{
          if(!String(input).startsWith('/api/v1/library/browse?'))return fetch(input,init);
          return new Promise((_resolve,reject)=>{
            init.signal.addEventListener('abort',()=>reject(init.signal.reason),{once:true});
          });
        };
      })()`);
    }
    await click(`${row} [data-confirm-removal]`);
    await until(`!document.querySelector('${row}')`,'deleted comment hidden from normal view');
    if(role==='owner'){
      await until('document.querySelector(".comments-panel [role=status]")?.textContent.includes("Comment deleted")','deletion succeeds independently of photo-grid refresh');
      await until('!!document.querySelector("[data-photo-grid-timeout]")','timed-out refresh reported in the photo grid',22000);
      if(await evaluate('document.querySelector(".production-notice")?.textContent.includes("timed out")'))throw Error('Photo-grid timeout appeared as an app-wide error');
      if(!await evaluate(`!!document.querySelector('${opener}')`))throw Error('Photo-grid timeout discarded the last loaded photo page');
      await evaluate('window.__resumePhotoGrid()');
      await click('[data-close-viewer]');
      await click('[data-photo-grid-timeout] button');
      await until('!document.querySelector("[data-photo-grid-timeout]")','successful grid retry clears the timeout');
      await click(opener,2);
      await until(ready,'reopen viewer after photo-grid retry');
      await disclosure('.comments-panel');
      await disclosure('.comments-panel>details');
    }
    await click('[data-show-deleted-comments]');
    await until(`!!document.querySelector('${row} [data-restore-comment]:enabled')`,'deleted comment available for restore');
    await click(`${row} [data-restore-comment]`);
    await until(`!!document.querySelector('${row} [data-delete-comment]:enabled')`,'comment restored');
    await click('[data-show-deleted-comments]');
    const restored=(await api('annotations/photos/'+photo.id)).comments.find(c=>c.id===saved.id);
    if(restored?.deleted!==false||restored.source!==role+' retained comment')throw Error('Restored comment lost its saved text');
  }else if(await evaluate('!!document.querySelector(".comments-panel form")'))throw Error('Viewer received comment mutation controls');
  await disclosure('[data-viewer-advanced]');
  await disclosure('[data-metadata-editor]');
  if(role!=='viewer'){
    await click('[data-reload-metadata]');
    await until('!document.querySelector("[data-metadata-editor] fieldset").disabled','current metadata revision');
    await input('[data-metadata-editor] textarea',role+' metadata draft');
    await confirmation('[data-close-viewer]',false);
  }else if(await evaluate('!!document.querySelector("[data-metadata-editor] form")'))throw Error('Viewer received metadata mutation controls');
  await disclosure('[data-source-details]');
  await until('document.querySelectorAll("[data-open-source]").length===2','exact source choices');
  const initial=await evaluate('document.querySelector(".production-viewer").dataset.viewerFile');
  const alternate=files.find(file=>file.id!==initial);
  const preferred=(await api('editions/photos/'+photo.id)).photo.preferredVersion;
  await click('[data-open-source="'+alternate.id+'"]');
  await until(`document.querySelector(".production-viewer").dataset.viewerFile===${JSON.stringify(alternate.id)}&&${ready}`,'alternate exact source');
  await click('.filmstrip button[aria-pressed=true]');
  await until(`(()=>{
    const image=document.querySelector('.filmstrip [aria-pressed=true] img');
    return document.querySelector('.production-viewer').dataset.viewerFile===${JSON.stringify(alternate.id)}&&image?.complete&&image.naturalWidth>0;
  })()`,'filmstrip retains the active exact source thumbnail');
  if(!await evaluate(`(async()=>{
    const image=document.querySelector('.filmstrip [aria-pressed=true] img');
    const expectedImage=new Image();
    await new Promise((resolve,reject)=>{
      expectedImage.onload=resolve;
      expectedImage.onerror=()=>reject(Error('Exact source thumbnail comparison image failed to load'));
      expectedImage.src='/api/v1/media/files/'+encodeURIComponent(${JSON.stringify(alternate.id)})+'/thumbnail?revision='+encodeURIComponent(${JSON.stringify(alternate.sourceRevision)});
    });
    if(image.naturalWidth!==expectedImage.naturalWidth||image.naturalHeight!==expectedImage.naturalHeight)return false;
    const pixels=source=>{
      const canvas=document.createElement('canvas');
      canvas.width=source.naturalWidth;canvas.height=source.naturalHeight;
      const context=canvas.getContext('2d');
      if(!context)throw Error('Exact source thumbnail comparison canvas unavailable');
      context.drawImage(source,0,0);
      return context.getImageData(0,0,canvas.width,canvas.height).data;
    };
    const actual=pixels(image),expected=pixels(expectedImage);
    return actual.every((value,index)=>value===expected[index]);
  })()`))throw Error('Filmstrip substituted the preferred source for the active exact source');
  if((await api('editions/photos/'+photo.id)).photo.preferredVersion!==preferred)throw Error('Inspecting a source changed the preferred version');
  if(role==='owner'&&!await evaluate(`document.querySelector(".production-viewer [data-metadata-sync] input").value===${JSON.stringify(alternate.id)}`))throw Error('Source-specific write controls retained a previous file');
  const sourceState=await evaluate('({viewer:{...document.querySelector(".production-viewer").dataset},sources:[...document.querySelectorAll("[data-open-source]")].map(button=>({id:button.dataset.openSource,disabled:button.disabled})),open:document.querySelector("[data-source-details]")?.open})');
  if(!sourceState.sources.some(source=>source.id===initial&&!source.disabled))throw Error('Original source choice disappeared: '+JSON.stringify({initial,alternate:alternate.id,...sourceState}));
  await call('Network.setBlockedURLs',{urls:['*/api/v1/library/photos/'+photo.id+'/files*']},sessionId);
  await click('[data-open-source="'+initial+'"]');
  await until('document.querySelector(".viewer-visual>p[role=alert]")?.textContent.includes("current photo has not changed")','explicit requested-source failure');
  if(!await evaluate(`document.querySelector(".production-viewer").dataset.viewerFile===${JSON.stringify(alternate.id)}&&${ready}`))throw Error('A failed source lookup substituted another image');
  await call('Network.setBlockedURLs',{urls:[]},sessionId);
  await click('[data-open-source="'+alternate.id+'"]');
  await until('!document.querySelector(".viewer-visual>p[role=alert]")','explicit source lookup recovery');
  const digest=await evaluate(`(async()=>{
    const link=document.querySelector(".viewer-inspector>a[download]");
    if(!link.href.includes(${JSON.stringify(alternate.id)}))throw Error('Download does not address displayed source');
    const response=await fetch(link.href);if(!response.ok)throw Error('Exact original unavailable');
    return [...new Uint8Array(await crypto.subtle.digest('SHA-256',await response.arrayBuffer()))].map(value=>value.toString(16).padStart(2,'0')).join('');
  })()`);
  if(digest!==alternate.sha256)throw Error('Downloaded source bytes differ from the displayed file identity');
  if(role!=='viewer'){
    if(!await evaluate(`document.querySelector("[data-metadata-editor] textarea").value===${JSON.stringify(role+' metadata draft')}`))throw Error('Source switch discarded photo-level metadata draft');
    const metadata=await api('library/photos/'+photo.id+'/metadata');
    const windows=traffic.length;
    const changed=await api('library/photos/'+photo.id+'/metadata',{expectedRevision:metadata.revision,expectedPolicyRevision:metadata.policyRevision,description:role+' concurrent metadata',date:null,tags:null,rating:null,location:null,clear:[]});
    const deadline=Date.now()+15000,inspected=new Set();
    let refreshed=false;
    while(!refreshed&&Date.now()<deadline){
      for(const entry of traffic.slice(windows).filter(entry=>entry.path==='/api/v1/library/browse'&&entry.complete&&entry.status===200&&!inspected.has(entry.requestId))){
        inspected.add(entry.requestId);
        const response=await call('Network.getResponseBody',{requestId:entry.requestId},sessionId);
        const page=JSON.parse(response.base64Encoded?Buffer.from(response.body,'base64').toString('utf8'):response.body);
        if(BigInt(page.revision)>=BigInt(changed.catalogRevision)){refreshed=true;break}
      }
      if(!refreshed)await new Promise(resolve=>setTimeout(resolve,50));
    }
    if(!refreshed)throw Error('No completed catalog invalidation refresh at revision '+changed.catalogRevision+' while an alternate source was displayed');
    await until('!document.querySelector(".browse-status")','rendered catalog invalidation refresh while an alternate source is displayed');
    if(!await evaluate(`document.querySelector(".production-viewer").dataset.viewerFile===${JSON.stringify(alternate.id)}`))throw Error('Background browse refresh replaced the explicitly displayed source');
    if(!await evaluate(`JSON.stringify([...document.querySelectorAll("[data-viewer-thumbnail]")].map(button=>button.dataset.viewerThumbnail))===${JSON.stringify(JSON.stringify(openingStrip))}`))throw Error('Background browse refresh reordered the opening filmstrip');
    await click('[data-save-metadata]');
    await until('!!document.querySelector("[data-reapply-metadata]")','metadata conflict retains draft');
    if(!await evaluate(`document.querySelector("[data-metadata-editor] textarea").value===${JSON.stringify(role+' metadata draft')}`))throw Error('Metadata conflict overwrote draft');
    await click('[data-reapply-metadata]');await click('[data-save-metadata]');
    await until('document.querySelector("[data-metadata-editor]").textContent.includes("Catalog changes saved.")','metadata draft saved after conflict');
    if(!(await api('library/photos/'+photo.id+'/metadata')).tags?.includes(role+' metadata draft'))throw Error('Reapplied metadata tags were not saved');
  }
  await disclosure('.versions-panel');
  await click('[data-refresh-versions]');
  const editions=await api('editions/photos/'+photo.id),version=editions.editions[0];
  await until('document.querySelectorAll(".versions-panel>ul>li").length===2','actual photo versions');
  if(role!=='viewer'){
    await input('[data-version-title="'+version.id+'"]',role+' version draft');
    await confirmation('[data-close-viewer]',false);
    await click('[data-save-version="'+version.id+'"]');
    await until('document.querySelector(".versions-panel").textContent.includes("Version saved;")','explicit version title save');
  }else if(await evaluate('!!document.querySelector("[data-version-title]")'))throw Error('Viewer received version mutation controls');
  await click('.versions-panel>ul>li:nth-child(1) input[type=checkbox]');
  await click('.versions-panel>ul>li:nth-child(2) input[type=checkbox]');
  await until('document.querySelectorAll(".version-comparison img").length===2&&[...document.querySelectorAll(".version-comparison img")].every(image=>image.naturalWidth>0)','read-only actual two-version comparison');
  await escape();
  await until('!document.querySelector(".production-viewer[open]")','saved viewer closes without an unsaved-draft prompt');
  if(!await evaluate(`document.querySelector(${JSON.stringify(search)}).value==="jpg"&&document.querySelector(".grid-viewport").scrollTop===${before.top}&&document.querySelector("[data-selection-count]").dataset.selectionCount===${JSON.stringify(before.selection)}&&document.activeElement?.dataset.photoId===${JSON.stringify(photo.id)}`))throw Error('Closing viewer lost browse state or focus');
  if(role==='viewer'){
    await api('library/photos/'+photo.id+'/metadata',{expectedRevision:'1',expectedPolicyRevision:'1',description:'forbidden',date:null,tags:null,rating:null,location:null,clear:[]},403);
    await call('Network.setBlockedURLs',{urls:['*/api/v1/library/photos/'+photo.id+'/metadata*']},sessionId);
    await click(opener,2);
    await until('document.querySelector("[data-photo-overview]").textContent.includes("Photo information unavailable")','honest unavailable common metadata');
    await disclosure('[data-viewer-advanced]');await disclosure('[data-metadata-editor]');
    await call('Network.setBlockedURLs',{urls:[]},sessionId);
    await click('[data-metadata-editor]>button');
    await until('document.querySelector("[data-photo-overview]").textContent.includes("Unknown capture date")','viewer retries authorized photo information');
    await escape();
  }
  console.log('PASS production viewer '+role+': exact sources/download hashes, bounded keyboard navigation, draft/conflict retention, actual source failure/retry and stale image fencing');
}
