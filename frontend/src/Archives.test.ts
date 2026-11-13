import {render} from 'svelte/server';
import {describe,it,expect,vi} from 'vitest';
import {APIError,Client} from './api';
import Archives from './Archives.svelte';

describe('private archive staging surface',()=>{
  it('does not expose owner archive controls to shared editors or viewers',()=>{
    for(const role of ['editor','viewer']){
      const client=new Client({role:'browser',csrf:'owned',smoke:false,expiresAt:'1797163200'});
      client.accessRole=role;
      expect(render(Archives,{props:{client,onfailure:()=>{}}}).body).not.toContain('data-archives');
    }
  });
  it('separates exact part declaration, staging and photo import claims',()=>{
    const client=new Client({role:'desktop',csrf:'owned',smoke:false,expiresAt:'1797163200'});
    const body=render(Archives,{props:{client,onfailure:()=>{}}}).body;
    for(const text of ['Privately stage multipart Takeout ZIP archives','64 MiB per part','512 MiB expanded','not a backup or completed import','Declare private archive set']){
      expect(body).toContain(text);
    }
    expect(body).not.toContain('Extract verified private ZIP set</button>');
    expect(body).not.toContain('Classify private archive collections</button>');
  });
  it('streams explicitly numbered files with CSRF and browser-generated multipart boundaries',async()=>{
    const value={id:'owned',expectedParts:2,state:'incomplete',revision:'2',rootId:'',error:'missing_parts',manifestSha256:'',expandedBytes:'0',parts:[],entries:[]};
    const fetch=vi.spyOn(globalThis,'fetch').mockResolvedValue(new Response(JSON.stringify(value),{status:200}));
    try{
      const client=new Client({role:'browser',csrf:'csrf-owned',smoke:false,expiresAt:'1797163200'});
      const file=new File(['owned fixture'],'untrusted-name.zip',{type:'application/zip'});
      expect((await client.archiveParts('owned/id',[{number:2,file}])).state).toBe('incomplete');
      const [url,options]=fetch.mock.calls[0]!;
      expect(url).toBe('/api/v1/archives/owned%2Fid/parts');
      expect(options?.headers).toEqual({'X-Piclib-CSRF':'csrf-owned'});
      expect(options?.credentials).toBe('same-origin');
      expect(options?.body).toBeInstanceOf(FormData);
      expect([...(options!.body as FormData).keys()]).toEqual(['part-2']);
      fetch.mockResolvedValue(new Response(JSON.stringify({...value,state:'failed',error:'archive_crc'}),{status:409}));
      try{await client.archiveParts('owned',[{number:1,file}]);throw Error('Failed stage accepted')}
      catch(cause){expect(cause).toBeInstanceOf(APIError);expect((cause as APIError).progress).toMatchObject({state:'failed',error:'archive_crc'})}
    }finally{fetch.mockRestore()}
  });
});
