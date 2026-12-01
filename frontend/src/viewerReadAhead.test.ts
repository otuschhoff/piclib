import {describe,expect,it} from 'vitest';
import {advanceViewerRun,viewerReadAhead,type ViewerRun} from './viewerReadAhead';

const source=(id:number,status='present',sourceRevision='1')=>({fileId:String(id),sourceRevision,status});
const strip=Array.from({length:11},(_,i)=>source(i));
const targetIDs=(run:ViewerRun|null,index=5)=>viewerReadAhead(strip,index,String(index),run).map(photo=>Number(photo.fileId));

describe('viewer preview read-ahead',()=>{
  it('warms the immediate neighbors by default and respects the filmstrip edges',()=>{
    expect(targetIDs(null)).toEqual([6,4]);
    expect(targetIDs(null,0)).toEqual([1]);
    expect(targetIDs(null,10)).toEqual([9]);
    expect(targetIDs(null,-1)).toEqual([]);
  });
  it('grows after each quick step, caps at four ahead, and queues nearest first',()=>{
    let run:ViewerRun|null=null;
    for(let i=1;i<=7;i++){
      run=advanceViewerRun(run,1,i*250);
      expect(targetIDs(run)).toEqual([...Array.from({length:Math.min(i,4)},(_,j)=>6+j),4]);
    }
    expect(targetIDs(run,9)).toEqual([10,8]);
  });
  it('rebases on reversal and returns to a one-step warmup after a pause',()=>{
    let run=advanceViewerRun(advanceViewerRun(null,1,100),1,200);
    run=advanceViewerRun(run,-1,300);
    expect(targetIDs(run)).toEqual([4,6]);
    run=advanceViewerRun(run,-1,1800);
    expect(targetIDs(run)).toEqual([4,3,6]);
    run=advanceViewerRun(run,-1,3301);
    expect(targetIDs(run)).toEqual([4,6]);
  });
  it('skips missing, retired, unsourced and active files, and deduplicates exact revisions',()=>{
    const files=[source(1),source(1),source(2),source(4,'missing'),source(5,'retired'),{...source(6),fileId:''},source(2)];
    expect(viewerReadAhead(files,2,'2',{direction:1,steps:4,lastStep:0})).toEqual([source(1)]);
    const duplicates=[source(1),source(2),source(1),source(1,'present','2')];
    expect(viewerReadAhead(duplicates,1,'2',{direction:1,steps:4,lastStep:0})).toEqual([source(1),source(1,'present','2')]);
  });
});
