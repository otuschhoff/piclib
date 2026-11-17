import {describe,expect,it} from 'vitest';
import {render} from 'svelte/server';
import {Client} from './api';
import RemoteSharing from './RemoteSharing.svelte';

const browser={running:false,url:'',listen:'127.0.0.1:0',connections:0,error:'',accessFile:''};
describe('trusted desktop remote sharing controls',()=>{
  for(const sessionRole of ['desktop','browser'] as const){
    for(const role of ['owner','editor','viewer']){
      it(`gates networking configuration for ${sessionRole}/${role}`,()=>{
        const client=new Client({role:sessionRole,csrf:'fixture',smoke:false,expiresAt:'1797163200'});
        client.accessRole=role;
        const body=render(RemoteSharing,{props:{client,browser,onfailure:()=>{}}}).body;
        if(sessionRole==='desktop'&&role==='owner'){
          expect(body).toContain('data-remote-sharing');
          expect(body).toContain('Allow HTTP');expect(body).toContain('Enable HTTPS');expect(body).toContain('Force HTTPS');
          expect(body).toContain('4444');expect(body).toContain('4445');
          expect(body).toContain('data-sharing-dot');
          expect(body).toContain('Sharing is off');
          expect(body).toContain('self-signed certificate');
          expect(body).toContain('does not change system trust settings');
          expect(body).not.toContain('Private key path');
        }else{
          expect(body).toContain('Only the owner on the trusted desktop');
          expect(body).not.toContain('data-start-sharing');
          expect(body).not.toContain('data-remote-sharing');
        }
      });
    }
  }
});
