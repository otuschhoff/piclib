import type {BrowseResult} from './contracts';
import {browsePageSize} from './gridSelection';

export const viewerWindowSize=24;
export const viewerWindowStep=12;

export function viewerWindowStart(index:number,total:number):number{
  return Math.max(0,Math.min(index-11,total-viewerWindowSize));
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
