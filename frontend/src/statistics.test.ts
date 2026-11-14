import {describe,expect,it,vi} from 'vitest';
import {APIError,Client} from './api';
import type {StatisticsDTO,StatisticsRecordDTO,StatisticsRecordsDTO} from './contracts';
import {LibraryStatistics,statisticsCategories,statisticsTime,validateStatistics} from './statistics';
import {statisticBytes as formatStatisticBytes} from './settingsNavigation';

function snapshot(count='3',bytes=count):StatisticsDTO{
  const categories=statisticsCategories.map(id=>({id,label:id,photos:id==='tracked'||id==='unmanaged'?count:'0',files:id==='tracked'||id==='unmanaged'?count:'0',bytes:id==='tracked'||id==='unmanaged'?bytes:'0',unknownSizes:'0',missing:'0',offline:'0',uniqueBytes:id==='tracked'||id==='unmanaged'?bytes:'0',duplicateGroups:'0',redundantBytes:'0'}));
  return {ready:true,stale:false,generation:'1',catalogRevision:'2',currentRevision:'2',syncRevision:'3',currentSyncRevision:'3',updatedAt:'2026-11-14T08:00:00.123456789Z',rebuilding:false,jobId:'',error:'',notes:[],categories,years:[{year:'Unknown',categories:categories.map(row=>({...row}))}],auxiliary:[{id:'sidecars',label:'Sidecars',state:'not_observed',files:'0',bytes:'0',updatedAt:'',note:'Not observed'}],drive:{configured:false,connected:false,enabledSelections:'0',disabledSelections:'0',lastVerifiedAt:''}};
}
function fixture(role='viewer'){
  const client=new Client({role:'browser',csrf:'fixture',smoke:false,expiresAt:'1797163200'});
  client.accessRole=role;
  const changed=vi.fn(),failure=vi.fn(),model=new LibraryStatistics(client,changed,failure);
  return {client,model,changed,failure};
}
function deferred<T>(){
  let resolve!:(value:T)=>void;
  const promise=new Promise<T>(done=>{resolve=done});
  return {promise,resolve};
}
function record(id:number):StatisticsRecordDTO{return {photoId:String(id),fileId:String(id),title:'owned-'+id+'.jpg',year:'Unknown',kind:'reference',status:'present',bytes:'1',unknownSize:false,hash:id.toString(16).padStart(64,'0'),redundant:false,reason:'',uniqueBytes:'1',duplicateGroups:'0',redundantBytes:'0'}}
function page(generation='1',start=1,count=3,nextCursor=''):StatisticsRecordsDTO{return {generation,records:Array.from({length:count},(_,index)=>record(start+index)),nextCursor}}

describe('coherent cached library statistics',()=>{
  it('preserves RFC3339 nanosecond observations and distinguishes absent times from invalid values',()=>{
    expect(statisticsTime('2026-11-14T08:00:00.123456789Z')).toBe('2026-11-14T08:00:00.123456789Z');
    expect(statisticsTime('')).toBe('Not yet observed');
    expect(()=>statisticsTime('2026-02-30T08:00:00Z')).toThrow('Invalid');
    expect(()=>statisticsTime('1794642000')).toThrow('Invalid');
  });
  it('keeps counters beyond 2^53 exact and rejects malformed or unreconciled snapshots',()=>{
    const data=snapshot('3','9007199254740993');
    expect(()=>validateStatistics(data)).not.toThrow();
    expect(formatStatisticBytes(data.categories[0]!.bytes)).toContain('9,007,199,254,740,993 B');
    const malformed=snapshot();malformed.categories[0]!.bytes='03';
    expect(()=>validateStatistics(malformed)).toThrow('Invalid');
    const partial=snapshot();partial.years[0]!.categories[0]!.bytes='2';
    expect(()=>validateStatistics(partial)).toThrow('reconcile');
  });
  it('coalesces invalidations without private administration, provider calls or automatic rebuilds',async()=>{
    const {client,model}=fixture(),first=deferred<StatisticsDTO>();
    const newer={...snapshot(),generation:'2'};
    const reads=vi.spyOn(client.library,'statistics').mockReturnValueOnce(first.promise).mockResolvedValue(newer);
    const privateRead=vi.spyOn(client.library,'driveStatus'),roots=vi.spyOn(client.library,'operationRoots'),rebuild=vi.spyOn(client.library,'rebuildStatistics');
    const pending=model.refresh();await model.refresh();await model.refresh();first.resolve(snapshot());await pending;
    expect(reads).toHaveBeenCalledTimes(2);expect(model.data?.generation).toBe('2');
    expect(privateRead).not.toHaveBeenCalled();expect(roots).not.toHaveBeenCalled();expect(rebuild).not.toHaveBeenCalled();
  });
  it('fences late responses after disposal or role loss',async()=>{
    for(const dispose of [false,true]){
      const {client,model,failure}=fixture(),reply=deferred<StatisticsDTO>();
      vi.spyOn(client.library,'statistics').mockReturnValue(reply.promise);
      const pending=model.refresh();if(dispose)model.dispose();else client.accessRole='';
      reply.resolve(snapshot());await pending;
      expect(model.data).toBeNull();expect(failure).not.toHaveBeenCalled();
    }
  });
  it('requires explicit owner confirmation and retains previous totals after a failed read',async()=>{
    const {client,model,failure}=fixture('owner');
    const read=vi.spyOn(client.library,'statistics').mockResolvedValue(snapshot());
    const rebuild=vi.spyOn(client.library,'rebuildStatistics').mockResolvedValue({jobId:'owned-rebuild'});
    await model.refresh();await model.rebuild(false);expect(rebuild).not.toHaveBeenCalled();expect(failure).toHaveBeenCalled();
    await model.rebuild(true);expect(rebuild).toHaveBeenCalledExactlyOnceWith({confirmed:true});
    read.mockRejectedValue(Error('Read unavailable'));await model.refresh();
    expect(model.data?.generation).toBe('1');expect(model.error).toBe('Read unavailable');
    client.accessRole='viewer';await model.rebuild(true);expect(rebuild).toHaveBeenCalledTimes(1);
  });
  it('preserves year/category across refresh while fencing obsolete generation pages',async()=>{
    const {client,model}=fixture(),late=deferred<StatisticsRecordsDTO>();
    const read=vi.spyOn(client.library,'statistics').mockResolvedValue(snapshot());
    const records=vi.spyOn(client.library,'statisticsRecords').mockReturnValueOnce(late.promise).mockResolvedValue(page('2'));
    await model.refresh();await model.selectYear('Unknown');const old=model.openRecords('tracked');
    read.mockResolvedValue({...snapshot(),generation:'2'});await model.refresh();
    late.resolve(page());await old;
    expect(model.year).toBe('Unknown');expect(model.category).toBe('tracked');expect(model.records).toEqual(page('2').records);
    expect(records.mock.calls[1]?.[0].get('generation')).toBe('2');expect(records.mock.calls[1]?.[0].get('year')).toBe('Unknown');
  });
  it('bounds pages in memory, supports previous pages, and explicitly rejects stale cursors',async()=>{
    const {client,model,failure}=fixture();
    vi.spyOn(client.library,'statistics').mockResolvedValue(snapshot('250'));
    const records=vi.spyOn(client.library,'statisticsRecords').mockResolvedValueOnce(page('1',1,100,'next')).mockResolvedValueOnce(page('1',101,100,'last')).mockResolvedValueOnce(page('1',1,100,'next'));
    await model.refresh();await model.openRecords('tracked');expect(model.records).toHaveLength(100);
    await model.nextPage();expect(model.records).toHaveLength(100);expect(model.records[0]?.fileId).toBe('101');expect(model.page).toBe(1);
    await model.previousPage();expect(model.records[0]?.fileId).toBe('1');expect(model.page).toBe(0);
    records.mockRejectedValue(new APIError('Changed generation',409,'owned-loopback'));await model.nextPage();
    expect(model.recordStale).toBe(true);expect(model.records).toHaveLength(0);expect(model.recordError).toContain('Refresh');expect(failure).toHaveBeenCalled();
  });
  it('does not publish incomplete contributor pages or silently change invalid year selections',async()=>{
    const {client,model,failure}=fixture();
    vi.spyOn(client.library,'statistics').mockResolvedValue(snapshot());
    vi.spyOn(client.library,'statisticsRecords').mockResolvedValue(page('1',1,2));
    await model.refresh();await model.openRecords('tracked');expect(model.records).toHaveLength(0);expect(model.recordError).toContain('reconcile');
    await model.selectYear('invalid');expect(model.year).toBe('all');expect(failure).toHaveBeenCalled();
  });
});
