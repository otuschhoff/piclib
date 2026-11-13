import {render} from 'svelte/server';
import {describe,it,expect} from 'vitest';
import {Client} from './api';
import Discovery from './Discovery.svelte';

describe('discovery-first storage boundaries',()=>{
  const client=new Client({role:'browser',csrf:'fixture',smoke:false,expiresAt:'1797163200'});
  const props={client,revision:1,desktop:false,photos:[],onfailure:()=>{}};
  it('separates virtual organization, unmanaged originals and managed import',()=>{
    const body=render(Discovery,{props}).body;
    for(const text of ['Unmanaged directories','Managed directories','Import selected discoveries','not your original folders']) {
      expect(body).toContain(text);
    }
    expect(body).toContain('Browser paths are never treated as server filesystem authority');
    expect(body).not.toContain('>Discover in place</button>');
    expect(body).toContain('Approve managed destination writes');
    expect(body).not.toContain('Import selected discoveries into managed storage</button>');
  });
  it('offers explicit native discovery without requiring managed storage',()=>{
    const body=render(Discovery,{props:{...props,desktop:true}}).body;
    expect(body).toContain('Discover an unmanaged directory');
    expect(body).toContain('>Discover in place</button>');
    expect(body).toContain('Configure managed storage only when ready to import');
  });
});
