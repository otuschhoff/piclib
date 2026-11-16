import {describe,expect,it} from 'vitest';
import {render} from 'svelte/server';
import {Client} from './api';
import ThumbnailSettings from './ThumbnailSettings.svelte';
import {parseThumbnailSettingsDTO} from './contracts';

describe('thumbnail performance settings',()=>{
  for(const role of ['owner','editor','viewer']){
    it(`exposes independent performance controls only to the owner (${role})`,()=>{
      const client=new Client({role:'browser',csrf:'fixture',smoke:false,expiresAt:'1797163200'});
      client.accessRole=role;
      const body=render(ThumbnailSettings,{props:{client,onfailure:()=>{}}}).body;
      if(role==='owner'){
        expect(body).toContain('data-thumbnail-settings');
        expect(body).toContain('Loading thumbnail settings');
        expect(body).toContain('Cached thumbnails do not wait for generation workers');
        expect(body).toContain('1 GiB');
        expect(body).toContain('256 MiB');
      }else{
        expect(body).toContain('Only the owner');
        expect(body).not.toContain('data-thumbnail-settings');
        expect(body).not.toContain('Refresh thumbnail settings');
      }
    });
  }
  it('requires both independently typed limits in the generated contract',()=>{
    const settings={fetchWorkers:64,generateWorkers:16,defaultFetchWorkers:64,defaultGenerateWorkers:16,maxWorkers:128,revision:'1'};
    expect(parseThumbnailSettingsDTO(settings)).toEqual(settings);
    expect(()=>parseThumbnailSettingsDTO({...settings,fetchWorkers:'64'})).toThrow();
    expect(()=>parseThumbnailSettingsDTO({...settings,generateWorkers:undefined})).toThrow();
  });
});
