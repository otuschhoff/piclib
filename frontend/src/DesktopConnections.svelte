<script lang="ts">
  import {onMount} from 'svelte';
  import type {Client} from './api';
  import type {DesktopConnectionDTO,PrincipalDTO} from './contracts';
  import {connectionDecision,exactTime,nativeApprovalAllowed,rolesFor} from './access';
  import ConnectionDecision from './ConnectionDecision.svelte';
  let {client,onfailure}:{client:Client;onfailure:(cause:unknown)=>void}=$props();
  let requests=$state<DesktopConnectionDTO[]>([]),users=$state<PrincipalDTO[]>([]);
  let selections=$state<Record<string,{principalId:string;role:string}>>({});
  let error=$state(''),busy=$state(false),stopped=false;
  let timer:ReturnType<typeof setTimeout>|undefined;
  let generation=0;
  const allowed=$derived(nativeApprovalAllowed(client));
  async function poll(){
    if(stopped||!nativeApprovalAllowed(client))return;
    const current=++generation;
    try{
      const [pending,roster]=await Promise.all([client.library.desktopConnections(),client.library.users()]);
      if(stopped||current!==generation||!nativeApprovalAllowed(client))return;
      requests=pending.requests.filter(item=>Number(item.expiresAt)*1000>Date.now());users=roster.users;error='';
      const next:typeof selections={};
      for(const item of requests)next[item.id]=selections[item.id]??{principalId:'',role:''};
      selections=next;
      timer=setTimeout(()=>void poll(),2000);
    }catch(cause){if(!stopped&&current===generation&&nativeApprovalAllowed(client)){requests=[];error='Desktop connection polling failed. Review the error and explicitly retry; no requests were approved.';onfailure(cause)}}
  }
  async function decide(item:DesktopConnectionDTO,approve:boolean){
    if(stopped||!nativeApprovalAllowed(client)||busy)return;
    if(Number(item.expiresAt)*1000<=Date.now()){requests=requests.filter(value=>value.id!==item.id);return}
    const decision=connectionDecision(client,item,approve,selections[item.id],users);
    if(!decision)return;
    busy=true;error='';clearTimeout(timer);generation++;
    try{
      await client.library.decideConnection(decision);
      if(stopped||!nativeApprovalAllowed(client))return;
      requests=approve?requests.map(value=>value.id===item.id?{...value,status:value.answered?'ready':'approved'}:value):requests.filter(value=>value.id!==item.id);
      await poll();
    }catch(cause){if(!stopped){error='Connection decision failed. Refresh pending requests before retrying.';onfailure(cause)}}
    finally{busy=false}
  }
  onMount(()=>{
    if(nativeApprovalAllowed(client))void poll();
    return ()=>{stopped=true;clearTimeout(timer)};
  });
</script>
{#if allowed}
<aside aria-label="Trusted desktop connection approvals">
  {#if error}<p role="alert">{error}</p><button disabled={busy} onclick={()=>{clearTimeout(timer);void poll()}}>Retry desktop connection polling</button>{/if}
  {#each requests as item(item.id)}
    <section aria-label="Pending browser connection">
      <h2>{item.status==='pending'?'Approve this browser connection?':'Browser connection awaiting completion'}</h2>
      <p>Unverified browser label: <span data-connection-label>{item.label}</span> · origin: <span data-connection-origin>{item.origin}</span></p>
      <p>Trusted matching number: <strong>{item.correctNumber}</strong> · expires {exactTime(item.expiresAt)} · {item.answered?'Browser has answered':'Browser has not answered yet'}</p>
      <p>Phishing warning: reject unsolicited requests. Verify the person and origin independently. Tell that person this number only on a trusted channel. The supplied label is not an authenticated identity. Number matching alone never grants access.</p>
      <label>Approve as principal<select bind:value={selections[item.id]!.principalId} onchange={()=>{selections[item.id]!.role=''}} disabled={busy||item.status!=='pending'}><option value="">Choose account explicitly</option>{#each users.filter(user=>!user.disabled) as user}<option value={user.id}>{user.username} ({user.role})</option>{/each}</select></label>
      <label>Approved role<select bind:value={selections[item.id]!.role} disabled={busy||item.status!=='pending'}><option value="">Choose role explicitly</option>{#each rolesFor(users.find(user=>user.id===selections[item.id]!.principalId)) as role}<option value={role}>{role}</option>{/each}</select></label>
      <ConnectionDecision status={item.status} {busy} hasSelection={!!selections[item.id]!.principalId&&!!selections[item.id]!.role} onapprove={()=>void decide(item,true)} oncancel={()=>void decide(item,false)}/>
    </section>
  {/each}
</aside>
{/if}
