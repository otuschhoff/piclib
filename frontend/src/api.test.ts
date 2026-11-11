import { afterEach, describe, expect, it, vi } from 'vitest';
import { request, sessionFrom, stateFrom } from './api';

afterEach(() => vi.unstubAllGlobals());

describe('typed API contract validation', () => {
  it('rejects invalid roles, malformed state, and imprecise counters', () => {
    expect(() => sessionFrom(null)).toThrow();
    expect(() => sessionFrom({ role: 'admin', csrf: 'x', smoke: false })).toThrow();
    expect(() => stateFrom({ revision: 1.5 })).toThrow();
    expect(() => stateFrom({ revision: Number.MAX_SAFE_INTEGER + 1 })).toThrow();
    expect(() => stateFrom({ revision: 1, checks: 0, closeRequested: false, browser: {} })).toThrow();
  });
  it('decodes an authenticated desktop session', () => {
    expect(sessionFrom({ role: 'desktop', csrf: 'token', smoke: false })).toEqual({
      role: 'desktop', csrf: 'token', smoke: false,
    });
  });
  it('distinguishes expired desktop sessions from browser pairing', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(
      JSON.stringify({ error: 'quit and reopen Piclib' }),
      { status: 401, headers: { 'X-Piclib-Host': 'desktop', 'Content-Type': 'application/json' } },
    )));
    await expect(request('session')).rejects.toMatchObject({
      status: 401, host: 'desktop', message: 'quit and reopen Piclib',
    });
  });
});
