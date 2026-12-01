<script lang="ts">
  import {untrack,type Snippet} from 'svelte';
  import {previewGeometry,centeredScroll,scrollCenter,visiblePreview,type Point} from './viewerPan';

  let {src,alt,zoom,ready,onready,onerror,children}:{
    src:string;alt:string;zoom:number;ready:boolean;onready:()=>void;onerror:()=>void;children:Snippet;
  }=$props();
  let viewport=$state<HTMLDivElement>();
  let width=$state(0),height=$state(0),natural=$state({width:0,height:0});
  let scroll=$state<Point>({x:0,y:0}),center:Point={x:.5,y:.5};
  let drag=$state<{id:number;x:number;y:number;left:number;top:number}|null>(null);
  const geometry=$derived(previewGeometry(natural,{width,height},zoom));
  const pannable=$derived(ready&&(geometry.maximum.x>0||geometry.maximum.y>0));
  const visible=$derived(visiblePreview(geometry,scroll));
  const overview=$derived(previewGeometry(natural,{width:Math.min(144,width*.28),height:Math.min(100,height*.3)},1).image);
  const helpId=$props.id();

  function syncScroll():void{
    if(!viewport)return;
    scroll={x:viewport.scrollLeft,y:viewport.scrollTop};
    center=scrollCenter(geometry,scroll);
  }
  function panTo(point:Point,current=geometry):void{
    if(!viewport)return;
    const target=centeredScroll(current,point);
    viewport.scrollLeft=target.x;viewport.scrollTop=target.y;
    syncScroll();
  }
  $effect(()=>{
    const current=geometry,element=viewport;
    if(!element||!ready)return;
    const fitted=zoom<=1;
    untrack(()=>panTo(fitted?{x:.5,y:.5}:center,current));
  });
  function startPan(event:PointerEvent):void{
    if(!viewport||!pannable||!event.isPrimary||event.button!==0)return;
    const bounds=viewport.getBoundingClientRect();
    if(event.clientX-bounds.left>=viewport.clientWidth||event.clientY-bounds.top>=viewport.clientHeight)return;
    event.preventDefault();
    viewport.focus({preventScroll:true});
    viewport.setPointerCapture(event.pointerId);
    drag={id:event.pointerId,x:event.clientX,y:event.clientY,left:viewport.scrollLeft,top:viewport.scrollTop};
  }
  function movePan(event:PointerEvent):void{
    if(!viewport||drag?.id!==event.pointerId)return;
    viewport.scrollLeft=drag.left+drag.x-event.clientX;
    viewport.scrollTop=drag.top+drag.y-event.clientY;
    syncScroll();
  }
  function stopPan(event:PointerEvent):void{
    if(drag?.id!==event.pointerId)return;
    drag=null;
    if(viewport?.hasPointerCapture(event.pointerId))viewport.releasePointerCapture(event.pointerId);
  }
  function keyboardPan(event:KeyboardEvent):void{
    if(!pannable||!event.shiftKey||event.ctrlKey||event.metaKey||event.altKey||!viewport)return;
    const delta:Record<string,Point>={ArrowLeft:{x:-64,y:0},ArrowRight:{x:64,y:0},ArrowUp:{x:0,y:-64},ArrowDown:{x:0,y:64}};
    const step=delta[event.key];if(!step)return;
    event.preventDefault();event.stopPropagation();
    viewport.scrollLeft+=step.x;viewport.scrollTop+=step.y;syncScroll();
  }
  function moveOverview(event:MouseEvent):void{
    const bounds=event.currentTarget instanceof HTMLElement?event.currentTarget.getBoundingClientRect():null;
    if(!bounds)return;
    panTo(event.detail?{x:(event.clientX-bounds.left)/bounds.width,y:(event.clientY-bounds.top)/bounds.height}:{x:.5,y:.5});
  }
</script>

<div class="viewer-viewport">
  <span class="sr-only" id={helpId}>When zoomed in, drag to pan, use the scrollbars, or press Shift with an arrow key.</span>
  <!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions (Scrollable preview requires keyboard focus for panning.) -->
  <div class="viewer-pan" class:pannable class:panning={drag!==null} bind:this={viewport} bind:clientWidth={width} bind:clientHeight={height}
    role="region" aria-label="Photo preview" tabindex="0" aria-describedby={helpId}
    onscroll={syncScroll} onpointerdown={startPan} onpointermove={movePan} onpointerup={stopPan} onpointercancel={stopPan} onlostpointercapture={stopPan} onkeydown={keyboardPan}>
    {@render children()}
    <div class="viewer-surface" style:width={`${geometry.content.width}px`} style:height={`${geometry.content.height}px`}>
      <img class="viewer-image" {src} {alt} draggable="false" style:visibility={ready?'visible':'hidden'} style:width={`${geometry.image.width}px`} style:height={`${geometry.image.height}px`}
        onload={event=>{if(event.currentTarget instanceof HTMLImageElement){natural={width:event.currentTarget.naturalWidth,height:event.currentTarget.naturalHeight};onready()}}} {onerror}/>
    </div>
  </div>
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

<style>
  .viewer-viewport { position:relative;flex:1;min-width:0;min-height:0 }
  .viewer-pan { position:absolute;inset:0;display:block;overflow:scroll;scrollbar-gutter:stable;overscroll-behavior:contain }
  .viewer-pan::-webkit-scrollbar { width:12px;height:12px }
  .viewer-pan::-webkit-scrollbar-track,.viewer-pan::-webkit-scrollbar-corner { background:#28333f }
  .viewer-pan::-webkit-scrollbar-thumb { background:#9aafc4;border:2px solid #28333f;border-radius:8px }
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
