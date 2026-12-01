<script lang="ts">
  let {orientation,label,controls,size,min,max,onresize,reverse=false}:{
    orientation:'horizontal'|'vertical';label:string;controls:string;
    size:number;min:number;max:number;onresize:(size:number)=>void;reverse?:boolean;
  }=$props();
  const horizontal=$derived(orientation==='horizontal');
  let drag=$state<{id:number;start:number;size:number}|null>(null);

  function resize(value:number):void{
    onresize(Math.round(Math.min(max,Math.max(min,value))));
  }
  function position(event:PointerEvent):number{return horizontal?event.clientY:event.clientX}
  function start(event:PointerEvent & {currentTarget:HTMLDivElement}):void{
    if(event.button!==0||drag)return;
    event.preventDefault();
    const handle=event.currentTarget;
    const pane=handle.ownerDocument.getElementById(controls);
    const startSize=pane?(horizontal?pane.offsetHeight:pane.offsetWidth):size;
    handle.focus({preventScroll:true});
    handle.setPointerCapture(event.pointerId);
    drag={id:event.pointerId,start:position(event),size:startSize};
  }
  function move(event:PointerEvent):void{
    if(drag?.id===event.pointerId)resize(drag.size+(position(event)-drag.start)*(reverse?-1:1));
  }
  function stop(event:PointerEvent):void{if(drag?.id===event.pointerId)drag=null}
  function keydown(event:KeyboardEvent):void{
    const decrease=horizontal?'ArrowUp':'ArrowLeft',increase=horizontal?'ArrowDown':'ArrowRight';
    const step=(event.shiftKey?1:10)*(reverse?-1:1);
    let next:number;
    switch(event.key){
      case decrease:next=size-step;break;
      case increase:next=size+step;break;
      case 'Home':next=min;break;
      case 'End':next=max;break;
      default:return;
    }
    event.preventDefault();
    resize(next);
  }
</script>

<!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions (A movable ARIA separator is a focusable window splitter.) -->
<div role="separator" tabindex="0" aria-label={label} aria-controls={controls} aria-orientation={orientation}
  aria-valuemin={min} aria-valuemax={max} aria-valuenow={Math.min(max,Math.max(min,size))}
  class:horizontal class:dragging={drag!==null} class="resize-divider"
  onpointerdown={start} onpointermove={move} onlostpointercapture={stop} onpointercancel={stop}
  onkeydown={keydown}></div>

<style>
  .resize-divider { position:relative;cursor:col-resize;touch-action:none;user-select:none }
  .horizontal { height:10px;cursor:row-resize }
  .resize-divider::before { content:'';position:absolute;inset:0 auto 0 calc(50% - 1px);width:2px;background:var(--line);pointer-events:none }
  .horizontal::before { inset:calc(50% - 1px) 0 auto;width:auto;height:2px }
  .resize-divider:hover::before,.resize-divider:focus-visible::before,.dragging::before { background:var(--accent) }
  .resize-divider:focus-visible { outline:2px solid var(--accent);outline-offset:-2px }
</style>
