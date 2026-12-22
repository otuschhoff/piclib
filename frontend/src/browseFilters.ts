export interface FilterChoice {id:string;label:string;smart?:boolean}
export type MatchMode='all'|'any';
export interface NearbyLocation {latitude:number;longitude:number;radiusKm:number;label:string}
export interface PhotoFilters {
  name:string;dir?:string;dateFrom:string;dateTo:string;near:NearbyLocation|null;
  albums:FilterChoice[];albumMode:MatchMode;people:FilterChoice[];peopleMode:MatchMode;
}

export function appendPhotoFilters(parameters:URLSearchParams,filters:PhotoFilters):void{
  if(filters.name)parameters.set('name',filters.name);
  if(filters.dir)parameters.set('dir',filters.dir);
  if(filters.dateFrom)parameters.set('dateFrom',filters.dateFrom);
  if(filters.dateTo)parameters.set('dateTo',filters.dateTo);
  if(filters.near)parameters.set('near',[filters.near.latitude,filters.near.longitude,filters.near.radiusKm].join(','));
  if(filters.albums.length)parameters.set(filters.albumMode==='all'?'albumAll':'albumAny',filters.albums.map(choice=>choice.id).join(','));
  if(filters.people.length)parameters.set(filters.peopleMode==='all'?'personAll':'personAny',filters.people.map(choice=>choice.id).join(','));
}

export function validDateRange(from:string,to:string):boolean{
  const valid=(value:string)=>!value||(/^\d{4}-\d{2}-\d{2}$/.test(value)&&value.slice(0,4)!=='0000'&&Number.isFinite(Date.parse(value))&&new Date(value).toISOString().slice(0,10)===value);
  return valid(from)&&valid(to)&&(!from||!to||from<=to);
}
