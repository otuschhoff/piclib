import { render } from 'svelte/server';
import { describe, expect, it } from 'vitest';
import App from './App.svelte';

describe('bootstrap interface', () => {
  it('renders the application and accurately states its scope', () => {
    const { body } = render(App);
    expect(body).toContain('<h1>Piclib</h1>');
    expect(body).toContain('Scanning adds photos without moving originals.');
    expect(body).not.toContain('No photos have been read or changed.');
    expect(body).toContain('Importing copies, metadata writes and browser access require their separate permissions and approvals.');
    expect(body).not.toContain('Imports, uploads and source editing are not implemented');
  });

  it('presents connection context instead of obsolete future-feature controls before sign-in', () => {
    const { body } = render(App);
    expect(body).toContain('Welcome to Piclib');
    expect(body).toContain('class="authentication"');
    expect(body).not.toContain('available in a later phase');
    expect(body).not.toContain('Photo views are not implemented');
    expect(body).not.toContain('aria-label="Library views"');
  });
});
