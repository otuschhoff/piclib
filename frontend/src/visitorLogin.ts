import {request} from './api';
import {parseVisitorConnectionDTO,type VisitorConnectionDTO} from './contracts';

type Transport=(path:string,method?:string,body?:object)=>Promise<unknown>;
export class VisitorLoginModel{
  connection:VisitorConnectionDTO|null=null;
  busy=false;
  error='';
  retryable=false;
  private generation=0;
  private operation=0;
  private timer:ReturnType<typeof setTimeout>|undefined;
  private expiry:ReturnType<typeof setTimeout>|undefined;
  private completing=false;
  private changed:()=>void;
  private authenticated:()=>Promise<void>;
  private transport:Transport;
  constructor(changed:()=>void,authenticated:()=>Promise<void>,transport:Transport=request){this.changed=changed;this.authenticated=authenticated;this.transport=transport}
  dispose():void{
    this.generation++;this.operation++;clearTimeout(this.timer);clearTimeout(this.expiry);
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
      this.expiry=setTimeout(()=>{this.generation++;this.operation++;clearTimeout(this.timer);this.busy=false;if(this.connection)this.connection={...this.connection,status:'expired'};this.error='';this.changed()},Math.max(0,deadline-Date.now()));
      await this.accept(generation);
    }catch(cause){if(generation===this.generation)this.fail(cause)}
    finally{if(generation===this.generation){this.busy=false;this.changed()}}
  }
  async answer(pin:string):Promise<void>{
    if(this.busy||this.connection?.status!=='approved'||this.connection.attemptsRemaining<=0)return;
    if(!/^[0-9]{4}$/.test(pin)){this.error='Enter the four-digit PIN from the library owner.';this.changed();return}
    const generation=this.generation;this.operation++;clearTimeout(this.timer);this.busy=true;this.error='';this.retryable=false;this.changed();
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
    const generation=this.generation;this.busy=true;this.operation++;clearTimeout(this.timer);this.changed();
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
      else await this.poll(generation);
    }finally{if(generation===this.generation){this.busy=false;this.changed()}}
  }
  private fail(cause:unknown):void{
    clearTimeout(this.timer);
    this.error=cause instanceof Error?cause.message:String(cause);this.retryable=!!this.connection;this.changed();
  }
  private async finish(generation:number):Promise<void>{
    if(this.completing)return;
    this.completing=true;clearTimeout(this.timer);clearTimeout(this.expiry);
    try{await this.authenticated()}
    catch(cause){if(generation===this.generation)this.fail(cause)}
    finally{if(generation===this.generation)this.completing=false}
  }
  private async accept(generation:number):Promise<void>{
    this.changed();
    if(this.connection?.status==='authenticated'){await this.finish(generation);return}
    if(this.connection&&['pending','approved'].includes(this.connection.status)){
      clearTimeout(this.timer);this.timer=setTimeout(()=>void this.poll(generation),2000);
    }else{clearTimeout(this.timer);clearTimeout(this.expiry)}
  }
  private async poll(generation:number):Promise<void>{
    if(generation!==this.generation||!this.connection)return;
    const operation=this.operation;
    try{
      const value=parseVisitorConnectionDTO(await this.transport('visitor/status','POST',{id:this.connection.id}));
      if(generation!==this.generation||operation!==this.operation)return;
      this.connection=value;await this.accept(generation);
    }catch(cause){if(generation===this.generation&&operation===this.operation)this.fail(cause)}
  }
}
