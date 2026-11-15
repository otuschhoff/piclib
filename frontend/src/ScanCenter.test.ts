import { render } from 'svelte/server';
import { describe, expect, it } from 'vitest';
import { Client } from './api';
import ScanCenter from './ScanCenter.svelte';
import SourceDetails from './SourceDetails.svelte';

describe('reference scanning scope', () => {
  const client = new Client({ role: 'browser', csrf: 'fixture', smoke: false, expiresAt: '1797163200' });
  it('states read-only and conservative reconciliation behavior', () => {
    const { body } = render(ScanCenter, { props: { client, revision: 1, onfailure: () => {} } });
    expect(body).toContain('No source bytes or names are changed');
    expect(body).toContain('Apple packages are detected and excluded');
    expect(body).toContain('incomplete traversal never triggers missing-file cleanup');
    expect(body).toContain('Scan reference source');
    expect(body).not.toContain('Authorize directory');
  });
  it('does not request original or thumbnail bytes before opening details', () => {
    const { body } = render(SourceDetails, { props: { client, photo: '1', revision: 1, onfailure: () => {} } });
    expect(body).toContain('Source details &amp; original files');
    expect(body).not.toContain('<img');
    expect(body).not.toContain('/original');
  });
});
