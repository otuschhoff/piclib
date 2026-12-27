import type {BrowseItem,BrowseVariant} from './contracts';

export function photoFilename(photo:Pick<BrowseVariant,'path'>):string{
  const name=photo.path.split('/').pop()||'Untitled',dot=name.lastIndexOf('.');
  return dot>0?name.slice(0,dot):name;
}

const managedDatePrefix=/^(?:\d{4}(?:-\d{2}(?:-\d{2})?)?(?:\s*-\s*\d{2}-\d{2}-\d{2})?|Unknown Date)\s+-\s+/i;
const managedTrailingSuffix=/(?:\s+-\s+v\d+)?\s+\([0-9a-z]+\)$/i;
const redundantMediaExt=/\.(?:jpe?g|png|heic|heif|webp|tiff?|orf|cr2|cr3|nef|arw|dng|rw2|gif|bmp)$/i;
const embeddedDateTimePatterns=[
  /(?<!\d)(?:19|20)\d{2}[-_.]?(?:0[1-9]|1[0-2])[-_.]?(?:0[1-9]|[12]\d|3[01])[T_ .\-]+(?:[01]\d|2[0-3])[-_.:]?[0-5]\d(?:[-_.:]?[0-5]\d)?(?:\.\d+)?(?!\d)/g,
  /(?<!\d)(?:19|20)\d{2}[-_.](?:0[1-9]|1[0-2])[-_.](?:0[1-9]|[12]\d|3[01])(?!\d)/g,
  /(?<!\d)(?:19|20)\d{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12]\d|3[01])(?!\d)/g,
];
const bareCameraPrefix=/^(?:img|pxl|dsc|dscn|dscf|vid|mov|photo|pic|image|screenshot|bildschirmfoto|whatsapp\s*image|signal|mvimg|burst|pano|hdr|raw)(?:\s*\(\d+\))?$/i;
const noNameMarker=/^\(?\s*no name\s*\)?$/i;

export interface PhotoDisplayTitle {
  text: string;
  unnamed: boolean;
}

function cleanNameCandidate(raw:string,hasResolvedDate:boolean):PhotoDisplayTitle{
  const trimmed=raw.trim();
  if(!trimmed)return {text:'no name',unnamed:true};
  if(noNameMarker.test(trimmed))return {text:'no name',unnamed:true};
  const noExt=trimmed.replace(redundantMediaExt,'').trim();
  if(!noExt||noNameMarker.test(noExt))return {text:'no name',unnamed:true};
  if(!hasResolvedDate)return {text:noExt,unnamed:false};
  let out=noExt;
  let stripped=false;
  for(const pattern of embeddedDateTimePatterns){
    const next=out.replace(pattern,' ');
    if(next!==out){
      stripped=true;
      out=next;
    }
  }
  if(!stripped)return {text:noExt,unnamed:false};
  out=out
    .replace(/\s*[-–—]\s*(?=[-–—\s]*$)/g,'')
    .replace(/^[\s\-_.,]+|[\s\-_.,]+$/g,'')
    .replace(/([\-_])\s*[\-_]+/g,'$1')
    .replace(/\s{2,}/g,' ')
    .replace(/\s+([\-_])\s+/g,'$1')
    .trim();
  if(!out||noNameMarker.test(out)||bareCameraPrefix.test(out))return {text:'no name',unnamed:true};
  return {text:out,unnamed:false};
}

export function photoDisplayTitle(photo:Pick<BrowseVariant,'path'|'description'>&Partial<Pick<BrowseVariant,'date'|'dateState'>>):PhotoDisplayTitle{
  const hasResolvedDate=Boolean(photo.date?.trim())||(Boolean(photo.dateState)&&photo.dateState!=='unknown');
  const desc=photo.description?.trim()??'';
  if(desc){
    const firstLine=desc.split(/\r?\n/,1)[0]?.trim()??'';
    if(firstLine){
      const fromDesc=cleanNameCandidate(firstLine,hasResolvedDate);
      if(!fromDesc.unnamed)return fromDesc;
    }
  }
  const stem=photoFilename(photo);
  if(stem==='Untitled')return {text:'no name',unnamed:true};
  const strippedStem=stem.replace(managedDatePrefix,'').replace(managedTrailingSuffix,'').trim();
  const hasDatePrefix=strippedStem!==stem;
  return cleanNameCandidate(strippedStem||stem,hasResolvedDate||hasDatePrefix);
}

export function photoDisplayName(photo:Pick<BrowseVariant,'path'|'description'>&Partial<Pick<BrowseVariant,'date'|'dateState'>>):string{
  return photoDisplayTitle(photo).text;
}

export function photoType(photo:Pick<BrowseItem,'coalesced'|'format'>):string{
  return photo.coalesced?'JPEG+ORF':photo.format.toUpperCase();
}

export function photoVariant(tile:BrowseItem,variant:BrowseVariant):BrowseItem{
  return {...variant,coalesced:tile.coalesced,variants:tile.variants};
}

export function viewedVariant(tile:BrowseItem,active:BrowseVariant):BrowseItem|undefined{
  if(tile.id===active.id)return tile;
  const variant=tile.variants.find(item=>item.id===active.id);
  return variant?photoVariant(tile,variant):undefined;
}

export function refreshVariantSource(tile:BrowseItem,updated:BrowseVariant):BrowseItem{
  const refresh=(photo:BrowseVariant)=>photo.fileId===updated.fileId?{...photo,revision:updated.revision,fileRevision:updated.fileRevision,sourceRevision:updated.sourceRevision}:photo;
  return {...refresh(tile),coalesced:tile.coalesced,variants:tile.variants.map(refresh)};
}

export function refreshViewerTile(tile:BrowseItem,refreshed:BrowseItem):BrowseItem{
  if(tile.id===refreshed.id)return refreshed;
  const canonical=viewedVariant(refreshed,tile);
  return canonical?{...canonical,coalesced:tile.coalesced}:{...tile,coalesced:false,variants:[]};
}
