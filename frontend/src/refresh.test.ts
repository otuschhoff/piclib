import { afterEach, expect, it, vi } from 'vitest';
import { createRefresh } from './refresh';

afterEach(() => vi.useRealTimers());

it('coalesces a burst and keeps just one follow-up during a running refresh', async () => {
  let finish: (() => void) | undefined;
  const work = vi.fn().mockImplementationOnce(() => new Promise<void>(resolve => { finish = resolve; })).mockResolvedValue(undefined);
  const errors = vi.fn();
  const refresh = createRefresh(work, errors);
  const pending = refresh.request();
  for (let i = 0; i < 100; i++) void refresh.request();
  await Promise.resolve();
  expect(work).toHaveBeenCalledTimes(1);
  for (let i = 0; i < 100; i++) expect(refresh.request()).toBe(pending);
  finish?.();
  await pending;
  expect(work).toHaveBeenCalledTimes(2);
  expect(errors).not.toHaveBeenCalled();
});

it('does no idle work and batches only after invalidation', async () => {
  vi.useFakeTimers();
  const work = vi.fn().mockResolvedValue(undefined);
  const refresh = createRefresh(work, vi.fn(), 50);
  await vi.advanceTimersByTimeAsync(60_000);
  expect(work).not.toHaveBeenCalled();
  const pending = refresh.request();
  await vi.advanceTimersByTimeAsync(25);
  void refresh.request();
  await vi.advanceTimersByTimeAsync(25);
  await pending;
  expect(work).toHaveBeenCalledTimes(1);
  expect(vi.getTimerCount()).toBe(0);
});

it('reports failures and allows explicit recovery without an automatic retry loop', async () => {
  const cause = new Error('unavailable');
  const work = vi.fn().mockRejectedValueOnce(cause).mockResolvedValue(undefined);
  const errors = vi.fn();
  const refresh = createRefresh(work, errors);
  await refresh.request();
  expect(errors).toHaveBeenCalledExactlyOnceWith(cause);
  expect(work).toHaveBeenCalledTimes(1);
  await refresh.request();
  expect(work).toHaveBeenCalledTimes(2);
});

it('disposes delayed and pending follow-up work', async () => {
  vi.useFakeTimers();
  const work = vi.fn().mockResolvedValue(undefined);
  const refresh = createRefresh(work, vi.fn(), 50);
  const pending = refresh.request();
  await Promise.resolve();
  refresh.dispose();
  await pending;
  await refresh.request();
  expect(work).not.toHaveBeenCalled();
  expect(vi.getTimerCount()).toBe(0);
});

it('drops dirty follow-up work when disposed during an active request', async () => {
  let finish: (() => void) | undefined;
  const work = vi.fn().mockImplementation(() => new Promise<void>(resolve => { finish = resolve; }));
  const refresh = createRefresh(work, vi.fn());
  const pending = refresh.request();
  await Promise.resolve();
  void refresh.request();
  refresh.dispose();
  finish?.();
  await pending;
  expect(work).toHaveBeenCalledTimes(1);
});
