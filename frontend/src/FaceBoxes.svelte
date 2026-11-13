<svelte:options namespace="svg"/>
<script lang="ts">
  import type {FaceDTO,FaceContextDTO} from './contracts';
  import {faceMatchesContext} from './faceAI';
  let {faces,context,selectedID=''}:{faces:FaceDTO[];context:FaceContextDTO|null;selectedID?:string}=$props();
  const overlay=$derived(faces.filter(face=>faceMatchesContext(face,context)));
</script>
{#each overlay as face(face.id)}
  <rect x={face.x} y={face.y} width={face.w} height={face.h}
    fill={face.id===selectedID?'#ffd16644':'none'} stroke="#52d9b8"
    stroke-width={face.id===selectedID?'.009':'.004'} stroke-dasharray={face.id===selectedID?'.015 .006':undefined}
    data-selected={face.id===selectedID?'true':undefined} role="img" aria-label={`${face.id===selectedID?'Inspected face':'Face'} ${face.id}`}>
    <title>{`${face.id===selectedID?'Inspected face':'Face'} ${face.id} — x ${face.x}, y ${face.y}, width ${face.w}, height ${face.h}`}</title>
  </rect>
{/each}
