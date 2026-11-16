import {describe,expect,it} from 'vitest';
import {render} from 'svelte/server';
import {Client} from './api';
import ScanSettings from './ScanSettings.svelte';

describe('scan performance settings',()=>{
  for(const role of ['owner','editor','viewer']){
    it(`exposes performance controls only to the owner (${role})`,()=>{
      const client=new Client({role:'browser',csrf:'fixture',smoke:false,expiresAt:'1797163200'});
      client.accessRole=role;
      const body=render(ScanSettings,{props:{client,onfailure:()=>{}}}).body;
      if(role==='owner'){
        expect(body).toContain('data-scan-settings');
        expect(body).toContain('Loading scan settings');
        expect(body).toContain('Identity reconciliation and catalog writes stay ordered');
        expect(body).not.toContain('data-scan-workers');
      }else{
        expect(body).toContain('Only the owner');
        expect(body).not.toContain('data-scan-settings');
        expect(body).not.toContain('Refresh scan settings');
      }
    });
  }
});
