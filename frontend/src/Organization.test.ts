import {render} from 'svelte/server';
import {describe,it,expect} from 'vitest';
import {Client} from './api';
import Comments from './Comments.svelte';
import Versions from './Versions.svelte';
import Albums from './Albums.svelte';
import GroupVersions from './GroupVersions.svelte';
describe('catalog organization surfaces',()=>{
  const client=new Client({role:'browser',csrf:'fixture',smoke:false,expiresAt:'1797163200'}),onfailure=()=>{};
  it('exposes explicit comment saves, literal format and safe previews with draft warnings',()=>{
    const body=render(Comments,{props:{client,photo:'1',onfailure}}).body;
    for(const text of ['Save comment','Plain text','Markdown','Preview comment','Export comments JSON','Refresh comments (keep draft)','Embedded HTML and remote images are disabled','Comment options'])expect(body).toContain(text);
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
    for(const text of ['data-create-album','Create album or folder','Disk file drops never grant paths'])expect(body).toContain(text);
    expect(body).not.toContain('data-album-name');
  });
});
