import {describe,expect,it} from 'vitest';
import {estimateRemaining,formatDuration} from './format';

describe('operation progress time remaining',()=>{
  it('formats durations across seconds, minutes, and hours',()=>{
    expect(formatDuration(0.2)).toBe('< 1s');
    expect(formatDuration(42)).toBe('42s');
    expect(formatDuration(135)).toBe('2m 15s');
    expect(formatDuration(120)).toBe('2m');
    expect(formatDuration(3600)).toBe('1h');
    expect(formatDuration(5400)).toBe('1h 30m');
  });

  it('estimates remaining time and throughput rate for active moves',()=>{
    const start=Date.parse('2026-12-22T12:00:00Z');
    const slow=estimateRemaining(10,7000,start,start+10_000);
    expect(slow?.label).toBe('~1h 56m remaining (1.0/s)');
    const fast=estimateRemaining(500,7000,start,start+10_000);
    expect(fast?.label).toBe('~2m 10s remaining (50/s)');
  });

  it('returns null before progress or once complete',()=>{
    const start=Date.parse('2026-12-22T12:00:00Z');
    expect(estimateRemaining(0,7000,start,start+5_000)).toBeNull();
    expect(estimateRemaining(7000,7000,start,start+5_000)).toBeNull();
    expect(estimateRemaining(5,7000,start,start+200)).toBeNull();
    expect(estimateRemaining(5,7000,Number.NaN,start+5_000)).toBeNull();
  });
});
