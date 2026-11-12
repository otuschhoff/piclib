import { render } from 'svelte/server';
import { describe, expect, it } from 'vitest';
import App from './App.svelte';

describe('bootstrap interface', () => {
  it('renders the application and accurately states its scope', () => {
    const { body } = render(App);
    expect(body).toContain('<h1>Piclib</h1>');
    expect(body).toContain('Sources are accessed only by explicitly authorized read-only jobs; no source files are changed.');
    expect(body).not.toContain('No photos have been read or changed.');
    expect(body).toContain('production photo browsing are not implemented yet.');
    expect(body).toContain('durable catalog and authenticated API are available');
  });

  it('exposes top search and view navigation without fake working controls', () => {
    const { body } = render(App);
    expect(body).toContain('Global search');
    expect(body).toContain('aria-label="Library views"');
    for (const view of ['Grid', 'Timeline', 'List', 'Map', 'People', 'Folders', 'Compare']) {
      expect(body).toContain(`>${view}</button>`);
    }
    expect(body.match(/<button[^>]*disabled/g)).toHaveLength(7);
    expect(body).toMatch(/<input[^>]*type="search"[^>]*disabled/);
  });
});
