import { render } from 'svelte/server';
import { describe, expect, it } from 'vitest';
import { Client } from './api';
import JobCenter from './JobCenter.svelte';
import JobActions from './JobActions.svelte';
import {parseJobDTO,type JobDTO} from './contracts';

describe('job center authorization and scope', () => {
  const client = new Client({ role: 'browser', csrf: 'fixture', smoke: false, expiresAt: '1797163200' });
  it('renders honest read-only scope and never offers browser root authorization', () => {
    const { body } = render(JobCenter, { props: { client, revision: 1, desktop: false, onfailure: () => {} } });
    expect(body).toContain('Background jobs');
    expect(body).toContain('Closing Activity does not cancel work');
    expect(body.indexOf('Durable jobs')).toBeLessThan(body.indexOf('data-integrity-tools'));
    expect(body).toContain('Loading background jobs');
    expect(body).toContain('No directory scanning, source edits, imports, or deletion');
    expect(body).toContain('an interrupted file is reread from its beginning');
    expect(body).not.toContain('>Authorize directory</button>');
    expect(body).toContain('Browser requests cannot choose arbitrary server paths');
  });

  describe('job attribution and actor-owned controls',()=>{
    const job:JobDTO={actorId:'alice-id',actorName:'alice',id:'1',rootId:'2',kind:'verify-files-v1',state:'running',revision:'3',total:1,completed:0,failed:0,cancelled:0,running:1};
    function clientFor(role:string,principalId='alice-id'){
      const client=new Client({role:'browser',csrf:'fixture',smoke:false,expiresAt:'1797163200'});
      client.setCapabilities({accessRole:role,principalId});return client;
    }
    function actions(client:Client,value:JobDTO=job){
      return render(JobActions,{props:{client,job:value,oncontrol:()=>{}}}).body;
    }
    it('displays the initiating username and parses authoritative attribution',()=>{
      expect(parseJobDTO(job)).toEqual(job);
      expect(actions(clientFor('viewer'))).toContain('Initiated by: alice');
      const historical={...job,actorId:'',actorName:''};
      expect(actions(clientFor('viewer'),historical)).toContain('Unattributed historical/system job');
    });
    it('offers editors cancel/retry only for their own attributed jobs',()=>{
      const editor=clientFor('editor');
      expect(actions(editor)).toContain('Cancel job');
      expect(actions(editor,{...job,state:'failed'})).toContain('Retry unfinished items');
      for(const value of [{...job,actorId:'bob-id',actorName:'bob'},{...job,actorId:'',actorName:''}]){
        expect(actions(editor,value)).not.toContain('Cancel job');
        expect(actions(editor,{...value,state:'failed'})).not.toContain('Retry unfinished items');
      }
      expect(actions(clientFor('editor',''))).not.toContain('Cancel job');
    });
    it('never offers viewers job controls and lets the owner control all actors',()=>{
      const historical={...job,actorId:'',actorName:''};
      for(const value of [job,historical]){
        expect(actions(clientFor('viewer'),value)).not.toContain('Cancel job');
        expect(actions(clientFor('viewer'),{...value,state:'failed'})).not.toContain('Retry unfinished items');
        expect(actions(clientFor('owner','owner-id'),value)).toContain('Cancel job');
        expect(actions(clientFor('owner','owner-id'),{...value,state:'failed'})).toContain('Retry unfinished items');
      }
      expect(actions(new Client({role:'desktop',csrf:'fixture',smoke:false,expiresAt:'1794600000'}),historical)).toContain('Cancel job');
    });
    it('preserves scan retry restrictions and uses updated authoritative principal identity',()=>{
      const client=clientFor('editor');
      expect(actions(client,{...job,kind:'scan-reference-v1',state:'failed'})).not.toContain('Retry unfinished items');
      expect(actions(client,{...job,state:'completed'})).not.toContain('Cancel job');
      client.setCapabilities({accessRole:'editor',principalId:'bob-id'});
      expect(client.principalId).toBe('bob-id');expect(client.canControlJob(job)).toBe(false);
      client.setCapabilities({accessRole:'viewer',principalId:'alice-id'});
      expect(client.canControlJob(job)).toBe(false);
    });
    it('shows attribution without rendering controls for job-list rows',()=>{
      const body=render(JobActions,{props:{client:clientFor('owner'),job}}).body;
      expect(body).toContain('Initiated by: alice');expect(body).not.toContain('Cancel job');
    });
  });
  it('offers explicit authorization only to the native host', () => {
    const { body } = render(JobCenter, { props: { client, revision: 1, desktop: true, onfailure: () => {} } });
    expect(body).toContain('>Authorize directory</button>');
    expect(body).toContain('Only local directories are currently supported');
  });
});
