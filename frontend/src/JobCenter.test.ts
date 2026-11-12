import { render } from 'svelte/server';
import { describe, expect, it } from 'vitest';
import { Client } from './api';
import JobCenter from './JobCenter.svelte';

describe('job center authorization and scope', () => {
  const client = new Client({ role: 'browser', csrf: 'fixture', smoke: false });
  it('renders honest read-only scope and never offers browser root authorization', () => {
    const { body } = render(JobCenter, { props: { client, revision: 1, desktop: false, onfailure: () => {} } });
    expect(body).toContain('Job center');
    expect(body).toContain('No directory scanning, source edits, imports, or deletion');
    expect(body).toContain('an interrupted file is reread from its beginning');
    expect(body).not.toContain('>Authorize directory</button>');
    expect(body).toContain('Browser requests cannot choose arbitrary server paths');
  });
  it('offers explicit authorization only to the native host', () => {
    const { body } = render(JobCenter, { props: { client, revision: 1, desktop: true, onfailure: () => {} } });
    expect(body).toContain('>Authorize directory</button>');
    expect(body).toContain('Only local directories are currently supported');
  });
});
