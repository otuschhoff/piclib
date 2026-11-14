import {APIError,type Client} from './api';
import type {StatisticsDTO,StatisticsCategoryDTO,StatisticsRecordDTO,StatisticsRecordsDTO} from './contracts';
import {statisticInteger} from './settingsNavigation';

export const statisticsMetrics=['photos','files','bytes','unknownSizes','missing','offline','uniqueBytes','duplicateGroups','redundantBytes'] as const;
export const statisticsCategories=['tracked','managed','unmanaged','exact_duplicates','similar_candidates','low_resolution_candidates','drive_selected','drive_verified','drive_pending','drive_conflicted','drive_failed'] as const;
export function statisticsYear(year:string):string{return year==='unknown'?'Unknown':year}
export function statisticsTime(value:string):string{
  if(value==='')return 'Not yet observed';
  const parsed=Date.parse(value);
  if(!/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?Z$/.test(value)||!Number.isFinite(parsed)||new Date(parsed).toISOString().slice(0,19)!==value.slice(0,19))throw Error('Invalid statistics observation time');
  return value;
}
function validateCategory(row:StatisticsCategoryDTO){
  for(const metric of statisticsMetrics)statisticInteger(row[metric]);
  for(const metric of ['photos','unknownSizes','missing','offline'] as const)if(statisticInteger(row[metric])>statisticInteger(row.files))throw Error('Invalid statistics instance accounting');
}
export function validateStatistics(data:StatisticsDTO):void{
  for(const value of [data.generation,data.catalogRevision,data.currentRevision,data.syncRevision,data.currentSyncRevision,data.drive.enabledSelections,data.drive.disabledSelections])statisticInteger(value);
  statisticsTime(data.updatedAt);statisticsTime(data.drive.lastVerifiedAt);
  for(const row of [...data.categories,...data.years.flatMap(year=>year.categories)])validateCategory(row);
  for(const row of data.auxiliary){
    statisticInteger(row.files);statisticInteger(row.bytes);statisticsTime(row.updatedAt);
    if(!['observed','incomplete','unavailable','not_observed'].includes(row.state))throw Error('Invalid auxiliary observation state');
  }
  if(!data.ready)return;
  const ids=data.categories.map(row=>row.id);
  if(ids.length!==statisticsCategories.length||new Set(ids).size!==ids.length||statisticsCategories.some(id=>!ids.includes(id)))throw Error('Incomplete published statistics categories');
  const years=data.years.map(row=>row.year);
  if(new Set(years).size!==years.length)throw Error('Duplicate statistics year buckets');
  for(const year of data.years){
    const categories=year.categories.map(row=>row.id);
    if(categories.length!==ids.length||new Set(categories).size!==ids.length||ids.some(id=>!categories.includes(id)))throw Error('Incomplete statistics year categories');
  }
  for(const row of data.categories)for(const metric of statisticsMetrics){
    let sum=0n;
    for(const year of data.years){const bucket=year.categories.find(category=>category.id===row.id);if(!bucket)throw Error('Missing statistics year category');sum+=statisticInteger(bucket[metric])}
    if(sum!==statisticInteger(row[metric]))throw Error('Statistics year accounting does not reconcile');
  }
}
function validateRecords(data:StatisticsRecordsDTO,generation:string,year:string,metric:StatisticsCategoryDTO|undefined,page:number):void{
  if(data.generation!==generation)throw Error('Contributing records belong to a different statistics generation');
  const seen=new Set<string>();
  for(const row of data.records){
    for(const value of [row.bytes,row.uniqueBytes,row.duplicateGroups,row.redundantBytes])statisticInteger(value);
    if(!row.fileId||!row.photoId||seen.has(row.fileId)||(year!=='all'&&row.year!==year))throw Error('Invalid contributing statistics records');
    seen.add(row.fileId);
  }
  if(data.records.length>100||BigInt(data.records.length)>statisticInteger(metric?.files??'0'))throw Error('Contributing records exceed the bounded snapshot category');
  if(page===0&&!data.nextCursor){
    if(BigInt(data.records.length)!==statisticInteger(metric?.files??'0')||BigInt(new Set(data.records.map(row=>row.photoId)).size)!==statisticInteger(metric?.photos??'0'))throw Error('Complete contributing records do not reconcile to snapshot counts');
    for(const key of ['bytes','uniqueBytes','duplicateGroups','redundantBytes'] as const)if(data.records.reduce((sum,row)=>sum+statisticInteger(row[key]),0n)!==statisticInteger(metric?.[key]??'0'))throw Error('Complete contributing records do not reconcile to snapshot bytes or allocations');
  }
}

export class LibraryStatistics{
  data:StatisticsDTO|null=null;
  loading=false;
  rebuilding=false;
  error='';
  year='all';
  category:string|null=null;
  records:StatisticsRecordDTO[]=[];
  recordLoading=false;
  recordError='';
  recordStale=false;
  page=0;
  nextCursor='';
  private cursors=[''];
  private active=true;
  private refreshWanted=false;
  private recordEpoch=0;
  private client:Client;
  private changed:()=>void;
  private onfailure:(cause:unknown)=>void;
  constructor(client:Client,changed:()=>void,onfailure:(cause:unknown)=>void){this.client=client;this.changed=changed;this.onfailure=onfailure}
  private get allowed(){return this.active&&['owner','editor','viewer'].includes(this.client.accessRole)}
  private notify(){if(this.active)this.changed()}
  private failure(cause:unknown,records=false){
    const message=cause instanceof Error?cause.message:String(cause);
    if(records)this.recordError=message;else this.error=message;
    this.onfailure(cause);this.notify();
  }
  dispose(){this.active=false;this.recordEpoch++;this.data=null;this.records=[]}
  async refresh():Promise<void>{
    if(!this.allowed)return;
    if(this.loading){this.refreshWanted=true;return}
    this.loading=true;this.error='';this.notify();
    do{
      this.refreshWanted=false;
      const role=this.client.accessRole;
      try{
        const data=await this.client.library.statistics();
        if(!this.allowed||role!==this.client.accessRole)continue;
        validateStatistics(data);
        const changedGeneration=this.data?.generation!==data.generation;
        this.data=data;this.error='';this.notify();
        if(changedGeneration&&this.category)await this.openRecords(this.category);
      }catch(cause){if(this.allowed&&role===this.client.accessRole)this.failure(cause)}
    }while(this.refreshWanted&&this.allowed);
    this.loading=false;this.notify();
  }
  async rebuild(confirmed:boolean):Promise<void>{
    if(!this.allowed||!this.client.isOwner||this.rebuilding)return;
    if(!confirmed){this.failure(Error('Confirm an explicit bounded statistics rebuild before starting it.'));return}
    this.rebuilding=true;this.error='';this.notify();
    const role=this.client.accessRole;
    try{
      const receipt=await this.client.library.rebuildStatistics({confirmed:true});
      if(!receipt.jobId)throw Error('Statistics rebuild omitted its durable operation identifier.');
      if(this.allowed&&role===this.client.accessRole)await this.refresh();
    }catch(cause){if(this.allowed&&role===this.client.accessRole)this.failure(cause)}
    finally{this.rebuilding=false;this.notify()}
  }
  async selectYear(year:string):Promise<void>{
    if(year!=='all'&&year!==this.year&&!this.data?.years.some(bucket=>bucket.year===year)){this.failure(Error('Unknown capture-year selection.'));return}
    this.year=year;
    if(this.category)await this.openRecords(this.category);else this.notify();
  }
  async openRecords(category:string):Promise<void>{
    if(!this.allowed||!this.data?.ready)return;
    if(!this.data.categories.some(row=>row.id===category)){this.failure(Error('Unknown statistics category.'),true);return}
    this.category=category;this.cursors=[''];this.page=0;this.records=[];this.nextCursor='';this.recordStale=false;
    await this.readPage(0,'');
  }
  closeRecords(){this.recordEpoch++;this.category=null;this.records=[];this.recordLoading=false;this.recordError='';this.recordStale=false;this.notify()}
  async nextPage():Promise<void>{
    if(this.recordLoading||!this.nextCursor||this.recordStale)return;
    await this.readPage(this.page+1,this.nextCursor);
  }
  async previousPage():Promise<void>{
    if(this.recordLoading||this.page===0||this.recordStale)return;
    const cursor=this.cursors[this.page-1];
    if(cursor===undefined){this.failure(Error('Statistics page cursor is unavailable.'),true);return}
    await this.readPage(this.page-1,cursor);
  }
  private async readPage(page:number,cursor:string):Promise<void>{
    if(!this.allowed||!this.data?.ready||!this.category)return;
    const generation=this.data.generation,year=this.year,role=this.client.accessRole,epoch=++this.recordEpoch;
    const params=new URLSearchParams({category:this.category,generation,limit:'100'});
    if(year!=='all')params.set('year',year);
    if(cursor)params.set('cursor',cursor);
    this.recordLoading=true;this.recordError='';this.notify();
    try{
      const result=await this.client.library.statisticsRecords(params);
      if(!this.allowed||epoch!==this.recordEpoch||role!==this.client.accessRole||generation!==this.data?.generation)return;
      const metric=(year==='all'?this.data.categories:this.data.years.find(bucket=>bucket.year===year)?.categories)?.find(row=>row.id===this.category);
      validateRecords(result,generation,year,metric,page);
      if(result.nextCursor&&result.nextCursor===cursor)throw Error('Contributing-record cursor did not advance');
      this.records=result.records;this.page=page;this.cursors[page]=cursor;this.nextCursor=result.nextCursor;
    }catch(cause){
      if(this.allowed&&epoch===this.recordEpoch&&role===this.client.accessRole){
        if(cause instanceof APIError&&cause.status===409){this.recordStale=true;this.records=[];this.nextCursor='';this.failure(Error('Statistics changed. Refresh the snapshot and reopen these contributing records.'),true)}
        else this.failure(cause,true);
      }
    }finally{if(epoch===this.recordEpoch){this.recordLoading=false;this.notify()}}
  }
}
