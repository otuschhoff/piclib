import {describe,expect,it,vi} from 'vitest';
import {APIError,Client} from './api';
import type {TagDTO,TagMutationDTO,TagPage} from './contracts';
import {TagAssignments,TagManager,TagSearch} from './tags';

function client(role='owner'){const client=new Client({role:'browser',csrf:'fixture',smoke:false,expiresAt:'1797163200'});client.accessRole=role;return client}
const tag:TagDTO={id:'1',label:'Café',normalized:'café',revision:'1',assigned:'0',deleted:false,mergedInto:''};
function deferred<T>(){let resolve!:(value:T)=>void;const promise=new Promise<T>(done=>{resolve=done});return {promise,resolve}}
describe('typed bounded tag workflows',()=>{
  it('fences obsolete searches and preserves read failures instead of reporting empty success',async()=>{
    const c=client(),failure=vi.fn(),search=new TagSearch(c,vi.fn(),failure),late=deferred<TagPage>();
    vi.spyOn(c.library,'tags').mockReturnValueOnce(late.promise).mockResolvedValue({tags:[tag],nextCursor:'',revision:'2'});
    const old=search.load('old');await search.load('new');late.resolve({tags:[],nextCursor:'',revision:'1'});await old;
    expect(search.tags).toEqual([tag]);expect(search.query).toBe('new');
    vi.mocked(c.library.tags).mockRejectedValue(Error('Read unavailable'));await search.load('draft');
    expect(search.error).toContain('Read unavailable');expect(search.tags).toEqual([tag]);expect(failure).toHaveBeenCalled();
  });
  it('bounds dictionary pages and rejects duplicated identities or malformed counters',async()=>{
    const c=client(),search=new TagSearch(c,vi.fn(),vi.fn());
    vi.spyOn(c.library,'tags').mockResolvedValue({tags:[tag,{...tag}],nextCursor:'',revision:'1'});
    await search.load();expect(search.error).toContain('Invalid bounded');
    vi.mocked(c.library.tags).mockResolvedValue({tags:[{...tag,assigned:'01'}],nextCursor:'',revision:'1'});
    await search.load();expect(search.error).toContain('Invalid');
  });
  it('does not adopt a late reply after role loss or disposal',async()=>{
    for(const dispose of [false,true]){
      const c=client(),search=new TagSearch(c,vi.fn(),vi.fn()),reply=deferred<TagPage>();
      vi.spyOn(c.library,'tags').mockReturnValue(reply.promise);
      const pending=search.load();if(dispose)search.dispose();else c.accessRole='';
      reply.resolve({tags:[tag],nextCursor:'',revision:'1'});await pending;expect(search.tags).toEqual([]);
    }
  });
  it('keeps rename/create drafts and the selected identity after a revision conflict',async()=>{
    const c=client(),search=new TagSearch(c,vi.fn(),vi.fn()),manager=new TagManager(c,search,vi.fn(),vi.fn());
    manager.selected=tag;manager.rename='Unsaved rename';manager.label='New draft';
    vi.spyOn(c.library,'renameTag').mockRejectedValue(new APIError('Revision conflict',409,'fixture'));
    await manager.renameTag();expect(manager.rename).toBe('Unsaved rename');expect(manager.label).toBe('New draft');expect(manager.selected?.id).toBe('1');expect(manager.error).toContain('conflict');
    c.accessRole='viewer';await manager.renameTag();expect(c.library.renameTag).toHaveBeenCalledOnce();
  });
  it('requires current impact consent and invalidates it after applying a catalog-only deletion',async()=>{
    const c=client(),search=new TagSearch(c,vi.fn(),vi.fn()),manager=new TagManager(c,search,vi.fn(),vi.fn());
    manager.selected=tag;manager.deleting=true;
    const receipt:TagMutationDTO={id:'op',tag:{...tag,revision:'2',deleted:true},outcomes:[],completed:'0',total:'0',historyId:'h'};
    vi.spyOn(c.library,'deleteTag').mockResolvedValue(receipt);vi.spyOn(c.library,'tags').mockResolvedValue({tags:[],nextCursor:'',revision:'2'});
    await manager.applyImpact();expect(c.library.deleteTag).not.toHaveBeenCalled();
    manager.confirmed=true;await manager.applyImpact();expect(c.library.deleteTag).toHaveBeenCalledExactlyOnceWith('1',{expectedRevision:'1'});
    expect(manager.selected?.deleted).toBe(true);expect(manager.confirmed).toBe(false);
  });
  it('never mutates assignments for a viewer',async()=>{
    const c=client('viewer'),model=new TagAssignments(c,vi.fn(),vi.fn(),vi.fn());
    vi.spyOn(c.library,'tagSelection').mockReturnValue(new Promise(()=>{}));
    model.chosen=tag;model.setTargets([{id:'1',revision:'1'}]);
    const mutate=vi.spyOn(c.library,'mutateTags');await model.mutate('add');expect(mutate).not.toHaveBeenCalled();model.dispose();
  });
  it('does not start tag or membership reads without current library read permission',async()=>{
    const c=client(''),failure=vi.fn(),model=new TagAssignments(c,vi.fn(),failure,vi.fn()),search=new TagSearch(c,vi.fn(),failure),manager=new TagManager(c,search,vi.fn(),failure);
    const read=vi.spyOn(c.library,'tag'),selection=vi.spyOn(c.library,'tagSelection');
    model.setTargets([{id:'1',revision:'1'}]);await model.choose(tag);await manager.choose(tag);
    expect(read).not.toHaveBeenCalled();expect(selection).not.toHaveBeenCalled();expect(failure).not.toHaveBeenCalled();
  });
  it('freezes and batches more than 100 targets, reports partial conflicts and never retargets',async()=>{
    const c=client(),failure=vi.fn(),model=new TagAssignments(c,vi.fn(),failure,vi.fn());
    const assigned=new Set<string>();let revision=1;
    vi.spyOn(c.library,'tag').mockImplementation(async()=>({...tag,revision:String(revision),assigned:String(assigned.size)}));
    vi.spyOn(c.library,'tagSelection').mockImplementation(async input=>({
      tags:[{tagId:'1',label:tag.label,revision:String(revision),assigned:String(input.photoIds.filter(id=>assigned.has(id)).length),total:String(input.photoIds.length)}],
      photos:input.photoIds.map(photoId=>({photoId,revision:'1'})),nextCursor:'',revision:String(revision),conflicts:[],
    }));
    const mutate=vi.spyOn(c.library,'mutateTags').mockImplementation(async input=>{
      expect(input.expectedTagRevision).toBe(String(revision));revision++;
      const outcomes=input.photos.map(photo=>{
        if(photo.photoId==='150')return {photoId:photo.photoId,status:'conflict',revision:'2',message:'Concurrent edit'};
        assigned.add(photo.photoId);return {photoId:photo.photoId,status:'applied',revision:'2',message:''};
      });
      if(revision===2)model.setTargets([{id:'999',revision:'1'}]);
      return {id:'op-'+revision,tag:{...tag,revision:String(revision),assigned:String(assigned.size)},outcomes,completed:String(outcomes.filter(row=>row.status==='applied').length),total:String(input.photos.length),historyId:'history-'+revision};
    });
    model.chosen=tag;model.setTargets(Array.from({length:250},(_,index)=>({id:String(index+1),revision:'1'})));
    await model.refresh();await model.mutate('add');
    expect(mutate.mock.calls.map(([command])=>command.photos.length)).toEqual([100,100,50]);
    expect(mutate.mock.calls.flatMap(([command])=>command.photos.map(photo=>photo.photoId))).not.toContain('999');
    expect(model.outcomes).toHaveLength(250);expect(model.outcomes.find(row=>row.photoId==='150')?.status).toBe('conflict');
    expect(model.error).toContain('not changed');expect(failure).toHaveBeenCalled();expect(assigned.size).toBe(249);model.dispose();
  });
  it('fences a late tag choice and does not remove a previously chosen tag when its lookup fails',async()=>{
    const c=client(),model=new TagAssignments(c,vi.fn(),vi.fn(),vi.fn()),late=deferred<TagDTO>();
    vi.spyOn(c.library,'tag').mockReturnValueOnce(late.promise).mockResolvedValue({...tag,id:'2'});
    const old=model.choose(tag);await model.choose({...tag,id:'2'});late.resolve(tag);await old;
    expect(model.chosen?.id).toBe('2');
    vi.mocked(c.library.tag).mockRejectedValue(Error('Lookup unavailable'));
    expect(await model.choose(tag)).toBe(false);expect(model.chosen?.id).toBe('2');model.dispose();
  });
});
