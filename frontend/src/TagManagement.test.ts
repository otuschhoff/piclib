import {describe,expect,it,vi} from 'vitest';
import {render} from 'svelte/server';
import {Client} from './api';
import Management from './TagManagement.svelte';
import Filters from './TagFilters.svelte';

describe('role-safe tag management and filter controls',()=>{
  for(const role of ['owner','editor','viewer'])it(`${role} receives only allowed controls`,()=>{
    const client=new Client({role:'browser',csrf:'fixture',smoke:false,expiresAt:'1797163200'});client.accessRole=role;
    const body=render(Management,{props:{client,onfailure:vi.fn()}}).body;
    expect(body.includes('data-tag-create=')).toBe(role!=='viewer');
    expect(body).toContain('Unicode NFC and case folding');expect(body).toContain('256 UTF-8 bytes');
    expect(body).toContain('data-tag-search');expect(body).not.toContain('maxlength="256"');
  });
  it('shows any/all/exclude stable tag filters without conflating labels',()=>{
    const client=new Client({role:'browser',csrf:'fixture',smoke:false,expiresAt:'1797163200'});
    const body=render(Filters,{props:{client,advanced:true,filters:{any:[{id:'1',label:'Café',revision:'1'}],all:[],exclude:[]},onchange:vi.fn(),onfailure:vi.fn()}}).body;
    for(const text of ['Any selected','All selected','Exclude selected','Café','Clear tags','type="checkbox"','Find tags'])expect(body).toContain(text);
    expect(body).not.toContain('(AND)');expect(body).not.toContain('bounded tag page');
    expect(body).not.toContain('Create tag');
  });
  it('defaults normal tag filtering to ALL and hides advanced matching controls',()=>{
    const client=new Client({role:'browser',csrf:'fixture',smoke:false,expiresAt:'1797163200'});
    const body=render(Filters,{props:{client,filters:{any:[],all:[{id:'1',label:'Family',revision:'1'}],exclude:[]},onchange:vi.fn(),onfailure:vi.fn()}}).body;
    expect(body).toContain('All selected:');
    expect(body).not.toContain('data-tag-filter-mode');
  });
  it('hides labels, pickers and management when library read permission is absent',()=>{
    const client=new Client({role:'browser',csrf:'fixture',smoke:false,expiresAt:'1797163200'});client.accessRole='';
    const body=render(Management,{props:{client,onfailure:vi.fn()}}).body;
    expect(body).toContain('Sign in with library read permission');expect(body).not.toContain('data-tag-search');expect(body).not.toContain('data-tag-create');
    const filters=render(Filters,{props:{client,filters:{any:[{id:'1',label:'PRIVATE LABEL SENTINEL',revision:'1'}],all:[],exclude:[]},onchange:vi.fn(),onfailure:vi.fn()}}).body;
    expect(filters).not.toContain('PRIVATE LABEL SENTINEL');expect(filters).not.toContain('data-tag-filters');
  });
});
