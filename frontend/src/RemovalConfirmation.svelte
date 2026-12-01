<script lang="ts">
  import {onMount} from 'svelte';
  import Icon from './Icon.svelte';

  let {label,detail,busy,onconfirm,oncancel}:{
    label:string;detail:string;busy:boolean;onconfirm:()=>void;oncancel:()=>void;
  }=$props();
  const descriptionId=$props.id();
  let cancel:HTMLButtonElement;
  onMount(()=>cancel.focus());
</script>

<div role="group" aria-label={`${label} confirmation`} aria-describedby={descriptionId} data-removal-confirmation>
  <p id={descriptionId}>{detail}</p>
  <button type="button" disabled={busy} onclick={oncancel} bind:this={cancel} data-cancel-removal>Cancel</button>
  <button type="button" disabled={busy} onclick={onconfirm} data-confirm-removal><Icon name="trash"/>{label}</button>
</div>
