import {describe,expect,it,vi} from 'vitest';
import type {BrowseItem,BrowseResult} from './contracts';
import {browsePageSize,resolveGridSelection,selectionChanged} from './gridSelection';

const snapshot = {total:2501, revision:'17'};
function photo(id:string):BrowseItem {
  return {id,fileId:id,description:'',revision:'1',private:false,managed:false,fileRevision:'1',rootId:'root',
    path:id+'.jpg',status:'present',format:'jpeg',width:64,height:48,date:'',camera:'',sourceRevision:'source',
    dateKey:'',bucket:'unknown',precision:'',dateState:'unknown',latitude:0,longitude:0,locationState:'no_location',
    place:'',coalesced:false,variants:[]};
}
function page(offset: number): BrowseResult {
  return {...snapshot,offset,items:Array.from({
    length:Math.min(browsePageSize,snapshot.total-offset),
  },(_,index)=>photo(String(offset+index+1)))};
}

describe('grid selection',()=>{
  it('resolves every matching photo, including the final partial page, beyond the old 1,000-photo cap',async()=>{
    const read=vi.fn(async(offset:number)=>page(offset)),progress=vi.fn();
    const result=await resolveGridSelection(0,snapshot.total-1,snapshot,read,new AbortController().signal,progress);
    expect(read.mock.calls.flat()).toEqual(Array.from({length:13},(_,i)=>i*200));
    expect([...result.keys()]).toEqual(Array.from({length:snapshot.total},(_,i)=>String(i+1)));
    expect(progress).toHaveBeenLastCalledWith(snapshot.total);
  });

  it('includes both ends of a backward range spanning uncached pages',async()=>{
    const read=vi.fn(async(offset:number)=>page(offset));
    const result=await resolveGridSelection(1203,195,snapshot,read,new AbortController().signal,()=>{});
    expect(read.mock.calls.flat()).toEqual([0,200,400,600,800,1000,1200]);
    expect([...result.keys()]).toEqual(Array.from({length:1009},(_,i)=>String(i+196)));
  });

  it('rejects a changed snapshot or a missing page rather than returning a partial range',async()=>{
    const signal=new AbortController().signal;
    await expect(resolveGridSelection(0,200,snapshot,offset=>offset?{...page(offset),revision:'18'}:page(offset),signal,()=>{})).rejects.toThrow(selectionChanged);
    await expect(resolveGridSelection(0,200,snapshot,offset=>offset?{...page(offset),items:[]}:page(offset),signal,()=>{})).rejects.toThrow('incomplete photo range');
    await expect(resolveGridSelection(0,200,snapshot,offset=>offset?{...page(offset),items:page(0).items}:page(offset),signal,()=>{})).rejects.toThrow('invalid photo range');
  });

  it('stops collecting if canceled while a page is loading',async()=>{
    const controller=new AbortController(),progress=vi.fn();
    const read=vi.fn(async(offset:number)=>{
      if(offset===200)controller.abort();
      return page(offset);
    });
    await expect(resolveGridSelection(0,900,snapshot,read,controller.signal,progress)).rejects.toMatchObject({name:'AbortError'});
    expect(read.mock.calls.flat()).toEqual([0,200]);
    expect(progress.mock.calls.flat()).toEqual([200]);
  });
});
