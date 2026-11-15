import {describe,expect,it} from 'vitest';
import type {JobDTO} from './contracts';
import {jobActivity,activityLabel} from './jobActivity';

describe('compact recent-job activity',()=>{
  const job:JobDTO={actorId:'private-id',actorName:'private-actor',id:'1',rootId:'2',kind:'verify-files-v1',state:'running',revision:'3',total:3,completed:0,failed:0,cancelled:0,running:1};
  it('uses authoritative states, rather than counting failed items as failed jobs',()=>{
    const jobs=['running','queued','failed','completed_with_errors','interrupted','completed','cancelled'].map(state=>({...job,state,failed:1}));
    const summary=jobActivity(jobs,true);
    expect(summary).toEqual({running:1,queued:1,attention:3,more:true,error:false});
    expect(activityLabel(summary)).toBe('1 running · 1 queued · 3 need attention');
    expect(JSON.stringify(summary)).not.toContain('private');
  });
  it('distinguishes an empty bounded page from loading or a failed observation',()=>{
    expect(activityLabel(null)).toBe('Loading recent jobs');
    expect(activityLabel(jobActivity([],false))).toBe('No active jobs in the latest page');
    expect(activityLabel(jobActivity([],false,true))).toBe('Activity unavailable — open to retry');
  });
});
