import type {Client} from './api';

export async function checkNormalizedMigration(client:Client,until:(test:()=>boolean)=>Promise<void>,click:(text:string)=>void,field:(scope:Element,label:string,value:string)=>void):Promise<void>{
  const adapters=await client.library.migrationAdapters();
  if(adapters.appleSupported||adapters.normalizedFormat!=='piclib-normalized-v1')throw Error('Native migration misrepresents Apple adapter compatibility');
  const destination=(await client.library.operationRoots()).roots.find(r=>r.root.name==='native-managed'&&r.writeApproved);
  const photo=(await client.library.browse(new URLSearchParams({format:'jpeg'}))).items[0];
  if(!destination||!photo)throw Error('Owned native migration roots/media unavailable');
  const file=(await client.library.files(photo.id)).files.find(f=>f.id===photo.fileId);
  if(!file)throw Error('Native migration source observation unavailable');
  const manifest={format:'piclib-normalized-v1',library:crypto.randomUUID(),application:'Owned native normalized fixture',schema:'synthetic-contract-v1',snapshot:'d'.repeat(64),assets:[{
    id:'asset',title:'Native migration fixture',fields:[{name:'tags',value:['Native migration']},{name:'source.favorite',value:true}],versions:[{id:'version',title:'Source original',fields:[],resources:[{id:'resource',kind:'media',availability:'present',root:file.rootId,path:file.path,sha256:file.sha256,format:'jpeg',role:'original',reuseFile:''}],preserved:{recipe:'owned synthetic preservation'}}]
  }],albums:[{id:'album',parent:'',name:'Native migration album',kind:'manual',assets:['asset']}]};
  const panel=document.querySelector<HTMLDetailsElement>('[data-migrations]');
  if(!panel)throw Error('Native migration panel missing');
  panel.open=true;
  await until(()=>!![...panel.querySelectorAll('option')].find(o=>o.value===destination.root.id));
  field(panel,'Manifest JSON',JSON.stringify(manifest));field(panel,'Separate destination',destination.root.id);
  await until(()=>![...panel.querySelectorAll<HTMLButtonElement>('button')].find(b=>b.innerText==='Prepare migration preview')?.disabled);
  click('Prepare migration preview');
  await until(()=>panel.textContent?.includes('1 verified copies')===true);
  const consent=[...panel.querySelectorAll('label')].find(l=>l.textContent?.startsWith(' I reviewed')||l.textContent?.includes('I reviewed the normalized source data'))?.querySelector<HTMLInputElement>('input');
  if(!consent)throw Error('Native migration explicit consent missing');consent.click();
  await until(()=>![...panel.querySelectorAll<HTMLButtonElement>('button')].find(b=>b.innerText==='Approve normalized migration')?.disabled);
  click('Approve normalized migration');
  let run=(await client.library.migrations()).runs.find(r=>r.library===manifest.library);
  const deadline=Date.now()+15000;
  while(run&&run.state!=='completed'&&Date.now()<deadline){await new Promise(r=>setTimeout(r,30));run=(await client.library.migrations()).runs.find(r=>r.library===manifest.library)}
  if(!run||run.state!=='completed')throw Error('Native normalized copy did not complete');
  const detail=await client.library.migration(run.id);
  if(!detail.report.includes(file.sha256)||!detail.report.includes('owned synthetic preservation'))throw Error('Native preservation report omitted source identity or recipe');
  click('Refresh migration history');
  await until(()=>panel.textContent?.includes('Download saved preservation report')===true);
  const repeated=await client.library.prepareMigration({requestId:crypto.randomUUID(),destinationRoot:destination.root.id,manifest:JSON.stringify(manifest)});
  if(repeated.copies!==0)throw Error('Native reimport duplicated verified bytes');
  await client.library.applyMigration({id:repeated.id,token:repeated.token,confirmed:true});
  const imported=await client.library.browse(new URLSearchParams({q:'Native migration fixture'}));
  if(imported.total!==1)throw Error('Native reimport duplicated source asset identity');
}
