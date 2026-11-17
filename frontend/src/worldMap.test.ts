import {describe,it,expect} from 'vitest';
import {mapPoint,mapLocation,radiusPath,searchWorld,validCenter} from './worldMap';
import world from './worldData.json';
describe('offline world location picker',()=>{
  it('ships land contours and a searchable public-domain world index',()=>{
    expect(world.land.startsWith('M')).toBe(true);
    expect(world.places.length).toBeGreaterThan(1000);
    expect(searchWorld(world.places,'Berlin Germany').some(place=>place.label.includes('Berlin'))).toBe(true);
    expect(searchWorld(world.places,'München').some(place=>place.label.includes('Munich'))).toBe(true);
    expect(searchWorld(world.places,'')).toEqual([]);
  });
  it.each([[0,0],[90,180],[-90,-180],[52.52,13.4]])('round trips the world projection at %s,%s',(latitude,longitude)=>{
    const point=mapPoint(latitude,longitude);
    const result=mapLocation(point.x,point.y);
    expect(result.latitude).toBeCloseTo(latitude,10);
    expect(result.longitude).toBeCloseTo(longitude,10);
  });
  it('rejects nonfinite or out-of-range coordinates',()=>{
    expect(validCenter(NaN,0)).toBe(false);expect(validCenter(0,Infinity)).toBe(false);
    expect(validCenter(91,0)).toBe(false);expect(validCenter(0,181)).toBe(false);
    expect(validCenter(0,0)).toBe(true);
  });
  it('splits the geodesic radius boundary across the date line without drawing a false chord',()=>{
    const path=radiusPath({latitude:0,longitude:179.9,radiusKm:100,label:''});
    expect(path.match(/M/g)!.length).toBeGreaterThan(1);
    expect(path).not.toMatch(/NaN|Infinity/);
    for(const segment of path.split('M').filter(Boolean)){
      const points=segment.split('L').map(pair=>Number(pair.split(',')[0]));
      for(let index=1;index<points.length;index++)expect(Math.abs(points[index]!-points[index-1]!)).toBeLessThan(360);
    }
    expect(radiusPath({latitude:90,longitude:0,radiusKm:100,label:''})).not.toMatch(/NaN|Infinity/);
  });
});
