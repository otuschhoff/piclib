import {describe, expect, it} from 'vitest';
import type {MetadataResult} from './contracts';
import {
  locationEdit, maxZoom, mercatorLimit, normalizeCamera, panCamera, parseCoordinates,
  project, projectWorldOutline, unproject, visibleTiles, worldCopies, zoomCamera,
} from './photoLocationMap';

describe('photo location map', () => {
  it('uses the same Web Mercator space for the outline and geographic pins', () => {
    expect(projectWorldOutline('M360,180L720,0Z')).toBe('M0.5000000,0.5000000L1.0000000,0.0000000Z');
    const vienna = {latitude:48.2, longitude:16.4};
    const result = unproject(project(vienna));
    expect(result.latitude).toBeCloseTo(vienna.latitude, 10);
    expect(result.longitude).toBeCloseTo(vienna.longitude, 10);
    expect(unproject(project({latitude:-90,longitude:180}))).toEqual({latitude:-mercatorLimit,longitude:-180});
  });

  it('wraps horizontal tile indices but never asks for tiles beyond the poles', () => {
    expect(visibleTiles({x:0,y:0,zoom:2},512,512)).toEqual([
      {z:2,x:3,y:0,column:-1},
      {z:2,x:0,y:0,column:0},
    ]);
    expect(worldCopies({x:0,y:0,zoom:2},512)).toEqual([-1,0]);
    expect(visibleTiles({x:0,y:1,zoom:2},512,512).map(tile=>tile.y)).toEqual([3,3]);
    expect(visibleTiles({x:0,y:0,zoom:2},0,512)).toEqual([]);
  });

  it('keeps the cursor anchored on zoom and clamps the zoom and vertical pan', () => {
    const start = {x:.17,y:.8,zoom:5};
    const offset = {x:150,y:-75};
    const before = panCamera(start,offset.x,offset.y);
    const after = panCamera(zoomCamera(start,1,offset),offset.x,offset.y);
    expect(after.x).toBeCloseTo(before.x, 12);
    expect(after.y).toBeCloseTo(before.y, 12);
    expect(zoomCamera(start,100,offset).zoom).toBe(maxZoom);
    expect(zoomCamera(start,-100,offset).zoom).toBe(0);
    expect(normalizeCamera(panCamera({x:.9,y:.8,zoom:0},64,100)).x).toBeCloseTo(.15);
    expect(panCamera(start,0,1e6).y).toBe(1);
  });

  it('accepts valid exact coordinates, not empty or out-of-range values', () => {
    expect(parseCoordinates('90','180')).toEqual({latitude:90,longitude:180});
    expect(parseCoordinates('','0')).toBeNull();
    expect(parseCoordinates('0','')).toBeNull();
    expect(parseCoordinates('0','181')).toBeNull();
    expect(parseCoordinates('NaN','0')).toBeNull();
  });
});

describe('location-only catalog edit', () => {
  const base:MetadataResult = {
    photoId:'photo', revision:'42', policyRevision:'7', catalogRevision:'99', description:'Keep me',
    timezone:'UTC', date:null, dateUTC:'', dateIssue:'', assumedUTC:false, tags:['keep'], rating:4, fields:[], approximateLocation:'',
    location:{
      latitude:48.2, longitude:16.4, altitude:173, country:'Austria', city:'Vienna', place:'Old place',
      placeProvider:'previous provider', placeAttribution:'previous credit',
    },
  };
  it('uses the supplied snapshot revisions and only changes location', () => {
    expect(locationEdit(base,{latitude:1,longitude:2},null)).toEqual({
      expectedRevision:'42', expectedPolicyRevision:'7', clear:[],
      description:null, date:null, tags:null, rating:null,
      location:{latitude:1,longitude:2,altitude:null,city:'',country:'',place:'',placeProvider:'',placeAttribution:''},
    });
  });
  it('retains altitude and locality for the same coordinates and attaches online attribution', () => {
    expect(locationEdit(base,{latitude:48.2,longitude:16.4},null).location).toEqual(base.location);
    expect(locationEdit(base,{latitude:48.2,longitude:16.4},{label:'New place',provider:'configured',attribution:'credit'}).location)
      .toEqual({...base.location,place:'New place',placeProvider:'configured',placeAttribution:'credit'});
  });
});
