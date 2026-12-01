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
