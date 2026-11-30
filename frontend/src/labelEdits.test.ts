import {describe,expect,it,vi} from 'vitest';
import {Client} from './api';
import type {TagDTO,TagOutcomeDTO} from './contracts';
import {labelMembership,saveLabelEdits} from './labelEdits';

const tag=(id:string,label:string):TagDTO=>({id,label,normalized:label.toLowerCase(),deleted:false,mergedInto:'',revision:'1',assigned:'0'});
const beach=tag('1','Beach'), family=tag('2','Family');
const targets=Array.from({length:12},(_,i)=>({id:String(i+1),revision:'1'}));
function fixture(){
  const client=new Client({role:'desktop',csrf:'fixture',smoke:false,expiresAt:'1797163200'});
  const api=client.library;
  const revisions=new Map(targets.map(photo=>[photo.id,photo.revision]));
  const labels=new Map(targets.map(photo=>[photo.id,new Set(photo.id==='1'?[beach.id]:[])]));
  const mutate=vi.spyOn(api,'mutateTags').mockImplementation(async input=>{
    const outcomes:TagOutcomeDTO[]=input.photos.map(({photoId,expectedRevision})=>{
      let revision=revisions.get(photoId)!;
      const current=labels.get(photoId)!;
      if(expectedRevision!==revision)return {photoId,revision,status:'conflict',message:'Changed elsewhere'};
      if(current.has(input.tagId)===(input.action==='add'))return {photoId,revision,status:'unchanged',message:''};
      if(input.action==='add')current.add(input.tagId);else current.delete(input.tagId);
      revision=String(Number(revision)+1);revisions.set(photoId,revision);
      return {photoId,revision,status:'applied',message:''};
    });
    return {tag:input.tagId===beach.id?beach:family,id:'history',historyId:'history',outcomes,total:String(outcomes.length),completed:String(outcomes.filter(row=>row.status!=='conflict').length)};
  });
  const create=vi.spyOn(api,'createTag').mockResolvedValue(family);
  return {api,labels,revisions,mutate,create};
}

describe('staged label changes',()=>{
  it('uses one UUID for every label and bounded request in a save, and a new UUID on the next save',async()=>{
    const {api}=fixture();
    const many=Array.from({length:205},(_,i)=>({id:String(i+1),revision:'1'}));
    const mutate=vi.fn(async (input:Parameters<typeof api.mutateTags>[0],_group:string)=>({
      tag:input.tagId===beach.id?beach:family,id:'history',historyId:'history',
      outcomes:input.photos.map(row=>({photoId:row.photoId,revision:'2',status:'applied',message:''})),
      total:String(input.photos.length),completed:String(input.photos.length),
    }));
    const edits=[{action:'add' as const,label:beach.label,tag:beach,count:many.length},
      {action:'add' as const,label:family.label,tag:family,count:many.length}];
    await saveLabelEdits(api,edits,many,()=>true,undefined,mutate);
    const groups=mutate.mock.calls.map(([,group])=>group);
    expect(mutate.mock.calls.map(([input])=>input.photos.length)).toEqual([100,100,5,100,100,5]);
    expect(new Set(groups).size).toBe(1);
    expect(groups[0]).toMatch(/^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$/);
    await saveLabelEdits(api,edits.slice(0,1),many,()=>true,undefined,mutate);
    expect(mutate.mock.calls[6]?.[1]).not.toBe(groups[0]);
  });
  it('applies an existing and a new label to 12 photos and undoes only confirmed changes',async()=>{
    const {api,labels,revisions,mutate,create}=fixture();
    const saved=await saveLabelEdits(api,[
      {action:'add',label:beach.label,tag:beach,count:11},
      {action:'add',label:family.label,count:12},
    ],targets,()=>true);
    expect(saved.results.map(row=>row.changed)).toEqual([11,12]);
    expect(create).toHaveBeenCalledOnce();
    expect(create).toHaveBeenCalledWith({label:'Family'});
    expect([...labels.values()].every(row=>row.has(beach.id)&&row.has(family.id))).toBe(true);
    expect(mutate.mock.calls[1]![0].photos[1]?.expectedRevision).toBe('2');
    revisions.set('3','4');
    expect(saved.undo).toBeDefined();
    const reversed=await saveLabelEdits(api,[],targets,()=>true,saved.undo!);
    expect(reversed.results.map(row=>row.changed)).toEqual([11,10]);
    expect(reversed.results.flatMap(row=>row.issues.map(issue=>issue.photoId))).toEqual(['3','3']);
    expect([...labels.get('1')!]).toEqual([beach.id]);
    expect([...labels.get('2')!]).toEqual([]);
    expect([...labels.get('3')!]).toEqual([beach.id,family.id]);
  });
  it('does not silently retry or reuse a colliding label identity',async()=>{
    const {api,mutate,create}=fixture();
    create.mockRejectedValueOnce(Error('Name already taken'));
    const saved=await saveLabelEdits(api,[{action:'add',label:'Family',count:12}],targets,()=>true);
    expect(saved.results[0]?.error).toBe('Name already taken');
    expect(saved.undo).toBeUndefined();
    expect(mutate).not.toHaveBeenCalled();
  });
  it('reads accurate mixed membership across bounded requests',async()=>{
    const {api}=fixture();
    const ids=Array.from({length:205},(_,i)=>String(i+1));
    const read=vi.spyOn(api,'tagSelection').mockImplementation(async input=>({
      photos:input.photoIds.map(photoId=>({photoId,revision:'2'})),
      revision:'10',nextCursor:'',conflicts:[],
      tags:[{tagId:beach.id,label:beach.label,revision:'1',assigned:'3',total:String(input.photoIds.length)}],
    }));
    const snapshot=await labelMembership(api,ids,[beach]);
    expect(read.mock.calls.map(([input])=>input.photoIds.length)).toEqual([100,100,5]);
    expect(snapshot.counts.get(beach.id)).toMatchObject({assigned:'9',total:'205'});
    expect(snapshot.photos).toHaveLength(205);
  });
});
