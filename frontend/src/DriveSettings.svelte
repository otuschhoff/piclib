<script lang="ts">
  import {onMount,untrack} from 'svelte';
  import type {Client} from './api';
  import {DriveSettings} from './drive';
  import {estimateBytesRemaining,formatBytes} from './format';
  let {client,onfailure,libraryRevision=0,active=true}:{client:Client;onfailure:(cause:unknown)=>void;libraryRevision?:number;active?:boolean}=$props();
  let mounted=$state(false);
  let revision=$state(0),selectionId=$state(''),rootId=$state(''),subpath=$state(''),folderId=$state('');
  let originalConsent=$state(false),comments=$state(false),albums=$state(false),relationships=$state(false),people=$state(false),tags=$state(false),backupCatalog=$state(true);
  let folderName=$state('Piclib managed photos'),folderConsent=$state(false),finishConsent=$state(false);
  let connectConsent=$state(false),disconnectConsent=$state(false),deleteConsent=$state(false),renameConsent=$state(false);
  let configMode=$state<'json'|'fields'>('json'),showConfigForm=$state(false),credentialsJson=$state(''),credentialsFileName=$state(''),clientId=$state(''),clientSecret=$state(''),configConsent=$state(false),clearConfigConsent=$state(false),copiedCallback=$state(false);
  let copyTimer:ReturnType<typeof setTimeout>|undefined;
  const callbackURL='http://localhost:8080/auth/callback';
  function copyCallbackURL():void{
    if(!navigator.clipboard?.writeText)return;
    void navigator.clipboard.writeText(callbackURL).then(()=>{
      copiedCallback=true;clearTimeout(copyTimer);copyTimer=setTimeout(()=>{copiedCallback=false},2000);
    }).catch(()=>{});
  }
  let decisions=$state<Record<string,string>>({});
  let dismissedFailures=$state<Record<string,boolean>>({});
  let stateConfirmFor=$state('');
  let stateConsent=$state<Record<string,boolean>>({});
  let historyState=$state(''),historySelection=$state('');
  let showAddBinding=$state(false);
  let customRateOpen=$state(false);
  let customRateMiB=$state('');
  const uploadRatePresets=[
    {label:'Unlimited',bytes:0},
    {label:'256 KiB/s',bytes:256*1024},
    {label:'512 KiB/s',bytes:512*1024},
    {label:'1 MiB/s',bytes:1024*1024},
    {label:'2 MiB/s',bytes:2*1024*1024},
    {label:'5 MiB/s',bytes:5*1024*1024},
    {label:'10 MiB/s',bytes:10*1024*1024},
    {label:'25 MiB/s',bytes:25*1024*1024},
    {label:'50 MiB/s',bytes:50*1024*1024},
  ] as const;
  function currentRatePreset(raw:string|undefined):string{
    const bps=Number(raw)||0;
    if(bps<=0)return '0';
    return uploadRatePresets.some(p=>p.bytes===bps)?String(bps):'custom';
  }
  function onRateSelectChange(value:string):void{
    if(value==='custom'){
      const cur=Number(view.data?.uploadBytesPerSec)||0;
      customRateMiB=cur>0?String(Number((cur/(1024*1024)).toFixed(2))):'3';
      customRateOpen=true;
      return;
    }
    customRateOpen=false;
    void model.setUploadRateLimit(Number(value)||0);
  }
  function applyCustomRate(event:SubmitEvent):void{
    event.preventDefault();
    const mib=Number(customRateMiB);
    if(!Number.isFinite(mib)||mib<=0)return;
    const bps=Math.max(64*1024,Math.min(100*1024*1024,Math.round(mib*1024*1024)));
    customRateOpen=false;
    void model.setUploadRateLimit(bps);
  }
  let syncMessage=$state('');
  let syncStage=$state('');
  let autoSyncing=$state(false);
  let planFilter=$state<'all'|'pending'|'changes'|'synced'>('all');
  let historyItemLimits=$state<Record<string,number>>({});
  let nowMs=$state(Date.now());
  let planBaselines=$state<Record<string,{startedAt:number;initialBytes:number}>>({});
  const planPageChunk=100;
  let planVisible=$state(planPageChunk);
  function formatDateTime(iso:string):string{
    if(!iso)return '';
    const d=new Date(iso);
    if(Number.isNaN(d.getTime()))return iso;
    return new Intl.DateTimeFormat(undefined,{dateStyle:'medium',timeStyle:'short'}).format(d);
  }
  function formatRetryCountdown(retryAt:string,now:number):string{
    if(!retryAt)return '';
    const ts=Date.parse(retryAt);
    if(Number.isNaN(ts))return '';
    const sec=Math.max(0,Math.ceil((ts-now)/1000));
    if(sec<=1)return 'Retrying now…';
    if(sec<60)return `Retrying automatically in ${sec}s…`;
    return `Retrying automatically in ${Math.ceil(sec/60)} min…`;
  }
  function formatSpeed(processed:number,base:{startedAt:number;initialBytes:number}|undefined,now:number):string{
    if(!base)return '';
    const elapsedSec=(now-base.startedAt)/1000;
    const delta=processed-base.initialBytes;
    if(elapsedSec<2||delta<=0)return '';
    return `${formatBytes(String(Math.round(delta/elapsedSec)))}/s`;
  }
  function describeDriveFailure(plan:{state:string;error:string}):{title:string;detail:string;action:'repreview'|'retry'|null;actionLabel:string}{
    const raw=(plan.error||plan.state||'').toLowerCase();
    if(raw.includes('incomplete')||raw.includes('fresh reviewed plan')||raw.includes('review')||raw.includes('publish-payload-missing')){
      return {
        title:'Google Drive changed during sync',
        detail:'Google Drive returned a partial file list or its contents changed while syncing. Re-check to build a fresh plan and continue.',
        action:'repreview',
        actionLabel:'Re-check & continue',
      };
    }
    if(plan.state==='authorization_expired'||raw.includes('auth')){
      return {
        title:'Google sign-in expired',
        detail:'Reconnect your Google account below to continue syncing.',
        action:null,
        actionLabel:'',
      };
    }
    if(plan.state==='quota'||raw.includes('quota')||raw.includes('rate')){
      return {
        title:'Google Drive rate limit reached',
        detail:'Google temporarily throttled requests. Wait a moment and retry.',
        action:'retry',
        actionLabel:'Retry sync',
      };
    }
    if(plan.state==='offline'||raw.includes('offline')||raw.includes('transport')){
      return {
        title:'Connection to Google Drive interrupted',
        detail:'Network access to Google Drive dropped. Check your connection and retry.',
        action:'retry',
        actionLabel:'Retry now',
      };
    }
    if(raw.includes('deadline exceeded')||raw.includes('timeout')){
      return {
        title:'Sync step timed out',
        detail:'A Google Drive request took too long. Re-check & continue to resume from your saved progress.',
        action:'repreview',
        actionLabel:'Re-check & continue',
      };
    }
    if(plan.state==='paused'){
      return {
        title:'Sync paused',
        detail:'Your progress is saved. Resume when ready or start a fresh check.',
        action:'retry',
        actionLabel:'Resume sync',
      };
    }
    return {
      title:'Sync stopped',
      detail:plan.error||`Stopped in state "${plan.state}".`,
      action:'repreview',
      actionLabel:'Re-check & continue',
    };
  }
  function friendlyPlanState(state:string):{label:string;tone:'ok'|'warn'|'neutral'}{
    if(state==='verified'||state==='completed')return {label:'Completed',tone:'ok'};
    if(state==='transferring'||state==='running')return {label:'Syncing',tone:'ok'};
    if(state==='queued')return {label:'Queued',tone:'warn'};
    if(state==='pausing')return {label:'Pausing…',tone:'warn'};
    if(state==='paused')return {label:'Paused',tone:'neutral'};
    if(state==='offline')return {label:'Reconnecting',tone:'warn'};
    if(state==='quota')return {label:'Rate-limited',tone:'warn'};
    if(state==='authorization_expired')return {label:'Sign-in expired',tone:'warn'};
    if(state==='needs_review'||state==='failed'||state==='conflicted')return {label:'Needs attention',tone:'warn'};
    return {label:state.replaceAll('_',' '),tone:'neutral'};
  }
  const classLabels:Record<string,string>={
    in_sync:'In sync',
    tombstone_verified:'Deleted (verified)',
    local_added:'New local file',
    local_changed:'Local file changed',
    local_renamed:'Local file renamed',
    local_missing:'Missing locally',
    remote_added:'New on Drive',
    remote_changed:'Changed on Drive',
    remote_renamed:'Renamed on Drive',
    remote_missing:'Missing on Drive',
    remote_duplicate:'Redundant old copy on Drive',
    missing_both:'Missing on both sides',
    conflict:'Conflict',
  };
  const choiceLabels:Record<string,string>={
    verify:'Already in sync (verify)',
    'keep-local':'Upload to Drive',
    'keep-remote':'Download from Drive',
    'keep-both':'Keep both copies',
    'trash-remote':'Move Drive copy to trash',
    'recover-local':'Move local copy to recovery',
    'rename-remote':'Rename on Drive',
    'rename-local':'Rename locally',
    skip:'Skip',
  };
  function formatClass(value:string):string{return classLabels[value]??value.replaceAll('_',' ')}
  function formatChoice(value:string):string{return choiceLabels[value]??value.replaceAll(/[_-]/g,' ')}
  function shortHash(value:string):string{return value?`${value.slice(0,12)}…`:'none'}
  function normalizeFolderInput(raw:string):string{
    const trimmed=raw.trim();
    const match=trimmed.match(/\/folders\/([A-Za-z0-9_-]+)/);
    return match?.[1]??trimmed;
  }
  function defaultDecision(classification:string,choices:string[]):string{
    if(choices.length===0)return '';
    if((classification==='in_sync'||classification==='tombstone_verified')&&choices.includes('verify'))return 'verify';
    if((classification==='local_added'||classification==='local_changed')&&choices.includes('keep-local'))return 'keep-local';
    return '';
  }
  // svelte-ignore state_referenced_locally
  const model=new DriveSettings(client,()=>revision++,onfailure);
  const isDesktopAdmin=$derived(client.isOwner&&client.session.role==='desktop');
  const view=$derived.by(()=>{void revision;return {data:model.data,roots:model.roots.filter(item=>item.root.kind==='managed'&&item.root.active&&!item.root.forgotten),plan:model.plan,url:model.authorizationURL,ready:model.connectionReady,folder:model.createdFolder,busy:model.busy,error:model.error}});
  const selectedRoot=$derived(view.roots.find(item=>item.root.id===rootId));
  const rootNames=$derived(new Map(view.roots.map(item=>[item.root.id,item.root.name])));
  const historyStates=$derived([...new Set(view.data?.plans.map(plan=>plan.state)??[])].sort());
  const history=$derived(view.data?.plans.filter(plan=>{
    if(historyState)return plan.state===historyState&&(!historySelection||plan.selectionId===historySelection);
    if(plan.state==='awaiting_review'||plan.state==='superseded')return false;
    return !historySelection||plan.selectionId===historySelection;
  })??[]);
  const activePlans=$derived(view.data?.plans.filter(plan=>['queued','transferring','running','pausing'].includes(plan.state)||((plan.state==='offline'||plan.state==='quota')&&!!plan.retryAt))??[]);
  function latestPlanFailure(selectionId:string){
    const plans=(view.data?.plans??[]).filter(p=>p.selectionId===selectionId&&p.state!=='awaiting_review'&&p.state!=='superseded');
    for(let i=plans.length-1;i>=0;i--){
      const plan=plans[i]!;
      if(plan.state==='verified'||plan.state==='completed')return null;
      if(['failed','needs_review','authorization_expired','quota','offline','conflicted'].includes(plan.state)||!!plan.error)return plan;
    }
    return null;
  }
  function planStageLabel(plan:{state:string;livePhase?:string;liveDetail?:string;retryAt?:string},processed:number,now:number):string{
    if(plan.state==='queued')return 'Waiting to start…';
    if(plan.state==='pausing')return 'Pausing safely…';
    if(plan.state==='offline')return formatRetryCountdown(plan.retryAt??'',now)||'Reconnecting to Google Drive…';
    if(plan.state==='quota')return formatRetryCountdown(plan.retryAt??'',now)||'Waiting for Google Drive quota…';
    if(plan.liveDetail)return plan.liveDetail;
    if(plan.livePhase==='listing')return 'Scanning Google Drive folder…';
    if(plan.livePhase==='verifying')return 'Verifying synced files on Google Drive…';
    if(plan.livePhase==='publishing')return 'Uploading sync manifest & saving checkpoint…';
    if(plan.livePhase==='backup')return 'Backing up catalog database to Google Drive…';
    if(processed<=0)return 'Checking Google Drive folder…';
    return 'Uploading photos to Google Drive…';
  }
  function planSteps(plan:{state:string;livePhase?:string},backupEnabled:boolean):{label:string;status:'done'|'active'|'pending'}[]{
    const phase=plan.livePhase||'';
    const order=['uploading','verifying','publishing',...(backupEnabled?['backup']:[])];
    const activeIndex=plan.state==='queued'||phase==='listing'?0:Math.max(0,order.indexOf(phase));
    const labels:Record<string,string>={uploading:'Transfer files',verifying:'Verify files',publishing:'Save manifest',backup:'DB backup'};
    return order.map((key,idx)=>({
      label:`${idx+1}. ${labels[key]}`,
      status:idx<activeIndex?'done':idx===activeIndex?'active':'pending',
    }));
  }
  function topFolderOf(filePath:string):string{
    const idx=filePath.indexOf('/');
    return idx>0?filePath.slice(0,idx)+'/':'(root folder)';
  }
  const conflictGroups=$derived.by(()=>{
    const items=view.plan?.items??[];
    const map=new Map<string,{id:string;folder:string;classification:string;keys:string[];bytes:number;commonChoices:string[];pending:number;selectedChoice:string}>();
    for(const item of items){
      if(item.choices.length===0)continue;
      if(item.classification==='in_sync'||item.classification==='tombstone_verified')continue;
      const folder=topFolderOf(item.path);
      const id=`${folder}::${item.classification}`;
      let g=map.get(id);
      if(!g){
        g={id,folder,classification:item.classification,keys:[],bytes:0,commonChoices:[...item.choices],pending:0,selectedChoice:''};
        map.set(id,g);
      }
      g.keys.push(item.key);
      g.bytes+=Number(item.bytes)||0;
      g.commonChoices=g.commonChoices.filter(c=>item.choices.includes(c));
      if(!item.choices.includes(decisions[item.key]??''))g.pending++;
    }
    for(const g of map.values()){
      if(g.pending===0&&g.keys.length>0){
        const first=decisions[g.keys[0]!]??'';
        if(first&&g.keys.every(k=>decisions[k]===first))g.selectedChoice=first;
      }
    }
    return [...map.values()].filter(g=>g.pending>0||g.classification!=='local_added').sort((a,b)=>b.pending-a.pending||b.keys.length-a.keys.length);
  });
  function applyGroupDecision(keys:string[],choice:string):void{
    const next={...decisions};
    for(const k of keys)next[k]=choice;
    decisions=next;
    const plan=view.plan;
    if(plan&&planFilter==='pending'&&plan.items.every(item=>item.choices.length===0||item.choices.includes(next[item.key]??''))){
      planFilter='changes';
    }
  }
  const decisionsComplete=$derived(view.plan?.items.every(item=>item.choices.length===0||item.choices.includes(decisions[item.key]??''))??false);
  const pendingDecisionsCount=$derived(view.plan?.items.filter(item=>item.choices.length>0&&!item.choices.includes(decisions[item.key]??'')).length??0);
  const hasDeleteDecisions=$derived(view.plan?.items.some(item=>{const c=decisions[item.key]??'';return c==='trash-remote'||c==='recover-local'})??false);
  const hasRenameDecisions=$derived(view.plan?.items.some(item=>{const c=decisions[item.key]??'';return c==='rename-remote'||c==='rename-local'})??false);
  const planSummary=$derived.by(()=>{
    const items=view.plan?.items??[];
    let toUpload=0,inSync=0,needsDecision=0;
    for(const item of items){
      const c=decisions[item.key]??'';
      if(item.choices.length>0&&!item.choices.includes(c))needsDecision++;
      else if(c==='keep-local')toUpload++;
      else if(item.classification==='in_sync'||item.classification==='tombstone_verified')inSync++;
    }
    return {total:items.length,toUpload,inSync,needsDecision};
  });
  const filteredPlanItems=$derived.by(()=>{
    const items=view.plan?.items??[];
    if(planFilter==='pending')return items.filter(item=>item.choices.length>0&&!item.choices.includes(decisions[item.key]??''));
    if(planFilter==='changes')return items.filter(item=>item.classification!=='in_sync'&&item.classification!=='tombstone_verified');
    if(planFilter==='synced')return items.filter(item=>item.classification==='in_sync'||item.classification==='tombstone_verified');
    return items;
  });
  const canSaveConfig=$derived(configConsent&&(configMode==='json'?credentialsJson.trim().length>0:clientId.trim().length>0));
  onMount(()=>{mounted=true;return ()=>{mounted=false;model.dispose()}});
  $effect(()=>{
    void libraryRevision;const visible=active;
    if(mounted)untrack(()=>{
      model.setVisible(visible);
      if(visible){
        if(model.data)void model.refreshSilent();
        else model.refreshStatus();
      }
    });
  });
  $effect(()=>{
    if(!active){
      connectConsent=false;finishConsent=false;disconnectConsent=false;folderConsent=false;originalConsent=false;
      configConsent=false;clearConfigConsent=false;
      deleteConsent=false;renameConsent=false;stateConsent={};
    }
  });
  $effect(()=>{
    if(!rootId&&view.roots.length){
      const preferred=view.roots.find(item=>item.root.default)??view.roots[0];
      if(preferred)rootId=preferred.root.id;
    }
  });
  $effect(()=>{
    if(view.folder?.id&&!selectionId)folderId=view.folder.id;
  });
  $effect(()=>{
    if(!active||!isDesktopAdmin||!view.url||view.ready||view.data?.connected)return;
    const timer=setInterval(()=>{void model.checkConnection(true)},2000);
    return()=>clearInterval(timer);
  });
  $effect(()=>{
    const running=activePlans;
    if(!running.length)return;
    untrack(()=>{
      const next={...planBaselines};
      let changed=false;
      for(const plan of running){
        if(!next[plan.id]){next[plan.id]={startedAt:Date.now(),initialBytes:Number(plan.processedBytes)||0};changed=true}
      }
      if(changed)planBaselines=next;
    });
    if(!active)return;
    nowMs=Date.now();
    const tickTimer=setInterval(()=>{nowMs=Date.now()},1000);
    const pollTimer=setInterval(()=>{void model.refreshSilent()},2000);
    return()=>{clearInterval(tickTimer);clearInterval(pollTimer)};
  });
  function onCredentialsFile(event:Event):void{
    const input=event.currentTarget as HTMLInputElement;
    const file=input.files?.[0];
    if(!file)return;
    credentialsFileName=file.name;
    void file.text().then(text=>{credentialsJson=text}).catch(onfailure);
  }
  async function saveConfig():Promise<void>{
    if(!isDesktopAdmin||!canSaveConfig)return;
    const payload=configMode==='json'
      ? {credentialsJson:credentialsJson.trim(),clientId:'',clientSecret:'',confirmed:true}
      : {credentialsJson:'',clientId:clientId.trim(),clientSecret:clientSecret.trim(),confirmed:true};
    configConsent=false;
    await model.configure(payload);
    if(!model.error){credentialsJson='';credentialsFileName='';clientId='';clientSecret=''}
  }
  async function clearConfig():Promise<void>{
    if(!isDesktopAdmin||!clearConfigConsent)return;
    clearConfigConsent=false;
    resetReview();
    await model.clearConfig();
  }
  function isReviewableState(state:string):boolean{return state==='awaiting_review'||state==='preview'}
  function resetReview(){decisions={};syncMessage='';planVisible=planPageChunk;planFilter='all';deleteConsent=false;renameConsent=false}
  async function syncNow(id:string):Promise<void>{
    resetReview();
    autoSyncing=true;
    try{
      const res=await model.syncSelection(id,defaultDecision,stage=>{syncStage=stage});
      decisions=res.decisions;
      if(res.outcome==='needs_review'){
        planFilter='pending';
      }else if(res.outcome==='up_to_date'){
        syncMessage=`Up to date (${res.total.toLocaleString()} file${res.total===1?'':'s'} in sync).`;
      }else if(res.outcome==='started'&&res.skipped>0){
        syncMessage=`Skipped ${res.skipped.toLocaleString()} conflicting file${res.skipped===1?'':'s'} for later review.`;
      }
    }finally{
      autoSyncing=false;
      syncStage='';
    }
  }
  function applyBulkDecision(choice:string,onlyUnset=false):void{
    const plan=view.plan;if(!plan)return;
    const next={...decisions};
    for(const item of plan.items){
      if(!item.choices.includes(choice))continue;
      if(onlyUnset&&item.choices.includes(next[item.key]??''))continue;
      next[item.key]=choice;
    }
    decisions=next;
    if(planFilter==='pending'&&plan.items.every(item=>item.choices.length===0||item.choices.includes(next[item.key]??''))){
      planFilter='changes';
    }
  }
  function apply(){
    const plan=view.plan;
    if(!plan||!decisionsComplete)return;
    if(hasDeleteDecisions&&!deleteConsent)return;
    if(hasRenameDecisions&&!renameConsent)return;
    void model.apply({id:plan.id,snapshot:plan.snapshot,confirmed:true,approveDeletes:hasDeleteDecisions&&deleteConsent,approveRenames:hasRenameDecisions&&renameConsent,decisions:plan.items.filter(item=>item.choices.length>0).map(item=>({key:item.key,choice:decisions[item.key]??''}))});
    deleteConsent=false;renameConsent=false;
  }
</script>
{#if client.isOwner}
<details class="settings-stack" aria-label="Google Drive synchronization settings" data-drive-settings open ontoggle={event=>{if(!event.currentTarget.open)model.clearAuthorization()}}>
  <summary class="sr-only">Connection &amp; selected folders</summary>
  <section class="settings-card">
    <div class="settings-card-header" style="margin-bottom:0;align-items:center">
      <div class="settings-row-actions">
        {#if view.data}
          <span class="settings-pill" class:ok={view.data.connected} class:warn={view.data.configured&&!view.data.connected} role="status" data-drive-connection-state>
            <span class="settings-pill-dot" aria-hidden="true"></span>
            {view.data.connected?'Connected':view.data.configured?'Ready to connect':'Not configured'}
          </span>
          {#if view.data.connected}<span class="settings-hint" style="margin:0">Account {view.data.account}</span>{/if}
        {:else}
          <span role="status" class="settings-hint" style="margin:0">{view.error?'Drive status unavailable':'Loading…'}</span>
        {/if}
      </div>
      <button class="quiet" disabled={view.busy} onclick={()=>void model.run(()=>model.load())}>Refresh Drive status</button>
    </div>
    {#if view.error}<p role="alert" style="margin:.6rem 0 0">{view.error}</p>{/if}
    {#if syncStage}<p role="status" class="settings-row-actions" style="margin:.6rem 0 0"><span class="settings-spinner" aria-hidden="true"></span><span>{syncStage}</span></p>{/if}
    {#if !syncStage&&syncMessage}<p role="status" class="settings-hint" style="margin:.6rem 0 0">{syncMessage}</p>{/if}
  </section>
  {#if activePlans.length}
    <section class="settings-card" data-drive-active-sync aria-label="Active Google Drive synchronization">
      <ul class="settings-list" style="margin:0">
        {#each activePlans as plan(plan.id)}
          {@const sel=view.data?.selections.find(s=>s.id===plan.selectionId)}
          {@const completeTotal=Number(plan.bytes)||0}
          {@const alreadySynced=Number(plan.syncedBytes)||0}
          {@const transferTotal=Number(plan.transferBytes)||(alreadySynced>0?Math.max(0,completeTotal-alreadySynced):completeTotal)}
          {@const processed=Number(plan.processedBytes)||0}
          {@const pct=transferTotal>0?Math.min(100,Math.round((processed/transferTotal)*100)):100}
          {@const overallPct=completeTotal>0?Math.min(100,Math.round(((alreadySynced+processed)/completeTotal)*100)):100}
          {@const base=planBaselines[plan.id]}
          {@const eta=base?estimateBytesRemaining(processed,transferTotal,base.startedAt,nowMs,base.initialBytes):null}
          {@const speed=formatSpeed(processed,base,nowMs)}
          {@const stateInfo=friendlyPlanState(plan.state)}
          {@const postTransfer=plan.livePhase==='verifying'||plan.livePhase==='publishing'||plan.livePhase==='backup'}
          {@const verifyPct=plan.livePhase==='verifying'&&plan.liveFilesTotal>0?Math.min(100,Math.round((plan.liveFilesDone/plan.liveFilesTotal)*100)):null}
          {@const steps=planSteps(plan,Boolean(sel?.backupCatalog))}
          <li class="settings-row">
            <div class="settings-row-main">
              <div class="settings-row-actions">
                <span class="settings-spinner" aria-hidden="true"></span>
                <strong>{sel?(rootNames.get(sel.rootId)??`Folder ${sel.rootId}`)+(sel.subpath?` / ${sel.subpath}`:''):'Google Drive sync'}</strong>
                <span class="settings-badge" class:ok={stateInfo.tone==='ok'} class:warn={stateInfo.tone==='warn'}>{stateInfo.label}</span>
              </div>
              <div class="settings-row-actions" data-drive-sync-steps style="margin-top:.35rem;gap:.35rem;flex-wrap:wrap">
                {#each steps as step}
                  <span class="settings-badge" class:ok={step.status==='done'} style={step.status==='active'?'font-weight:600;border-color:var(--accent,#477767)':step.status==='pending'?'opacity:.55':''}>
                    {#if step.status==='done'}✓ {/if}{step.label}
                  </span>
                {/each}
              </div>
              <p class="settings-row-meta" style="margin-top:.35rem">{planStageLabel(plan,processed,nowMs)}</p>
              {#if postTransfer}
                {#if verifyPct!==null}
                  <progress class="job-progress-bar" value={plan.liveFilesDone} max={plan.liveFilesTotal} style="margin-top:.35rem"></progress>
                  <p class="settings-row-meta" role="status">
                    <strong>{plan.liveFilesDone.toLocaleString()} / {plan.liveFilesTotal.toLocaleString()}</strong> files verified ({verifyPct}%){#if transferTotal>0} · Transfers done ({formatBytes(String(transferTotal))}){/if}
                  </p>
                {:else}
                  <progress class="job-progress-bar" style="margin-top:.35rem"></progress>
                  {#if transferTotal>0}
                    <p class="settings-row-meta" role="status">Transfers complete ({formatBytes(String(transferTotal))}) · finalizing sync…</p>
                  {/if}
                {/if}
                {#if alreadySynced>0||completeTotal>transferTotal}
                  <p class="settings-row-meta">
                    Already synced: {formatBytes(String(alreadySynced))} · Library total: {formatBytes(String(completeTotal))} ({overallPct}% overall)
                  </p>
                {/if}
              {:else if transferTotal>0}
                <progress class="job-progress-bar" value={Math.min(processed,transferTotal)} max={transferTotal} style="margin-top:.35rem"></progress>
                <p class="settings-row-meta" role="status">
                  {#if plan.liveFilesTotal>0}<strong>{plan.liveFilesDone.toLocaleString()} / {plan.liveFilesTotal.toLocaleString()}</strong> files · {/if}{formatBytes(plan.processedBytes)} / {formatBytes(String(transferTotal))} ({pct}%){#if speed} · {speed}{/if}{#if eta} · <span data-drive-eta>{eta.label}</span>{/if}
                </p>
                {#if plan.liveCurrentFile}
                  <p class="settings-row-meta" style="opacity:.85;word-break:break-word">Current: <code>{plan.liveCurrentFile}</code></p>
                {/if}
                {#if alreadySynced>0||completeTotal>transferTotal}
                  <p class="settings-row-meta">
                    Already synced: {formatBytes(String(alreadySynced))} · Library total: {formatBytes(String(completeTotal))} ({overallPct}% overall)
                  </p>
                {/if}
              {:else if completeTotal>0}
                <p class="settings-row-meta" role="status">Already synced: {formatBytes(String(alreadySynced||completeTotal))} / {formatBytes(String(completeTotal))} (100%)</p>
              {/if}
            </div>
            <div class="settings-row-actions">
              <button class="quiet" disabled={view.busy} onclick={()=>void model.control(plan.id,'pause')}>Pause</button>
            </div>
          </li>
        {/each}
      </ul>
    </section>
  {/if}
  {#if view.data}
    {#if !isDesktopAdmin}
      <p class="settings-restricted" data-drive-desktop-only>Only the local desktop admin can set up or change the Google Drive sync backend, OAuth credentials, or folder bindings. Open Piclib on the desktop host to configure or modify Google Drive sync.</p>
    {/if}
    {#if !view.data.configured}
      {#if isDesktopAdmin}
        <section class="settings-card">
          <p class="settings-hint">Drive is not configured. Add Google Drive OAuth credentials to enable managed-folder sync.</p>
          {#if !showConfigForm}
            <div class="settings-actions">
              <button type="button" class="primary" data-open-drive-config onclick={()=>{showConfigForm=true}}>Configure Google Drive credentials</button>
            </div>
          {:else}
            <form data-drive-config-form onsubmit={event=>{event.preventDefault();void saveConfig()}}>
              <fieldset disabled={view.busy}>
                <legend>Step 1: Add Google Drive OAuth credentials</legend>
                <p class="settings-hint">Credentials are stored privately outside your photo library (<code>0600</code> permissions) and never placed in the catalog database.</p>
                <details class="settings-disclosure"><summary>How to create Google Drive OAuth credentials</summary>
                  <ol>
                    <li>Open <a href="https://console.cloud.google.com/apis/credentials" target="_blank" rel="noopener noreferrer">Google Cloud Console → APIs &amp; Services → Credentials</a> and enable the <strong>Google Drive API</strong>.</li>
                    <li>Create an <strong>OAuth client ID</strong> of type <strong>Desktop app</strong> (or Web application with Authorized redirect URI <code>{callbackURL}</code> <button type="button" class="quiet" style="padding:2px 8px;min-height:24px;font-size:.78rem;margin:0" onclick={copyCallbackURL}>{copiedCallback?'Copied!':'Copy URL'}</button>).</li>
                    <li>Download the JSON file and choose it below, or paste the Client ID and Client Secret directly.</li>
                  </ol>
                </details>
                <div class="settings-presets" role="group" aria-label="Credential input method">
                  <button type="button" class="quiet" aria-pressed={configMode==='json'} onclick={()=>{configMode='json'}}>Upload / paste credentials.json</button>
                  <button type="button" class="quiet" aria-pressed={configMode==='fields'} onclick={()=>{configMode='fields'}}>Enter Client ID &amp; Secret</button>
                </div>
                {#if configMode==='json'}
                  <label>Choose downloaded Google OAuth JSON<input data-drive-credentials-file type="file" accept=".json,application/json" onchange={onCredentialsFile}/></label>
                  {#if credentialsFileName}<p role="status" class="settings-hint">Loaded {credentialsFileName}</p>{/if}
                  <label>Or paste credentials.json<textarea data-drive-credentials-json rows="4" bind:value={credentialsJson} placeholder={'{"installed":{"client_id":"...apps.googleusercontent.com",...}}'} autocomplete="off" spellcheck="false"></textarea></label>
                {:else}
                  <div class="settings-form-grid">
                    <label>Google OAuth Client ID<input data-drive-client-id bind:value={clientId} placeholder="1234567890-xxxx.apps.googleusercontent.com" autocomplete="off"/></label>
                    <label>Google OAuth Client Secret<input data-drive-client-secret type="password" bind:value={clientSecret} placeholder="GOCSPX-..." autocomplete="off"/></label>
                  </div>
                {/if}
                <label><input data-drive-config-consent type="checkbox" bind:checked={configConsent}/>Save these Google Drive OAuth credentials privately on this desktop host.</label>
                <div class="settings-actions">
                  <button class="primary" data-save-drive-config disabled={!canSaveConfig}>Save Google Drive credentials</button>
                  <button type="button" class="quiet" onclick={()=>{showConfigForm=false}}>Cancel</button>
                </div>
              </fieldset>
            </form>
          {/if}
        </section>
      {:else}
        <p class="settings-hint">Drive is not configured. Open Piclib on the local desktop host as admin to add Google Drive OAuth credentials.</p>
      {/if}
    {:else if !view.data.connected}
      {#if isDesktopAdmin}
        <section class="settings-card">
          <h4>Step 2: Authorize your Google account</h4>
          <label><input type="checkbox" bind:checked={connectConsent}/>I authorize connecting my Google account using only the app-created/selected-files Drive scope.</label>
          <div class="settings-actions">
            <button class="primary" disabled={view.busy||!connectConsent} onclick={()=>{connectConsent=false;void model.connect()}}>Connect Google Drive in system browser</button>
            <button class="quiet" disabled={view.busy} onclick={()=>void model.checkConnection()}>Check completed Google authorization</button>
          </div>
          {#if view.url}<p class="settings-hint"><a href={view.url} target="_blank" rel="noopener noreferrer">Continue authorization at Google</a> — after authorizing in your browser, Piclib will automatically detect the callback. Never paste authorization codes or tokens into Piclib.</p>{/if}
          {#if view.ready}
            <div class="settings-card" style="margin-top:.75rem">
              <p>Google returned a private authorization receipt. Only this original owner session can finish connecting.</p>
              <label><input type="checkbox" bind:checked={finishConsent}/>Complete the pending Google Drive connection from this owner session.</label>
              <div class="settings-actions">
                <button class="primary" disabled={view.busy||!finishConsent} onclick={()=>{finishConsent=false;void model.finish()}}>Finish connecting Google Drive</button>
              </div>
            </div>
          {/if}
          <details class="settings-disclosure"><summary>Replace or remove OAuth credentials</summary>
            <label><input type="checkbox" bind:checked={clearConfigConsent}/>Remove saved Google Drive OAuth credentials from this desktop host.</label>
            <div class="settings-actions"><button class="settings-danger" disabled={view.busy||!clearConfigConsent} onclick={()=>void clearConfig()}>Remove Google Drive credentials</button></div>
          </details>
        </section>
      {/if}
    {:else}
      <section class="settings-card">
        <div class="settings-card-header">
          <div>
            <h4>Synced folders</h4>
          </div>
          {#if isDesktopAdmin}
            <div class="settings-row-actions">
              <label style="display:inline-flex;align-items:center;gap:.4rem;min-width:0;max-width:none;font-size:.85rem">
                <span>Parallel uploads</span>
                <select aria-label="Parallel Drive uploads" disabled={view.busy} value={String(view.data.uploadWorkers||6)} onchange={event=>void model.setUploadWorkers(Number(event.currentTarget.value))} style="width:auto;padding:4px 8px">
                  {#each [1,2,4,6,8,10,12,16].filter(n=>n<=(view.data?.maxUploadWorkers||16)) as n}<option value={String(n)}>{n}</option>{/each}
                </select>
              </label>
              <label style="display:inline-flex;align-items:center;gap:.4rem;min-width:0;max-width:none;font-size:.85rem">
                <span>Max upload speed</span>
                <select aria-label="Max Drive upload speed" data-drive-rate-limit disabled={view.busy} value={customRateOpen?'custom':currentRatePreset(view.data.uploadBytesPerSec)} onchange={event=>onRateSelectChange(event.currentTarget.value)} style="width:auto;padding:4px 8px">
                  {#each uploadRatePresets as preset}<option value={String(preset.bytes)}>{preset.label}</option>{/each}
                  <option value="custom">{!customRateOpen&&currentRatePreset(view.data.uploadBytesPerSec)==='custom'?`${formatBytes(view.data.uploadBytesPerSec)}/s (Custom)`:'Custom…'}</option>
                </select>
              </label>
              {#if customRateOpen}
                <form onsubmit={applyCustomRate} style="display:inline-flex;align-items:center;gap:.35rem">
                  <input type="number" min="0.1" max="100" step="0.1" bind:value={customRateMiB} aria-label="Custom max upload speed in MiB/s" style="width:5.5rem;padding:4px 6px" required/>
                  <span class="settings-hint" style="margin:0">MiB/s</span>
                  <button type="submit" class="primary" disabled={view.busy} style="padding:4px 10px">Set</button>
                  <button type="button" class="quiet" disabled={view.busy} onclick={()=>{customRateOpen=false}} style="padding:4px 8px">Cancel</button>
                </form>
              {/if}
              <button type="button" class="quiet" onclick={()=>{showAddBinding=!showAddBinding;if(!showAddBinding&&selectionId){selectionId='';rootId='';subpath='';folderId='';originalConsent=false}}}>{showAddBinding||selectionId?'Close':'+ Add folder'}</button>
            </div>
          {/if}
        </div>
        {#if view.data.selections.length===0}<p class="settings-hint">No folders connected yet. Add a managed folder below to start syncing.</p>{/if}
        <ul class="settings-list">{#each view.data.selections as selection(selection.id)}
          {@const isSyncing=activePlans.some(p=>p.selectionId===selection.id)}
          {@const failedPlan=!isSyncing?latestPlanFailure(selection.id):null}
          {@const visibleFailure=failedPlan&&!dismissedFailures[failedPlan.id]?failedPlan:null}
          {@const failureInfo=visibleFailure?describeDriveFailure(visibleFailure):null}
          <li class="settings-row" title={`Drive folder ID: ${selection.folderId}`}>
            <div class="settings-row-main">
              <div class="settings-row-actions" style="gap:.45rem">
                <strong>{rootNames.get(selection.rootId)??`Folder ${selection.rootId}`}{selection.subpath?` / ${selection.subpath}`:''}</strong>
                {#if !selection.enabled}
                  <span class="settings-badge">Disabled</span>
                {:else if isSyncing}
                  <span class="settings-badge ok">Syncing</span>
                {:else if visibleFailure}
                  <span class="settings-badge warn">Needs attention</span>
                {:else if selection.verifiedAt}
                  <span class="settings-badge ok">Up to date</span>
                {:else}
                  <span class="settings-badge">Not synced yet</span>
                {/if}
              </div>
              <p class="settings-row-meta">
                {selection.verifiedAt?`Last synced ${formatDateTime(selection.verifiedAt)}`:'No completed sync yet'}
                · {selection.catalogBackupAt
                  ? `DB backup ${formatDateTime(selection.catalogBackupAt)} (${formatBytes(selection.catalogBackupBytes)})`
                  : selection.backupCatalog?'Auto DB backup enabled':'Auto DB backup off'}
              </p>
              {#if visibleFailure&&failureInfo}
                <div role="alert" style="margin-top:.5rem;padding:.55rem .7rem;border:1px solid var(--warn, #d97706);border-radius:var(--radius);background:var(--surface)">
                  <strong style="display:block;font-size:.88rem">{failureInfo.title}</strong>
                  <p class="settings-hint" style="margin:.15rem 0 .45rem">{failureInfo.detail}</p>
                  <div class="settings-actions" style="margin:0">
                    {#if failureInfo.action==='repreview'}
                      <button type="button" class="primary" disabled={view.busy||!selection.enabled} onclick={()=>{dismissedFailures={...dismissedFailures,[visibleFailure.id]:true};void syncNow(selection.id)}}>{failureInfo.actionLabel}</button>
                    {:else if failureInfo.action==='retry'}
                      <button type="button" class="primary" disabled={view.busy||!selection.enabled} onclick={()=>{dismissedFailures={...dismissedFailures,[visibleFailure.id]:true};void model.control(visibleFailure.id,'retry')}}>{failureInfo.actionLabel}</button>
                      <button type="button" class="quiet" disabled={view.busy||!selection.enabled} onclick={()=>{dismissedFailures={...dismissedFailures,[visibleFailure.id]:true};void syncNow(selection.id)}}>Re-check &amp; continue</button>
                    {/if}
                    <button type="button" class="quiet" onclick={()=>{dismissedFailures={...dismissedFailures,[visibleFailure.id]:true}}}>Dismiss</button>
                  </div>
                </div>
              {/if}
            </div>
            <div class="settings-row-actions">
              {#if view.plan&&view.plan.selectionId===selection.id&&isReviewableState(view.plan.state)&&!autoSyncing}
                {#if decisionsComplete&&(!hasDeleteDecisions||deleteConsent)&&(!hasRenameDecisions||renameConsent)}
                  <button class="primary" disabled={view.busy||!selection.enabled||isSyncing} onclick={apply}>Start sync</button>
                {:else}
                  <button class="quiet" disabled={view.busy||!selection.enabled||isSyncing} onclick={()=>void syncNow(selection.id)}>Re-check</button>
                {/if}
              {:else}
                <button class="primary" disabled={view.busy||!selection.enabled||isSyncing} onclick={()=>void syncNow(selection.id)}>{isSyncing?'Syncing…':'Sync now'}</button>
              {/if}
              {#if isDesktopAdmin}
                <button type="button" class="quiet" disabled={view.busy||!selection.enabled||isSyncing} onclick={async()=>{syncStage='Backing up SQLite catalog database to Google Drive…';syncMessage='';try{await model.backupCatalog(selection.id);if(!model.error)syncMessage='Catalog SQLite database backed up to Google Drive (retaining latest 3 compressed snapshots).'}finally{syncStage=''}}}>Back up DB now</button>
                <button class="quiet" disabled={view.busy} onclick={()=>{selectionId=selection.id;rootId=selection.rootId;subpath=selection.subpath;folderId=selection.folderId;originalConsent=false;comments=selection.comments;albums=selection.albums;relationships=selection.relationships;people=selection.people;tags=selection.tags;backupCatalog=selection.backupCatalog;showAddBinding=true;resetReview()}}>Edit</button>
                {#if stateConfirmFor===selection.id}
                  <label class="settings-hint"><input type="checkbox" checked={stateConsent[selection.id]??false} onchange={event=>{stateConsent={...stateConsent,[selection.id]:event.currentTarget.checked}}}/>Confirm</label>
                  <button class="quiet" disabled={view.busy||!stateConsent[selection.id]} onclick={()=>{stateConsent={...stateConsent,[selection.id]:false};stateConfirmFor='';resetReview();void model.selectionState(selection.id,!selection.enabled)}}>{selection.enabled?'Disable':'Enable'}</button>
                  <button type="button" class="quiet" onclick={()=>{stateConfirmFor='';stateConsent={...stateConsent,[selection.id]:false}}}>Cancel</button>
                {:else}
                  <button type="button" class="quiet" disabled={view.busy} onclick={()=>{stateConfirmFor=selection.id;stateConsent={...stateConsent,[selection.id]:false}}}>{selection.enabled?'Disable':'Enable'}</button>
                {/if}
              {/if}
            </div>
          </li>
        {/each}</ul>
      </section>
      {#if isDesktopAdmin && (showAddBinding || selectionId || view.data.selections.length===0)}
        <section class="settings-card">
          <form onsubmit={event=>{
            event.preventDefault();
            if(!selectedRoot||!originalConsent)return;
            resetReview();
            showAddBinding=false;
            void model.saveSelection({id:selectionId,rootId,subpath,folderId:normalizeFolderInput(folderId),originalMetadataConsent:originalConsent,comments,albums,relationships,people,tags,backupCatalog});
          }}>
            <fieldset disabled={view.busy}>
              <legend>{selectionId?'Edit sync folder':'Sync a managed folder to Google Drive'}</legend>
              {#if selectionId}<p class="settings-hint">Editing selection {selectionId}. <button type="button" class="quiet" onclick={()=>{selectionId='';rootId='';subpath='';folderId='';originalConsent=false;comments=false;albums=false;relationships=false;people=false;tags=false;backupCatalog=true;showAddBinding=false;resetReview()}}>Cancel edit</button></p>{/if}
              <details class="settings-disclosure" open={!folderId&&view.data.selections.length===0}>
                <summary>Create a Google Drive folder (recommended)</summary>
                <p class="settings-hint">Piclib can only sync into folders it creates in your Google Drive. Create one here and its folder ID will be filled in automatically.</p>
                <div class="settings-form-grid" style="margin-top:.5rem">
                  <label>New Drive folder name<input bind:value={folderName} maxlength="120"/></label>
                </div>
                <label><input type="checkbox" bind:checked={folderConsent}/>Create this folder in my Google Drive (no photos uploaded yet)</label>
                <div class="settings-actions">
                  <button type="button" class="primary" disabled={view.busy||!folderConsent||!folderName.trim()} onclick={()=>{if(folderConsent){folderConsent=false;void model.createFolder(folderName)}}}>Create Drive folder</button>
                </div>
                {#if view.folder}<p class="settings-hint">Created <strong>{view.folder.name}</strong> · ID <code>{view.folder.id}</code> <button type="button" class="quiet" disabled={view.busy} onclick={()=>{folderId=view.folder?.id??''}}>Use this folder</button></p>{/if}
              </details>
              <div class="settings-form-grid" style="margin-top:.75rem">
                <label>Managed folder<select bind:value={rootId} required><option value="">Choose managed folder</option>{#each view.roots as item}<option value={item.root.id}>{item.root.name} {item.writeApproved?'(write approved)':'(read only)'}</option>{/each}</select></label>
                <label>Subfolder (optional)<input bind:value={subpath} placeholder="Leave blank for entire managed folder" maxlength="1024"/></label>
                <label>Google Drive folder ID<input bind:value={folderId} oninput={event=>{folderId=normalizeFolderInput(event.currentTarget.value)}} required maxlength="256" autocomplete="off" placeholder="Auto-filled when you create a folder above"/></label>
              </div>
              <label><input type="checkbox" bind:checked={originalConsent} required/>Approve uploading original photos (embedded EXIF/metadata is kept as-is)</label>
              <label><input type="checkbox" bind:checked={backupCatalog}/>Back up Piclib SQLite catalog database (<code>.piclib-catalog-backup.*.sqlite.gz</code>) after every sync (keeps latest 3 snapshots; excludes session tokens &amp; OAuth credentials)</label>
              <details class="settings-disclosure">
                <summary>Optional catalog metadata to sync</summary>
                <label><input type="checkbox" bind:checked={comments}/>Comments</label>
                <label><input type="checkbox" bind:checked={tags}/>Labels</label>
                <label><input type="checkbox" bind:checked={albums}/>Albums</label>
                <label><input type="checkbox" bind:checked={relationships}/>Version / edition grouping</label>
                <label><input type="checkbox" bind:checked={people}/>People names &amp; face boxes (never biometric data)</label>
              </details>
              <div class="settings-actions">
                <button class="primary" disabled={!rootId||!folderId||!originalConsent}>Save sync folder</button>
              </div>
            </fieldset>
          </form>
        </section>
      {/if}
      {#if view.plan && !autoSyncing}
        <section class="settings-card" aria-label="Reviewed Drive synchronization plan">
          <div class="settings-card-header">
            <div>
              <h4>Sync preview — {planSummary.total.toLocaleString()} file{planSummary.total===1?'':'s'} ({formatBytes(view.plan.bytes)})</h4>
              <p>New and updated local photos are auto-selected to upload. Private photos are obfuscated in Google Drive.</p>
            </div>
            <div class="settings-row-actions">
              <span class="settings-badge ok">{planSummary.toUpload.toLocaleString()} to upload</span>
              <span class="settings-badge">{planSummary.inSync.toLocaleString()} in sync</span>
              {#if planSummary.needsDecision>0}<span class="settings-badge warn">{planSummary.needsDecision.toLocaleString()} need decision</span>{/if}
            </div>
          </div>
          {#if view.plan.warnings.length}
            <details class="settings-disclosure" style="margin-bottom:.75rem"><summary>Plan notes ({view.plan.warnings.length})</summary>
              {#each view.plan.warnings as warning}<p class="settings-hint">{warning}</p>{/each}
            </details>
          {/if}
          {#if hasDeleteDecisions}
            <label><input type="checkbox" bind:checked={deleteConsent}/>Approve selected deletions (moved to local recovery or Drive trash, never permanently deleted).</label>
          {/if}
          {#if hasRenameDecisions}
            <label><input type="checkbox" bind:checked={renameConsent}/>Approve selected file renames.</label>
          {/if}
          <div class="settings-actions" style="margin-bottom:.75rem">
            <button class="primary" disabled={view.busy||!isReviewableState(view.plan.state)||!decisionsComplete||(hasDeleteDecisions&&!deleteConsent)||(hasRenameDecisions&&!renameConsent)} onclick={apply}>
              {pendingDecisionsCount>0?`Resolve ${pendingDecisionsCount.toLocaleString()} decision${pendingDecisionsCount===1?'':'s'} first`:`Start sync (${planSummary.toUpload.toLocaleString()} upload${planSummary.toUpload===1?'':'s'})`}
            </button>
            {#if pendingDecisionsCount>0}
              {#if view.plan.items.some(i=>i.choices.includes('rename-remote')&&!i.choices.includes(decisions[i.key]??''))}
                <button type="button" class="quiet" onclick={()=>applyBulkDecision('rename-remote',true)}>Rename remaining on Drive</button>
              {/if}
              {#if view.plan.items.some(i=>i.classification==='remote_duplicate'&&!i.choices.includes(decisions[i.key]??''))}
                <button type="button" class="quiet" onclick={()=>applyBulkDecision('trash-remote',true)}>Trash redundant Drive copies</button>
              {/if}
              <button type="button" class="quiet" onclick={()=>applyBulkDecision('keep-local',true)}>Upload remaining local</button>
              <button type="button" class="quiet" onclick={()=>applyBulkDecision('skip',true)}>Skip remaining</button>
            {/if}
            <button type="button" class="quiet" onclick={()=>{model.clearPlan();resetReview()}}>Dismiss</button>
          </div>
          {#if conflictGroups.length>0}
            <div style="margin-bottom:.75rem;padding:.65rem .75rem;border:1px solid var(--line);border-radius:var(--radius);background:var(--surface)">
              <strong style="display:block;font-size:.88rem;margin-bottom:.35rem">Quick bulk actions by folder ({conflictGroups.length} group{conflictGroups.length===1?'':'s'}){#if pendingDecisionsCount===0} · <span class="settings-badge ok">All resolved — click Start sync above</span>{/if}</strong>
              <ul class="settings-list" style="margin:0">
                {#each conflictGroups as group(group.id)}
                  <li class="settings-row" style="padding:.35rem .5rem">
                    <div class="settings-row-main">
                      <strong>{group.folder}</strong> · <span class="settings-badge warn">{formatClass(group.classification)}</span> · {group.keys.length.toLocaleString()} file{group.keys.length===1?'':'s'} ({formatBytes(String(group.bytes))})
                      {#if group.pending>0}<span class="settings-hint"> · {group.pending.toLocaleString()} undecided</span>{:else}<span class="settings-badge ok">Decided{group.selectedChoice?`: ${formatChoice(group.selectedChoice)}`:''}</span>{/if}
                    </div>
                    <div class="settings-row-actions">
                      {#each group.commonChoices.filter(c=>c!=='verify') as choice}
                        <button type="button" class={group.selectedChoice===choice?'primary':'quiet'} aria-pressed={group.selectedChoice===choice} onclick={()=>applyGroupDecision(group.keys,choice)}>{formatChoice(choice)}</button>
                      {/each}
                    </div>
                  </li>
                {/each}
              </ul>
            </div>
          {/if}
          <details class="settings-disclosure" open={pendingDecisionsCount>0}>
            <summary>{pendingDecisionsCount>0?`Items needing your decision (${pendingDecisionsCount.toLocaleString()})`:`Inspect planned files (${planSummary.total.toLocaleString()})`}</summary>
            <div class="settings-presets" role="group" aria-label="Filter preview items" style="margin-top:.5rem">
              <button type="button" class="quiet" aria-pressed={planFilter==='changes'} onclick={()=>{planFilter='changes';planVisible=planPageChunk}}>Changes ({(planSummary.total-planSummary.inSync).toLocaleString()})</button>
              {#if planSummary.needsDecision>0}<button type="button" class="quiet" aria-pressed={planFilter==='pending'} onclick={()=>{planFilter='pending';planVisible=planPageChunk}}>Needs decision ({planSummary.needsDecision.toLocaleString()})</button>{/if}
              <button type="button" class="quiet" aria-pressed={planFilter==='synced'} onclick={()=>{planFilter='synced';planVisible=planPageChunk}}>In sync ({planSummary.inSync.toLocaleString()})</button>
              <button type="button" class="quiet" aria-pressed={planFilter==='all'} onclick={()=>{planFilter='all';planVisible=planPageChunk}}>All ({planSummary.total.toLocaleString()})</button>
            </div>
            <ul class="settings-list">{#each filteredPlanItems.slice(0,planVisible) as item(item.key)}
              <li class="settings-row">
                <div class="settings-row-main">
                  <strong>{item.path}</strong> <span class="settings-badge" class:ok={item.classification==='in_sync'} class:warn={item.classification==='conflict'}>{formatClass(item.classification)}</span> <span class="settings-hint">{formatBytes(item.bytes)}</span>
                  {#if item.fieldChanges.length||item.outgoingMetadata||item.incomingMetadata}
                    <details><summary class="settings-hint">Metadata details</summary>
                      <p class="settings-row-meta" title={`Local: ${item.localHash||'none'}\nRemote: ${item.remoteHash||'none'}\nRemote ID: ${item.remoteId||'none'}`}>Local: <code>{shortHash(item.localHash)}</code> · Remote: <code>{shortHash(item.remoteHash)}</code></p>
                      {#if item.fieldChanges.length}<p class="settings-row-meta">{item.fieldChanges.map(c=>`${c.field} (${c.classification.replaceAll('_',' ')})`).join(', ')}</p>{/if}
                      {#if item.outgoingMetadata}<details><summary>Outgoing metadata JSON</summary><pre>{JSON.stringify(item.outgoingMetadata,null,2)}</pre></details>{/if}
                      {#if item.incomingMetadata}<details><summary>Incoming metadata JSON</summary><pre>{JSON.stringify(item.incomingMetadata,null,2)}</pre></details>{/if}
                    </details>
                  {/if}
                </div>
                {#if item.choices.length>0}
                  <div class="settings-row-actions">
                    <select aria-label={`Action for ${item.path}`} value={decisions[item.key]??''} onchange={event=>{decisions={...decisions,[item.key]:event.currentTarget.value}}} required><option value="">Choose action…</option>{#each item.choices as choice}<option value={choice}>{formatChoice(choice)}</option>{/each}</select>
                  </div>
                {/if}
              </li>
            {/each}</ul>
            {#if filteredPlanItems.length>planVisible}
              <div class="settings-actions">
                <button type="button" class="quiet" onclick={()=>{planVisible+=planPageChunk}}>Show {Math.min(planPageChunk,filteredPlanItems.length-planVisible)} more files ({(filteredPlanItems.length-planVisible).toLocaleString()} remaining)</button>
              </div>
            {/if}
          </details>
        </section>
      {/if}
      <details class="settings-disclosure">
        <summary>Transfer history ({history.length})</summary>
        <div class="settings-form-grid" style="margin-top:.5rem">
          <label>Filter by state<select bind:value={historyState}><option value="">Completed &amp; active transfers</option>{#each historyStates as state}<option value={state}>{state}</option>{/each}</select></label>
          <label>Filter by selection<select bind:value={historySelection}><option value="">All selections</option>{#each view.data.selections as selection}<option value={selection.id}>{rootNames.get(selection.rootId)??selection.id}{selection.subpath?` / ${selection.subpath}`:''}</option>{/each}</select></label>
        </div>
        {#if history.length===0}<p class="settings-hint">No transfer runs yet.</p>{/if}
        <ul class="settings-list">{#each history as plan(plan.id)}
          {@const itemLimit=historyItemLimits[plan.id]??planPageChunk}
          {@const canPause=['queued','transferring','running','pausing'].includes(plan.state)}
          {@const canRetry=['paused','failed','needs_review','awaiting_import'].includes(plan.state)}
          {@const histSynced=Number(plan.syncedBytes)||0}
          {@const histTransfer=Number(plan.transferBytes)||Number(plan.bytes)||0}
          {@const stateInfo=friendlyPlanState(plan.state)}
          {@const sel=view.data?.selections.find(s=>s.id===plan.selectionId)}
          {@const histErr=plan.error?describeDriveFailure(plan):null}
          <li class="settings-row">
            <div class="settings-row-main">
              <div class="settings-row-actions" style="gap:.45rem">
                <span class="settings-badge" class:ok={stateInfo.tone==='ok'} class:warn={stateInfo.tone==='warn'}>{stateInfo.label}</span>
                <strong>{sel?(rootNames.get(sel.rootId)??`Folder ${sel.rootId}`)+(sel.subpath?` / ${sel.subpath}`:''):'Drive sync'}</strong>
                <span class="settings-hint" style="margin:0">{formatBytes(plan.processedBytes)} / {formatBytes(String(histTransfer))}{#if histSynced>0} · {formatBytes(String(histSynced))} already synced{/if}</span>
              </div>
              <p class="settings-row-meta">{plan.verifiedAt?`Completed ${formatDateTime(plan.verifiedAt)}`:'Not yet completed'}{#if plan.retryAt} · {formatRetryCountdown(plan.retryAt,nowMs)||`Retry at ${formatDateTime(plan.retryAt)}`}{/if} · Run <code>{plan.id.slice(0,8)}</code></p>
              {#if histErr}<p class="settings-hint" role="alert" style="margin:.25rem 0 0"><strong>{histErr.title}:</strong> {histErr.detail}</p>{/if}
              {#if plan.items.length>0}
                <details><summary>Inspect recorded items ({plan.items.length.toLocaleString()})</summary>
                  <ul>{#each plan.items.slice(0,itemLimit) as item}<li>{item.path} · {formatClass(item.classification)} · {formatBytes(item.bytes)}{#each item.fieldChanges as change}<p>{change.field}: {change.classification}</p>{/each}</li>{/each}</ul>
                  {#if plan.items.length>itemLimit}<button type="button" class="quiet" onclick={()=>{historyItemLimits={...historyItemLimits,[plan.id]:itemLimit+planPageChunk}}}>Show {Math.min(planPageChunk,plan.items.length-itemLimit)} more ({(plan.items.length-itemLimit).toLocaleString()} remaining)</button>{/if}
                </details>
              {/if}
            </div>
            {#if canPause||canRetry}
              <div class="settings-row-actions">
                {#if canPause}<button class="quiet" disabled={view.busy} onclick={()=>void model.control(plan.id,'pause')}>Pause</button>{/if}
                {#if canRetry}<button class="quiet" disabled={view.busy} onclick={()=>void model.control(plan.id,'retry')}>Retry</button>{/if}
              </div>
            {/if}
          </li>
        {/each}</ul>
      </details>
      <details class="settings-disclosure">
        <summary>Transfer limits &amp; safety</summary>
        <p class="settings-hint">Limits: {view.data.limits.files.toLocaleString()} files, {formatBytes(view.data.limits.fileBytes)} per file, {formatBytes(view.data.limits.runBytes)} per sync run. Private photos are obfuscated before upload. Unmanaged folders, active session tokens, and OAuth credentials are never uploaded. Optional compressed SQLite catalog backups retain the latest 3 snapshots.</p>
      </details>
      {#if isDesktopAdmin}
        <details class="settings-disclosure">
          <summary>Disconnect or replace OAuth credentials</summary>
          <label><input type="checkbox" bind:checked={disconnectConsent}/>Stop synchronization and forget the stored Drive connection without deleting photos.</label>
          <div class="settings-actions">
            <button class="settings-danger" disabled={!disconnectConsent} onclick={()=>{disconnectConsent=false;resetReview();void model.disconnect()}}>Disconnect Google Drive</button>
          </div>
          <label style="margin-top:.75rem"><input type="checkbox" bind:checked={clearConfigConsent}/>Disconnect and remove saved Google Drive OAuth credentials from this desktop host.</label>
          <div class="settings-actions">
            <button class="settings-danger" disabled={view.busy||!clearConfigConsent} onclick={()=>void clearConfig()}>Remove Google Drive credentials</button>
          </div>
        </details>
      {/if}
    {/if}
  {/if}
</details>
{/if}
