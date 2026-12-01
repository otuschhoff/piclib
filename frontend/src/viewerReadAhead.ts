import type {BrowseItem} from './contracts';

export type ViewerDirection=-1|1;
export type ViewerRun={direction:ViewerDirection;steps:number;lastStep:number};

const maxAhead=4;
const maxStepGap=1500;
type PreviewSource=Pick<BrowseItem,'fileId'|'sourceRevision'|'status'>;

export function advanceViewerRun(previous:ViewerRun|null,direction:ViewerDirection,now:number):ViewerRun{
  const continuing=previous?.direction===direction&&now-previous.lastStep<=maxStepGap;
  return {direction,steps:continuing?Math.min(maxAhead,previous.steps+1):1,lastStep:now};
}

export function viewerReadAhead<T extends PreviewSource>(strip:readonly T[],index:number,currentFile:string,run:ViewerRun|null):T[]{
  if(index<0||index>=strip.length)return [];
  const direction=run?.direction??1;
  const depth=run?.steps??1;
  const offsets=[...Array.from({length:depth},(_,i)=>(i+1)*direction),-direction];
  const seen=new Set<string>();
  const targets:T[]=[];
  for(const offset of offsets){
    const photo=strip[index+offset];
    if(!photo?.fileId||photo.fileId===currentFile||photo.status==='missing'||photo.status==='retired')continue;
    const key=JSON.stringify([photo.fileId,photo.sourceRevision]);
    if(!seen.has(key)){seen.add(key);targets.push(photo)}
  }
  return targets;
}
