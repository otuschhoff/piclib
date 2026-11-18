export const gridGeometry=`(()=>{
  const grid=document.querySelector('.grid-viewport'),row=grid.querySelector('.photo-row');
  if(!row)throw Error('Photo grid has no measured row');
  return {columns:getComputedStyle(row).gridTemplateColumns.trim().split(/\\s+/).length,rowHeight:parseFloat(row.style.height),height:grid.clientHeight};
})()`;

export async function scrollGridTo(evaluate,index){
  await evaluate(`(()=>{const geometry=${gridGeometry};document.querySelector('.grid-viewport').scrollTop=Math.floor(${index}/geometry.columns)*geometry.rowHeight})()`);
}

export function browserControls({call,evaluate,sessionId}){
  async function click(selector,count=1,modifiers=0){
    const point=await evaluate(`(()=>{
      const element=document.querySelector(${JSON.stringify(selector)});
      if(!element||element.matches(':disabled'))throw Error('Missing or disabled browser action: '+${JSON.stringify(selector)});
      element.scrollIntoView({block:'center',inline:'nearest'});
      const rect=element.getBoundingClientRect(),x=rect.x+rect.width/2,y=rect.y+rect.height/2;
      if(!rect.width||!rect.height||!element.contains(document.elementFromPoint(x,y)))throw Error('Browser action is hidden or covered: '+${JSON.stringify(selector)}+' '+JSON.stringify({x,y,width:rect.width,height:rect.height,cover:document.elementFromPoint(x,y)?.tagName,coverClass:document.elementFromPoint(x,y)?.className}));
      return {x,y};
    })()`);
    await call('Input.dispatchMouseEvent',{type:'mousePressed',...point,button:'left',clickCount:count,modifiers},sessionId);
    await call('Input.dispatchMouseEvent',{type:'mouseReleased',...point,button:'left',clickCount:count,modifiers},sessionId);
  }

  async function key(key,code,windowsVirtualKeyCode,modifiers=0){
    for(const type of ['keyDown','keyUp'])await call('Input.dispatchKeyEvent',{type,key,code,windowsVirtualKeyCode,modifiers},sessionId);
  }
  async function input(selector,value){
    await click(selector);
    await evaluate(`document.querySelector(${JSON.stringify(selector)}).select()`);
    if(value)await call('Input.insertText',{text:value},sessionId);else await key('Backspace','Backspace',8);
  }
  async function select(selector,value){
    await evaluate(`(()=>{
      const field=document.querySelector(${JSON.stringify(selector)});
      if(!field||!field.getBoundingClientRect().height||!field.querySelector('option[value="'+CSS.escape(${JSON.stringify(value)})+'"]'))throw Error('Unavailable select option');
      field.value=${JSON.stringify(value)};field.dispatchEvent(new Event('change',{bubbles:true}));
    })()`);
  }
  async function filterSection(name){
    if(await evaluate('document.querySelector(".browse-filters").hidden'))await click('[data-toggle-filters]');
    const selector='[data-filter-section="'+name+'"]';
    if(!await evaluate(`document.querySelector(${JSON.stringify(selector)})?.open`))await click(selector+'>summary');
  }
  return {click,key,input,select,filterSection,escape:()=>key('Escape','Escape',27)};
}

export async function checkIconButtons(evaluate,scope='body'){
  const result=await evaluate(`(()=>{
    const buttons=[...document.querySelectorAll(${JSON.stringify(scope)}+' button.icon-button')].filter(button=>button.getBoundingClientRect().width>0);
    return {count:buttons.length,invalid:buttons.flatMap(button=>{
      const icon=button.querySelector('svg'),rect=button.getBoundingClientRect(),glyph=icon?.getBoundingClientRect();
      const reasons=[];
      if(!button.getAttribute('aria-label')?.trim()||!button.title.trim())reasons.push('missing accessible label or tooltip');
      if(!icon||icon.getAttribute('aria-hidden')!=='true'||icon.getAttribute('focusable')!=='false')reasons.push('nondecorative or focusable glyph');
      if(rect.width<36||rect.height<36)reasons.push('target below 36 CSS pixels');
      if(!glyph||glyph.width<12||glyph.height<12||glyph.left<rect.left||glyph.right>rect.right||glyph.top<rect.top||glyph.bottom>rect.bottom)reasons.push('missing or clipped glyph');
      return reasons.length?[{label:button.getAttribute('aria-label'),reasons}]:[];
    })};
  })()`);
  if(!result.count||result.invalid.length)throw Error('Icon button usability regression: '+JSON.stringify(result));
}

export async function checkThumbnailCaptions(evaluate,overlay=true){
  const result=await evaluate(`(()=>{
    const buttons=[...document.querySelectorAll('.grid-viewport .photo-button')];
    const rgba=value=>{const parts=value.match(/[\\d.]+/g).map(Number);return [...parts.slice(0,3),parts[3]??1]};
    const luminance=color=>color.map(value=>{value/=255;return value<=.04045?value/12.92:((value+.055)/1.055)**2.4}).reduce((sum,value,index)=>sum+value*[.2126,.7152,.0722][index],0);
    return {count:buttons.length,invalid:buttons.flatMap(button=>{
      const caption=button.querySelector('.photo-caption'),frame=button.querySelector('.thumbnail').getBoundingClientRect(),rect=caption.getBoundingClientRect(),style=getComputedStyle(caption);
      const reasons=[];
      if(!button.title.trim()||!caption.querySelector('.photo-title')?.textContent.trim())reasons.push('missing full-title tooltip or visible title');
      const name=caption.querySelector('.photo-title'),type=caption.querySelector('.photo-type');
      if(!type?.textContent.trim())reasons.push('missing file type');
      else{
        const left=name.getBoundingClientRect(),right=type.getBoundingClientRect();
        if(Math.abs(left.top-right.top)>3||left.right>right.left+.5||Math.abs(right.right-rect.right+parseFloat(style.paddingRight))>1)reasons.push('filename and type are not aligned left/right on one row');
      }
      if(${overlay}){
        if(style.position!=='absolute'||rect.top<frame.top||rect.top>=frame.bottom||rect.left<frame.left-.5||rect.right>frame.right+.5||Math.abs(rect.bottom-frame.bottom)>.5)reasons.push('caption is outside the picture');
        if(Math.abs(button.getBoundingClientRect().bottom-frame.bottom-parseFloat(getComputedStyle(button).borderBottomWidth))>.5)reasons.push('unused caption strip below the picture');
        const background=rgba(style.backgroundColor);
        if(background[3]<=0||background[3]>=1||background.slice(0,3).some(value=>value>32))reasons.push('pane is not translucent and dark');
        const worstBackground=background.slice(0,3).map(value=>value*background[3]+255*(1-background[3])),back=luminance(worstBackground);
        for(const text of caption.querySelectorAll('.photo-title,.photo-type,small,strong')){
          const textStyle=getComputedStyle(text),color=rgba(textStyle.color),front=luminance(color.slice(0,3));
          if(color[3]!==1||color.slice(0,3).some(value=>value<230)||getComputedStyle(caption).opacity!=='1'||textStyle.opacity!=='1')reasons.push('caption text is not opaque and light');
          if((Math.max(front,back)+.05)/(Math.min(front,back)+.05)<4.5)reasons.push('caption contrast below 4.5:1 over a white photo');
        }
      }else if(style.position==='absolute'||rect.left<frame.right-.5)reasons.push('List caption is no longer beside its thumbnail');
      return reasons.length?[{photo:button.dataset.photoId,reasons}]:[];
    })};
  })()`);
  if(!result.count||result.invalid.length)throw Error('Thumbnail caption layout regression: '+JSON.stringify(result));
}
