import {render} from 'svelte/server';
import {describe,expect,it,vi} from 'vitest';
import {Client} from './api';
import RecentActivity from './RecentActivity.svelte';
import Users from './Users.svelte';

describe('owner opt-in recent activity',()=>{
  function fixture(role:string){
    const client=new Client({role:'browser',csrf:'fixture',smoke:false,expiresAt:'1797163200'});client.accessRole=role;
    const audit=vi.fn(async()=>({events:[]}));
    Object.assign(client.library,{audit});
    return {client,audit,onfailure:vi.fn()};
  }
  it('offers an explicit bounded load without automatically requesting activity',()=>{
    const props=fixture('owner');
    const body=render(RecentActivity,{props}).body;
    expect(body).toContain('Recent activity');expect(body).toContain('Load recent activity');
    expect(body).toContain('up to 100');expect(body).toContain('does not poll automatically');
    expect(body).toContain('Activity has not been loaded.');expect(props.audit).not.toHaveBeenCalled();
  });
  it('is included in owner user settings, but never exposed to editors or viewers',()=>{
    const owner=fixture('owner');
    expect(render(Users,{props:owner}).body).toContain('Load recent activity');
    expect(owner.audit).not.toHaveBeenCalled();
    for(const role of ['editor','viewer']){
      const props=fixture(role);
      expect(render(RecentActivity,{props}).body).not.toContain('Recent activity');
      expect(render(Users,{props}).body).not.toContain('Recent activity');
      expect(props.audit).not.toHaveBeenCalled();
    }
  });
});
