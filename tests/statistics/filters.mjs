import {browserControls,checkIconButtons} from './controls.mjs';

export async function checkUnifiedFilters({call,evaluate,until,sessionId,role,fixture,known,traffic}){
  const {click,input,select,escape}=browserControls({call,evaluate,sessionId});
  await call('Emulation.setDeviceMetricsOverride',{width:1440,height:1000,deviceScaleFactor:1,mobile:false},sessionId);
  if(role==='owner'){
    known=await evaluate(`(async()=>{
      const {csrf}=await fetch('/api/v1/session').then(response=>response.json());
      async function api(path,body){
        const response=await fetch('/api/v1/'+path,{method:body?'POST':'GET',headers:{'Content-Type':'application/json','X-Piclib-CSRF':csrf},...(body?{body:JSON.stringify(body)}:{})});
        if(!response.ok)throw Error('Filter fixture '+path+' HTTP '+response.status+': '+await response.text());
        return response.json();
      }
      const photos=(await api('library/browse?sort=name&direction=asc&limit=200')).items;
      if(photos.length!==3)throw Error('Filter fixture requires three isolated photos');
      const names=['Alice filter','Bob filter'];
      for(const name of names)await api('people/edit',{action:'create',id:'',name,expectedRevision:'',target:'',targetRevision:'',faces:[]});
      const people=(await api('people/list')).people.filter(person=>names.includes(person.name)).sort((a,b)=>a.name.localeCompare(b.name));
      const tags=[];
      for(const label of ['Family filter','Travel filter'])tags.push(await api('tags',{label}));
      const albums=[];
      for(const name of ['Family album filter','Travel album filter'])albums.push(await api('albums',{id:'',parentId:'',kind:'manual',name,description:'Isolated unified-filter acceptance',position:0,expectedRevision:'',action:'save',photos:[],rule:{search:'',format:'',year:'',minRating:null}}));
      for(let index=0;index<photos.length;index++){
        const photo=photos[index],metadata=await api('library/photos/'+photo.id+'/metadata');
        const date=index===2?'2023-02-01T12:00:00':'2024-06-15T12:00:00';
        await api('library/photos/'+photo.id+'/metadata',{expectedRevision:metadata.revision,expectedPolicyRevision:metadata.policyRevision,description:null,tags:null,rating:null,clear:[],
          date:{local:date,original:date,precision:'second',offsetMinutes:0,zone:'',ambiguity:''},
          location:{latitude:index===2?40.7:index===1?52.7:52.52,longitude:index===2?-74:index===1?13.7:13.405,altitude:null,place:index===2?'Fixture New York':'Fixture Berlin',placeProvider:'',placeAttribution:''}});
        for(let group=0;group<2;group++){
          if(index!==0&&index!==group+1)continue;
          await api('people/context',{fileId:photo.fileId,sourceRevision:photo.sourceRevision});
          await api('people/face',{action:'save',id:'',fileId:photo.fileId,sourceRevision:photo.sourceRevision,expectedRevision:'',person:people[group].id,state:'confirmed',x:group*.3+.1,y:.1,w:.2,h:.2});
          const current=(await api('library/browse?sort=name&direction=asc&limit=200')).items.find(item=>item.id===photo.id);
          const tag=await api('tags/'+tags[group].id);
          await api('tags/mutate',{tagId:tag.id,expectedTagRevision:tag.revision,action:'add',photos:[{photoId:photo.id,expectedRevision:current.revision}]});
        }
      }
      for(let group=0;group<2;group++){
        const album=albums[group];
        await api('albums',{id:album.id,parentId:album.parentId,kind:album.kind,name:album.name,description:album.description,rule:album.rule,position:album.position,action:'add',expectedRevision:album.revision,photos:[photos[0].id,photos[group+1].id]});
      }
      return {people,tags,albums,first:photos[0].id};
    })()`);
  }
  if(!known)throw Error('Missing isolated unified-filter identities');
  async function count(expected){await until(`document.querySelector('.workspace-heading p')?.textContent.includes('${expected} matching photos')&&!document.querySelector('.browse-status')`,'unified filter result count '+expected)}
  async function openFilters(){if(await evaluate('document.querySelector(".browse-filters").hidden'))await click('[data-toggle-filters]')}
  async function clear(){
    const chip=await evaluate('!!document.querySelector("[data-clear-filters]")');
    if(chip)await click('[data-clear-filters]');
    await count(3);await openFilters();
  }
  await count(3);
  if(await evaluate('!!document.querySelector("[data-library-view],.library-views")'))throw Error('Unified browsing still exposes separate view modes');
  await openFilters();
  await input('[data-filter-name]','one');
  await click('[data-apply-dates]');
  await count(1);
  await escape();
  await click('[data-filter-chip=name]');await count(3);await openFilters();
  await evaluate(`(()=>{
    for(const selector of ['[data-date-from]','[data-date-to]']){const field=document.querySelector(selector);field.value='2024-06-15';field.dispatchEvent(new Event('input',{bubbles:true}))}
  })()`);
  await click('[data-apply-dates]');await count(2);
  await select('[data-source-filter]',fixture.initialRoot);
  await click('[data-open-location]');
  await until('!!document.querySelector(".location-picker[open] .world-map path[fill-rule]")','offline world land geometry');
  await input('[data-location-search]','Berlin Germany');
  await until('!!document.querySelector("[data-world-place]")','offline world-name search');
  await click('[data-world-place]');
  await input('[data-location-radius]','10');
  await click('[data-apply-location]');
  await count(1);
  await openFilters();
  await click('[data-open-location]');
  await input('[data-location-search]','Fixture Berlin');
  await click('.place-search button');
  await until('!!document.querySelector("[data-saved-place]")','privacy-scoped saved place lookup');
  await click('[data-saved-place]');
  await click('[data-apply-location]');await count(1);
  await openFilters();await click('[data-open-location]');
  await checkIconButtons(evaluate,'.location-picker');
  const previous=await evaluate('document.querySelector("[data-location-lat]").value');
  const pin=await evaluate(`(()=>{const box=document.querySelector('.world-map').getBoundingClientRect();return {x:box.x+box.width*.3,y:box.y+box.height*.3}})()`);
  for(const type of ['mousePressed','mouseReleased'])await call('Input.dispatchMouseEvent',{type,...pin,button:'left',clickCount:1},sessionId);
  await until(`document.querySelector('[data-location-lat]').value!==''&&!!document.querySelector('[data-location-pin]')`,'world map pin placement');
  if(await evaluate('document.querySelector("[data-location-lat]").value')===previous)throw Error('Clicking the world map did not change its pin coordinates');
  await input('[data-location-lat]','91');
  if(!await evaluate('document.querySelector("[data-apply-location]").disabled'))throw Error('Invalid map latitude was accepted');
  await input('[data-location-lat]','52.52');
  await input('[data-location-lon]','13.405');
  await click('[data-apply-location]');await count(1);
  await openFilters();await click('[data-open-location]');await escape();
  if(await evaluate('!!document.querySelector(".location-picker[open]")'))throw Error('Escape did not close the location dialog');
  if(await evaluate('document.querySelector(".browse-filters").hidden'))throw Error('Location Escape unexpectedly discarded its parent filter panel');
  await escape();
  await clear();
  await until(`document.querySelectorAll('[data-catalog-filter=albums] [data-filter-choice]').length===2&&document.querySelectorAll('[data-catalog-filter=people] [data-filter-choice]').length===2`,'multiple album and people choices');
  if(await evaluate('!!document.querySelector("[data-catalog-filter] select,[data-tag-filter-mode]")'))throw Error('Normal filtering exposed advanced logical operators');
  await click(`[data-catalog-filter=albums] [data-filter-choice="${known.albums[0].id}"]`);await count(2);
  await click(`[data-catalog-filter=albums] [data-filter-choice="${known.albums[1].id}"]`);await count(1);
  for(const person of known.people)await click(`[data-catalog-filter=people] [data-filter-choice="${person.id}"]`);
  for(const tag of known.tags){
    await until(`!!document.querySelector('.browse-filters [data-tag-choice="${tag.id}"]')`,'current stable tag choices');
    await click(`.browse-filters [data-tag-choice="${tag.id}"]`);
  }
  await count(1);
  await click('[data-advanced-filters]');
  await select('[data-catalog-filter=albums] select','any');
  await select('[data-catalog-filter=people] select','any');
  await select('[data-tag-filter-mode]','any');
  await count(3);
  await click('[data-advanced-filters]');await count(1);
  await escape();
  const before=await evaluate('document.querySelector(".grid-viewport").scrollTop');
  await click('.photo-button',2);
  await until('document.querySelector(".production-viewer[open]")?.dataset.previewState==="ready"','single photo from combined filters');
  await escape();
  if(await evaluate('document.querySelector(".grid-viewport").scrollTop')!==before)throw Error('Single-photo return lost the filtered grid position');
  if(await evaluate('document.querySelectorAll("[data-filter-chip=people]").length')!==2||await evaluate('document.querySelectorAll("[data-filter-chip=album]").length')!==2)throw Error('Single-photo return lost multi-select criteria');
  await call('Emulation.setDeviceMetricsOverride',{width:390,height:844,deviceScaleFactor:1,mobile:false},sessionId);
  await openFilters();await click('[data-open-location]');
  if(!await evaluate(`(()=>{
    const box=document.querySelector('.location-picker').getBoundingClientRect();
    return box.x>=0&&box.right<=innerWidth+1&&box.top>=0&&box.bottom<=innerHeight+1&&document.documentElement.scrollWidth<=innerWidth;
  })()`))throw Error('Location picker overflowed the narrow viewport');
  await click('[data-close-location]');
  const external=traffic.filter(request=>{const url=new URL(request.url);return ['http:','https:','ws:','wss:'].includes(url.protocol)&&url.origin!==new URL(fixture.url).origin});
  if(external.length)throw Error('Offline filtering contacted an external service: '+JSON.stringify(external.map(request=>new URL(request.url).origin)));
  console.log(JSON.stringify({scenario:'filters',role,normal:'AND',advanced:'independent OR groups',albums:true,people:true,tags:true,name:true,time:true,source:true,worldSearch:true,savedPlaces:true,pinAndRadius:true,viewerReturn:true,externalRequests:external.length}));
  return known;
}
