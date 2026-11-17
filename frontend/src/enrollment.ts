import {APIError,request} from './api';
import {parseConnectionDTO,type ConnectionDTO} from './contracts';
import {connectionEventSource,type ConnectionEventSource,type ConnectionEventStream} from './visitorLogin';

type Transport=(path:string,method?:string,body?:object)=>Promise<unknown>;
export async function exchangeToken(token:string,label:string):Promise<void>{
  await request('enrollment/token','POST',{token,label});
}
export class Enrollment {
  connection:ConnectionDTO|null=null;
  error='';
  busy=false;
  answered=false;
  retryable=false;
  private generation=0;
  private stream:ConnectionEventStream|undefined;
  private streamGeneration=0;
  private expiryTimer:ReturnType<typeof setTimeout>|undefined;
  private deadline=0;
  private completing=false;
  private changed:()=>void;
  private authenticated:()=>Promise<void>;
  private transport:Transport;
  private events:ConnectionEventSource;
  constructor(changed:()=>void,authenticated:()=>Promise<void>,transport:Transport=request,events:ConnectionEventSource=connectionEventSource){this.changed=changed;this.authenticated=authenticated;this.transport=transport;this.events=events}
  private closeStream(){this.streamGeneration++;this.stream?.close();this.stream=undefined}
  stop(){
    this.generation++;this.closeStream();clearTimeout(this.expiryTimer);
    this.connection=null;this.busy=false;this.answered=false;this.completing=false;this.error='';this.retryable=false;this.changed();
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
    this.answered=true;this.busy=true;this.closeStream();this.changed();
    try{const value=parseConnectionDTO(await this.transport('enrollment/answer','POST',{id,number}));
      if(generation!==this.generation)return;
      this.connection=value;this.accept(generation);
    }catch(cause){if(generation===this.generation)this.fail(cause)}
    finally{if(generation===this.generation){this.busy=false;this.changed()}}
  }
  retry(){if(this.busy||!this.retryable||!this.connection)return;this.error='';this.retryable=false;this.openStream(this.generation);this.changed()}
  private expire(){this.generation++;this.closeStream();clearTimeout(this.expiryTimer);this.busy=false;this.retryable=false;if(this.connection)this.connection={...this.connection,status:'expired'};this.error='Connection request expired. Start a new request or use a token or password.';this.changed()}
  private fail(cause:unknown){
    this.closeStream();clearTimeout(this.expiryTimer);this.generation++;this.busy=false;this.retryable=false;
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
      this.closeStream();this.retryable=false;
      this.completing=true;
      void this.transport('enrollment/complete','POST',{id:this.connection.id}).then(async()=>{
        if(generation!==this.generation)return;
        this.closeStream();clearTimeout(this.expiryTimer);
        await this.authenticated();
        if(generation===this.generation)this.stop();
      }).catch(cause=>{if(generation===this.generation)this.fail(cause)});
    }else if(this.connection&&['pending','approved'].includes(this.connection.status)){
      if(!this.stream)this.openStream(generation);
    }else{
      this.closeStream();this.retryable=false;
      clearTimeout(this.expiryTimer);
    }
  }
  private openStream(generation:number){
    this.closeStream();
    if(generation!==this.generation||!this.connection)return;
    if(Date.now()>=this.deadline){this.expire();return}
    const epoch=this.streamGeneration,id=this.connection.id;
    const disconnected=()=>{if(generation!==this.generation||epoch!==this.streamGeneration)return;this.closeStream();this.retryable=true;this.error='Connection updates disconnected. Retry connection or explicitly start a new request.';this.changed()};
    try{
      const stream=this.events(`/api/v1/enrollment/events?id=${encodeURIComponent(id)}`);this.stream=stream;
      stream.addEventListener('connection',event=>{
        if(generation!==this.generation||epoch!==this.streamGeneration)return;
        try{const value=parseConnectionDTO(JSON.parse((event as MessageEvent<string>).data));
          if(value.id!==id)throw new Error('Mismatched connection event');
          this.connection=value;this.accept(generation);
        }catch{disconnected()}
      });
      stream.onerror=disconnected;
    }catch{disconnected()}
  }
}
