import {browserControls} from './controls.mjs';

export async function checkAccessibility(context){
  const {call,evaluate,sessionId}=context;
  await call('Accessibility.enable',{},sessionId);
  const {nodes}=await call('Accessibility.getFullAXTree',{},sessionId);
  const controls=nodes.filter(node=>!node.ignored&&['button','textbox','searchbox','combobox','slider','tab'].includes(node.role?.value));
  if(!controls.length||controls.some(node=>!node.name?.value?.trim()))throw Error('An exposed accessibility control has no accessible name');
  const contrast=await evaluate(`(()=>{
    const rgba=value=>{const parts=value.match(/[\\d.]+/g)?.map(Number);if(!parts||parts.length<3)throw Error('Unsupported computed color');return [...parts.slice(0,3),parts[3]??1]};
    const over=(front,back)=>front.slice(0,3).map((value,index)=>value*front[3]+back[index]*(1-front[3])).concat(1);
    const luminance=color=>color.slice(0,3).map(value=>{value/=255;return value<=.04045?value/12.92:((value+.055)/1.055)**2.4}).reduce((sum,value,index)=>sum+value*[.2126,.7152,.0722][index],0);
    const failures=[];let checked=0;
    for(const element of document.querySelectorAll('body *')){
      if(![...element.childNodes].some(node=>node.nodeType===Node.TEXT_NODE&&node.textContent.trim())||!element.checkVisibility({checkOpacity:true,checkVisibilityCSS:true})||element.closest(':disabled'))continue;
      const style=getComputedStyle(element);if(style.opacity==='0')continue;
      const chain=[];for(let parent=element;parent;parent=parent.parentElement)chain.push(parent);
      let background=[255,255,255,1];for(const parent of chain.reverse())background=over(rgba(getComputedStyle(parent).backgroundColor),background);
      const foreground=over(rgba(style.color),background),a=luminance(foreground),b=luminance(background),ratio=(Math.max(a,b)+.05)/(Math.min(a,b)+.05);
      const size=parseFloat(style.fontSize),large=size>=24||(size>=18.66&&parseInt(style.fontWeight)>=700),minimum=large?3:4.5;
      checked++;if(ratio<minimum)failures.push({tag:element.tagName,className:element.className,ratio,minimum});
    }
    return {checked,failures};
  })()`);
  if(!contrast.checked||contrast.failures.length)throw Error('Rendered text contrast failed: '+JSON.stringify(contrast));
  const {key}=browserControls(context);
  await call('Page.bringToFront',{},sessionId);
  await evaluate('document.querySelector("header input[type=search],[data-visitor-name],input[autocomplete=username]")?.focus()');
  await key('Tab','Tab',9);
  const focus=await evaluate('(()=>{const node=document.activeElement,style=getComputedStyle(node);return {tag:node.tagName,className:node.className,visible:node.matches(":focus-visible"),outline:style.outlineStyle,width:parseFloat(style.outlineWidth)}})()');
  if(!focus.visible||focus.outline==='none'||focus.width<2)throw Error('Keyboard focus has no visible outline: '+JSON.stringify(focus));
  await call('Emulation.setEmulatedMedia',{features:[{name:'prefers-reduced-motion',value:'reduce'},{name:'prefers-color-scheme',value:await evaluate('matchMedia("(prefers-color-scheme: dark)").matches?"dark":"light"')}]},sessionId);
  if(!await evaluate('matchMedia("(prefers-reduced-motion: reduce)").matches&&[...document.querySelectorAll("body *")].filter(node=>node.checkVisibility()).every(node=>{const style=getComputedStyle(node);return style.scrollBehavior!=="smooth"&&style.animationDuration.split(",").every(value=>parseFloat(value)===0)&&style.transitionDuration.split(",").every(value=>parseFloat(value)===0)})'))throw Error('Reduced-motion preference is not respected');
}
