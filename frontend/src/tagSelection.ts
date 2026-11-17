export interface TagTarget {id:string;revision:string}
export interface TagChoice {id:string;label:string;revision:string}
export type TagFilterMode='any'|'all'|'exclude';
export type TagFilters=Record<TagFilterMode,TagChoice[]>;

export function setTagMatch(filters:TagFilters,mode:'all'|'any'):TagFilters{
  const selected=[...new Map([...filters.all,...filters.any].map(tag=>[tag.id,tag])).values()];
  return {all:mode==='all'?selected:[],any:mode==='any'?selected:[],exclude:filters.exclude};
}

export function freezeTagSelection(photos:readonly TagTarget[]):TagTarget[]{
  const ids=new Set<string>();
  return photos.map(photo=>{
    if(!photo.id||ids.has(photo.id)||!/^[1-9]\d*$/.test(photo.revision))throw Error('Invalid or duplicate stable photo selection');
    ids.add(photo.id);return {id:photo.id,revision:photo.revision};
  });
}

export function chooseTagFilter(filters:TagFilters,mode:TagFilterMode,tag:TagChoice):TagFilters{
  if(!tag.id)throw Error('A tag filter requires a stable tag identity');
  const next={any:filters.any.filter(item=>item.id!==tag.id),all:filters.all.filter(item=>item.id!==tag.id),exclude:filters.exclude.filter(item=>item.id!==tag.id)};
  next[mode]=[...next[mode],{...tag}];return next;
}

export function removeTagFilter(filters:TagFilters,id:string):TagFilters{
  return {any:filters.any.filter(item=>item.id!==id),all:filters.all.filter(item=>item.id!==id),exclude:filters.exclude.filter(item=>item.id!==id)};
}
