import type {ScanDTO} from './contracts';

type Snapshot=Pick<ScanDTO,'id'|'revision'|'state'|'discovered'|'pending'>;
export type ScanSpeedSample={
  id:string;
  revision:string;
  state:string;
  completed:number;
  at:number;
  filesPerSecond:number|null;
};

export function isScanning(state:string):boolean{
  return ['inventory','processing','reconciling'].includes(state);
}

export function sampleScanSpeed(run:Snapshot,at:number,previous:ScanSpeedSample|null):ScanSpeedSample{
  // Publication moves ready entries to cataloged without processing them again.
  const completed=run.discovered-run.pending;
  const sample:ScanSpeedSample={id:run.id,revision:run.revision,state:run.state,completed,at,filesPerSecond:null};
  if(!isScanning(run.state)||!previous||previous.id!==run.id||!isScanning(previous.state)||
    completed<previous.completed||(run.state==='inventory'&&(previous.state!=='inventory'||previous.revision!==run.revision)))return sample;
  const elapsed=at-previous.at;
  if(elapsed<1000)return previous;
  const current=(completed-previous.completed)*1000/elapsed;
  const weight=-Math.expm1(-elapsed/5000);
  sample.filesPerSecond=previous.filesPerSecond===null?current:
    previous.filesPerSecond+weight*(current-previous.filesPerSecond);
  return sample;
}
