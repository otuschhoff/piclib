import {APIError,type Client} from './api';
import type {AccessSettingsDTO,ConnectionDecisionCommand,DesktopConnectionDTO,PrincipalDTO,TokenIssueCommand,TokenIssuedDTO} from './contracts';

export const rolesFor=(principal:PrincipalDTO|undefined):string[]=>principal&&!principal.disabled
  ?principal.role==='owner'?['owner','editor','viewer']:principal.role==='editor'?['editor','viewer']:principal.role==='viewer'?['viewer']:[]:[];
export const nativeApprovalAllowed=(client:Client)=>client.session.role==='desktop'&&client.isOwner;
export function connectionDecision(client:Client,item:DesktopConnectionDTO,approve:boolean,selection:{principalId:string;role:string}|undefined,users:PrincipalDTO[]):ConnectionDecisionCommand|null{
  if(!nativeApprovalAllowed(client)||Number(item.expiresAt)*1000<=Date.now())return null;
  if(approve){
    if(item.status!=='pending'||!selection?.principalId||!rolesFor(users.find(user=>user.id===selection.principalId)).includes(selection.role))return null;
    return {id:item.id,approve:true,principalId:selection.principalId,role:selection.role};
  }
  return ['pending','approved','ready'].includes(item.status)?{id:item.id,approve:false,principalId:'',role:''}:null;
}
export function exactTime(seconds:string):string {
  const value=Number(seconds);
  if(!Number.isSafeInteger(value)||value<=0||value>8640000000000)return 'Unavailable';
  return new Date(value*1000).toISOString();
}
export class AccessSettings {
  data:AccessSettingsDTO|null=null;
  users:PrincipalDTO[]=[];
  secret='';
  proposedAge='2592000';
  conflict=false;
  error='';
  busy=false;
  private secretGeneration=0;
  private active=true;
  private client:Client;
  private changed:()=>void;
  private onfailure:(cause:unknown)=>void;
  constructor(client:Client,changed:()=>void,onfailure:(cause:unknown)=>void){this.client=client;this.changed=changed;this.onfailure=onfailure}
  clearSecret(){this.secretGeneration++;this.secret='';this.changed()}
  dispose(){this.active=false;this.clearSecret()}
  private get allowed(){return this.active&&this.client.isOwner}
  async load(initial=false){
    if(!this.allowed)return;
    const [data,users]=await Promise.all([this.client.library.accessSettings(),this.client.library.users()]);
    if(!this.allowed)return;
    this.data=data;this.users=users.users;
    if(initial)this.proposedAge=data.policy.maxAgeSeconds;
    this.changed();
  }
  async run(action:()=>Promise<void>){
    if(!this.allowed||this.busy)return;
    this.busy=true;this.error='';this.clearSecret();
    try{await action()}catch(cause){if(this.allowed){this.error=cause instanceof Error?cause.message:String(cause);this.onfailure(cause)}}
    finally{this.busy=false;this.changed()}
  }
  private show(result:TokenIssuedDTO,generation:number){if(this.allowed&&generation===this.secretGeneration){this.secret=result.token;this.changed()}}
  async issue(input:TokenIssueCommand){await this.run(async()=>{const generation=this.secretGeneration;const result=await this.client.library.issueToken(input);this.show(result,generation);await this.load()})}
  async rotate(id:string,expectedRevision:string){await this.run(async()=>{const generation=this.secretGeneration;const result=await this.client.library.rotateToken({id,expectedRevision});this.show(result,generation);await this.load()})}
  async savePolicy(){
    if(this.conflict||!this.data)return;
    await this.run(async()=>{
      try{
        const policy=await this.client.library.remotePolicy({expectedRevision:this.data!.policy.revision,maxAgeSeconds:this.proposedAge});
        if(this.allowed){this.data={...this.data!,policy};await this.load()}
      }catch(cause){
        if(cause instanceof APIError&&cause.status===409&&this.allowed){this.conflict=true;this.data=null;await this.load();this.error='Session policy changed. Proposed value retained; compare and explicitly retry.'}
        else throw cause;
      }
    });
  }
  retryPolicy(){if(this.data){this.conflict=false;this.error='Current revision selected. Save explicitly to apply the retained proposal.';this.changed()}}
}
