import {render} from 'svelte/server';
import {describe,it,expect} from 'vitest';
import {Client} from './api';
import DuplicateReview from './DuplicateReview.svelte';
import {parseExactPage} from './contracts';
describe('duplicate review safeguards',()=>{
  it('distinguishes content, representations and versions without automatic removal',()=>{
    const body=render(DuplicateReview,{props:{client:new Client({role:'browser',csrf:'fixture',smoke:false,expiresAt:'1797163200'}),onfailure:()=>{},onchanged:()=>{}}}).body;
    for(const text of ['Exact content copies','full SHA-256','RAW/JPEG','not removal permission','Refresh exact-copy groups','Start / recheck similarity analysis','permission to remove anything','not global score order'])expect(body).toContain(text);
    expect(body).not.toContain('Delete all duplicates');
  });
  it('validates string revisions and bounded typed group results',()=>{
    expect(parseExactPage({revision:'9223372036854775807',groups:[{sha256:'a'.repeat(64),bytes:'8589934592',copies:3}],members:[],more:false}).groups[0]?.bytes).toBe('8589934592');
    expect(()=>parseExactPage({revision:2,groups:[],members:[],more:false})).toThrow();
  });
  it('starts with exact copies and retains separate similarity and version entry points',()=>{
    const body=render(DuplicateReview,{props:{client:new Client({role:'desktop',csrf:'fixture',smoke:false,expiresAt:'1797163200'}),onfailure:()=>{},onchanged:()=>{}}}).body;
    expect(body).toContain('data-review-mode="exact" aria-pressed="true"');
    expect(body).toContain('data-review-mode="similar" aria-pressed="false"');
    expect(body).toContain('data-review-mode="versions"');
    expect(body).toContain('Open File recovery');
    expect(body).not.toContain('No exact-copy groups on this catalog page');
  });
});
