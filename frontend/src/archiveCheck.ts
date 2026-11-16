import type {Client} from './api';

function ownedStoredZIP(name:string,data:Uint8Array<ArrayBuffer>):Uint8Array<ArrayBuffer>{
  const filename=new TextEncoder().encode(name),local=new Uint8Array(30+filename.length+data.length),central=new Uint8Array(46+filename.length),end=new Uint8Array(22);
  let crc=0xffffffff;
  for(const byte of data){crc^=byte;for(let bit=0;bit<8;bit++)crc=(crc>>>1)^((crc&1)?0xedb88320:0)}
  crc=(crc^0xffffffff)>>>0;
  const header=new DataView(local.buffer),directory=new DataView(central.buffer),footer=new DataView(end.buffer);
  header.setUint32(0,0x04034b50,true);header.setUint16(4,20,true);header.setUint32(14,crc,true);header.setUint32(18,data.length,true);header.setUint32(22,data.length,true);header.setUint16(26,filename.length,true);
  local.set(filename,30);local.set(data,30+filename.length);
  directory.setUint32(0,0x02014b50,true);directory.setUint16(4,20,true);directory.setUint16(6,20,true);directory.setUint32(16,crc,true);directory.setUint32(20,data.length,true);directory.setUint32(24,data.length,true);directory.setUint16(28,filename.length,true);central.set(filename,46);
  footer.setUint32(0,0x06054b50,true);footer.setUint16(8,1,true);footer.setUint16(10,1,true);footer.setUint32(12,central.length,true);footer.setUint32(16,local.length,true);
  const result=new Uint8Array(local.length+central.length+end.length);result.set(local);result.set(central,local.length);result.set(end,local.length+central.length);
  return result;
}

export async function checkNativeArchives(client:Client,until:(test:()=>boolean)=>Promise<void>,click:(text:string)=>void,field:(scope:Element,label:string,value:string)=>void):Promise<void>{
  const intake=document.querySelector<HTMLDetailsElement>('[data-special-intake]');if(intake)intake.open=true;
  const panel=document.querySelector<HTMLDetailsElement>('[data-archives]');
  if(!panel)throw Error('Native archive staging panel missing');
  panel.open=true;
  await until(()=>[...panel.querySelectorAll<HTMLButtonElement>('button')].some(button=>button.innerText==='Refresh private archive sets'&&!button.disabled));
  function consent(prefix:string):void{
    const box=[...panel!.querySelectorAll('label')].find(label=>label.textContent?.trim().startsWith(prefix))?.querySelector<HTMLInputElement>('input[type=checkbox]');
    if(!box)throw Error('Native archive consent missing: '+prefix);box.click();
  }
  async function press(text:string):Promise<void>{await until(()=>[...panel!.querySelectorAll<HTMLButtonElement>('button')].some(button=>button.innerText===text&&!button.disabled));click(text)}
  field(panel,'Declared ZIP part count','2');consent('I declare this exact numbered part count');
  await press('Declare private archive set');
  await until(()=>panel.textContent?.includes('State incomplete')===true);
  const declared=(await client.library.archives()).archives.find(item=>item.state==='incomplete');
  if(!declared)throw Error('Native numbered archive declaration not persisted');
  const source=(await client.library.browse(new URLSearchParams({q:'phase21-takeout',format:'jpeg'}))).items[0];
  if(!source)throw Error('Owned native archive photo missing');
  const original=await fetch('/api/v1/media/files/'+encodeURIComponent(source.fileId)+'/original?revision='+encodeURIComponent(source.sourceRevision));
  if(!original.ok)throw Error('Owned native archive bytes unavailable');
  const data=new Uint8Array(await original.arrayBuffer()),metadata=new TextEncoder().encode('{"title":"archive-owned.jpg","description":"Owned native archive fixture","photoTakenTime":{"timestamp":"1388758853"},"creationTime":{"timestamp":"1515521977"}}');
  async function submit(number:number,zip:Uint8Array<ArrayBuffer>):Promise<void>{
    field(panel!,'First submitted part number',String(number));
    const input=panel!.querySelector<HTMLInputElement>('input[type=file]');
    if(!input)throw Error('Native ZIP file chooser missing');
    const transfer=new DataTransfer();transfer.items.add(new File([zip],'owned-part-'+number+'.zip',{type:'application/zip'}));input.files=transfer.files;input.dispatchEvent(new Event('change',{bubbles:true}));
    await press('Upload exactly mapped archive parts');
    await until(()=>panel!.textContent?.includes(number===1?'1/2 verified numbered parts':'2/2 verified numbered parts')===true);
  }
  await submit(1,ownedStoredZIP('Takeout/Google Photos/Album/archive-owned.jpg',data));
  const extract=[...panel.querySelectorAll<HTMLButtonElement>('button')].find(button=>button.innerText==='Extract verified private ZIP set');
  if(!extract?.disabled||(await client.library.archive(declared.id)).state!=='incomplete')throw Error('Native incomplete archive enabled extraction or claimed ready');
  await submit(2,ownedStoredZIP('Takeout/Google Photos/Album/archive-owned.jpg.json',metadata));
  consent('I approve bounded extraction');
  await press('Extract verified private ZIP set');
  await until(()=>panel.textContent?.includes('State ready')===true);
  const ready=await client.library.archive(declared.id);
  if(!ready.rootId||ready.entries.length!==2||!ready.manifestSha256)throw Error('Native extraction evidence incomplete');
  consent('I approve read-only inherited collection classification');
  await press('Classify private archive collections');
  let found=false;
  const end=Date.now()+15000;
  while(Date.now()<end){
    const detected=(await client.library.collections()).collections.some(scope=>scope.rootId===ready.rootId&&scope.type==='google_photos_takeout'&&scope.staged);
    const completed=(await client.library.jobs()).jobs.some(job=>job.rootId===ready.rootId&&job.kind==='scan-reference-v1'&&job.state==='completed');
    if(detected&&completed){found=true;break}
    await new Promise(resolve=>setTimeout(resolve,30));
  }
  if(!found)throw Error('Native staged archive did not use shared inherited classification');
  consent('I approve deletion of this owned private stage');
  await press('Discard owned archive staging');
  await until(()=>panel.textContent?.includes('State discarded')===true);
  if((await client.library.archive(declared.id)).rootId)throw Error('Discarded native archive retained source authority');
  panel.open=false;
}
