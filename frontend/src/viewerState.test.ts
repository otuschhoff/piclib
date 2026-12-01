import {describe,expect,it} from 'vitest';
import type {BrowseItem} from './contracts';
import {nearbyFilmstrip,refreshViewedPhoto,viewerFilmstrip,viewerSourceKey} from './viewerState';

function photo(id:string,fileId=id):BrowseItem{
  return {id,fileId,description:'',revision:'1',private:false,fileRevision:'1',rootId:'root',path:id+'.jpg',status:'present',format:'jpeg',width:64,height:48,date:'',camera:'',sourceRevision:'source',dateKey:'',bucket:'unknown',precision:'',dateState:'unknown',latitude:0,longitude:0,locationState:'no_location',place:'',coalesced:false,variants:[]};
}

describe('viewer source identity and bounded navigation',()=>{
  it('distinguishes sources, source revisions, photos and explicit retry attempts',()=>{
    const first=photo('one'),other=photo('one','alternate');
    expect(new Set([viewerSourceKey(first,0),viewerSourceKey(other,0),viewerSourceKey({...first,sourceRevision:'new'},0),viewerSourceKey({...first,id:'other'},0),viewerSourceKey(first,1)]).size).toBe(5);
  });
  it('preserves selected order, deduplicates visible photos and uses the active exact source',()=>{
    const first=photo('one'),second=photo('two'),alternate=photo('one','alternate');
    const selected=[first,second];
    expect(viewerFilmstrip(selected,[first,photo('three')],alternate)).toEqual([alternate,second,photo('three')]);
    expect(selected[0]).toBe(first);
  });
  it('keeps an active source beyond a large selection in the 24-entry strip',()=>{
    const selected=Array.from({length:1000},(_,i)=>photo(String(i)));
    const active=photo('900','alternate');
    const strip=viewerFilmstrip(selected,[],active);
    expect(strip).toHaveLength(24);
    expect(strip[0]).toBe(active);
    expect(new Set(strip.map(p=>p.id)).size).toBe(24);
  });
  it('has no phantom photos or navigation in an empty library',()=>{
    expect(viewerFilmstrip([],[],null)).toEqual([]);
    expect(viewerFilmstrip([],[],photo('only'))).toEqual([photo('only')]);
  });
  it('starts on the active result with contiguous neighbors on both sides',()=>{
    const results=Array.from({length:80},(_,i)=>photo(String(i)));
    const active=photo('40','alternate');
    const strip=nearbyFilmstrip(active,40,i=>results[i]);
    expect(strip.map(p=>Number(p.id))).toEqual(Array.from({length:24},(_,i)=>29+i));
    expect(strip[11]).toBe(active);
    expect(nearbyFilmstrip(results[1]!,1,i=>results[i])).toEqual(results.slice(0,24));
    expect(nearbyFilmstrip(results[78]!,78,i=>results[i])).toEqual(results.slice(-24));
  });
  it('does not jump over unloaded browse results',()=>{
    const loaded=new Map([[2,photo('2')],[3,photo('3')],[5,photo('5')]]);
    expect(nearbyFilmstrip(photo('3'),3,i=>loaded.get(i)).map(p=>p.id)).toEqual(['2','3']);
  });
  it('updates photo-level browse data without replacing the explicitly displayed source',()=>{
    const active=photo('one','alternate'),preferred={...photo('one'),description:'Updated title',revision:'2',sourceRevision:'new preferred source'};
    expect(refreshViewedPhoto(active,preferred)).toEqual({...active,description:'Updated title',revision:'2'});
    expect(refreshViewedPhoto(active,photo('another'))).toBe(active);
  });
  it('adopts a changed rotation/source revision for the same displayed physical file',()=>{
    const active=photo('one'),updated={...active,revision:'2',fileRevision:'2',sourceRevision:'rotated'};
    expect(refreshViewedPhoto(active,updated)).toEqual(updated);
    expect(viewerSourceKey(refreshViewedPhoto(active,updated),0)).not.toBe(viewerSourceKey(active,0));
  });
});
