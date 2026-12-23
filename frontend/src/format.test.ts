import {describe,expect,it} from 'vitest';
import {estimateBytesRemaining,estimateRemaining,formatDuration} from './format';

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

  it('estimates remaining time and throughput in bytes/sec for Drive sync plans',()=>{
    const start=Date.parse('2026-12-23T14:00:00Z');
    const mid=estimateBytesRemaining(String(50*1024*1024),String(250*1024*1024),start,start+10_000,0);
    expect(mid?.percent).toBe(20);
    expect(mid?.label).toBe('~40s remaining (5.00 MiB/s)');
    // Resumed baseline accounts for bytes already processed before observation started.
    const resumed=estimateBytesRemaining(String(150*1024*1024),String(250*1024*1024),start,start+10_000,100*1024*1024);
    expect(resumed?.percent).toBe(60);
    expect(resumed?.label).toBe('~20s remaining (5.00 MiB/s)');
    expect(estimateBytesRemaining('0','1024',start,start+5_000)).toBeNull();
    expect(estimateBytesRemaining('1024','1024',start,start+5_000)).toBeNull();
  });
});
