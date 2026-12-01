<script lang="ts">
  import {untrack,type Snippet} from 'svelte';
  import {previewGeometry,centeredScroll,scrollCenter,visiblePreview,anchoredScroll,previewPoint,type Point} from './viewerPan';

  let {src,alt,zoom,ready,getCenter,oncenter,onready,onerror,onzoom,onnavigate,children}:{
    src:string;alt:string;zoom:number;ready:boolean;onready:()=>void;onerror:()=>void;
    getCenter:()=>Point;oncenter:(point:Point)=>void;
    onzoom:(value:number)=>void;onnavigate:(direction:-1|1)=>void;children:Snippet;
  }=$props();
  let viewport=$state<HTMLDivElement>();
  let width=$state(0),height=$state(0),natural=$state({width:0,height:0});
  let fitWidth=$state(0),fitHeight=$state(0);
  let scroll=$state<Point>({x:0,y:0}),center=untrack(()=>getCenter());
  let drag=$state<{id:number;x:number;y:number;left:number;top:number}|null>(null);
  let scrolling=$state(false),scrollIdle:ReturnType<typeof setTimeout>;
  const touches=new Map<number,Point>();
  let touchStart:{point:Point;time:number;fitted:boolean;moved:boolean}|null=null;
  let tap:{point:Point;time:number}|null=null;
  let lastTouchEnd=-Infinity;
  let pinch:{distance:number;zoom:number;anchor:Point}|null=null;
  let nativePinch:{zoom:number;anchor:Point}|null=null;
  let zoomAnchor:{point:Point;client:Point;zoom:number}|null=null;
  const geometry=$derived(previewGeometry(natural,{width,height},zoom,{width:fitWidth,height:fitHeight}));
  const pannable=$derived(ready&&(geometry.maximum.x>0||geometry.maximum.y>0));
  const visible=$derived(visiblePreview(geometry,scroll));
  const overview=$derived(previewGeometry(natural,{width:Math.min(144,width*.28),height:Math.min(100,height*.3)},1).image);
  const helpId=$props.id();

  function syncScroll():void{
    if(!viewport)return;
    scroll={x:viewport.scrollLeft,y:viewport.scrollTop};
    center=scrollCenter(geometry,scroll);
    oncenter(center);
  }
  function scrolled():void{
    if(!ready||!natural.width||!viewport||viewport.clientWidth!==width||viewport.clientHeight!==height)return;
    syncScroll();
    scrolling=true;
    clearTimeout(scrollIdle);
    scrollIdle=setTimeout(()=>{scrolling=false},850);
  }
  function scrollAxis(axis:'x'|'y',value:number):void{
    if(!viewport)return;
    zoomAnchor=null;
    if(axis==='x')viewport.scrollLeft=value;
    else viewport.scrollTop=value;
    syncScroll();
  }
  $effect(()=>()=>clearTimeout(scrollIdle));
  function panTo(point:Point,current=geometry):void{
    if(!viewport)return;
    const target=centeredScroll(current,point);
    viewport.scrollTo(target.x,target.y);
    syncScroll();
  }
  function localPoint(client:Point):Point{
    const bounds=viewport!.getBoundingClientRect();
    return {x:client.x-bounds.left,y:client.y-bounds.top};
  }
  function imagePoint(client:Point):Point{
    return previewPoint(geometry,{x:viewport!.scrollLeft,y:viewport!.scrollTop},localPoint(client));
  }
  function gestureZoom(value:number,client:Point,point=imagePoint(client)):void{
    const next=Math.max(.25,Math.min(8,value));
    zoomAnchor=next!==1?{point,client,zoom:next}:null;
    onzoom(next);
    if(next===zoom&&zoomAnchor)applyZoomAnchor(geometry,zoomAnchor);
  }
  function applyZoomAnchor(current:typeof geometry,anchor:NonNullable<typeof zoomAnchor>):void{
    if(!viewport)return;
    const target=anchoredScroll(current,anchor.point,localPoint(anchor.client));
    viewport.scrollTo(target.x,target.y);
    syncScroll();
    requestAnimationFrame(()=>{
      if(zoomAnchor===anchor)zoomAnchor=null;
    });
  }
  $effect(()=>{
    const current=geometry,element=viewport,currentZoom=zoom;
    if(!element||!ready||!current.image.width||!current.image.height)return;
    return untrack(()=>{
      const restore=()=>{
        const actualWidth=element.clientWidth,actualHeight=element.clientHeight;
        if(current.viewport.width!==actualWidth||current.viewport.height!==actualHeight){
          width=actualWidth;height=actualHeight;
          return;
        }
        if(zoomAnchor?.zoom===currentZoom)applyZoomAnchor(current,zoomAnchor);
        else {zoomAnchor=null;panTo(currentZoom<=1?{x:.5,y:.5}:center,current)}
      };
      // Wait for the new surface before restoring an offset that might not fit the old one.
      if(element.scrollWidth===current.content.width&&element.scrollHeight===current.content.height){
        restore();return;
      }
      const frame=requestAnimationFrame(restore);
      return ()=>cancelAnimationFrame(frame);
    });
  });
  const eventPoint=(event:MouseEvent):Point=>({x:event.clientX,y:event.clientY});
  const distance=(a:Point,b:Point)=>Math.hypot(a.x-b.x,a.y-b.y);
  function touchPair():{center:Point;distance:number}|null{
    const [a,b]=touches.values();
    return a&&b?{center:{x:(a.x+b.x)/2,y:(a.y+b.y)/2},distance:distance(a,b)}:null;
  }
  function toggleZoom(point:Point):void{gestureZoom(zoom>1?1:2,point)}
  function doubleClick(event:MouseEvent):void{
    if(!ready||(event instanceof PointerEvent&&event.pointerType==='touch')||event.timeStamp-lastTouchEnd<350)return;
    event.preventDefault();
    toggleZoom(eventPoint(event));
  }
  function wheel(event:WheelEvent):void{
    if(!ready)return;
    const unit=event.deltaMode===1?16:event.deltaMode===2?height:1;
    if(event.altKey&&viewport){
      event.preventDefault();
      zoomAnchor=null;
      viewport.scrollLeft+=event.deltaX*unit;
      viewport.scrollTop+=event.deltaY*unit;
      syncScroll();
      return;
    }
    if(event.metaKey||event.shiftKey||!event.deltaY||(!event.ctrlKey&&Math.abs(event.deltaX)>Math.abs(event.deltaY))){zoomAnchor=null;return}
    event.preventDefault();
    const delta=Math.max(-120,Math.min(120,event.deltaY*unit));
    gestureZoom(zoom*Math.exp(-delta*.004),eventPoint(event));
  }
  function gestureListeners(node:HTMLDivElement){
    // WebKit can deliver trackpad pinch as gesture events instead of Ctrl+wheel.
    const start=(event:Event)=>{
      if(!ready||touches.size)return;
      event.preventDefault();
      const bounds=node.getBoundingClientRect();
      const center=event instanceof MouseEvent?eventPoint(event):{x:bounds.left+width/2,y:bounds.top+height/2};
      nativePinch={zoom,anchor:imagePoint(center)};
    };
    const change=(event:Event)=>{
      if(!nativePinch||!('scale' in event)||typeof event.scale!=='number'||!Number.isFinite(event.scale))return;
      event.preventDefault();
      const bounds=node.getBoundingClientRect();
      const center=event instanceof MouseEvent?eventPoint(event):{x:bounds.left+width/2,y:bounds.top+height/2};
      gestureZoom(nativePinch.zoom*event.scale,center,nativePinch.anchor);
    };
    const end=(event:Event)=>{if(nativePinch){event.preventDefault();nativePinch=null}};
    node.addEventListener('wheel',wheel,{passive:false});
    node.addEventListener('gesturestart',start);
    node.addEventListener('gesturechange',change);
    node.addEventListener('gestureend',end);
    return {destroy(){
      node.removeEventListener('wheel',wheel);
      node.removeEventListener('gesturestart',start);
      node.removeEventListener('gesturechange',change);
      node.removeEventListener('gestureend',end);
    }};
  }
  function startPan(event:PointerEvent):void{
    if(!viewport||!ready||event.button!==0)return;
    const point=eventPoint(event),local=localPoint(point);
    if(local.x>=viewport.clientWidth||local.y>=viewport.clientHeight){zoomAnchor=null;return}
    if(event.pointerType==='touch'){
      if(touches.size>=2)return;
      touches.set(event.pointerId,point);
      const pair=touchPair();
      if(pair){
        pinch={distance:Math.max(1,pair.distance),zoom,anchor:imagePoint(pair.center)};
        touchStart=null;tap=null;drag=null;
      }else touchStart={point,time:event.timeStamp,fitted:zoom===1,moved:false};
    }else if(!pannable||!event.isPrimary)return;
    event.preventDefault();
    viewport.focus({preventScroll:true});
    viewport.setPointerCapture(event.pointerId);
    if(pannable&&!pinch)beginDrag(event.pointerId,point);
  }
  function beginDrag(id:number,point:Point):void{
    if(viewport)drag={id,x:point.x,y:point.y,left:viewport.scrollLeft,top:viewport.scrollTop};
  }
  function movePan(event:PointerEvent):void{
    if(touches.has(event.pointerId)){
      const point=eventPoint(event);
      touches.set(event.pointerId,point);
      const pair=touchPair();
      if(pinch&&pair){gestureZoom(pinch.zoom*pair.distance/pinch.distance,pair.center,pinch.anchor);return}
      if(touchStart&&distance(touchStart.point,point)>12)touchStart.moved=true;
    }
    if(!viewport||drag?.id!==event.pointerId)return;
    zoomAnchor=null;
    viewport.scrollLeft=drag.left+drag.x-event.clientX;
    viewport.scrollTop=drag.top+drag.y-event.clientY;
    syncScroll();
  }
  function stopPan(event:PointerEvent):void{
    if(drag?.id===event.pointerId)drag=null;
    if(!touches.delete(event.pointerId))return;
    lastTouchEnd=event.timeStamp;
    if(pinch){
      pinch=null;
      const remaining=touches.entries().next().value;
      if(remaining&&zoom>1&&event.type==='pointerup')beginDrag(remaining[0],remaining[1]);
      return;
    }
    const start=touchStart;touchStart=null;
    if(event.type!=='pointerup'||!start){tap=null;return}
    const end=eventPoint(event),elapsed=event.timeStamp-start.time;
    const dx=end.x-start.point.x,dy=end.y-start.point.y;
    if(start.fitted&&zoom===1&&elapsed<650&&Math.abs(dx)>=55&&Math.abs(dx)>Math.abs(dy)*1.5){
      tap=null;onnavigate(dx<0?1:-1);
    }else if(!start.moved&&distance(start.point,end)<=12&&elapsed<300){
      if(tap&&event.timeStamp-tap.time<320&&distance(tap.point,end)<=30){tap=null;toggleZoom(end)}
      else tap={point:end,time:event.timeStamp};
    }else tap=null;
  }
  function keyboardPan(event:KeyboardEvent):void{
    if(!pannable||!event.shiftKey||event.ctrlKey||event.metaKey||event.altKey||!viewport)return;
    const delta:Record<string,Point>={ArrowLeft:{x:-64,y:0},ArrowRight:{x:64,y:0},ArrowUp:{x:0,y:-64},ArrowDown:{x:0,y:64}};
    const step=delta[event.key];if(!step)return;
    zoomAnchor=null;
    event.preventDefault();event.stopPropagation();
    viewport.scrollLeft+=step.x;viewport.scrollTop+=step.y;syncScroll();
  }
  function moveOverview(event:MouseEvent):void{
    const bounds=event.currentTarget instanceof HTMLElement?event.currentTarget.getBoundingClientRect():null;
    if(!bounds)return;
    zoomAnchor=null;
    panTo(event.detail?{x:(event.clientX-bounds.left)/bounds.width,y:(event.clientY-bounds.top)/bounds.height}:{x:.5,y:.5});
  }
</script>

<div class="viewer-fit-reference" bind:clientWidth={fitWidth} bind:clientHeight={fitHeight}>
<div class="viewer-viewport" class:scrolling class:panning={drag!==null}>
  <span class="sr-only" id={helpId}>Scroll, pinch, or double-click to zoom. Drag or press Shift with an arrow key to pan when zoomed in. Swipe left or right to browse in Fit mode.</span>
  <!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions (Scrollable preview requires keyboard focus for panning.) -->
  <div class="viewer-pan" class:pannable class:panning={drag!==null} bind:this={viewport} bind:clientWidth={width} bind:clientHeight={height}
    role="region" aria-label="Photo preview" tabindex="0" aria-describedby={helpId}
    use:gestureListeners ondblclick={doubleClick} onscroll={scrolled} onpointerdown={startPan} onpointermove={movePan} onpointerup={stopPan} onpointercancel={stopPan} onlostpointercapture={stopPan} onkeydown={keyboardPan}>
    {@render children()}
    <div class="viewer-surface" style:width={`${geometry.content.width}px`} style:height={`${geometry.content.height}px`}>
      <img class="viewer-image" {src} {alt} draggable="false" style:visibility={ready?'visible':'hidden'} style:width={`${geometry.image.width}px`} style:height={`${geometry.image.height}px`}
        onload={event=>{if(event.currentTarget instanceof HTMLImageElement){natural={width:event.currentTarget.naturalWidth,height:event.currentTarget.naturalHeight};onready()}}} {onerror}/>
    </div>
  </div>
  {#each ['x','y'] as axis}
    {@const horizontal=axis==='x'}
    {@const maximum=horizontal?geometry.maximum.x:geometry.maximum.y}
    {#if ready&&maximum>0}
      <input type="range" class="viewer-scrollbar" class:horizontal aria-label={horizontal?'Pan photo horizontally':'Pan photo vertically'}
        aria-orientation={horizontal?'horizontal':'vertical'} aria-valuetext={`${Math.round(100*(horizontal?scroll.x:scroll.y)/maximum)}%`}
        min="0" max={maximum} value={horizontal?scroll.x:scroll.y}
        style:--thumb-size={`${100*(horizontal?visible.width:visible.height)}%`}
        oninput={event=>scrollAxis(horizontal?'x':'y',event.currentTarget.valueAsNumber)}/>
    {/if}
  {/each}
  {#if ready&&zoom!==1}
    <span class="viewer-zoom-level" aria-label={`Zoom ${Math.round(zoom*100)}% of fitted preview`}>{Math.round(zoom*100)}%</span>
  {/if}
  {#if pannable}
    <button class="viewer-overview" type="button" aria-label="Zoom overview: click to move the viewport" title="Click to move the viewport; keyboard activation recenters"
      style:width={`${overview.width}px`} style:height={`${overview.height}px`} onclick={moveOverview}>
      <img {src} alt="" draggable="false"/>
      <span class="viewer-overview-window" aria-hidden="true" style:left={`${visible.x*100}%`} style:top={`${visible.y*100}%`} style:width={`${visible.width*100}%`} style:height={`${visible.height*100}%`}></span>
    </button>
  {/if}
</div>
</div>

<style>
  .viewer-fit-reference { position:absolute;inset:0 }
  .viewer-viewport { position:absolute;inset:calc(-1 * var(--viewer-extend-top, 0px)) 0 calc(-1 * var(--viewer-extend-bottom, 0px)) }
  .viewer-pan { position:absolute;inset:0;display:block;overflow:auto;scrollbar-width:none;overflow-anchor:none;overscroll-behavior:contain;touch-action:none }
  .viewer-pan::-webkit-scrollbar { display:none }
  .viewer-scrollbar {
    appearance:none;position:absolute;z-index:1;inset:calc(var(--viewer-top-inset, 0px) + 4px) 1px calc(var(--viewer-overview-inset, 0px) + 28px) auto;
    writing-mode:vertical-lr;direction:ltr;width:14px;height:auto;margin:0;padding:2px;border:0;border-radius:8px;
    background:#171b2080;opacity:0;transition:opacity 150ms;cursor:pointer;touch-action:none;
  }
  .viewer-scrollbar.horizontal {
    writing-mode:horizontal-tb;inset:auto 16px calc(var(--viewer-overview-inset, 0px) + 13px) 4px;
    height:14px;width:calc(100% - 20px);
  }
  .scrolling .viewer-scrollbar,.panning .viewer-scrollbar,.viewer-scrollbar:is(:hover,:focus-visible,:active) { opacity:1 }
  .viewer-scrollbar::-webkit-slider-runnable-track { inline-size:100%;block-size:100%;background:transparent }
  .viewer-scrollbar::-webkit-slider-thumb { appearance:none;inline-size:max(22px,var(--thumb-size));block-size:100%;border:1px solid #171b20;border-radius:8px;background:#b8cce0 }
  .viewer-scrollbar::-moz-range-thumb { inline-size:max(22px,var(--thumb-size));block-size:100%;border:1px solid #171b20;border-radius:8px;background:#b8cce0 }
  @media(prefers-reduced-motion:reduce) { .viewer-scrollbar { transition:none } }
  .viewer-pan:focus-visible { outline:2px solid #a9c9ff;outline-offset:-2px }
  .pannable { cursor:grab;touch-action:none }
  .panning { cursor:grabbing }
  .viewer-surface { display:flex;align-items:center;justify-content:center }
  .viewer-surface .viewer-image { display:block;flex:none;margin:0;max-width:none;max-height:none;user-select:none }
  .viewer-overview { position:absolute;right:24px;bottom:calc(24px + var(--viewer-overview-inset, 0px));overflow:hidden;padding:0;margin:0;min-height:0;border:1px solid #9aafc4;border-radius:3px;background:#141c25;box-shadow:0 2px 8px #0008;cursor:crosshair }
  .viewer-overview img { display:block;width:100%;height:100%;max-width:none;max-height:none;margin:0;pointer-events:none;user-select:none }
  .viewer-overview-window { position:absolute;box-sizing:border-box;border:2px solid #fff;background:#a9c9ff26;box-shadow:0 0 0 200px #0006;pointer-events:none }
  .viewer-zoom-level { position:absolute;z-index:1;right:28px;bottom:calc(28px + var(--viewer-overview-inset, 0px));padding:2px 6px;border-radius:4px;background:#141c25e8;color:#fff;font-size:12px;font-variant-numeric:tabular-nums;pointer-events:none }
</style>
