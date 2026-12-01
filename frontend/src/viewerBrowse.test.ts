import {describe,expect,it} from 'vitest';
import type {BrowseResult} from './contracts';
import {validateViewerPage,viewerBuffer,viewerScrollStart,viewerWindowOffsets,viewerWindowStart} from './viewerBrowse';

describe('continuous filmstrip window',()=>{
  it('keeps the window within the filtered results without capping navigation',()=>{
    expect(viewerWindowStart(0,240)).toBe(0);
    expect(viewerWindowStart(25,240)).toBe(2);
    expect(viewerWindowStart(199,240)).toBe(176);
    expect(viewerWindowStart(239,240)).toBe(192);
    expect(viewerWindowStart(1,2)).toBe(0);
  });
  it('requests no more than two pages for a window spanning a page boundary',()=>{
    expect(viewerWindowOffsets(152,240)).toEqual([0]);
    expect(viewerWindowOffsets(153,240)).toEqual([0,200]);
    expect(viewerWindowOffsets(200,248)).toEqual([200]);
  });
  it('hydrates ahead of the rendered range across page boundaries',()=>{
    expect(viewerBuffer(144,240)).toEqual({first:132,end:204});
    expect(viewerBuffer(0,240)).toEqual({first:0,end:60});
    expect(viewerBuffer(192,240)).toEqual({first:180,end:240});
  });
  it('advances before either edge, without going past the filtered results or chasing the other direction',()=>{
    expect(viewerScrollStart(24,240,2900,3800,1200,1)).toBe(24);
    expect(viewerScrollStart(24,240,3100,3800,1200,1)).toBe(36);
    expect(viewerScrollStart(24,240,3100,3800,1200,-1)).toBe(24);
    expect(viewerScrollStart(24,240,700,3800,1200,-1)).toBe(12);
    expect(viewerScrollStart(192,240,3750,3800,1200,1)).toBe(192);
    expect(viewerScrollStart(0,240,50,3800,1200,-1)).toBe(0);
  });
  it('rejects stale or incomplete pages before merging them into the strip',()=>{
    const page:BrowseResult={offset:200,total:200,revision:'2',items:[]};
    expect(()=>validateViewerPage(page,200,{revision:'1',total:200})).toThrow('Photo results changed');
    expect(()=>validateViewerPage({...page,total:240},200,{revision:'2',total:240})).toThrow('incomplete');
  });
});
