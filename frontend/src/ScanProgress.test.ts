import {render} from 'svelte/server';
import {describe,expect,it} from 'vitest';
import ScanProgress from './ScanProgress.svelte';
import type {ScanDTO} from './contracts';

const run:ScanDTO={id:'1',rootId:'2',state:'inventory',error:'',revision:'3',inventoryComplete:false,discovered:123,pending:120,ready:2,cataloged:1,unchanged:0,review:0,failed:0,ignored:0};
describe('scan-specific progress',()=>{
  it('reports file counters instead of a single job item or invented percentage',()=>{
    const body=render(ScanProgress,{props:{run}}).body;
    expect(body).toContain('Finding files');
    expect(body).toContain('123 files found');
    expect(body).toContain('120 pending');
    expect(body).toContain('final file count is not known');
    expect(body).toContain('Hashing and metadata extraction run as files are found');
    expect(body).toContain('staged hashes and metadata');
    expect(body).toContain('data-scan-speed');
    expect(body).toContain('Measuring scan speed');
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
  it('shows processing, review, excluded and failure outcomes without claiming completion',()=>{
    const body=render(ScanProgress,{props:{run:{...run,state:'processing',inventoryComplete:true,review:3,ignored:4,failed:2,error:'Source became unavailable'}}}).body;
    expect(body).toContain('Finishing photo reads');
    expect(body).toContain('3 need review');
    expect(body).toContain('4 excluded');
    expect(body).toContain('2 failed');
    expect(body).toContain('role="alert"');
    expect(body).toContain('Source became unavailable');
    expect(body).not.toContain('final file count is not known');
    expect(body).not.toContain('Scan complete');
  });
  it('distinguishes finished discovery from validated inventory and published photos',()=>{
    const body=render(ScanProgress,{props:{run:{...run,state:'processing',inventoryComplete:false}}}).body;
    expect(body).toContain('Finishing photo reads');
    expect(body).toContain('inventory is not yet validated');
    expect(body).toContain('Staged reads do not publish photos or mark files missing');
    expect(body).not.toContain('final file count is not known');
    expect(body).not.toContain('Scan complete');
  });
});
