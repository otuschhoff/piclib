import {Client} from './api';
import type {TagDTO,TagHistoryDTO,TagMembershipDTO,TagMergeDTO,TagOutcomeDTO} from './contracts';
import {freezeTagSelection,type TagChoice,type TagTarget} from './tagSelection';
import {statisticInteger} from './settingsNavigation';

function validateTag(tag:TagDTO){
  if(!tag.id||!tag.label||statisticInteger(tag.revision)<1n)throw Error('Invalid stable tag');
  statisticInteger(tag.assigned);return tag;
}
export type LabelSort = 'name'|'count';

export class TagSearch {
  tags:TagDTO[]=[];query='';page=0;next='';loading=false;error='';includeDeleted=false;
  sort:''|LabelSort='';
  private cursors=[''];private epoch=0;private active=true;
  readonly client:Client;private changed:()=>void;private failure:(cause:unknown)=>void;
  constructor(client:Client,changed:()=>void,failure:(cause:unknown)=>void){this.client=client;this.changed=changed;this.failure=failure}
  dispose(){this.active=false;this.epoch++}
  async load(query=this.query,page=0,cursor='',sort=this.sort){
    if(!this.active||!['owner','editor','viewer'].includes(this.client.accessRole))return;
    const epoch=++this.epoch,role=this.client.accessRole;
    this.query=query;this.sort=sort;this.loading=true;this.error='';this.changed();
    try{
      const result=await this.client.library.tags(query,cursor,'100',this.includeDeleted,sort);
      if(!this.active||epoch!==this.epoch||role!==this.client.accessRole)return;
      if(result.tags.length>100||new Set(result.tags.map(tag=>tag.id)).size!==result.tags.length||result.nextCursor&&result.nextCursor===cursor)throw Error('Invalid bounded tag page');
      this.tags=result.tags.map(validateTag);this.page=page;this.next=result.nextCursor;
      if(page===0)this.cursors=[''];this.cursors[page]=cursor;
    }catch(cause){if(this.active&&epoch===this.epoch&&role===this.client.accessRole){this.error=String(cause);this.failure(cause)}}
    finally{if(this.active&&epoch===this.epoch){this.loading=false;this.changed()}}
  }
  async nextPage(){if(this.next&&!this.loading)await this.load(this.query,this.page+1,this.next)}
  async previousPage(){if(this.page&&!this.loading)await this.load(this.query,this.page-1,this.cursors[this.page-1]!)}
}

export class TagAssignments {
  chosen:TagDTO|null=null;assigned=0n;total=0n;busy=false;reading=false;error='';message='';outcomes:TagOutcomeDTO[]=[];
  chips:TagMembershipDTO[]=[];chipNext='';chipPage=0;private chipCursors=[''];
  private active=true;private epoch=0;private targets:TagTarget[]=[];
  readonly client:Client;private changed:()=>void;private failure:(cause:unknown)=>void;private updated:()=>void;
  constructor(client:Client,changed:()=>void,failure:(cause:unknown)=>void,updated:()=>void){this.client=client;this.changed=changed;this.failure=failure;this.updated=updated}
  dispose(){this.active=false;this.epoch++}
  setTargets(photos:TagTarget[]){this.targets=freezeTagSelection(photos);if(!this.busy){this.epoch++;void this.refresh()}}
  private fail(cause:unknown){this.error=String(cause);this.failure(cause);this.changed()}
  async choose(tag:TagChoice):Promise<boolean>{
    if(this.busy||!this.active||!['owner','editor','viewer'].includes(this.client.accessRole))return false;
    const epoch=++this.epoch,role=this.client.accessRole;
    try{
      const chosen=validateTag(await this.client.library.tag(tag.id));
      if(!this.active||epoch!==this.epoch||role!==this.client.accessRole)return false;
      this.chosen=chosen;this.error='';await this.refresh();return true;
    }catch(cause){if(this.active&&epoch===this.epoch&&role===this.client.accessRole)this.fail(cause);return false}
  }
  async refresh(adoptRevisions=false){
    if(!this.active||!this.targets.length||!['owner','editor','viewer'].includes(this.client.accessRole))return;
    const epoch=++this.epoch,role=this.client.accessRole,targets=freezeTagSelection(this.targets),id=this.chosen?.id;
    this.reading=true;this.error='';this.changed();
    try{
      let assigned=0n,total=0n,revision='',tagRevision='';
      if(id){
        for(let offset=0;offset<targets.length;offset+=100){
          const batch=targets.slice(offset,offset+100);
          const command={photoIds:batch.map(photo=>photo.id),tagIds:[id],cursor:'',limit:'100'};
          const result=await this.client.library.tagSelection(command);
          if(!this.active||epoch!==this.epoch||role!==this.client.accessRole)return;
          if(result.conflicts.length){this.outcomes=result.conflicts;throw Error('Some selected photo identities require review; no assignment mutation was started')}
          const row=result.tags.find(tag=>tag.tagId===id);
          if(!row||result.nextCursor||result.photos.length!==batch.length||new Set(result.photos.map(photo=>photo.photoId)).size!==batch.length||result.photos.some(photo=>!batch.some(target=>target.id===photo.photoId)))throw Error('Incomplete selected-tag membership');
          const count=statisticInteger(row.assigned),size=statisticInteger(row.total);
          if(count>size||size!==BigInt(batch.length))throw Error('Invalid mixed tag membership');
          if(revision&&revision!==result.revision||tagRevision&&tagRevision!==row.revision)throw Error('Selection changed between bounded membership pages; refresh before retrying');
          revision=result.revision;tagRevision=row.revision;
          if(adoptRevisions)for(const photo of result.photos){const target=this.targets.find(target=>target.id===photo.photoId);if(target)target.revision=photo.revision}
          assigned+=count;total+=size;
        }
        this.chosen=validateTag(await this.client.library.tag(id));
        if(!this.active||epoch!==this.epoch||role!==this.client.accessRole)return;
        if(this.chosen.revision!==tagRevision)throw Error('Tag changed while reading selected membership; refresh before retrying');
      }
      this.assigned=assigned;this.total=total;
      if(targets.length===1)await this.readChips(0,'');
      this.changed();
    }catch(cause){if(this.active&&epoch===this.epoch&&role===this.client.accessRole)this.fail(cause)}
    finally{if(this.active&&epoch===this.epoch){this.reading=false;this.changed()}}
  }
  async readChips(page:number,cursor:string){
    if(!this.active||this.targets.length!==1||!['owner','editor','viewer'].includes(this.client.accessRole))return;
    const epoch=this.epoch,role=this.client.accessRole;
    try{
      const result=await this.client.library.photoTags(this.targets[0]!.id,cursor,'100');
      if(!this.active||epoch!==this.epoch||role!==this.client.accessRole)return;
      if(result.tags.length>100||result.nextCursor&&result.nextCursor===cursor)throw Error('Invalid bounded photo-tag page');
      this.chips=result.tags;this.chipPage=page;this.chipNext=result.nextCursor;
      if(page===0)this.chipCursors=[''];this.chipCursors[page]=cursor;this.changed();
    }catch(cause){if(this.active&&epoch===this.epoch)this.fail(cause)}
  }
  nextChips(){if(this.chipNext)return this.readChips(this.chipPage+1,this.chipNext)}
  previousChips(){if(this.chipPage>0)return this.readChips(this.chipPage-1,this.chipCursors[this.chipPage-1]!)}
  async mutate(action:'add'|'remove'){
    if(!this.active||!this.client.canEdit||this.busy||this.reading||!this.chosen||!this.targets.length)return;
    const tag=this.chosen,targets=freezeTagSelection(this.targets),role=this.client.accessRole;
    this.busy=true;this.error='';this.message=`Processing 0 of ${targets.length} frozen photo IDs.`;this.outcomes=[];this.changed();
    let revision=tag.revision;
    try{
      for(let offset=0;offset<targets.length;offset+=100){
        if(!this.active||role!==this.client.accessRole)break;
        const batch=targets.slice(offset,offset+100);
        const result=await this.client.library.mutateTags({tagId:tag.id,expectedTagRevision:revision,action,photos:batch.map(photo=>({photoId:photo.id,expectedRevision:photo.revision}))});
        if(!this.active||role!==this.client.accessRole)return;
        if(result.tag.id!==tag.id||result.outcomes.length!==batch.length||new Set(result.outcomes.map(row=>row.photoId)).size!==batch.length||result.outcomes.some(row=>!batch.some(photo=>photo.id===row.photoId)||!['applied','unchanged','conflict','not_found'].includes(row.status)))throw Error('Invalid bounded tag mutation receipt');
        if(statisticInteger(result.total)!==BigInt(batch.length)||statisticInteger(result.completed)>statisticInteger(result.total))throw Error('Invalid tag mutation progress counters');
        revision=result.tag.revision;this.chosen=validateTag(result.tag);this.outcomes=[...this.outcomes,...result.outcomes];
        for(const row of result.outcomes)if(['applied','unchanged'].includes(row.status)){const target=this.targets.find(photo=>photo.id===row.photoId);if(target)target.revision=row.revision}
        this.message=`Processed ${this.outcomes.length} of ${targets.length} frozen photo IDs. Conflicts require review, never automatic retry.`;this.updated();this.changed();
      }
      await this.refresh();
      if(this.outcomes.some(row=>['conflict','not_found'].includes(row.status)))this.fail(Error('Some photo assignments were not changed. Review the per-photo outcomes and refresh before explicitly retrying.'));
    }catch(cause){if(this.active&&role===this.client.accessRole)this.fail(cause)}
    finally{this.busy=false;if(this.active)this.changed()}
  }
}

export class TagManager {
  selected:TagDTO|null=null;label='';rename='';target='';preview:TagMergeDTO|null=null;deleting=false;confirmed=false;
  history:TagHistoryDTO[]=[];historyNext='';busy=false;error='';message='';
  private active=true;
  readonly client:Client;readonly search:TagSearch;private changed:()=>void;private failure:(cause:unknown)=>void;
  constructor(client:Client,search:TagSearch,changed:()=>void,failure:(cause:unknown)=>void){this.client=client;this.search=search;this.changed=changed;this.failure=failure}
  dispose(){this.active=false}
  private async run(work:()=>Promise<void>){
    if(this.busy||!this.active||!['owner','editor','viewer'].includes(this.client.accessRole))return;const role=this.client.accessRole;this.busy=true;this.error='';this.changed();
    try{await work()}catch(cause){if(this.active&&role===this.client.accessRole){this.error=String(cause);this.failure(cause)}}
    finally{this.busy=false;if(this.active)this.changed()}
  }
  choose(tag:TagChoice){return this.run(async()=>{this.selected=validateTag(await this.client.library.tag(tag.id));this.rename=this.selected.label;this.preview=null;this.deleting=false;this.confirmed=false;this.history=[];this.historyNext='';this.changed()})}
  create(){if(!this.client.canEdit)return;return this.run(async()=>{const tag=validateTag(await this.client.library.createTag({label:this.label}));if(!this.active)return;this.label='';this.selected=tag;this.rename=tag.label;await this.search.load(tag.label);this.message='Stable catalog tag created; files unchanged.'})}
  renameTag(){if(!this.client.canEdit||!this.selected)return;const tag=this.selected;return this.run(async()=>{const result=await this.client.library.renameTag(tag.id,{label:this.rename,expectedRevision:tag.revision});if(!this.active)return;this.selected=validateTag(result.tag);await this.search.load(result.tag.label);this.message='Stable tag renamed; assignments and files preserved.'})}
  impact(kind:'delete'|'merge'){if(!this.selected||!this.client.canEdit)return;const tag=this.selected;return this.run(async()=>{this.selected=validateTag(await this.client.library.tag(tag.id));this.confirmed=false;this.deleting=kind==='delete';this.preview=null;if(kind==='merge'){const target=await this.client.library.tag(this.target);this.preview=await this.client.library.previewTagMerge(tag.id,{targetId:target.id,expectedRevision:this.selected.revision,expectedTargetRevision:target.revision})}})}
  applyImpact(){if(!this.selected||!this.confirmed||!this.client.canEdit)return;const tag=this.selected,preview=this.preview;return this.run(async()=>{const result=this.deleting?await this.client.library.deleteTag(tag.id,{expectedRevision:tag.revision}):preview?await this.client.library.mergeTag(tag.id,{targetId:preview.target.id,expectedRevision:preview.source.revision,expectedTargetRevision:preview.target.revision}):null;if(!result)throw Error('Review a current impact preview first');if(!this.active)return;this.selected=validateTag(result.tag);this.deleting=false;this.preview=null;this.confirmed=false;await this.search.load();this.message='Catalog-only change recorded with recoverable history.'})}
  loadHistory(cursor=''){if(!this.selected)return;const id=this.selected.id;return this.run(async()=>{const result=await this.client.library.tagHistory(id,cursor,'100');if(!this.active)return;if(result.history.length>100||result.nextCursor&&result.nextCursor===cursor)throw Error('Invalid bounded tag history');this.history=result.history;this.historyNext=result.nextCursor})}
  restore(history:TagHistoryDTO){if(!this.selected||!this.client.canEdit)return;const tag=this.selected;return this.run(async()=>{const result=await this.client.library.restoreTagHistory(tag.id,{historyId:history.id,expectedRevision:tag.revision});if(!this.active)return;this.selected=validateTag(result.tag);await this.search.load(result.tag.label);await this.client.library.tagHistory(tag.id).then(page=>{this.history=page.history;this.historyNext=page.nextCursor});this.message='History restored conditionally; unrelated changes remain untouched.'})}
}
