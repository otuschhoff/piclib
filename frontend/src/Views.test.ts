import {render} from 'svelte/server';
import {describe,it,expect} from 'vitest';
import {Client} from './api';
import PeopleView from './PeopleView.svelte';
import ViewNavigator from './ViewNavigator.svelte';
import MapServices from './MapServices.svelte';
import {parseViewGroupsDTO,parseFaceDTO,parseMapProviderDTO} from './contracts';
describe('timeline, places and manual people',()=>{
  const client=new Client({role:'browser',csrf:'fixture',smoke:false,expiresAt:'1797163200'});
  const onfailure=()=>{};
  it('explains partial dates, offline maps and privacy gates',()=>{
    const timeline=render(ViewNavigator,{props:{client,view:'Timeline',filters:'',onbucket:()=>{},onbounds:()=>{},onfailure}}).body;
    for(const text of ['UTC timeline','Partial dates','unresolved DST','All dates'])expect(timeline).toContain(text);
    const map=render(ViewNavigator,{props:{client,view:'Map',filters:'',onbucket:()=>{},onbounds:()=>{},onfailure}}).body;
    for(const text of ['offline coordinate atlas','date line','No location','geographic bounds'])expect(map.toLowerCase()).toContain(text.toLowerCase());
    const privacy=render(MapServices,{props:{client,photo:undefined,ontiles:()=>{},onchanged:()=>{},onfailure}}).body;
    for(const text of ['Default is offline','coordinate disclosure','No photos','Save map provider settings'])expect(privacy).toContain(text);
    expect(privacy).not.toContain('<img');
  });
  it('keeps identity deletion distinct from deleting pictures',()=>{
    const body=render(PeopleView,{props:{client,photo:undefined,onfilter:()=>{},onchanged:()=>{},onfailure}}).body;
    for(const text of ['manual, local-only','never photos','Unknown','Ignore','Not a face','backups','reversible people changes'])expect(body.toLowerCase()).toContain(text.toLowerCase());
  });
  it('checks typed coordinates, string revisions and provider defaults',()=>{
    expect(parseViewGroupsDTO({groups:[{key:'2024-02',count:3,latitude:0,longitude:0}],revision:'9223372036854775807',more:false}).groups[0]?.key).toBe('2024-02');
    expect(()=>parseViewGroupsDTO({groups:[],revision:3,more:false})).toThrow();
    const face={id:'fixture',representation:'1',fileId:'2',sourceRevision:'a'.repeat(64),person:'',state:'unknown',x:.1,y:.2,w:.3,h:.4,basis:'upright_full',provenance:'{}',revision:'1'};
    expect(parseFaceDTO(face).x).toBe(.1);
    expect(()=>parseFaceDTO({...face,x:NaN})).toThrow();
    expect(parseMapProviderDTO({revision:'1',tiles:'',geocoder:'',attribution:'',tilesEnabled:false,geocoderEnabled:false}).tilesEnabled).toBe(false);
  });
});
