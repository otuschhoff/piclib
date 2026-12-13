import {describe,expect,it} from 'vitest';
import type {BrowseItem,BrowseVariant} from './contracts';
import {photoFilename,photoType,photoVariant,viewedVariant,refreshVariantSource,refreshViewerTile} from './photoVariants';
import {refreshViewedPhoto,viewerFilmstrip,viewerSourceKey} from './viewerState';

const jpeg:BrowseVariant={id:'jpeg',fileId:'j',description:'My caption',revision:'1',private:false,managed:false,fileRevision:'1',rootId:'one',path:'jpeg/IMG.001.JPG',status:'present',format:'jpeg',width:64,height:48,date:'',camera:'',sourceRevision:'jpeg-source',dateKey:'',bucket:'unknown',precision:'second',dateState:'utc',latitude:0,longitude:0,locationState:'no_location',place:''};
const raw:BrowseVariant={...jpeg,id:'raw',fileId:'r',rootId:'two',path:'raw/IMG.001.ORF',format:'orf',sourceRevision:'raw-source'};
const tile:BrowseItem={...jpeg,coalesced:true,variants:[jpeg,raw]};

describe('photo captions and display-only variants',()=>{
  it.each([
    ['folder/IMG.001.JPG','IMG.001'],['IMG.jpeg','IMG'],['folder/IMG.ORF','IMG'],
    ['folder/no-extension','no-extension'],['.hidden','.hidden'],['','Untitled'],
  ])('shows the filename stem of %s without using its description',(path,name)=>{
    expect(photoFilename({path})).toBe(name);
  });
  it('distinguishes a combined tile from a matching standalone filtered variant',()=>{
    expect(photoType(tile)).toBe('JPEG+ORF');
    expect(photoType({...tile,coalesced:false})).toBe('JPEG');
    expect(photoType({...tile,format:'orf',coalesced:false})).toBe('ORF');
  });
  it('switches exact independent photo/source identities without changing tile navigation',()=>{
    const active=photoVariant(tile,raw);
    expect(active.id).toBe(raw.id);
    expect(active.fileId).toBe(raw.fileId);
    expect(active.sourceRevision).toBe(raw.sourceRevision);
    expect(active.variants).toBe(tile.variants);
    expect(viewerSourceKey(active,0)).not.toBe(viewerSourceKey(tile,0));
    const next={...tile,id:'next',fileId:'next',coalesced:false,variants:[]};
    const strip=viewerFilmstrip([tile,next],[],tile);
    expect(strip.map(photo=>photo.id)).toEqual(['jpeg','next']);
    expect(viewerFilmstrip(strip,[],tile)).toEqual(strip);
  });
  it('refreshes active RAW metadata and source revisions from a JPEG representative',()=>{
    const active=photoVariant(tile,raw);
    const updatedRaw={...raw,revision:'2',sourceRevision:'rotated-raw'};
    const updated={...tile,variants:[jpeg,updatedRaw]};
    const member=viewedVariant(updated,active);
    expect(member).toBeDefined();
    expect(refreshViewedPhoto(active,member!)).toEqual({...updatedRaw,coalesced:true,variants:updated.variants});
    expect(viewedVariant({...tile,variants:[]},active)).toBeUndefined();
    expect(viewedVariant(tile,tile)).toBe(tile);
  });
  it('keeps the opening JPEG navigation identity when filters expose only RAW',()=>{
    const filtered={...photoVariant(tile,raw),coalesced:false};
    const refreshed=refreshViewerTile(tile,filtered);
    expect(refreshed.id).toBe(jpeg.id);
    expect(refreshed.variants).toBe(filtered.variants);
    expect(viewerFilmstrip([tile],[],refreshed).map(photo=>photo.id)).toEqual([jpeg.id]);
    expect(refreshViewerTile(tile,{...filtered,variants:[]})).toEqual({...tile,coalesced:false,variants:[]});
    expect(refreshViewerTile(tile,{...tile,variants:[],coalesced:false})).toEqual({...tile,variants:[],coalesced:false});
  });
  it('immediately updates a rotated RAW member without changing the JPEG source',()=>{
    const updated={...raw,revision:'2',fileRevision:'2',sourceRevision:'rotated-raw'};
    const refreshed=refreshVariantSource(tile,updated);
    expect(refreshed.fileId).toBe(jpeg.fileId);
    expect(refreshed.sourceRevision).toBe(jpeg.sourceRevision);
    expect(refreshed.variants).toEqual([jpeg,updated]);
    expect(photoVariant(refreshed,refreshed.variants[1]!)).toEqual({...updated,coalesced:true,variants:refreshed.variants});
  });
});
