import {describe,expect,it,vi} from 'vitest';
import {render} from 'svelte/server';
import VisitorLogin from './VisitorLogin.svelte';
import VisitorApprovals from './VisitorApprovals.svelte';
import {Client} from './api';

describe('simple visitor login presentation',()=>{
  it('initially renders one name field, one request action and a secondary password link',()=>{
    const authenticated=vi.fn(),body=render(VisitorLogin,{props:{onauthenticated:authenticated}}).body;
    expect(body).toContain('Your name');expect(body).toContain('Request access');
    expect(body).toContain('Sign in with a password');
    expect(body).not.toContain('type="password"');expect(body).not.toContain('<select');
    expect(body).not.toContain('Enrollment token');expect(body).not.toContain('Private local pairing');
    expect(authenticated).not.toHaveBeenCalled();
  });
  for(const role of ['owner','editor','viewer']){
    it(`exposes approval surfaces only to owner, not ${role}`,()=>{
      const client=new Client({role:'browser',csrf:'fixture',expiresAt:'1797163200',smoke:false});client.accessRole=role;
      const body=render(VisitorApprovals,{props:{client}}).body;
      if(role==='owner')expect(body).toContain('data-visitor-approvals');
      else expect(body).not.toContain('data-visitor-approvals');
    });
  }
});
