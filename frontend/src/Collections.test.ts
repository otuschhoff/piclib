import {render} from 'svelte/server';
import {describe,it,expect,vi} from 'vitest';
import {Client} from './api';
import {LibraryClient,parseTakeoutPreviewDTO,parseTakeoutFilesDTO,parseCollectionsDTO} from './contracts';
import Collections from './Collections.svelte';

describe('inherited collection review surface',()=>{
  it('is owner-only in desktop and browser modes and never reads on unauthorized mount',()=>{
    const fetch=vi.spyOn(globalThis,'fetch');
    for(const role of ['desktop','browser'] as const){
      for(const accessRole of ['viewer','editor']){
        const client=new Client({role,csrf:'owned',smoke:false,expiresAt:'1797163200'});
        client.accessRole=accessRole;
        const body=render(Collections,{props:{client,onfailure:()=>{}}}).body;
        expect(body).not.toContain('data-collections');
      }
    }
    expect(fetch).not.toHaveBeenCalled();
    fetch.mockRestore();
  });
  it('explains inherited ownership, unsupported siblings, bounds and separate consent',()=>{
    const client=new Client({role:'browser',csrf:'owned',smoke:false,expiresAt:'1797163200'});
    const body=render(Collections,{props:{client,onfailure:()=>{}}}).body;
    for(const text of ['Mixed collections and Google Photos Takeout','a detected collection owns every descendant','Apple packages stay explicit unsupported boundaries','multi-product Takeout wrapper','Refresh detected collections']){
      expect(body).toContain(text);
    }
    expect(body).not.toContain('Commit Takeout import</button>');
    expect(body).not.toContain('Prepare approved Takeout import</button>');
  });
  it('uses protected typed paths and explicit batch/association/mode payloads',async()=>{
    const transport=vi.fn().mockResolvedValue({files:[],next:'',total:0});
    const client=new LibraryClient(transport);
    await client.takeoutFiles({id:'scope/owned',after:'Google Photos/photo.jpg'});
    expect(transport).toHaveBeenLastCalledWith('collections/files','POST',{id:'scope/owned',after:'Google Photos/photo.jpg'});
    transport.mockResolvedValue({collections:[]});
    await client.collections();
    expect(transport).toHaveBeenLastCalledWith('collections');
    expect(()=>parseTakeoutFilesDTO({files:[],next:'',total:'100'})).toThrow();
    expect(()=>parseCollectionsDTO({collections:[{id:'missing-fields'}]})).toThrow();
    expect(()=>parseTakeoutPreviewDTO({ready:true,complete:true})).toThrow();
  });
});
