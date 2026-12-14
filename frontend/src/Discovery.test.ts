import {render} from 'svelte/server';
import {describe,it,expect} from 'vitest';
import {Client} from './api';
import Discovery from './Discovery.svelte';

describe('discovery-first storage boundaries',()=>{
  const client=new Client({role:'browser',csrf:'fixture',smoke:false,expiresAt:'1797163200'});
  const props={client,revision:1,desktop:false,photos:[],onfailure:()=>{}};
  it('separates virtual organization, unmanaged originals and managed import',()=>{
    const body=render(Discovery,{props:{...props,flow:'scan'}}).body;
    for(const text of ['Unmanaged discoveries','Managed directories','Import selected discoveries','not your original folders']) {
      expect(body).toContain(text);
    }
    expect(body).toContain('Browser paths are never treated as server filesystem authority');
    expect(body).not.toContain('>Discover in place</button>');
    expect(body).toContain('Approve managed destination writes');
    expect(body).not.toContain('Import selected discoveries into managed storage</button>');
  });
  it('offers explicit native discovery without requiring managed storage',()=>{
    const body=render(Discovery,{props:{...props,desktop:true,flow:'scan'}}).body;
    expect(body).toContain('Discover an unmanaged directory');
    expect(body).toContain('>Discover in place</button>');
    expect(body).toContain('data-create-managed-root');
    expect(body).toContain('Add managed folder');
    expect(body).toContain('role never grants write permission');
  });
  it('starts with two nonexecuting choices and no selected scan step',()=>{
    const body=render(Discovery,{props}).body;
    for(const text of ['Scan a folder','Copy into managed storage','Opening this panel never starts a scan','data-source-manager','data-special-intake','Repair source identities'])expect(body).toContain(text);
    expect(body).not.toContain('data-start-guided-scan');
    expect(body).not.toContain('Discover an unmanaged directory');
  });
  it('explains missing managed storage, bounded selection and exact separate approval',()=>{
    const body=render(Discovery,{props:{...props,flow:'copy'}}).body;
    for(const text of ['data-intake-step="copy-select"','Managed copies need a configured destination','at most 100 photos and 200 physical files','data-intake-selection-help','partial or cancelled job is not a complete import','Google Photos Takeout requires collection evidence'])expect(body).toContain(text);
    expect(body).toContain('Sources have not been loaded yet');
    expect(body).not.toContain('data-no-managed-storage');
  });
  it('does not silently truncate oversized selections or expose intake to viewers',()=>{
    const body=render(Discovery,{props:{...props,flow:'copy',photos:Array.from({length:101},(_,i)=>String(i))}}).body;
    expect(body).toContain('at most 100 photos and 200 physical files');
    const viewer=new Client(client.session);viewer.accessRole='viewer';
    expect(render(Discovery,{props:{...props,client:viewer}}).body).not.toContain('data-discovery');
  });
  it('gives editors authorized scan/copy controls without owner storage or collection authority',()=>{
    const editor=new Client(client.session);editor.accessRole='editor';
    const body=render(Discovery,{props:{...props,client:editor,desktop:true,flow:'scan'}}).body;
    expect(body).toContain('editors can scan existing authorized folders');
    expect(body).toContain('data-start-guided-scan');
    for(const text of ['Discover an unmanaged directory','data-special-intake','Approve managed destination writes','directory role change or removal','Repair source identities','data-open-device-repairs'])expect(body).not.toContain(text);
  });
  it('gives repair a focused source chooser instead of expanding every source',()=>{
    const body=render(Discovery,{props:{...props,workspace:'repair'}}).body;
    expect(body).toContain('data-repair-heading');
    expect(body).toContain('data-repair-source');
    expect(body).toContain('Opening this view does not start a scan');
    expect(body).toMatch(/data-source-manager[^>]*hidden/);
    expect(body).not.toContain('data-start-guided-scan');
    expect(body).not.toContain('data-start-device-repair');
    const editor=new Client(client.session);editor.accessRole='editor';
    expect(render(Discovery,{props:{...props,client:editor,workspace:'repair'}}).body).not.toContain('data-repair-source');
  });
});
