import {describe,expect,it} from 'vitest';
import {render} from 'svelte/server';
import PhotoContextMenu from './PhotoContextMenu.svelte';
import {Client} from './api';
import type {BrowseItem} from './contracts';

const photo:BrowseItem={id:'1',fileId:'2',description:'',revision:'3',private:false,managed:false,fileRevision:'4',rootId:'5',path:'image.jpg',status:'present',format:'jpeg',width:64,height:48,date:'',camera:'',sourceRevision:'jpeg',dateKey:'',bucket:'unknown',precision:'',dateState:'unknown',latitude:0,longitude:0,locationState:'no_location',place:'',coalesced:false,variants:[]};

describe('photo context-menu semantics',()=>{
  it.each([['owner',true,true],['editor',true,false],['viewer',false,false]] as const)(
    'offers role-appropriate submenus for %s',(role,labels,visibility)=>{
      const client=new Client({role,csrf:'',smoke:false,expiresAt:''});
      client.accessRole=role;
      const body=render(PhotoContextMenu,{props:{client,photos:[photo],x:0,y:0,revision:0,
        onlabel:async()=>'',onprivate:()=>{},onclose:()=>{}}}).body;
      expect(body).toContain('role="menu"');
      expect(body).toContain('aria-label="Photo actions"');
      expect(body.includes('data-photo-menu-labels')).toBe(labels);
      expect(body.includes('data-photo-menu-visibility')).toBe(visibility);
      expect(body).not.toContain('data-photo-privacy');
    },
  );
});
