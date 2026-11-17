import type {NearbyLocation} from './browseFilters';
export interface PlaceChoice {label:string;latitude:number;longitude:number}
export interface WorldPlace extends PlaceChoice {aliases:string}
export const earthRadiusKm=6371.0088;
export function normalizePlace(value:string):string{return value.normalize('NFD').replace(/\p{Diacritic}/gu,'').toLocaleLowerCase()}
export function searchWorld(places:WorldPlace[],query:string):PlaceChoice[]{
  const words=normalizePlace(query).trim().split(/\s+/).filter(Boolean);
  if(!words.length)return [];
  return places.filter(place=>words.every(word=>normalizePlace(place.label+';'+place.aliases).includes(word))).slice(0,8).map(({label,latitude,longitude})=>({label,latitude,longitude}));
}
export function validCenter(latitude:number,longitude:number):boolean{return Number.isFinite(latitude)&&Number.isFinite(longitude)&&Math.abs(latitude)<=90&&Math.abs(longitude)<=180}
export function mapPoint(latitude:number,longitude:number):{x:number;y:number}{return {x:(longitude+180)*2,y:(90-latitude)*2}}
export function mapLocation(x:number,y:number):PlaceChoice{
  return {latitude:Math.max(-90,Math.min(90,90-y/2)),longitude:Math.max(-180,Math.min(180,x/2-180)),label:''};
}
export function radiusPath(near:NearbyLocation):string{
  const radians=Math.PI/180,lat=near.latitude*radians,lon=near.longitude*radians,distance=near.radiusKm/earthRadiusKm;
  let path='',previous:number|undefined;
  for(let degrees=0;degrees<=360;degrees+=3){
    const bearing=degrees*radians;
    const latitude=Math.asin(Math.max(-1,Math.min(1,Math.sin(lat)*Math.cos(distance)+Math.cos(lat)*Math.sin(distance)*Math.cos(bearing))));
    const longitude=lon+Math.atan2(Math.sin(bearing)*Math.sin(distance)*Math.cos(lat),Math.cos(distance)-Math.sin(lat)*Math.sin(latitude));
    const point=mapPoint(latitude/radians,((longitude/radians+540)%360)-180);
    path+=(previous===undefined||Math.abs(point.x-previous)>360?'M':'L')+point.x.toFixed(3)+','+point.y.toFixed(3);
    previous=point.x;
  }
  return path;
}
