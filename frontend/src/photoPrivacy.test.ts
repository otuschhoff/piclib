import {describe,expect,it} from 'vitest';
import type {BrowseItem,BrowseVariant} from './contracts';
import {privacySelection,privacyPhotos,privacyState,privacyLabel,refreshPrivacy} from './photoPrivacy';
import {refreshViewedPhoto} from './viewerState';

const jpeg:BrowseVariant={id:'1',fileId:'2',description:'',revision:'3',private:false,managed:false,fileRevision:'4',rootId:'5',path:'image.jpg',status:'present',format:'jpeg',width:64,height:48,date:'',camera:'',sourceRevision:'jpeg',dateKey:'',bucket:'unknown',precision:'',dateState:'unknown',latitude:0,longitude:0,locationState:'no_location',place:''};
const raw:BrowseVariant={...jpeg,id:'6',fileId:'7',revision:'8',path:'image.ORF',format:'orf',sourceRevision:'raw'};
const tile:BrowseItem={...jpeg,coalesced:true,variants:[jpeg,raw]};

describe('picture privacy across independent JPEG/ORF identities',()=>{
  it('protects both variants exactly once, including a standalone filtered member',()=>{
    const expected=[{id:'1',revision:'3'},{id:'6',revision:'8'}];
    expect(privacyPhotos([tile])).toEqual(expected);
    expect(privacyPhotos([{...tile,coalesced:false}])).toEqual(expected);
    expect(privacyPhotos([{...tile,variants:[]}])).toEqual(expected.slice(0,1));
  });
  it('uses the entire selection only when the context target is selected',()=>{
    const other={...tile,id:'9',fileId:'10',variants:[],coalesced:false};
    const selected=new Map([[tile.id,tile],[other.id,other]]);
    expect(privacySelection(tile,selected)).toEqual([tile,other]);
    expect(privacySelection(other,selected)).toEqual([tile,other]);
    expect(privacySelection({...other,id:'11'},selected)).toEqual([{...other,id:'11'}]);
    expect(privacySelection(tile,new Map())).toEqual([tile]);
    expect(selected.size).toBe(2);
  });
  it('collects every selected picture and its variants, deduplicating overlapping identities',()=>{
    const rawTile={...raw,coalesced:false,variants:[jpeg,raw]};
    const other={...tile,id:'9',fileId:'10',variants:[],coalesced:false};
    expect(privacyPhotos([tile,rawTile,other])).toEqual([{id:'1',revision:'3'},{id:'6',revision:'8'},{id:'9',revision:'3'}]);
  });
  it('rejects empty or oversized selections before issuing any partial updates',()=>{
    const photos=Array.from({length:201},(_,i)=>({...tile,id:String(i+10),coalesced:false,variants:[]}));
    expect(privacyPhotos(photos.slice(0,200))).toHaveLength(200);
    expect(()=>privacyPhotos(photos)).toThrow('nothing was changed');
    expect(()=>privacyPhotos([...photos.slice(0,199),tile])).toThrow('including JPEG/ORF variants');
    expect(()=>privacyPhotos([])).toThrow('Select at least one');
  });
  it('rejects inconsistent revisions instead of guessing which variant snapshot is current',()=>{
    expect(()=>privacyPhotos([{...tile,variants:[{...jpeg,revision:'9'},raw]}])).toThrow('refresh');
    expect(()=>privacyPhotos([tile,{...tile,revision:'9',variants:[]}])).toThrow('refresh');
  });
  it('distinguishes public, entirely private and mixed-visibility variants',()=>{
    expect(privacyState(tile)).toBe('public');
    const mixed={...tile,variants:[jpeg,{...raw,private:true}]};
    expect(privacyState(mixed)).toBe('mixed');
    expect(privacyLabel(mixed)).toBe('Some variants are private');
    const updated=refreshPrivacy(tile,[{id:'1',revision:'4',private:true},{id:'6',revision:'9',private:true}]);
    expect(privacyState(updated)).toBe('private');
    expect(privacyLabel(updated)).toBe('Private (owner only)');
  });
  it('refreshes all nested flags and revisions without changing files or merging identities',()=>{
    const updated=refreshPrivacy(tile,[{id:'1',revision:'4',private:true},{id:'6',revision:'9',private:true}]);
    expect(updated).toEqual({...tile,private:true,revision:'4',variants:[{...jpeg,private:true,revision:'4'},{...raw,private:true,revision:'9'}]});
    expect(tile.private).toBe(false);
    expect(tile.variants).toEqual([jpeg,raw]);
    expect(refreshPrivacy(tile,[{id:'99',revision:'1',private:true}])).toEqual(tile);
    expect(privacyState(refreshPrivacy(updated,[{id:'1',revision:'5',private:false},{id:'6',revision:'10',private:false}]))).toBe('public');
  });
  it('also updates privacy while preserving an explicitly selected alternate source',()=>{
    const active={...tile,fileId:'alternate',sourceRevision:'alternate-source'};
    const updated=refreshPrivacy(tile,[{id:'1',revision:'4',private:true}]);
    expect(refreshViewedPhoto(active,updated)).toMatchObject({fileId:'alternate',sourceRevision:'alternate-source',private:true,revision:'4',variants:updated.variants});
  });
});
