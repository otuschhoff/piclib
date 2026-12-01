import type {BrowseResult} from './contracts';
import {browsePageSize} from './gridSelection';

export const viewerWindowSize=48;
export const viewerWindowStep=12;

export function viewerWindowStart(index:number,total:number):number{
  return Math.max(0,Math.min(index-Math.floor((viewerWindowSize-1)/2),total-viewerWindowSize));
}

export function viewerBuffer(start:number,total:number):{first:number;end:number}{
  return {first:Math.max(0,start-viewerWindowStep),end:Math.min(total,start+viewerWindowSize+viewerWindowStep)};
}

export function viewerScrollStart(start:number,total:number,left:number,max:number,width:number,direction:number):number{
  const lead=Math.min(max/3,width/2+164);
  if(max<=1)return start;
  if(direction>0&&left>=max-lead)return Math.min(Math.max(0,total-viewerWindowSize),start+viewerWindowStep);
  if(direction<0&&left<=lead)return Math.max(0,start-viewerWindowStep);
  return start;
}

export function viewerPageOffset(index:number):number{
  return Math.floor(index/browsePageSize)*browsePageSize;
}

export function viewerWindowOffsets(start:number,total:number):number[]{
  const first=viewerPageOffset(start),last=viewerPageOffset(Math.min(total-1,start+viewerWindowSize-1));
  return first===last?[first]:[first,last];
}

export function validateViewerPage(page:BrowseResult,offset:number,snapshot:Pick<BrowseResult,'revision'|'total'>):void{
  if(page.revision!==snapshot.revision||page.total!==snapshot.total)throw Error('Photo results changed. Reopen the viewer to continue with the updated results.');
  if(page.offset!==offset||page.items.length!==Math.min(browsePageSize,snapshot.total-offset))throw Error('The library returned an incomplete filmstrip page.');
}
