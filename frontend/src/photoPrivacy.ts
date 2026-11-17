import type {BrowseItem,BrowseVariant,PhotoSummary} from './contracts';

export function privacySelection(photo:BrowseItem,selected:ReadonlyMap<string,BrowseItem>):BrowseItem[]{
  return selected.has(photo.id)?[...selected.values()]:[photo];
}

export function privacyPhotos(selection:readonly BrowseItem[]):{id:string;revision:string}[]{
  const photos=new Map<string,string>();
  for(const photo of selection){
    for(const member of [photo,...photo.variants]){
      const revision=photos.get(member.id);
      if(revision!==undefined&&revision!==member.revision)throw Error('Photo variants changed; refresh before changing privacy.');
      photos.set(member.id,member.revision);
    }
  }
  if(photos.size===0)throw Error('Select at least one picture before changing privacy.');
  if(photos.size>200)throw Error('Privacy changes are limited to 200 photos including JPEG/ORF variants. Select fewer pictures; nothing was changed.');
  return [...photos].map(([id,revision])=>({id,revision}));
}

export function privacyState(photo:BrowseItem):'public'|'private'|'mixed'{
  const members=[photo,...photo.variants];
  return members.every(member=>member.private)?'private':members.some(member=>member.private)?'mixed':'public';
}

export function privacyLabel(photo:BrowseItem):string{
  const state=privacyState(photo);
  return state==='private'?'Private (owner only)':state==='mixed'?'Some variants are private':'Public';
}

export function refreshPrivacy(photo:BrowseItem,updated:Pick<PhotoSummary,'id'|'revision'|'private'>[]):BrowseItem{
  const changes=new Map(updated.map(item=>[item.id,item]));
  const refresh=(member:BrowseVariant):BrowseVariant=>{
    const change=changes.get(member.id);
    return change?{...member,revision:change.revision,private:change.private}:member;
  };
  return {...refresh(photo),coalesced:photo.coalesced,variants:photo.variants.map(refresh)};
}
