import {describe,expect,it} from 'vitest';
import {previewGeometry,centeredScroll,scrollCenter,visiblePreview,anchoredScroll,previewPoint} from './viewerPan';

describe('zoomed photo viewport',()=>{
  it('uses the original Fit dimensions when the viewport extends behind the overlays',()=>{
    const image={width:1600,height:1200},fit={width:800,height:480},expanded={width:800,height:600};
    expect(previewGeometry(image,fit,1).image).toEqual({width:640,height:480});
    const justZoomed=previewGeometry(image,expanded,1.05,fit);
    expect(justZoomed.image).toEqual({width:672,height:504});
    expect(justZoomed.maximum).toEqual({x:0,y:0});
    const larger=previewGeometry(image,expanded,1.5,fit);
    expect(larger.image).toEqual({width:960,height:720});
    expect(larger.maximum).toEqual({x:160,y:120});
  });
  it('keeps the same image point under a moving pinch center across viewport sizes',()=>{
    const image={width:1600,height:1200};
    const before=previewGeometry(image,{width:800,height:600},1);
    const after=previewGeometry(image,{width:800,height:660},2);
    const point=previewPoint(before,{x:0,y:0},{x:520,y:360});
    const center={x:490,y:380};
    expect(previewPoint(after,anchoredScroll(after,point,center),center)).toEqual(point);
  });
  it('clamps a gesture over letterboxing to the image and never scrolls beyond its edges',()=>{
    const image={width:800,height:200},viewport={width:800,height:600};
    const point=previewPoint(previewGeometry(image,viewport,1),{x:0,y:0},{x:0,y:40});
    expect(point).toEqual({x:0,y:0});
    expect(anchoredScroll(previewGeometry(image,viewport,2),point,{x:20,y:80})).toEqual({x:0,y:0});
  });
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
