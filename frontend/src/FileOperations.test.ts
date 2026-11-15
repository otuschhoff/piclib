import {render} from 'svelte/server';
import {describe,it,expect} from 'vitest';
import {Client} from './api';
import FileOperations from './FileOperations.svelte';

describe('guided individual copy intake',()=>{
  function body(role:string){
    const client=new Client({role:'browser',csrf:'fixture',smoke:false,expiresAt:'1797163200'});
    client.accessRole=role;
    return render(FileOperations,{props:{client,onfailure:()=>{}}}).body;
  }
  it('separates local staging, source/destination inspection and approval',()=>{
    const html=body('owner');
    for(const text of ['1. Choose a local file','2. Inspect file','Inspect only','explicit duplicate/version decision','keep the upload/resume ID','data-write-consent','data-import-recovery'])expect(html).toContain(text);
    expect(html).not.toContain('Exact-match file ID (reuse only)');
    expect(html).not.toContain('Existing photo ID (add-as-version only)');
    expect(html).not.toContain('Approve verified import copy</button>');
    expect(html).not.toContain('Pause after current upload chunk</button>');
  });
  it('keeps editor staging/copy and actor-scoped jobs without owner consent/recovery',()=>{
    const html=body('editor');
    expect(html).toContain('Photo to stage');
    expect(html).toContain('permission-scoped cancellation/retry');
    for(const text of ['data-write-consent','data-import-recovery','Discard private staging','Export recovery manifest'])expect(html).not.toContain(text);
  });
});
