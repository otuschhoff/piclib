import {render} from 'svelte/server';
import {describe,it,expect} from 'vitest';
import {Client} from './api';
import StatisticsOverview from './StatisticsOverview.svelte';

describe('summary-first accounting states',()=>{
  function body(storage:boolean,role:string){
    const client=new Client({role:'browser',csrf:'fixture',smoke:false,expiresAt:'1797163200'});
    client.accessRole=role;
    return render(StatisticsOverview,{props:{client,revision:1,storage,canOpenPhoto:true,onopen:()=>{},onfailure:()=>{}}}).body;
  }
  it('does not confuse an unread snapshot with empty or unpublished accounting',()=>{
    for(const storage of [false,true]){
      const html=body(storage,'viewer');
      expect(html).toContain('No totals are assumed');
      expect(html).not.toContain('No complete statistics snapshot has been published');
      expect(html).not.toContain('data-statistics-total');
      expect(html).toContain('reads cached accounting');
    }
  });
  it('keeps bounded rebuild maintenance separate and owner-confirmed',()=>{
    const html=body(false,'owner');
    expect(html).toContain('data-statistics-maintenance');
    expect(html).toMatch(/data-statistics-rebuild="" disabled=""/);
    expect(body(true,'viewer')).toContain('Only the owner can rebuild accounting');
  });
});
