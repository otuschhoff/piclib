import {request} from './api';
import {parseVisitorConnectionDTO,type VisitorConnectionDTO} from './contracts';

type Transport=(path:string,method?:string,body?:object)=>Promise<unknown>;
export type ConnectionEventStream={addEventListener:(type:string,listener:(event:Event)=>void)=>void;onerror:((event:Event)=>unknown)|null;close:()=>void};
export type ConnectionEventSource=(url:string)=>ConnectionEventStream;
export const connectionEventSource:ConnectionEventSource=url=>new EventSource(url);
export class VisitorLoginModel{
  connection:VisitorConnectionDTO|null=null;
  busy=false;
  error='';
  retryable=false;
  private generation=0;
  private stream:ConnectionEventStream|undefined;
  private streamGeneration=0;
  private expiry:ReturnType<typeof setTimeout>|undefined;
  private completing=false;
  private changed:()=>void;
  private authenticated:()=>Promise<void>;
  private transport:Transport;
  private events:ConnectionEventSource;
  constructor(changed:()=>void,authenticated:()=>Promise<void>,transport:Transport=request,events:ConnectionEventSource=connectionEventSource){this.changed=changed;this.authenticated=authenticated;this.transport=transport;this.events=events}
  private closeStream():void{this.streamGeneration++;this.stream?.close();this.stream=undefined}
  dispose():void{
    this.generation++;this.closeStream();clearTimeout(this.expiry);
    this.connection=null;this.busy=false;this.error='';this.retryable=false;this.completing=false;
  }
  async start(name:string):Promise<void>{
    if(this.busy)return;
    this.dispose();
    const generation=this.generation;this.busy=true;this.changed();
    try{
      const value=parseVisitorConnectionDTO(await this.transport('visitor/start','POST',{name:name.trim()}));
      if(generation!==this.generation)return;
      this.connection=value;
      const deadline=Number(value.expiresAt)*1000;
      if(!Number.isFinite(deadline))throw new Error('Invalid connection expiry returned by the library.');
      this.expiry=setTimeout(()=>{this.generation++;this.closeStream();this.busy=false;if(this.connection)this.connection={...this.connection,status:'expired'};this.error='';this.retryable=false;this.changed()},Math.max(0,deadline-Date.now()));
      await this.accept(generation);
    }catch(cause){if(generation===this.generation)this.fail(cause)}
    finally{if(generation===this.generation){this.busy=false;this.changed()}}
  }
  async answer(pin:string):Promise<void>{
    if(this.busy||this.connection?.status!=='approved'||this.connection.attemptsRemaining<=0)return;
    if(!/^[0-9]{4}$/.test(pin)){this.error='Enter the four-digit PIN from the library owner.';this.changed();return}
    const generation=this.generation;this.closeStream();this.busy=true;this.error='';this.retryable=false;this.changed();
    try{
      const value=parseVisitorConnectionDTO(await this.transport('visitor/answer','POST',{id:this.connection.id,pin}));
      if(generation!==this.generation)return;
      this.connection=value;
      if(value.status==='approved')this.error=`Incorrect PIN. ${value.attemptsRemaining} ${value.attemptsRemaining===1?'try':'tries'} remaining.`;
      await this.accept(generation);
    }catch(cause){if(generation===this.generation)this.fail(cause)}
    finally{if(generation===this.generation){this.busy=false;this.changed()}}
  }
  async cancel():Promise<void>{
    if(this.busy)return;
    if(!this.connection||!['pending','approved'].includes(this.connection.status)){this.dispose();this.changed();return}
    const generation=this.generation;this.busy=true;this.closeStream();this.changed();
    try{
      await this.transport('visitor/cancel','POST',{id:this.connection.id});
      if(generation===this.generation){this.dispose();this.changed()}
    }catch(cause){if(generation===this.generation)this.fail(cause)}
    finally{if(generation===this.generation){this.busy=false;this.changed()}}
  }
  async retry():Promise<void>{
    if(this.busy||!this.connection)return;
    const generation=this.generation;this.error='';this.retryable=false;this.busy=true;this.changed();
    try{
      if(this.connection.status==='authenticated')await this.finish(generation);
      else this.openStream(generation);
    }finally{if(generation===this.generation){this.busy=false;this.changed()}}
  }
  private fail(cause:unknown):void{
    this.closeStream();
    this.error=cause instanceof Error?cause.message:String(cause);this.retryable=!!this.connection;this.changed();
  }
  private async finish(generation:number):Promise<void>{
    if(this.completing)return;
    this.completing=true;this.closeStream();clearTimeout(this.expiry);
    try{await this.authenticated()}
    catch(cause){if(generation===this.generation)this.fail(cause)}
    finally{if(generation===this.generation)this.completing=false}
  }
  private async accept(generation:number):Promise<void>{
    this.changed();
    if(this.connection?.status==='authenticated'){await this.finish(generation);return}
    if(this.connection&&['pending','approved'].includes(this.connection.status)){
      if(!this.stream)this.openStream(generation);
    }else{this.closeStream();clearTimeout(this.expiry);this.retryable=false}
  }
  private openStream(generation:number):void{
    this.closeStream();
    if(generation!==this.generation||!this.connection||!['pending','approved'].includes(this.connection.status))return;
    const epoch=this.streamGeneration,id=this.connection.id;
    try{
      const stream=this.events(`/api/v1/visitor/events?id=${encodeURIComponent(id)}`);this.stream=stream;
      stream.addEventListener('connection',event=>{
        if(generation!==this.generation||epoch!==this.streamGeneration)return;
        try{
          const value=parseVisitorConnectionDTO(JSON.parse((event as MessageEvent<string>).data));
          if(value.id!==id)throw new Error('Connection event does not match this request.');
          this.connection=value;void this.accept(generation);
        }catch(cause){this.fail(cause)}
      });
      stream.onerror=()=>{if(generation===this.generation&&epoch===this.streamGeneration)this.fail(new Error('Connection updates disconnected. Retry connection to resume waiting.'))};
    }catch(cause){if(generation===this.generation)this.fail(cause)}
  }
}
