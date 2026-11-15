import {describe,expect,it} from 'vitest';
import {browseContext,restorePosition,libraryViews,type BrowsePosition} from './browseNavigation';
import {anchoredTop,layout} from './grid';

describe('browse navigation context and restoration',()=>{
  const position:BrowsePosition={context:'album=trip&q=mountain',index:210,fraction:.3,sort:'name',direction:'desc'};
  it('keeps seven views distinct from scopes and the inspector',()=>{
    expect(libraryViews).toEqual(['Grid','Timeline','List','Map','People','Folders','Compare']);
  });
  it('ignores transient windows, generations and per-view sort when identifying scope',()=>{
    expect(browseContext(new URLSearchParams('q=mountain&at=200&revision=abc&album=trip&sort=date&direction=asc&limit=200'))).toBe(position.context);
  });
  it('restores a matching context without mutating its saved presentation',()=>{
    expect(restorePosition(position,position.context)).toBe(position);
    expect(position.sort).toBe('name');
  });
  it.each(['album=another&q=mountain','album=trip&q=sea','album=trip&q=mountain&root=source','album=trip&q=mountain&tagAny=tag'])('does not resurrect a stale scroll/sort after %s',context=>{
    expect(restorePosition(position,context)).toBeUndefined();
  });
  it('handles a never visited view',()=>expect(restorePosition(undefined,'')).toBeUndefined());
  it('restores the same logical row after width or thumbnail-size changes',()=>{
    const geometry=layout(240,480,500,220,0,false);
    const top=anchoredTop(position.index,position.fraction,geometry.columns,geometry.rowHeight);
    expect(Math.floor(top/geometry.rowHeight)*geometry.columns).toBe(position.index);
    expect(top%geometry.rowHeight/geometry.rowHeight).toBeCloseTo(position.fraction);
  });
});
