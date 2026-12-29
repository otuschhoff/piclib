import {describe,it,expect} from 'vitest';
import {render} from 'svelte/server';
import DateRangeScrubber from './DateRangeScrubber.svelte';
import TimeScrubber from './TimeScrubber.svelte';
import {
  buildRangeScale,
  buildScrubberTimeline,
  dateToRangeIndex,
  formatYearMonth,
  monthEndDate,
  monthStartDate,
  scrubberSegmentAtIndex,
  scrubberSegmentAtRatio,
  scrubberTargetIndex,
} from './timelineScrubber';

describe('timelineScrubber math', () => {
  const sampleGroups = [
    {key: '2022-03', count: 10, latitude: 0, longitude: 0},
    {key: '2023-06', count: 20, latitude: 0, longitude: 0},
    {key: '2024-02', count: 30, latitude: 0, longitude: 0},
    {key: '2024-11', count: 40, latitude: 0, longitude: 0},
    {key: 'unknown', count: 5, latitude: 0, longitude: 0},
  ];

  it('formats year-months and computes leap-year-safe month start/end dates', () => {
    expect(formatYearMonth('2024-02')).toBe('Feb 2024');
    expect(formatYearMonth('unknown')).toBe('Undated');
    expect(formatYearMonth('partial:2020')).toBe('2020');
    expect(monthStartDate('2024-02')).toBe('2024-02-01');
    expect(monthEndDate('2024-02')).toBe('2024-02-29');
    expect(monthEndDate('2025-02')).toBe('2025-02-28');
    expect(monthEndDate('2026-03')).toBe('2026-03-31');
  });

  it('builds descending and ascending scrubber timelines matching SQL date_key ordering', () => {
    const desc = buildScrubberTimeline(sampleGroups, 'desc');
    expect(desc.totalCount).toBe(105);
    expect(desc.segments.map((s) => s.key)).toEqual(['2024-11', '2024-02', '2023-06', '2022-03', 'unknown']);
    expect(desc.yearMarks.map((y) => y.year)).toEqual(['2024', '2023', '2022']);
    expect(scrubberSegmentAtIndex(desc, 0)?.key).toBe('2024-11');
    expect(scrubberSegmentAtIndex(desc, 45)?.key).toBe('2024-02');
    expect(scrubberSegmentAtRatio(desc, 0.99)?.key).toBe('unknown');
    expect(scrubberTargetIndex(desc, 0.5, 105)).toBe(52);

    const asc = buildScrubberTimeline(sampleGroups, 'asc');
    expect(asc.segments.map((s) => s.key)).toEqual(['unknown', '2022-03', '2023-06', '2024-02', '2024-11']);
  });

  it('filters scrubber timeline in memory when a date range is active', () => {
    const narrowed = buildScrubberTimeline(sampleGroups, 'desc', '2023-01-01', '2024-06-30');
    expect(narrowed.segments.map((s) => s.key)).toEqual(['2024-02', '2023-06']);
    expect(narrowed.totalCount).toBe(50);
  });

  it('builds a continuous chronological month scale with year/month ticks and maps dates bidirectionally', () => {
    const scale = buildRangeScale(sampleGroups);
    expect(scale.months[0]?.ym).toBe('2022-03');
    expect(scale.months.at(-1)?.ym).toBe('2024-11');
    expect(scale.months).toHaveLength(33);
    expect(scale.maxCount).toBe(40);
    expect(scale.yearMarks.map((y) => y.year)).toEqual([2022, 2023, 2024]);
    expect(dateToRangeIndex(scale, '', 'start')).toBe(0);
    expect(dateToRangeIndex(scale, '', 'end')).toBe(32);
    expect(dateToRangeIndex(scale, '2024-02-15', 'start')).toBe(23);
    expect(dateToRangeIndex(scale, '2020-01-01', 'start')).toBe(0);
    expect(dateToRangeIndex(scale, '2026-12-31', 'end')).toBe(32);
  });

  it('renders right-edge TimeScrubber and minimalist dual-thumb DateRangeScrubber with exact date trigger', () => {
    const scrubberBody = render(TimeScrubber, {
      props: {groups: sampleGroups, total: 105, currentIndex: 0, direction: 'desc', sort: 'date', onjump: () => {}},
    }).body;
    expect(scrubberBody).toContain('data-time-scrubber');
    expect(scrubberBody).toContain('2024');
    expect(scrubberBody).toContain('2022');

    const rangeBody = render(DateRangeScrubber, {
      props: {groups: sampleGroups, dateFrom: '2023-06-01', dateTo: '2024-02-29', onchange: () => {}},
    }).body;
    expect(rangeBody).toContain('data-date-range-scrubber');
    expect(rangeBody).toContain('data-date-thumb="start"');
    expect(rangeBody).toContain('data-date-thumb="end"');
    expect(rangeBody).toContain('data-open-exact-date-picker');
    expect(rangeBody).toContain('Jun 2023 – Feb 2024');
  });
});
