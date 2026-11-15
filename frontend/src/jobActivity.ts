import type {JobDTO} from './contracts';

export interface JobActivity {running:number;queued:number;attention:number;more:boolean;error:boolean}
export function jobActivity(jobs:JobDTO[],more:boolean,error=false):JobActivity{
  return {
    running:jobs.filter(job=>job.state==='running').length,
    queued:jobs.filter(job=>job.state==='queued').length,
    attention:jobs.filter(job=>['failed','completed_with_errors','interrupted'].includes(job.state)).length,
    more,error,
  };
}
export function activityLabel(activity:JobActivity|null):string{
  if(!activity)return 'Loading recent jobs';
  if(activity.error)return 'Activity unavailable — open to retry';
  const parts=[];
  if(activity.running)parts.push(`${activity.running} running`);
  if(activity.queued)parts.push(`${activity.queued} queued`);
  if(activity.attention)parts.push(`${activity.attention} need attention`);
  return parts.length?parts.join(' · '):'No active jobs in the latest page';
}
