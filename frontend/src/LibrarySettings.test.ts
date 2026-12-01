import {describe,expect,it} from 'vitest';
import {createRawSnippet} from 'svelte';
import {render} from 'svelte/server';
import {Client} from './api';
import Settings from './LibrarySettings.svelte';

const statistics=createRawSnippet<[boolean,boolean]>(()=>({render:()=>'<p>Public cached statistics</p>'}));
const server=createRawSnippet(()=>({render:()=>'<p>PRIVATE SERVER SENTINEL</p>'}));

describe('accessible role-safe library Settings sheet',()=>{
  it('provides all labeled tabs with one keyboard stop and a valid shared panel',()=>{
    for(const role of ['owner','editor','viewer']){
      const client=new Client({role:'browser',csrf:'fixture',smoke:false,expiresAt:'1797163200'});
      client.accessRole=role;
      const body=render(Settings,{props:{client,open:true,revision:1,canManageUsers:role==='owner',statistics,server,onfailure:()=>{}}}).body;
      for(const label of ['Overview','Storage','Appearance','Google Drive','Users &amp; sessions','Labels','Performance','Server','Close Settings'])expect(body).toContain(label);
      expect(body).toContain('aria-modal="false"');expect(body).toContain('role="tablist"');
      expect(body).toContain('id="settings-panel"');expect(body.match(/aria-controls="settings-panel"/g)).toHaveLength(8);
      expect(body).toContain('Public cached statistics');
      expect(body).not.toContain('PRIVATE SERVER SENTINEL');
      expect(body).not.toContain('Issue an access token');expect(body).not.toContain('data-drive-settings');
    }
  });
  it('does not mount public reads or private administration while closed',()=>{
    const client=new Client({role:'browser',csrf:'fixture',smoke:false,expiresAt:'1797163200'});
    const body=render(Settings,{props:{client,open:false,revision:1,canManageUsers:true,statistics,server,onfailure:()=>{}}}).body;
    expect(body).not.toContain('Public cached statistics');
    expect(body).not.toContain('PRIVATE SERVER SENTINEL');
    expect(body).not.toContain('Remote access settings');
  });
});
