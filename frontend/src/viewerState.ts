import type {BrowseItem} from './contracts';

const filmstripLimit=24;

export function viewerSourceKey(photo:BrowseItem,attempt:number):string{
  return JSON.stringify([photo.id,photo.fileId,photo.sourceRevision,attempt]);
}

export function refreshViewedPhoto(active:BrowseItem,photo:BrowseItem):BrowseItem{
  if(active.id!==photo.id)return active;
  return active.fileId===photo.fileId?{...photo}:{...active,description:photo.description,revision:photo.revision,private:photo.private,variants:photo.variants};
}

export function viewerFilmstrip(selected:Iterable<BrowseItem>,visible:BrowseItem[],active:BrowseItem|null):BrowseItem[]{
  const items=new Map<string,BrowseItem>();
  for(const photo of selected){if(items.size===filmstripLimit)break;items.set(photo.id,photo)}
  for(const photo of visible){if(items.size===filmstripLimit)break;items.set(photo.id,photo)}
  if(active&&items.has(active.id))items.set(active.id,active);
  const result=[...items.values()];
  return active&&!items.has(active.id)?[active,...result.slice(0,filmstripLimit-1)]:result;
}

export function nearbyFilmstrip(active:BrowseItem,index:number,at:(index:number)=>BrowseItem|undefined):BrowseItem[]{
  const before:BrowseItem[]=[],after:BrowseItem[]=[];
  if(index<0)return [active];
  for(let offset=1;offset<filmstripLimit;offset++){
    const previous=before.length===offset-1?at(index-offset):undefined;
    const next=after.length===offset-1?at(index+offset):undefined;
    if(previous)before.push(previous);
    if(next)after.push(next);
    if(!previous&&!next)break;
  }
  const start=Math.min(before.length,Math.max(Math.floor((filmstripLimit-1)/2),filmstripLimit-1-after.length));
  return viewerFilmstrip(before.slice(0,start).reverse(),[active,...after],active);
}
