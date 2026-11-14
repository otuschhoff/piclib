import {render} from 'svelte/server';
import {describe,it,expect} from 'vitest';
import {Client} from './api';
import LibraryBrowser from './LibraryBrowser.svelte';
import PairPanel from './PairPanel.svelte';
import MetadataEditor from './MetadataEditor.svelte';
import OrganizationPreview from './OrganizationPreview.svelte';
describe('production reference-only browsing',()=>{
  const client=new Client({role:'browser',csrf:'fixture',smoke:false,expiresAt:'1797163200'});
  it('exposes working browsing affordances without importing or future face/map features',()=>{
    const {body}=render(LibraryBrowser,{props:{client,revision:1,desktop:false,onfailure:()=>{},onsettings:()=>{}}});
    for(const text of ['Global search','Timeline','List','Details','Folders','Filename','Capture date','All formats','All states','Open selected','About browser upload'])expect(body).toContain(text);
    expect(body).toContain('role="grid"');expect(body).not.toContain('Choose files for import intent');
    expect(body).toContain('separate verified preview and write-approval workflow');
  });
  it('offers a native-only non-executing file intent',()=>{
    const {body}=render(LibraryBrowser,{props:{client,revision:1,desktop:true,onfailure:()=>{},onsettings:()=>{}}});
    expect(body).toContain('Choose files for import intent');expect(body).not.toContain('About browser upload');
  });
  it('explains independent pair identities and revision-guarded manual association',()=>{
    const {body}=render(PairPanel,{props:{client,photo:'1',revision:1,candidates:[],onopen:()=>{},onfailure:()=>{}}});
    expect(body).toContain('Expand RAW/JPEG pair');
    expect(body).toContain('not merged identities or versions');
    expect(body).toContain('expected file revision');
    expect(body).not.toContain('Delete original');
  });
  it('exposes catalog-only metadata and a preview-only organization surface',()=>{
    const metadata=render(MetadataEditor,{props:{client,photo:'1',onfailure:()=>{}}}).body;
    expect(metadata).toContain('Catalog metadata editor and provenance');expect(metadata).toContain('sidecars are never written');
    const preview=render(OrganizationPreview,{props:{client,photos:['1'],onfailure:()=>{}}}).body;
    expect(preview).toContain('explicit approval');expect(preview).toContain('100 photos / 500 files');
    expect(preview).toContain('Generate organization preview');expect(preview).not.toContain('>Apply<');
  });
});
