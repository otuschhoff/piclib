import {describe,expect,it} from 'vitest';
import {previewGeometry,centeredScroll,scrollCenter,visiblePreview} from './viewerPan';

describe('zoomed photo viewport',()=>{
  for(const sample of [
    {name:'landscape',image:{width:1600,height:900}},
    {name:'portrait',image:{width:900,height:1600}},
    {name:'panorama',image:{width:8000,height:500}},
  ])it(`fits the entire ${sample.name} without overflow`,()=>{
    const geometry=previewGeometry(sample.image,{width:800,height:600},1);
    expect(geometry.maximum).toEqual({x:0,y:0});
    expect(visiblePreview(geometry,{x:0,y:0})).toEqual({x:0,y:0,width:1,height:1});
  });
  it('handles the not-yet-loaded preview and zero-sized viewport',()=>{
    for(const geometry of [
      previewGeometry({width:0,height:0},{width:800,height:600},1),
      previewGeometry({width:1600,height:900},{width:0,height:0},8),
    ]){
      expect(geometry.maximum).toEqual({x:0,y:0});
      expect(centeredScroll(geometry,{x:.5,y:.5})).toEqual({x:0,y:0});
      expect(scrollCenter(geometry,{x:0,y:0})).toEqual({x:.5,y:.5});
    }
  });
  it('centers a zoomed image and projects its visible rectangle into the overview',()=>{
    const geometry=previewGeometry({width:1600,height:1200},{width:800,height:600},2);
    const scroll=centeredScroll(geometry,{x:.5,y:.5});
    expect(scroll).toEqual({x:400,y:300});
    expect(visiblePreview(geometry,scroll)).toEqual({x:.25,y:.25,width:.5,height:.5});
    expect(scrollCenter(geometry,scroll)).toEqual({x:.5,y:.5});
  });
  it('clamps both axes so all image edges remain reachable without blank overscroll',()=>{
    const geometry=previewGeometry({width:1600,height:1200},{width:800,height:600},4);
    expect(centeredScroll(geometry,{x:-1,y:-1})).toEqual({x:0,y:0});
    expect(centeredScroll(geometry,{x:2,y:2})).toEqual(geometry.maximum);
    expect(visiblePreview(geometry,geometry.maximum)).toEqual({x:.75,y:.75,width:.25,height:.25});
  });
  it('keeps the full non-overflowing axis visible for a wide panorama',()=>{
    const geometry=previewGeometry({width:8000,height:500},{width:800,height:600},4);
    expect(geometry.offset).toEqual({x:0,y:200});
    expect(visiblePreview(geometry,{x:1200,y:0})).toEqual({x:.375,y:0,width:.25,height:1});
    expect(scrollCenter(geometry,{x:1200,y:0})).toEqual({x:.5,y:.5});
  });
  it('preserves the viewed image center through zoom and viewport resizing',()=>{
    const image={width:1600,height:1200},center={x:.65,y:.6};
    for(const geometry of [
      previewGeometry(image,{width:800,height:600},3),
      previewGeometry(image,{width:1100,height:600},3),
      previewGeometry(image,{width:1100,height:600},5),
    ]){
      const actual=scrollCenter(geometry,centeredScroll(geometry,center));
      expect(actual.x).toBeCloseTo(center.x);
      expect(actual.y).toBeCloseTo(center.y);
    }
  });
});
