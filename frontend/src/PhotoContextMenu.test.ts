import {describe,expect,it} from 'vitest';
import {render} from 'svelte/server';
import PhotoContextMenu from './PhotoContextMenu.svelte';
import type {BrowseItem} from './contracts';

const photo:BrowseItem={id:'1',fileId:'2',description:'',revision:'3',private:false,fileRevision:'4',rootId:'5',path:'image.jpg',status:'present',format:'jpeg',width:64,height:48,date:'',camera:'',sourceRevision:'jpeg',dateKey:'',bucket:'unknown',precision:'',dateState:'unknown',latitude:0,longitude:0,locationState:'no_location',place:'',coalesced:false,variants:[]};

describe('photo context-menu semantics',()=>{
  it.each([false,true])('offers explicitly labelled privacy actions for private=%s',value=>{
    const body=render(PhotoContextMenu,{props:{photo:{...photo,private:value},x:0,y:0,onprivate:()=>{},onclose:()=>{}}}).body;
    expect(body).toContain('role="menu"');
    expect(body).toContain('aria-label="Photo actions"');
    expect(body.match(/role="menuitem"/g)).toHaveLength(2);
    expect(body).toContain('Make private');
    expect(body).toContain('Make public');
    expect(body).toContain('visible only to the owner');
  });
  it('explains that independent JPEG/ORF identities are protected together',()=>{
    const body=render(PhotoContextMenu,{props:{photo:{...photo,variants:[photo,{...photo,id:'6',fileId:'7',format:'orf'}]},x:0,y:0,disabled:true,onprivate:()=>{},onclose:()=>{}}}).body;
    expect(body).toContain('Both JPEG and ORF variants change together.');
    expect(body).toContain('save/discard unsaved photo edits');
  });
});
