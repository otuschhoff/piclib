import {render} from 'svelte/server';
import {describe,it,expect} from 'vitest';
import {Client} from './api';
import Discovery from './Discovery.svelte';

describe('discovery-first storage boundaries',()=>{
  const client=new Client({role:'browser',csrf:'fixture',smoke:false,expiresAt:'1797163200'});
  const props={client,revision:1,desktop:false,photos:[],onfailure:()=>{}};
  it('separates virtual organization, unmanaged originals and managed import',()=>{
    const body=render(Discovery,{props:{...props,flow:'scan'}}).body;
    for(const text of ['Linked folders (read-only)','Managed folders','Import selected discoveries','not your original folders']) {
      expect(body).toContain(text);
    }
    expect(body).toContain('Browser paths are never treated as server filesystem authority');
    expect(body).not.toContain('>Link &amp; scan folder</button>');
    expect(body).toContain('Approve managed destination writes');
    expect(body).not.toContain('Import selected discoveries into managed storage</button>');
  });
  it('offers explicit native discovery without requiring managed storage',()=>{
    const body=render(Discovery,{props:{...props,desktop:true,flow:'scan'}}).body;
    expect(body).toContain('Link an existing folder (read-only)');
    expect(body).toContain('>Link &amp; scan folder</button>');
    expect(body).toContain('data-add-managed-root');
    expect(body).toContain('data-add-linked-root');
    expect(body).not.toContain('data-create-managed-root');
    expect(body).toContain('role never grants write permission');
  });
  it('starts with two nonexecuting choices and no selected scan step',()=>{
    const body=render(Discovery,{props}).body;
    for(const text of ['Scan a folder','Migrate to managed storage','Opening this panel never starts a scan','data-source-manager','data-special-intake','Repair source identities'])expect(body).toContain(text);
    expect(body).not.toContain('data-start-guided-scan');
    expect(body).not.toContain('Link an existing folder (read-only)');
  });
  it('explains missing managed storage, bounded selection and exact separate approval',()=>{
    const body=render(Discovery,{props:{...props,flow:'copy'}}).body;
    for(const text of ['data-intake-step="copy-select"','data-intake-selection-help','Google Photos Takeout requires collection evidence'])expect(body).toContain(text);
    expect(body).toContain('Sources have not been loaded yet');
    expect(body).not.toContain('data-no-managed-storage');
    expect(body).not.toContain('data-large-batch-confirm');
  });
  it('asks for explicit confirmation above 100 photos instead of blocking and hides intake from viewers',()=>{
    const body=render(Discovery,{props:{...props,flow:'copy',photos:Array.from({length:101},(_,i)=>String(i))}}).body;
    expect(body).toContain('data-large-batch-confirm');
    expect(body).toContain('Confirm large batch (101 photos)');
    expect(body).not.toContain('data-bulk-selection-summary');
    const bulk=render(Discovery,{props:{...props,flow:'copy',photos:Array.from({length:250},(_,i)=>String(i))}}).body;
    expect(bulk).toContain('data-bulk-selection-summary');
    expect(bulk).toContain('Confirm large batch (250 photos)');
    const viewer=new Client(client.session);viewer.accessRole='viewer';
    expect(render(Discovery,{props:{...props,client:viewer}}).body).not.toContain('data-discovery');
  });
  it('gives editors authorized scan/copy controls without owner storage or collection authority',()=>{
    const editor=new Client(client.session);editor.accessRole='editor';
    const body=render(Discovery,{props:{...props,client:editor,desktop:true,flow:'scan'}}).body;
    expect(body).toContain('editors can scan existing authorized folders');
    expect(body).toContain('data-start-guided-scan');
    for(const text of ['Link an existing folder (read-only)','data-special-intake','Approve managed destination writes','directory role change or removal','Repair source identities','data-open-device-repairs'])expect(body).not.toContain(text);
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
