import {render} from 'svelte/server';
import {describe,it,expect,vi} from 'vitest';
import FilterChoices from './FilterChoices.svelte';
import LocationFilter from './LocationFilter.svelte';
import {Client} from './api';

describe('human-readable filter controls',()=>{
  it('uses labeled checkboxes, retains off-page selections and does not reorder current choices',()=>{
    const body=render(FilterChoices,{props:{title:'People',choices:[{id:'a',label:'Alice'},{id:'b',label:'Bob'}],selected:[{id:'b',label:'Old Bob'},{id:'c',label:'Claire'}],query:'',onsearch:vi.fn(),onchoose:vi.fn()}}).body;
    expect(body.match(/type="checkbox"/g)).toHaveLength(3);
    expect(body).toContain('Find people');
    expect(body.indexOf('Alice')).toBeLessThan(body.indexOf('Bob'));
    expect(body).not.toContain('Old Bob');
    expect(body).toMatch(/data-filter-choice="b"[^>]*checked/);
    expect(body).toMatch(/data-filter-choice="c"[^>]*checked/);
  });
  it('bounds displayed options with an explicit show-more action',()=>{
    const choices=Array.from({length:20},(_,index)=>({id:String(index),label:'Person '+index}));
    const body=render(FilterChoices,{props:{title:'People',choices,selected:[],query:'',onsearch:vi.fn(),onchoose:vi.fn()}}).body;
    expect(body.match(/type="checkbox"/g)).toHaveLength(8);
    expect(body).toContain('Show more people');
  });
  it('starts location with a place search and radius, keeping map and online details secondary',()=>{
    const client=new Client({role:'browser',csrf:'fixture',smoke:false,expiresAt:'1797163200'});
    const body=render(LocationFilter,{props:{client,value:null,onchange:vi.fn(),onservices:vi.fn(),onfailure:vi.fn()}}).body;
    for(const label of ['Find a place','Within (km)','Choose on world map','Search online'])expect(body).toContain(label);
    expect(body).not.toContain('Apply location');
    expect(body).not.toContain('data-location-lat');
    expect(body).not.toContain('Search saved places');
  });
});
