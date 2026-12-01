export type Point={x:number;y:number};
export type Size={width:number;height:number};
export type PreviewGeometry={
  image:Size;viewport:Size;content:Size;offset:Point;maximum:Point;
};

const clamp=(value:number,maximum:number)=>Math.max(0,Math.min(maximum,value));

export function previewGeometry(image:Size,viewport:Size,zoom:number,fit=viewport):PreviewGeometry{
  const scale=image.width&&image.height?Math.min(fit.width/image.width,fit.height/image.height)*zoom:0;
  const rendered={width:Math.floor(image.width*scale),height:Math.floor(image.height*scale)};
  const content={width:Math.max(viewport.width,rendered.width),height:Math.max(viewport.height,rendered.height)};
  return {
    image:rendered,viewport,content,
    offset:{x:(content.width-rendered.width)/2,y:(content.height-rendered.height)/2},
    maximum:{x:content.width-viewport.width,y:content.height-viewport.height},
  };
}

export function centeredScroll(geometry:PreviewGeometry,center:Point):Point{
  return anchoredScroll(geometry,center,{x:geometry.viewport.width/2,y:geometry.viewport.height/2});
}

export function previewPoint(geometry:PreviewGeometry,scroll:Point,position:Point):Point{
  return {
    x:geometry.image.width?clamp((scroll.x+position.x-geometry.offset.x)/geometry.image.width,1):.5,
    y:geometry.image.height?clamp((scroll.y+position.y-geometry.offset.y)/geometry.image.height,1):.5,
  };
}

export function anchoredScroll(geometry:PreviewGeometry,point:Point,position:Point):Point{
  return {
    x:clamp(point.x*geometry.image.width+geometry.offset.x-position.x,geometry.maximum.x),
    y:clamp(point.y*geometry.image.height+geometry.offset.y-position.y,geometry.maximum.y),
  };
}

export function scrollCenter(geometry:PreviewGeometry,scroll:Point):Point{
  return {
    x:geometry.maximum.x?(scroll.x+geometry.viewport.width/2-geometry.offset.x)/geometry.image.width:.5,
    y:geometry.maximum.y?(scroll.y+geometry.viewport.height/2-geometry.offset.y)/geometry.image.height:.5,
  };
}

export function visiblePreview(geometry:PreviewGeometry,scroll:Point){
  const width=geometry.image.width?Math.min(1,geometry.viewport.width/geometry.image.width):1;
  const height=geometry.image.height?Math.min(1,geometry.viewport.height/geometry.image.height):1;
  return {
    x:geometry.image.width?clamp((scroll.x-geometry.offset.x)/geometry.image.width,1-width):0,
    y:geometry.image.height?clamp((scroll.y-geometry.offset.y)/geometry.image.height,1-height):0,
    width,height,
  };
}
