<script lang="ts">
  import {onMount,tick} from 'svelte';
  import {request} from './api';
  import {VisitorLoginModel} from './visitorLogin';
  let {onauthenticated}:{onauthenticated:()=>Promise<void>}=$props();
  let revision=$state(0),name=$state(''),pin=$state(''),passwordMode=$state(false);
  let username=$state('owner'),password=$state(''),passwordError=$state(''),passwordBusy=$state(false);
  let nameInput=$state<HTMLInputElement>(),pinInput=$state<HTMLInputElement>();
  const model=new VisitorLoginModel(()=>revision++,()=>onauthenticated());
  const view=$derived.by(()=>{void revision;return {connection:model.connection,busy:model.busy,error:model.error,retryable:model.retryable}});
  const stage=$derived(view.connection?.status??'');
  const terminal=$derived(!!view.connection&&!['pending','approved','authenticated'].includes(view.connection.status));
  async function showPassword():Promise<void>{
    await model.cancel();if(model.connection)return;passwordMode=true;passwordError='';
  }
  async function passwordLogin():Promise<void>{
    if(passwordBusy)return;
    passwordBusy=true;passwordError='';
    try{await request('session/login','POST',{username,password});password='';await onauthenticated()}
    catch(cause){passwordError=cause instanceof Error?cause.message:String(cause)}
    finally{password='';passwordBusy=false}
  }
  $effect(()=>{if(stage==='approved')void tick().then(()=>pinInput?.focus())});
  onMount(()=>{nameInput?.focus();return()=>{model.dispose();password='';pin=''}});
</script>
<section class="visitor-login" data-visitor-login aria-label="Connect to Piclib">
  {#if passwordMode}
    <h2>Sign in</h2>
    <form onsubmit={event=>{event.preventDefault();void passwordLogin()}}>
      <label>Username<input bind:value={username} required autocomplete="username" autocapitalize="none" spellcheck="false" maxlength="64"/></label>
      <label>Password<input type="password" bind:value={password} required autocomplete="current-password"/></label>
      {#if passwordError}<p role="alert">{passwordError}</p>{/if}
      <button type="submit" class="primary" disabled={passwordBusy}>Sign in</button>
    </form>
    <button class="quiet secondary" data-visitor-sign-in disabled={passwordBusy} onclick={()=>{password='';passwordError='';passwordMode=false;void tick().then(()=>nameInput?.focus())}}>Ask the owner for access instead</button>
  {:else}
    <h2>{!view.connection?'Welcome to Piclib':view.connection.status==='approved'?'Enter your PIN':view.connection.status==='pending'?'Waiting for approval':view.connection.status==='authenticated'?'Connecting...':'Connection ended'}</h2>
    {#if !view.connection}
      <p>What name should the library owner see?</p>
      <form onsubmit={event=>{event.preventDefault();void model.start(name)}}>
        <label>Your name<input data-visitor-name bind:this={nameInput} bind:value={name} required maxlength="128" autocomplete="nickname" disabled={view.busy}/></label>
        <button type="submit" class="primary" data-request-access disabled={view.busy||!name.trim()}>{view.busy?'Requesting...':'Request access'}</button>
      </form>
    {:else if view.connection.status==='pending'}
      <p role="status">The library owner has been notified, {view.connection.name}. Please wait.</p>
    {:else if view.connection.status==='approved'}
      <p>The owner approved your request. Ask them for your four-digit PIN.</p>
      <form onsubmit={event=>{event.preventDefault();const value=pin;pin='';void model.answer(value)}}>
        <label>PIN<input data-visitor-pin bind:this={pinInput} type="password" inputmode="numeric" pattern={'[0-9]{4}'} minlength="4" maxlength="4" autocomplete="one-time-code" bind:value={pin} required disabled={view.busy}/></label>
        <p class="hint">This browser will stay signed in for up to 30 days, unless access is revoked.</p>
        <button type="submit" class="primary" data-submit-visitor-pin disabled={view.busy||!/^[0-9]{4}$/.test(pin)}>{view.busy?'Connecting...':'Connect'}</button>
      </form>
    {:else if terminal}
      <p role="status">{view.connection.status==='locked'?'Three incorrect PINs. Start a new request to try again.':view.connection.status==='rejected'?'The library owner declined this request.':view.connection.status==='expired'?'This request expired. Start again when the owner is available.':'This request has ended.'}</p>
    {/if}
    {#if view.error}<p role="alert">{view.error}</p>{#if view.retryable}<button class="quiet" data-retry-visitor disabled={view.busy} onclick={()=>void model.retry()}>Retry connection</button>{/if}{/if}
    {#if view.connection&&(view.connection.status!=='authenticated'||view.error)}<button class="quiet secondary" data-cancel-visitor disabled={view.busy} onclick={()=>{pin='';void model.cancel()}}>{terminal||view.connection.status==='authenticated'?'Start again':'Cancel request'}</button>{/if}
    {#if !view.connection}<button class="quiet secondary" data-password-sign-in disabled={view.busy} onclick={()=>void showPassword()}>Sign in with a password</button>{/if}
  {/if}
</section>
<style>
  .visitor-login { max-width:24rem;margin-inline:auto;padding:1.5rem!important }
  h2 { margin-top:0 }
  p { line-height:1.5 }
  label { display:flex;flex-direction:column;gap:.45rem }
  input { width:100%;min-width:0 }
  button.primary { width:100%;justify-content:center;margin:.5rem 0 }
  .secondary { display:block;margin:1.25rem auto 0;font-size:.85rem;color:var(--muted) }
  .hint { color:var(--muted);font-size:.85rem }
  [data-visitor-pin] { font-size:1.8rem;letter-spacing:.5rem;text-align:center }
</style>
