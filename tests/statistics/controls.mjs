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
  return {click,key,input,select,escape:()=>key('Escape','Escape',27)};
}
