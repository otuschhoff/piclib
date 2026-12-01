<script lang="ts">
  import type {Client} from './api';
  import SidebarSection from './SidebarSection.svelte';

  type Selection = {country:string;city:string;placeName:string};
  let {client,revision,selection,onchange}:{client:Client;revision:number;selection:Selection;onchange:(selection:Selection)=>void}=$props();
  let open=$state(false),loading=$state(false),error=$state(''),retry=$state(0);
  let options=$state({countries:[] as string[],cities:[] as string[],places:[] as string[]});
  $effect(()=>{
    void revision;void retry;void client.principalId;void client.accessRole;
    if(!open)return;
    const {country,city}=selection;
    let active=true;
    loading=true;error='';options={countries:[],cities:[],places:[]};
    void client.library.placeChoices(country,city).then(data=>{
      if(active)options=data;
    }).catch(cause=>{
      if(active)error=cause instanceof Error?cause.message:String(cause);
    }).finally(()=>{if(active)loading=false});
    return ()=>{active=false};
  });
</script>

<SidebarSection title="Places" icon="map" bind:open>
  {#if open}
    <p>Filter by country, city or a named place from your catalog. GPS suggestions are offline and may be approximate.</p>
    <label>Country
      <select aria-label="Country" value={selection.country} disabled={loading||!!error} onchange={event=>onchange({country:event.currentTarget.value,city:'',placeName:''})}>
        <option value="">All countries</option>
        {#each new Set([...options.countries,...(selection.country?[selection.country]:[])]) as country(country)}
          <option value={country}>{country}</option>
        {/each}
      </select>
    </label>
    <label>City
      <select aria-label="City" value={selection.city} disabled={loading||!!error} onchange={event=>onchange({...selection,city:event.currentTarget.value,placeName:''})}>
        <option value="">All cities</option>
        {#each new Set([...options.cities,...(selection.city?[selection.city]:[])]) as city(city)}
          <option value={city}>{city}</option>
        {/each}
      </select>
    </label>
    <label>Place
      <select aria-label="Place" value={selection.placeName} disabled={loading||!!error} onchange={event=>onchange({...selection,placeName:event.currentTarget.value})}>
        <option value="">All named places</option>
        {#each new Set([...options.places,...(selection.placeName?[selection.placeName]:[])]) as place(place)}
          <option value={place}>{place}</option>
        {/each}
      </select>
    </label>
    {#if loading}<p role="status">Loading places…</p>
    {:else if error}<p role="alert">{error}</p><button onclick={()=>retry++}>Retry places</button>
    {:else if !options.countries.length&&!options.cities.length&&!options.places.length}<p>No matching places in the catalog.</p>{/if}
    {#if selection.country||selection.city||selection.placeName}
      <button onclick={()=>onchange({country:'',city:'',placeName:''})}>Clear places</button>
    {/if}
  {/if}
</SidebarSection>

<style>
  label { display:grid;gap:4px;margin:6px 0 }
  select { min-width:0;width:100% }
  p { color:var(--muted);margin:6px 0 }
</style>
