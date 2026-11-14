import {describe,expect,it} from 'vitest';
import {chooseTagFilter,freezeTagSelection,removeTagFilter,type TagFilters} from './tagSelection';

describe('stable tag selections and independent filter modes',()=>{
  it('freezes IDs and revisions without retargeting an ongoing bulk operation',()=>{
    const photos=[{id:'1',revision:'9007199254740993'},{id:'2',revision:'3'}];
    const frozen=freezeTagSelection(photos);
    photos[0]!.revision='4';photos.push({id:'3',revision:'1'});
    expect(frozen).toEqual([{id:'1',revision:'9007199254740993'},{id:'2',revision:'3'}]);
  });
  it('rejects duplicate IDs and invalid revisions rather than silently dropping targets',()=>{
    expect(()=>freezeTagSelection([{id:'1',revision:'1'},{id:'1',revision:'2'}])).toThrow('duplicate');
    for(const revision of ['', '01','-1','0','NaN'])expect(()=>freezeTagSelection([{id:'1',revision}])).toThrow('Invalid');
  });
  it('moves one tag between any/all/exclude without changing unrelated filters',()=>{
    const filters:TagFilters={any:[{id:'1',label:'Café',revision:'1'}],all:[{id:'2',label:'Beach',revision:'1'}],exclude:[]};
    const next=chooseTagFilter(filters,'exclude',{id:'1',label:'CAFÉ',revision:'2'});
    expect(next.any).toEqual([]);expect(next.all).toEqual(filters.all);expect(next.exclude.map(tag=>tag.id)).toEqual(['1']);
    expect(filters.any).toHaveLength(1);
    expect(removeTagFilter(next,'1')).toEqual({any:[],all:filters.all,exclude:[]});
  });
});
