import {APIError,request} from './api';
import {parseConnectionDTO,type ConnectionDTO} from './contracts';

type Transport=(path:string,method?:string,body?:object)=>Promise<unknown>;
export async function exchangeToken(token:string,label:string):Promise<void>{
  await request('enrollment/token','POST',{token,label});
}
export class Enrollment {
  connection:ConnectionDTO|null=null;
  error='';
  busy=false;
  answered=false;
  private generation=0;
  private timer:ReturnType<typeof setTimeout>|undefined;
  private expiryTimer:ReturnType<typeof setTimeout>|undefined;
  private deadline=0;
  private completing=false;
  private operation=0;
  private changed:()=>void;
  private authenticated:()=>Promise<void>;
  private transport:Transport;
  constructor(changed:()=>void,authenticated:()=>Promise<void>,transport:Transport=request){this.changed=changed;this.authenticated=authenticated;this.transport=transport}
  stop(){
    this.generation++;clearTimeout(this.timer);clearTimeout(this.expiryTimer);this.timer=undefined;
    this.connection=null;this.busy=false;this.answered=false;this.completing=false;this.error='';this.changed();
  }
  async start(label:string){
    this.stop();const generation=this.generation;this.busy=true;this.changed();
    this.deadline=Date.now()+120000;
    this.expiryTimer=setTimeout(()=>this.expire(),120000);
    try{const value=parseConnectionDTO(await this.transport('enrollment/start','POST',{label}));
      if(generation!==this.generation)return;
      this.connection=value;this.deadline=Math.min(this.deadline,Number(value.expiresAt)*1000);
      clearTimeout(this.expiryTimer);
      this.expiryTimer=setTimeout(()=>this.expire(),Math.max(0,this.deadline-Date.now()));
      this.accept(generation);
    }catch(cause){if(generation===this.generation)this.fail(cause)}
    finally{if(generation===this.generation){this.busy=false;this.changed()}}
  }
  async answer(number:string){
    if(!this.connection||this.answered||this.busy||!['pending','approved'].includes(this.connection.status))return;
    if(Date.now()>=this.deadline){this.expire();return}
    const generation=this.generation,id=this.connection.id;
    this.operation++;
    this.answered=true;this.busy=true;clearTimeout(this.timer);this.changed();
    try{const value=parseConnectionDTO(await this.transport('enrollment/answer','POST',{id,number}));
      if(generation!==this.generation)return;
      this.connection=value;this.accept(generation);
    }catch(cause){if(generation===this.generation)this.fail(cause)}
    finally{if(generation===this.generation){this.busy=false;this.changed()}}
  }
  private expire(){this.generation++;clearTimeout(this.timer);clearTimeout(this.expiryTimer);this.busy=false;if(this.connection)this.connection={...this.connection,status:'expired'};this.error='Connection request expired. Start a new request or use a token or password.';this.changed()}
  private fail(cause:unknown){
    clearTimeout(this.timer);clearTimeout(this.expiryTimer);this.generation++;this.busy=false;
    this.error=cause instanceof APIError&&cause.status===503
      ?'Desktop approval is unavailable. Use an owner-issued token or your username and password.'
      :cause instanceof APIError&&cause.status===401
        ?'Connection answer was rejected and consumed. Start a new request; do not guess numbers.'
        :'Connection request failed. Use a token or password, or explicitly start a new request.';
    this.connection=null;this.changed();
  }
  private accept(generation:number){
    this.changed();
    if(Date.now()>=this.deadline){this.expire();return}
    if(this.connection?.status==='ready'){
      if(this.completing)return;
      this.completing=true;
      void this.transport('enrollment/complete','POST',{id:this.connection.id}).then(async()=>{
        if(generation!==this.generation)return;
        clearTimeout(this.timer);clearTimeout(this.expiryTimer);
        await this.authenticated();
        if(generation===this.generation)this.stop();
      }).catch(cause=>{if(generation===this.generation)this.fail(cause)});
    }else if(this.connection&&['pending','approved'].includes(this.connection.status)){
      clearTimeout(this.timer);
      this.timer=setTimeout(()=>void this.poll(generation),Math.min(2000,Math.max(0,this.deadline-Date.now())));
    }else{
      clearTimeout(this.expiryTimer);
    }
  }
  private async poll(generation:number){
    if(generation!==this.generation||!this.connection)return;
    if(Date.now()>=this.deadline){this.expire();return}
    const operation=this.operation;
    try{const value=parseConnectionDTO(await this.transport('enrollment/status','POST',{id:this.connection.id}));
      if(generation!==this.generation||operation!==this.operation)return;
      this.connection=value;this.accept(generation);
    }catch(cause){if(generation===this.generation&&operation===this.operation)this.fail(cause)}
  }
}
