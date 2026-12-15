import { describe, expect, it } from 'vitest';
import { explainOperationError } from './operationErrors';

describe('operation error guidance', () => {
  it('translates source_changed into a rescan recommendation', () => {
    const g = explainOperationError('item 1 (a.jpg -> b.jpg): source_changed');
    expect(g.title).toContain('changed on disk');
    expect(g.action).toBe('rescan');
  });

  it('translates permission denied into a permissions/clone hint', () => {
    const g = explainOperationError('openat .piclib-recovery: permission denied');
    expect(g.title).toContain('permissions');
    expect(g.hint).toContain('Clone / copy');
  });

  it('translates conflict/revision errors into a refresh hint', () => {
    const g = explainOperationError('catalog revision conflict');
    expect(g.action).toBe('refresh');
    expect(g.hint).toContain('fresh preview');
  });

  it('provides a safe fallback for unknown errors', () => {
    const g = explainOperationError('unexpected io fault');
    expect(g.title).toBe('Operation needs review');
    expect(g.raw).toBe('unexpected io fault');
  });
});
