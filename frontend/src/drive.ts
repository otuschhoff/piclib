import type {Client} from './api';
import type {DriveStatusDTO,DrivePlanDTO,DriveSelectionCommand,DriveApplyCommand,DriveFolderDTO,OperationRootDTO} from './contracts';

export function googleAuthorizationURL(value:string):string {
  const url=new URL(value);
  if(url.protocol!=='https:'||url.hostname!=='accounts.google.com'||url.port!==''||url.username!==''||url.password!==''||url.hash!==''||url.pathname!=='/o/oauth2/v2/auth')throw new Error('Unexpected Google authorization address');
  for(const key of url.searchParams.keys())if(url.searchParams.getAll(key).length!==1||['access_token','refresh_token','id_token','client_secret','code'].includes(key))throw new Error('Unexpected Google authorization parameters');
  if(url.searchParams.get('scope')!=='https://www.googleapis.com/auth/drive.file'||url.searchParams.get('response_type')!=='code'||url.searchParams.get('code_challenge_method')!=='S256'||!url.searchParams.get('state')||!url.searchParams.get('code_challenge'))throw new Error('Unexpected Google authorization scope or handshake');
  return url.href;
}

export class DriveSettings {
  data:DriveStatusDTO|null=null;
  roots:OperationRootDTO[]=[];
  plan:DrivePlanDTO|null=null;
  authorizationURL='';
  createdFolder:DriveFolderDTO|null=null;
  busy=false;
  error='';
  private active=true;
  private generation=0;
  private work=0;
  private disconnecting=false;
  private refreshQueued=false;
  private visible=true;
  private receipt='';
  private authorizationEpoch=0;
  private client:Client;
  private changed:()=>void;
  private onfailure:(cause:unknown)=>void;
  constructor(client:Client,changed:()=>void,onfailure:(cause:unknown)=>void){this.client=client;this.changed=changed;this.onfailure=onfailure}
  get connectionReady(){return this.receipt!==''}
  private get allowed(){return this.active&&this.client.isOwner}
  dispose(){this.active=false;this.generation++;this.refreshQueued=false;this.authorizationURL='';this.receipt='';this.plan=null;this.createdFolder=null;this.changed()}
  clearAuthorization(){this.authorizationEpoch++;this.authorizationURL='';this.receipt='';this.changed()}
  setVisible(visible:boolean){this.visible=visible;if(!visible){this.refreshQueued=false;this.clearAuthorization()}}
  async load(){
    if(!this.allowed)return;
    const generation=this.generation;
    const [data,roots]=await Promise.all([this.client.library.driveStatus(),this.client.library.operationRoots()]);
    if(!this.allowed||generation!==this.generation)return;
    this.data=data;this.roots=roots.roots;this.changed();
  }
  async run(action:()=>Promise<void>){
    if(!this.allowed||this.busy)return;
    const work=++this.work;
    let generation=this.generation;
    this.busy=true;this.error='';this.changed();
    try{const operation=action();generation=this.generation;await operation}catch(cause){if(this.allowed&&generation===this.generation){this.error=cause instanceof Error?cause.message:String(cause);this.onfailure(cause)}}
    finally{if(work===this.work){this.busy=this.disconnecting;this.refreshIfQueued()}if(this.active)this.changed()}
  }
  refreshStatus(){
    if(!this.allowed||!this.visible)return;
    if(this.busy){this.refreshQueued=true;return}
    void this.run(()=>this.load());
  }
  private refreshIfQueued(){if(this.refreshQueued&&!this.busy&&this.allowed&&this.visible){this.refreshQueued=false;this.refreshStatus()}}
  async connect(){
    await this.run(async()=>{
      const generation=++this.generation;
      const authorizationEpoch=++this.authorizationEpoch;
      this.authorizationURL='';this.receipt='';
      const result=await this.client.library.driveConnect({confirmed:true});
      if(this.allowed&&generation===this.generation&&authorizationEpoch===this.authorizationEpoch){this.authorizationURL=googleAuthorizationURL(result.url);this.changed()}
    });
  }
  async disconnect(){
    if(!this.allowed||this.disconnecting)return;
    this.work++;
    this.disconnecting=true;this.busy=true;this.error='';
    this.generation++;this.authorizationURL='';this.receipt='';this.plan=null;this.createdFolder=null;this.changed();
    try{
      await this.client.library.driveDisconnect({confirmed:true});
      await this.load();
    }catch(cause){if(this.allowed){this.error=cause instanceof Error?cause.message:String(cause);this.onfailure(cause)}}
    finally{this.disconnecting=false;this.busy=false;this.refreshIfQueued();if(this.active)this.changed()}
  }
  async checkConnection(){
    await this.run(async()=>{
      const generation=this.generation;
      const authorizationEpoch=this.authorizationEpoch;
      const result=await this.client.library.driveConnectionReceipt();
      if(this.allowed&&generation===this.generation&&authorizationEpoch===this.authorizationEpoch){this.receipt=result.ready?result.receipt:'';if(!result.ready)this.error='Google authorization has not returned yet. Complete consent in your browser and check again.';this.changed()}
    });
  }
  async finish(){
    await this.run(async()=>{
      if(!this.receipt)throw new Error('Check for a completed Google callback before confirming the connection');
      const generation=this.generation;
      await this.client.library.driveFinish({confirmed:true,receipt:this.receipt});
      if(this.allowed&&generation===this.generation){this.receipt='';this.authorizationURL='';await this.load()}
    });
  }
  async createFolder(name:string){
    await this.run(async()=>{
      const generation=this.generation;
      this.createdFolder=null;
      const result=await this.client.library.driveFolder({name,confirmed:true});
      if(this.allowed&&generation===this.generation){this.createdFolder=result;this.changed()}
    });
  }
  async saveSelection(input:DriveSelectionCommand){
    await this.run(async()=>{this.plan=null;await this.client.library.driveSelection(input);await this.load()});
  }
  async selectionState(id:string,enabled:boolean){
    await this.run(async()=>{this.generation++;this.plan=null;await this.client.library.driveSelectionState({id,enabled,confirmed:true});await this.load()});
  }
  async preview(id:string){
    await this.run(async()=>{
      this.plan=null;
      const generation=++this.generation;
      const plan=await this.client.library.drivePreview({selectionId:id});
      if(this.allowed&&generation===this.generation){this.plan=plan;this.changed()}
      await this.load();
    });
  }
  async apply(input:DriveApplyCommand){
    await this.run(async()=>{
      if(!this.plan||this.plan.state!=='preview'||input.id!==this.plan.id||input.snapshot!==this.plan.snapshot)throw new Error('Review a fresh Drive preview before applying');
      const generation=++this.generation;
      const result=await this.client.library.driveApply(input);
      if(this.allowed&&generation===this.generation){this.plan=result;this.changed()}
      await this.load();
    });
  }
  async control(id:string,action:'pause'|'retry'){
    await this.run(async()=>{
      const generation=this.generation;
      const result=await (action==='pause'?this.client.library.drivePause({id}):this.client.library.driveRetry({id}));
      if(this.allowed&&generation===this.generation){if(this.plan?.id===id)this.plan=result;await this.load()}
    });
  }
}
