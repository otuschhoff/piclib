import {render} from 'svelte/server';
import {describe,expect,it} from 'vitest';
import ScanProgress from './ScanProgress.svelte';
import type {ScanDTO} from './contracts';

const run:ScanDTO={id:'1',rootId:'2',state:'inventory',error:'',revision:'3',inventoryComplete:false,discovered:123,pending:120,ready:2,cataloged:1,unchanged:0,review:0,failed:0,ignored:0};
describe('scan-specific progress',()=>{
  it('reports file counters instead of a single job item or invented percentage',()=>{
    const body=render(ScanProgress,{props:{run}}).body;
    expect(body).toContain('Scanning folders');
    expect(body).toContain('123 scanned');
    expect(body).toContain('120 reading');
    expect(body).toContain('2 staged to add');
    expect(body).toContain('total count isn\'t known until discovery finishes');
    expect(body).toContain('data-scan-speed');
    expect(body).toContain('Measuring speed');
    expect(body).not.toContain('<progress');
    expect(body).not.toContain('1 total');
  });
  for(const state of ['queued','completed','completed_with_errors','failed','cancelled','interrupted']){
    it(`does not show a live rate for ${state}`,()=>{
      const body=render(ScanProgress,{props:{run:{...run,state}}}).body;
      expect(body).not.toContain('data-scan-speed');
      expect(body).not.toContain('files/s');
    });
  }
  it('shows processing, review, non-photo skipped and failure outcomes without claiming completion',()=>{
    const body=render(ScanProgress,{props:{run:{...run,state:'processing',inventoryComplete:true,review:3,ignored:4,failed:2,error:'Source became unavailable'}}}).body;
    expect(body).toContain('Finishing photo reads');
    expect(body).toContain('3 need review');
    expect(body).toContain('4 non-photo skipped');
    expect(body).toContain('duplicates are not counted here');
    expect(body).toContain('2 failed');
    expect(body).toContain('role="alert"');
    expect(body).toContain('Source became unavailable');
    expect(body).not.toContain('total count isn\'t known');
    expect(body).not.toContain('Scan complete');
  });
  it('distinguishes finished discovery from validated inventory and published photos',()=>{
    const body=render(ScanProgress,{props:{run:{...run,state:'processing',inventoryComplete:false}}}).body;
    expect(body).toContain('Finishing photo reads');
    expect(body).toContain('folder inventory is validated');
    expect(body).not.toContain('total count isn\'t known');
    expect(body).not.toContain('Scan complete');
  });
});
