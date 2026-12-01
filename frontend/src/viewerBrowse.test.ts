import {describe,expect,it} from 'vitest';
import type {BrowseResult} from './contracts';
import {validateViewerPage,viewerWindowOffsets,viewerWindowStart} from './viewerBrowse';

describe('continuous filmstrip window',()=>{
  it('keeps the window within the filtered results without capping navigation',()=>{
    expect(viewerWindowStart(0,240)).toBe(0);
    expect(viewerWindowStart(25,240)).toBe(14);
    expect(viewerWindowStart(199,240)).toBe(188);
    expect(viewerWindowStart(239,240)).toBe(216);
    expect(viewerWindowStart(1,2)).toBe(0);
  });
  it('requests no more than two pages for a window spanning a page boundary',()=>{
    expect(viewerWindowOffsets(176,240)).toEqual([0]);
    expect(viewerWindowOffsets(177,240)).toEqual([0,200]);
    expect(viewerWindowOffsets(216,240)).toEqual([200]);
  });
  it('rejects stale or incomplete pages before merging them into the strip',()=>{
    const page:BrowseResult={offset:200,total:200,revision:'2',items:[]};
    expect(()=>validateViewerPage(page,200,{revision:'1',total:200})).toThrow('Photo results changed');
    expect(()=>validateViewerPage({...page,total:240},200,{revision:'2',total:240})).toThrow('incomplete');
  });
});
