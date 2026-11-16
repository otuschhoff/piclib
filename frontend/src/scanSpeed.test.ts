import {describe,expect,it} from 'vitest';
import {isScanning,sampleScanSpeed} from './scanSpeed';

const run={id:'1',revision:'3',state:'inventory',discovered:1000,pending:200};
describe('smoothed scan speed',()=>{
  it('baselines existing checkpoints and measures only newly completed entries',()=>{
    const first=sampleScanSpeed(run,1000,null);
    expect(first.filesPerSecond).toBeNull();
    const next=sampleScanSpeed({...run,discovered:1100,pending:250},3000,first);
    expect(next.filesPerSecond).toBe(25);
  });
  it('does not count newly discovered pending entries or publication a second time',()=>{
    const first=sampleScanSpeed(run,0,null);
    const pending=sampleScanSpeed({...run,discovered:1100,pending:300},1000,first);
    expect(pending.filesPerSecond).toBe(0);
    const published=sampleScanSpeed({...run,state:'reconciling'},2000,pending);
    expect(published.filesPerSecond).toBe(0);
  });
  it('smooths bursts and decays during zero-progress polls',()=>{
    const baseline=sampleScanSpeed({...run,discovered:0,pending:0},0,null);
    const first=sampleScanSpeed({...run,discovered:100,pending:0},1000,baseline);
    expect(first.filesPerSecond).toBe(100);
    const stalled=sampleScanSpeed({...run,discovered:100,pending:0},6000,first);
    expect(stalled.filesPerSecond).toBeCloseTo(100/Math.E,8);
    const burst=sampleScanSpeed({...run,discovered:1100,pending:0},7000,stalled);
    expect(burst.filesPerSecond).toBeGreaterThan(stalled.filesPerSecond!);
    expect(burst.filesPerSecond).toBeLessThan(1000);
  });
  it('uses elapsed time rather than poll frequency for smoothing',()=>{
    const baseline=sampleScanSpeed({...run,discovered:0,pending:0},0,null);
    const first=sampleScanSpeed({...run,discovered:100,pending:0},1000,baseline);
    const once=sampleScanSpeed({...run,discovered:100,pending:0},6000,first);
    let frequent=first;
    for(let at=2000;at<=6000;at+=1000)frequent=sampleScanSpeed({...run,discovered:100,pending:0},at,frequent);
    expect(frequent.filesPerSecond).toBeCloseTo(once.filesPerSecond!,8);
  });
  for(const [name,next] of [
    ['new job',{...run,id:'2'}],
    ['counter reset',{...run,discovered:1,pending:1}],
    ['same-state retry',{...run,revision:'4',discovered:1200}],
    ['retry after interruption',{...run,state:'interrupted'}],
    ['return to inventory',{...run,state:'processing'}],
  ] as const){
    it(`resets the baseline for ${name}`,()=>{
      const previous=sampleScanSpeed(run,0,null);
      if(name==='return to inventory'||name==='retry after interruption'){
        const changed=sampleScanSpeed(next,1000,previous);
        expect(sampleScanSpeed(run,2000,changed).filesPerSecond).toBeNull();
      }else expect(sampleScanSpeed(next,1000,previous).filesPerSecond).toBeNull();
    });
  }
  for(const state of ['queued','completed','completed_with_errors','failed','cancelled','interrupted']){
    it(`does not report live speed for ${state}`,()=>{
      expect(isScanning(state)).toBe(false);
      expect(sampleScanSpeed({...run,state},1000,sampleScanSpeed(run,0,null)).filesPerSecond).toBeNull();
    });
  }
  it('does not divide by zero or discard work when a sample has the same timestamp',()=>{
    const previous=sampleScanSpeed(run,1000,null);
    expect(sampleScanSpeed({...run,discovered:1100},1000,previous)).toBe(previous);
    expect(sampleScanSpeed({...run,discovered:1100},1001,previous)).toBe(previous);
    expect(sampleScanSpeed({...run,discovered:1100},2000,previous).filesPerSecond).toBe(100);
  });
});
