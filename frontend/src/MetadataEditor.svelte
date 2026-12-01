<script lang="ts">
  import Icon from './Icon.svelte';
  import {onMount} from 'svelte';
  import {APIError,type Client} from './api';
  import type {MetadataCommand,MetadataResult} from './contracts';
  let {client,photo,onfailure,ondirty=()=>{},onmetadata=()=>{},onmetadataerror=()=>{}}:{client:Client;photo:string;onfailure:(cause:unknown)=>void;ondirty?:(dirty:boolean)=>void;onmetadata?:(data:MetadataResult)=>void;onmetadataerror?:()=>void}=$props();
  let view=$state<MetadataResult|null>(null),comparison=$state<MetadataResult|null>(null),error=$state(''),message=$state(''),busy=$state(false);
  let changed=$state(new Set<string>()),clear=$state(new Set<string>());
  let description=$state(''),local=$state(''),original=$state(''),precision=$state('unknown'),offset=$state(''),zone=$state(''),ambiguity=$state(''),tags=$state(''),rating=$state(''),latitude=$state(''),longitude=$state(''),altitude=$state('');
  let place=$state(''),country=$state(''),city=$state('');
  let mounted=false;
  function adopt(data:MetadataResult):void{
    view=data;comparison=null;changed=new Set();clear=new Set();
    description=data.description;local=data.date?.local??'';original=data.date?.original??'';precision=data.date?.precision??'unknown';offset=data.date?.offsetMinutes?.toString()??'';zone=data.date?.zone??'';ambiguity=data.date?.ambiguity??'';
    tags=data.tags.join('\n');rating=data.rating?.toString()??'';    latitude=data.location?.latitude?.toString()??'';longitude=data.location?.longitude?.toString()??'';altitude=data.location?.altitude?.toString()??'';
    place=data.location?.place??'';
    country=data.location?.country??'';city=data.location?.city??'';
    onmetadata(data);
  }
  function fail(cause:unknown):void{if(!mounted)return;error=cause instanceof Error?cause.message:String(cause);onfailure(cause)}
  async function load():Promise<void>{busy=true;error='';try{const data=await client.library.metadata(photo);if(mounted)adopt(data)}catch(cause){if(mounted)onmetadataerror();fail(cause)}finally{busy=false}}
  function mark(field:string):void{changed=new Set(changed).add(field);clear=new Set([...clear].filter(x=>x!==field));message=''}
  function reset(field:string,enabled:boolean):void{const next=new Set(clear);if(enabled)next.add(field);else next.delete(field);clear=next;changed=new Set([...changed].filter(x=>x!==field));message=''}
  function numeric(value:string,label:string):number{if(!value.trim()||!Number.isFinite(Number(value)))throw new Error(`${label} must be a finite number`);return Number(value)}
  function locationEdit(current:MetadataResult['location']):MetadataCommand['location']{
    const hasCoordinates=Boolean(latitude.trim()||longitude.trim());
    const lat=hasCoordinates?numeric(latitude,'Latitude'):null;
    const lon=hasCoordinates?numeric(longitude,'Longitude'):null;
    const samePlace=current!==null&&current.latitude===lat&&current.longitude===lon&&current.place===place;
    return {
      latitude:lat,longitude:lon,altitude:altitude.trim()?numeric(altitude,'Altitude'):null,place,country,city,
      placeProvider:samePlace?current.placeProvider:'',placeAttribution:samePlace?current.placeAttribution:'',
    };
  }
  async function save():Promise<void>{
    if(!view||busy)return;busy=true;error='';message='';
    try{
      let minutes:number|null=null;
      if(changed.has('capture_date')&&precision!=='unknown'&&offset.trim()){if(!/^-?\d+$/.test(offset.trim()))throw new Error('Offset must be whole minutes');minutes=numeric(offset,'Offset')}
      const input:MetadataCommand={expectedRevision:view.revision,expectedPolicyRevision:view.policyRevision,description:changed.has('description')?description:null,date:changed.has('capture_date')?{original:original||local,local:precision==='unknown'?'':local,precision,offsetMinutes:precision==='unknown'?null:minutes,zone:precision==='unknown'?'':zone,ambiguity:precision==='unknown'?'':ambiguity}:null,tags:changed.has('tags')?(tags===''?[]:tags.split('\n')):null,rating:changed.has('rating')?numeric(rating,'Rating'):null,location:changed.has('location')?locationEdit(view.location):null,clear:[...clear]};
      const data=await client.library.editMetadata(photo,input);if(mounted){adopt(data);message='Catalog changes saved. Source files and sidecars are unchanged.'}
    }catch(cause){
      fail(cause);
      if(cause instanceof APIError&&cause.status===409){try{const current=await client.library.metadata(photo);if(mounted){comparison=current;onmetadata(current)}}catch(refreshError){fail(refreshError)}}
    }finally{busy=false}
  }
  $effect(()=>ondirty(changed.size+clear.size>0));
  onMount(()=>{mounted=true;void load();return()=>{mounted=false;ondirty(false)}});
</script>
<details data-metadata-editor>
  <summary>Catalog metadata editor and provenance</summary>
  <p>Catalog-only edits. Originals, EXIF, MakerNotes and sidecars are never written. Only changed fields are submitted. Tags: one per line; rating: 0-5; location: decimal degrees and optional altitude in metres.</p>
  {#if error}<p role="alert">{error}</p>{/if}
  {#if error&&!view}<button disabled={busy} onclick={()=>void load()}>Retry photo information</button>{/if}
  {#if message}<p role="status">{message}</p>{/if}
  {#if view}
    <p>Photo revision {view.revision}; timezone policy {view.timezone}, revision {view.policyRevision}. UTC: {view.dateUTC||'No resolved instant'} {view.assumedUTC?'(assumed UTC; source offset unknown)':''}. Source precision: {view.date?.precision??'unknown'}.</p>
    {#if view.dateIssue}<p role="alert">{view.dateIssue}</p>{/if}
    {#if comparison}
      <section aria-label="Metadata revision conflict">
        <h3>Revision conflict: draft preserved</h3>
        <p>Current revision {comparison.revision}, policy {comparison.policyRevision}. Compare current authoritative values before explicitly reapplying your checked changes.</p>
        {#each comparison.fields as field}<p>{field.name}: {field.value||field.issue||'not set'}</p>{/each}
        <button data-reapply-metadata disabled={busy} onclick={()=>{view=comparison;comparison=null;error='';message='Current revision adopted; draft retained. Review and save explicitly.'}}>Use latest revision and keep draft</button>
      </section>
    {/if}
    {#if client.canEdit}<form onsubmit={event=>{event.preventDefault();void save()}}>
      <fieldset disabled={busy}>
        <legend>Catalog overrides</legend>
        <label>Description<textarea bind:value={description} oninput={()=>mark('description')}></textarea></label>
        <fieldset><legend>Capture date</legend>
          <label>Source precision<select bind:value={precision} onchange={()=>mark('capture_date')}>{#each ['unknown','year','month','day','minute','second','subsecond'] as item}<option>{item}</option>{/each}</select></label>
          <label>Local date (ISO; precision must match)<input bind:value={local} disabled={precision==='unknown'} oninput={()=>mark('capture_date')} placeholder="2024-06-15T14:30:00"/></label>
          <label>Original date text (defaults to entered local date)<input bind:value={original} oninput={()=>mark('capture_date')}/></label>
          <label>Explicit UTC offset in minutes<input bind:value={offset} oninput={()=>mark('capture_date')} placeholder="Blank uses source zone / library policy"/></label>
          <label>Source IANA timezone<input bind:value={zone} oninput={()=>mark('capture_date')} placeholder="Use zone OR offset, never both"/></label>
          <label>DST ambiguity<select bind:value={ambiguity} onchange={()=>mark('capture_date')}><option value="">No explicit choice</option><option value="earlier">Earlier instant</option><option value="later">Later instant</option></select></label>
        </fieldset>
        <label>Tags, one per line<textarea bind:value={tags} oninput={()=>mark('tags')}></textarea></label>
        <label>Rating<select bind:value={rating} onchange={()=>mark('rating')}><option value="" disabled>Not set; use reset to remove override</option>{#each [0,1,2,3,4,5] as number}<option value={String(number)}>{number}</option>{/each}</select></label>
        <label>Latitude<input bind:value={latitude} oninput={()=>mark('location')}/></label>
        <label>Longitude<input bind:value={longitude} oninput={()=>mark('location')}/></label>
        <label>Altitude (optional)<input bind:value={altitude} oninput={()=>mark('location')}/></label>
        <label>Place name (manual, optional)<input bind:value={place} maxlength="256" oninput={()=>mark('location')}/></label>
        <label>Country override<input bind:value={country} maxlength="256" placeholder="Blank uses offline GPS inference" oninput={()=>mark('location')}/></label>
        <label>City override<input bind:value={city} maxlength="256" placeholder="Blank uses offline GPS inference" oninput={()=>mark('location')}/></label>
        {#each ['capture_date','tags','rating','location'] as field}
          <label><input type="checkbox" checked={clear.has(field)} onchange={event=>reset(field,event.currentTarget.checked)}/> Reset {field} override to source (history retained)</label>
        {/each}
        <p>Changed: {[...changed,...clear].join(', ')||'none'}.</p>
        <button data-save-metadata disabled={changed.size+clear.size===0||comparison!==null}><Icon name="save"/>Save catalog metadata</button>
        <button data-reload-metadata type="button" onclick={()=>void load()}><Icon name="refresh"/>Discard draft and reload current</button>
      </fieldset>
    </form>{/if}
    {#each view.fields as field}
      <details>
        <summary>{field.name} provenance / history{field.issue?' — review required':''}</summary>
        <p>Effective value: {field.value||'not selected'}. Source: {field.sourceKind} {field.sourceRef} {field.sourceRevision}. Confidence: {field.confidence??'not assigned'}.</p>
        {#if field.issue}<p role="alert">{field.issue}</p>{/if}
        {#each field.conflicts as entry}<p>Competing {entry.sourceKind} {entry.sourceRef}: {entry.value}</p>{/each}
        {#each field.history as entry}<p>{entry.createdAt} · {entry.sourceKind} {entry.sourceRef} revision {entry.sourceRevision} ·         {entry.accepted?'accepted':'historical/reset'} · confidence {entry.confidence??'not assigned'} · version {entry.version||'photo'}, representation {entry.representation||'all'}: {entry.value}</p>{/each}
        {#if field.historyMore}<p>Latest 20 history entries shown; older provenance is retained in the catalog.</p>{/if}
      </details>
    {/each}
  {:else if busy}<p role="status">Loading metadata...</p>{:else}<button onclick={()=>void load()}>Retry metadata</button>{/if}
</details>
