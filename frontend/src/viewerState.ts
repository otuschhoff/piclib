import type {BrowseItem} from './contracts';

export function viewerSourceKey(photo:BrowseItem,attempt:number):string{
  return JSON.stringify([photo.id,photo.fileId,photo.sourceRevision,attempt]);
}

export function refreshViewedPhoto(active:BrowseItem,photo:BrowseItem):BrowseItem{
  return active.id===photo.id?{...active,description:photo.description,revision:photo.revision}:active;
}

export function viewerFilmstrip(selected:Iterable<BrowseItem>,visible:BrowseItem[],active:BrowseItem|null):BrowseItem[]{
  const items=new Map<string,BrowseItem>();
  for(const photo of selected){if(items.size===24)break;items.set(photo.id,photo)}
  for(const photo of visible){if(items.size===24)break;items.set(photo.id,photo)}
  if(active&&items.has(active.id))items.set(active.id,active);
  const result=[...items.values()];
  return active&&!items.has(active.id)?[active,...result.slice(0,23)]:result;
}
