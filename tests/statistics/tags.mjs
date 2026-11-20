export async function checkBrowserTags({evaluate,until,click,role}){
  async function input(selector,value){
    await evaluate(`(()=>{
      const field=document.querySelector(${JSON.stringify(selector)});
      if(!field)throw Error('Tag acceptance input missing');
      field.value=${JSON.stringify(value)};field.dispatchEvent(new Event('input',{bubbles:true}));
    })()`);
  }
  async function choose(scope,label){
    await input(scope+' [data-tag-search]',label);
    await until(`[...document.querySelectorAll(${JSON.stringify(scope+' [data-tag-choice]')})].some(row=>(row.textContent||row.parentElement.textContent)===${JSON.stringify(label)})`,'exact tag label suggestion');
    await evaluate(`[...document.querySelectorAll(${JSON.stringify(scope+' [data-tag-choice]')})].find(row=>(row.textContent||row.parentElement.textContent)===${JSON.stringify(label)}).click()`);
    if(scope!=='[data-tag-filters]')await until(`(()=>{
      const scope=document.querySelector(${JSON.stringify(scope)});
      return scope?.querySelector('[data-tag-selected-id]')?.textContent.includes(${JSON.stringify(label)})&&!scope.querySelector('[data-tag-apply]')?.disabled&&!scope.querySelector('[data-tag-history]')?.disabled;
    })()`,'current selected tag and membership readiness');
  }
  const bulk='[data-tag-bulk]';
  async function findBulk(label,action='add'){
    await input(bulk+' [data-tag-search]',label);
    const selector=bulk+(action==='add'?' [data-tag-choice]':' [data-tag-remove]');
    await until(`document.querySelector('${bulk} [data-label-results-query]')?.dataset.labelResultsQuery===${JSON.stringify(label)}&&!!document.querySelector(${JSON.stringify(selector)}+':enabled')`,'ready label action for '+label);
    return selector;
  }
  async function membership(state){await until(`document.querySelector('${bulk} [data-tag-membership]')?.dataset.tagMembership===${JSON.stringify(state)}`,'label membership '+state)}
  await input('header.application-bar input[type="search"]','');
  await until('document.body.innerText.includes("3 matching photos")','unfiltered isolated tag photos');
  await click('[data-open-settings]');
  await click('[data-settings-tab="tags"]');
  await until('!!document.querySelector("[data-tag-manager]")','real tag administration tab');
  if(role==='viewer'){
    if(await evaluate('!!document.querySelector("[data-tag-create]")&&!document.querySelector("[data-tag-create]").disabled'))throw Error('Viewer received tag mutation controls');
    const status=await evaluate(`(async()=>{
      const {csrf}=await fetch('/api/v1/session').then(response=>response.json());
      return (await fetch('/api/v1/tags',{method:'POST',headers:{'Content-Type':'application/json','X-Piclib-CSRF':csrf},body:JSON.stringify({label:'Forbidden viewer creation'})})).status;
    })()`);
    if(status!==403)throw Error('Viewer tag mutation was not forbidden by the actual server');
    await click('[data-close-settings]');
    return;
  }
  const shared='Phase24 Café',independent='Phase24 Beach';
  for(const label of [shared,independent]){
    await input('[data-tag-create-label]',label);await click('[data-tag-create]');
    await until(`[...document.querySelectorAll('[data-tag-manager] [data-tag-choice]')].some(row=>row.textContent===${JSON.stringify(label)})`,'created tag identity');
  }
  await choose('[data-tag-manager]',shared);
  const sharedID=await evaluate('document.querySelector("[data-tag-manager] [data-tag-selected-id]").dataset.tagSelectedId');
  await input('[data-tag-create-label]',' PHASE24 CAFE\u0301 ');
  await click('[data-tag-create]');
  await until('!!document.querySelector("[data-tag-manager] [role=alert]")','normalization collision is explicit');
  if(!await evaluate('document.querySelector("[data-tag-create-label]").value===" PHASE24 CAFE\\u0301 "'))throw Error('Normalization collision destroyed the label draft');
  await click('[data-close-settings]');
  await until('!!document.querySelector(".production-notice[role=alert]")','failure remains visible outside collapsed account/activity');
  await click('.production-notice button');
  await evaluate(`(()=>{
    const photos=[...document.querySelectorAll('.photo-button')];
    photos[0].click();photos[1].dispatchEvent(new MouseEvent('click',{ctrlKey:true,bubbles:true}));
  })()`);
  await until('!!document.querySelector("[data-tag-bulk]")','mounted stable bulk controls');
  await click('[data-selection-tags]');
  await until(`document.activeElement===document.querySelector('${bulk} [data-tag-search]')`,'label search receives focus');
  await click(await findBulk(shared));
  const inline='Phase24 Created inline';
  await input(bulk+' [data-tag-search]',inline);
  await until(`!!document.querySelector('${bulk} [data-tag-create-inline]')`,'inline label creation');
  await click(bulk+' [data-tag-create-inline]');
  await click(bulk+' [data-tag-apply]');
  await membership('all');
  await until(`document.querySelector('${bulk} [data-label-result]')?.textContent.includes('added to 2 photos')`,'batch receipt');
  await click(bulk+' [data-tag-undo]');
  await membership('none');
  await click(await findBulk(shared));await click(bulk+' [data-tag-apply]');
  await membership('all');
  await click('[data-close-tools]');
  await click('[data-clear-photo-selection]');
  await evaluate(`document.querySelector('.photo-button').dispatchEvent(new MouseEvent('dblclick',{bubbles:true}))`);
  const single='dialog[open] [data-photo-tags]';
  await click(single+' [data-edit-photo-labels]');
  await input(single+' [data-tag-search]',independent);
  await until(`!!document.querySelector('${single} [data-tag-choice]')`,'single-photo add');
  await click(single+' [data-tag-choice]');
  await click(single+' [data-tag-apply]');
  await until(`document.querySelector('${single} [aria-label="Assigned labels"]')?.textContent.includes(${JSON.stringify(independent)})`,'viewer chip updates');
  await click('[data-close-viewer]');
  await evaluate(`document.querySelector('.photo-button').click()`);
  await evaluate(`[...document.querySelectorAll('.photo-button')][1].dispatchEvent(new MouseEvent('click',{ctrlKey:true,bubbles:true}))`);
  await click('[data-selection-tags]');
  await findBulk(independent);
  await membership('some');
  await click(await findBulk(shared,'remove'));await click(bulk+' [data-tag-apply]');
  await membership('none');
  await click(await findBulk(shared));await click(bulk+' [data-tag-apply]');
  await membership('all');
  await click('[data-close-tools]');
  await input('header.application-bar input[type="search"]',shared);
  await until('document.body.innerText.includes("2 matching photos")','immediate tag global search');
  await input('header.application-bar input[type="search"]','');
  await until('document.body.innerText.includes("3 matching photos")','clear global search');
  await click('[data-toggle-filters]');
  await click('[data-advanced-filters]');
  await click('[data-filter-section="tags"]>summary');
  for(const [mode,label,count] of [['any',shared,2],['all',independent,1],['exclude',independent,1]]){
    await evaluate(`(()=>{const field=document.querySelector('[data-tag-filter-mode]');field.value=${JSON.stringify(mode)};field.dispatchEvent(new Event('change',{bubbles:true}))})()`);
    await choose('[data-tag-filters]',label);
    await until(`document.body.innerText.includes(${JSON.stringify(count+' matching photos')})`,'stable '+mode+' tag filter');
  }
  await click('[data-clear-tag-filters]');
  await until('document.body.innerText.includes("3 matching photos")','clear only tag filters');
  await click('[data-open-settings]');await click('[data-settings-tab="tags"]');
  await until('!!document.querySelector("[data-tag-manager]")','tag history management remount');
  await choose('[data-tag-manager]',shared);
  await click('[data-tag-show-photos]');
  await until('!document.querySelector("[data-library-preferences]")?.open&&document.body.innerText.includes("2 matching photos")','management shows photos by label');
  await click('button[aria-label^="Remove all label filter"]');
  await until('document.body.innerText.includes("3 matching photos")','clear label filter after leaving Settings');
  await click('[data-open-settings]');await click('[data-settings-tab="tags"]');
  await choose('[data-tag-manager]',shared);
  await input('[data-tag-rename-label]','Phase24 renamed Café');await click('[data-tag-rename]');
  await until('document.querySelector("[data-tag-manager] [data-tag-selected-id]")?.textContent.includes("Phase24 renamed Café")','revisioned tag rename');
  if(await evaluate('document.querySelector("[data-tag-manager] [data-tag-selected-id]").dataset.tagSelectedId')!==sharedID)throw Error('Rename replaced the stable tag identity');
  await choose('[data-tag-manager]',independent);
  const targetID=await evaluate('document.querySelector("[data-tag-manager] [data-tag-selected-id]").dataset.tagSelectedId');
  await choose('[data-tag-manager]','Phase24 renamed Café');
  await click('[data-tag-open-merge]');
  await input('[data-tag-merge-target] [data-tag-search]',independent);
  await until(`!!document.querySelector('[data-tag-merge-target] [data-tag-choice="${targetID}"]:enabled')`,'merge destination by name');
  await click(`[data-tag-merge-target] [data-tag-choice="${targetID}"]`);await click('[data-tag-merge-preview]');
  await until('!!document.querySelector("[data-tag-impact]")','explicit merge impact preview');
  await evaluate(`(()=>{const field=document.querySelector('[data-tag-confirm]');field.checked=true;field.dispatchEvent(new Event('change',{bubbles:true}))})()`);
  await click('[data-tag-merge]');
  await until('!!document.querySelector("[data-tag-deleted]")','recoverable source merge');
  await click('[data-tag-history]');
  await until('!!document.querySelector(\'[data-tag-history-action="merge"] [data-tag-restore]\')','recoverable merge history');
  await click('[data-tag-history-action="merge"] [data-tag-restore]');
  await until('!document.querySelector("[data-tag-manager] [data-tag-deleted]")&&!!document.querySelector("[data-tag-manager] [data-tag-selected-id]")','revision-fenced merge restoration');
  for(const label of ['Phase24 renamed Café',independent]){
    await choose('[data-tag-manager]',label);await click('[data-tag-delete-preview]');
    await until('!!document.querySelector("[data-tag-impact]")','explicit delete impact preview');
    await evaluate(`(()=>{const field=document.querySelector('[data-tag-confirm]');field.checked=true;field.dispatchEvent(new Event('change',{bubbles:true}))})()`);
    await click('[data-tag-delete]');await until('!!document.querySelector("[data-tag-deleted]")','catalog-only tag deletion');
  }
  await click('[data-close-settings]');
  await click('[data-clear-photo-selection]');
  console.log('PASS real Chrome tag normalization, mixed bulk add/remove, any/all/exclude, search, rename, merge/history restore and catalog-only deletion');
}
