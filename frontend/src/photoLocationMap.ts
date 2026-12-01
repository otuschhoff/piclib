import type {MetadataCommand, MetadataLocation, MetadataResult} from './contracts';
import {validCenter} from './worldMap';

export interface Point {x:number; y:number}
export interface Coordinates {latitude:number; longitude:number}
export interface Camera extends Point {zoom:number}
export interface PlaceName {label:string; provider:string; attribution:string}
export const tileSize = 256;
export const maxZoom = 16; // Limit enforced by the tile proxy.
export const mercatorLimit = Math.atan(Math.sinh(Math.PI)) * 180 / Math.PI;
const wrap = (n:number, length:number) => ((n % length) + length) % length;
const clamp = (n:number, min:number, max:number) => Math.min(max, Math.max(min, n));

export function project({latitude, longitude}:Coordinates):Point {
  const radians = clamp(latitude, -mercatorLimit, mercatorLimit) * Math.PI / 180;
  return {x:(longitude + 180) / 360, y:clamp((1 - Math.asinh(Math.tan(radians)) / Math.PI) / 2, 0, 1)};
}

export function unproject({x,y}:Point):Coordinates {
  return {longitude:wrap(x, 1) * 360 - 180, latitude:Math.atan(Math.sinh(Math.PI * (1 - 2 * clamp(y, 0, 1)))) * 180 / Math.PI};
}

export const worldSize = (zoom:number) => tileSize * 2 ** zoom;
export const normalizeCamera = (camera:Camera):Camera => ({...camera, x:wrap(camera.x, 1), y:clamp(camera.y, 0, 1)});

export function panCamera(camera:Camera, dx:number, dy:number):Camera {
  const size = worldSize(camera.zoom);
  return {...camera, x:camera.x + dx / size, y:clamp(camera.y + dy / size, 0, 1)};
}

export function zoomCamera(camera:Camera, step:number, offset:Point):Camera {
  const zoom = clamp(camera.zoom + step, 0, maxZoom);
  const factor = 1 / worldSize(camera.zoom) - 1 / worldSize(zoom);
  return normalizeCamera({zoom, x:camera.x + offset.x * factor, y:camera.y + offset.y * factor});
}

export function worldCopies(camera:Camera, width:number):number[] {
  if (width <= 0) return [];
  const half = width / (2 * worldSize(camera.zoom));
  const first = Math.floor(camera.x - half);
  return Array.from({length:Math.ceil(camera.x + half) - first}, (_,i) => first + i);
}

export function visibleTiles(camera:Camera, width:number, height:number) {
  if (width <= 0 || height <= 0) return [];
  const count = 2 ** camera.zoom;
  const cx = camera.x * count, cy = camera.y * count;
  const halfX = width / (2 * tileSize), halfY = height / (2 * tileSize);
  const tiles = [];
  for (let column = Math.floor(cx - halfX); column < Math.ceil(cx + halfX); column++) {
    for (let y = Math.max(0, Math.floor(cy - halfY)); y < Math.min(count, Math.ceil(cy + halfY)); y++) {
      tiles.push({z:camera.zoom, x:wrap(column,count), y, column});
    }
  }
  return tiles;
}

// The bundled Natural Earth outline is an absolute M/L/Z path on a 720×360 lon/lat grid.
export function projectWorldOutline(path:string):string {
  return path.replace(/([ML])([\d.]+),([\d.]+)/g, (_,command:string,x:string,y:string) => {
    const point = project({longitude:Number(x) / 2 - 180, latitude:90 - Number(y) / 2});
    return `${command}${point.x.toFixed(7)},${point.y.toFixed(7)}`;
  });
}

export function parseCoordinates(latitude:string, longitude:string):Coordinates|null {
  const lat = Number(latitude), lon = Number(longitude);
  return latitude.trim() && longitude.trim() && validCenter(lat, lon) ? {latitude:lat, longitude:lon} : null;
}

export function locationCoordinates(location:MetadataLocation|null|undefined):Coordinates|null {
  if (location?.latitude == null || location.longitude == null || !validCenter(location.latitude, location.longitude)) return null;
  return {latitude:location.latitude, longitude:location.longitude};
}

export function locationEdit(base:MetadataResult, point:Coordinates, name:PlaceName|null):MetadataCommand {
  const current = base.location;
  const unchanged = current?.latitude === point.latitude && current.longitude === point.longitude;
  return {
    expectedRevision:base.revision, expectedPolicyRevision:base.policyRevision,
    description:null, date:null, tags:null, rating:null, clear:[],
    location:{
      ...point, altitude:unchanged ? current.altitude : null,
      city:unchanged ? current.city : '', country:unchanged ? current.country : '',
      place:name?.label ?? (unchanged ? current.place : ''),
      placeProvider:name?.provider ?? (unchanged ? current.placeProvider : ''),
      placeAttribution:name?.attribution ?? (unchanged ? current.placeAttribution : ''),
    },
  };
}
