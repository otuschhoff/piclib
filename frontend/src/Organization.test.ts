import {render} from 'svelte/server';
import {describe,it,expect} from 'vitest';
import {Client} from './api';
import Comments from './Comments.svelte';
import Versions from './Versions.svelte';
import Albums from './Albums.svelte';
import GroupVersions from './GroupVersions.svelte';
describe('catalog organization surfaces',()=>{
  const client=new Client({role:'browser',csrf:'fixture',smoke:false,expiresAt:'1797163200'}),onfailure=()=>{};
  it('offers visual and source Markdown editing with explicit saves and no format selector',()=>{
    const body=render(Comments,{props:{client,photo:'1',photoRevision:'1',onfailure}}).body;
    for(const text of ['Save comment','Visual','Markdown source','Comment formatting','Export comments JSON','Refresh comments (keep draft)','Embedded HTML and images are disabled','Comment options'])expect(body).toContain(text);
    expect(body).not.toMatch(/Comment format\s*<select/);
    expect(body).not.toContain('<img');
  });
  it('distinguishes version grouping and comparison from format pairing and file operations',()=>{
    const versions=render(Versions,{props:{client,photo:'1',onfailure}}).body;
    expect(versions).toContain('Versions, preferred edition and compare');expect(versions).toContain('not RAW/JPEG format pairing');
    const group=render(GroupVersions,{props:{client,photos:['1','2'],onfailure,onchanged:()=>{}}}).body;
    expect(group).toContain('Group selected photos as versions');expect(group).toContain('no file');expect(group).not.toContain('Delete original');
  });
  it('offers a dedicated album creation control without exposing editing forms in navigation',()=>{
    const body=render(Albums,{props:{client,selected:[],active:'',onselect:()=>{},onchanged:()=>{},onfailure}}).body;
    for(const text of ['data-create-album','Create album or folder'])expect(body).toContain(text);
    expect(body).not.toContain('About albums');
    expect(body).not.toContain('data-album-name');
  });
});
