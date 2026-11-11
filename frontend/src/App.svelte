<script lang="ts">
  const views = ['Grid', 'Timeline', 'List', 'Map', 'People', 'Folders', 'Compare'];
</script>

<svelte:head>
  <meta name="description" content="Piclib personal photo library" />
</svelte:head>

<header class="application-bar">
  <h1>Piclib</h1>
  <label>
    <span>Global search</span>
    <input type="search" placeholder="Search will be available in a later phase" disabled />
  </label>
</header>

<nav aria-label="Library views">
  {#each views as view}
    <button type="button" disabled title="Not implemented in Phase 00">{view}</button>
  {/each}
</nav>

<main>
  <section aria-labelledby="bootstrap-heading">
    <p class="eyebrow">Phase 00 / Project bootstrap</p>
    <h2 id="bootstrap-heading">A foundation for your photo library</h2>
    <p>The Go, Wails, and Svelte application is ready for development.</p>
    <p>No photos have been read or changed. Scanning, imports, and server modes are not implemented yet.</p>
  </section>
</main>
