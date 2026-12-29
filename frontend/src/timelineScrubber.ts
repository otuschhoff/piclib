import type {ViewGroupDTO} from './contracts';

const MONTH_SHORT = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'] as const;
const YM_RE = /^(\d{4})-(\d{2})$/;
const PARTIAL_YEAR_RE = /^partial:(\d{4})$/;

export interface ScrubberSegment {
  key: string;
  label: string;
  year: string;
  count: number;
  startIndex: number;
  endIndex: number;
  startRatio: number;
  endRatio: number;
}

export interface ScrubberYearMark {
  year: string;
  ratio: number;
  startIndex: number;
}

export interface ScrubberTimeline {
  segments: ScrubberSegment[];
  yearMarks: ScrubberYearMark[];
  totalCount: number;
}

export interface RangeMonthSlot {
  ym: string;
  year: number;
  month: number; // 1..12
  label: string;
  count: number;
  ratio: number; // 0..1
}

export interface RangeYearMark {
  year: number;
  index: number;
  ratio: number;
  showLabel: boolean;
}

export interface RangeScale {
  months: RangeMonthSlot[];
  yearMarks: RangeYearMark[];
  maxCount: number;
}

export function formatYearMonth(ym: string): string {
  const m = YM_RE.exec(ym);
  if (!m) {
    if (ym === 'unknown') return 'Undated';
    const p = PARTIAL_YEAR_RE.exec(ym);
    if (p) return p[1]!;
    return ym;
  }
  const monthIdx = Number(m[2]) - 1;
  const mon = MONTH_SHORT[monthIdx] ?? m[2];
  return `${mon} ${m[1]}`;
}

export function monthStartDate(ym: string): string {
  return YM_RE.test(ym) ? `${ym}-01` : '';
}

export function monthEndDate(ym: string): string {
  const m = YM_RE.exec(ym);
  if (!m) return '';
  const year = Number(m[1]);
  const month = Number(m[2]);
  const lastDay = new Date(Date.UTC(year, month, 0)).getUTCDate();
  return `${m[1]}-${m[2]}-${String(lastDay).padStart(2, '0')}`;
}

function normalizeMonthKey(raw: string): {sortKey: string; displayKey: string; year: string; dated: boolean} {
  if (YM_RE.test(raw)) {
    return {sortKey: raw, displayKey: raw, year: raw.slice(0, 4), dated: true};
  }
  const partial = PARTIAL_YEAR_RE.exec(raw);
  if (partial) {
    return {sortKey: `${partial[1]}-00`, displayKey: partial[1]!, year: partial[1]!, dated: true};
  }
  if (/^\d{4}$/.test(raw)) {
    return {sortKey: `${raw}-00`, displayKey: raw, year: raw, dated: true};
  }
  return {sortKey: '', displayKey: 'unknown', year: 'Undated', dated: false};
}

// Filters month groups to an optional [dateFrom, dateTo] YYYY-MM-DD window and
// builds proportional scroll segments matching Browse()'s SQL sort order.
export function buildScrubberTimeline(
  groups: ViewGroupDTO[],
  direction: 'asc' | 'desc',
  dateFrom = '',
  dateTo = '',
  maxYearLabels = 14,
): ScrubberTimeline {
  const fromYM = dateFrom ? dateFrom.slice(0, 7) : '';
  const toYM = dateTo ? dateTo.slice(0, 7) : '';
  const hasDateFilter = Boolean(fromYM || toYM);

  const items: {sortKey: string; key: string; year: string; dated: boolean; count: number}[] = [];
  for (const g of groups) {
    if (g.count <= 0) continue;
    const norm = normalizeMonthKey(g.key);
    if (!norm.dated) {
      if (hasDateFilter) continue;
      items.push({sortKey: '', key: 'unknown', year: 'Undated', dated: false, count: g.count});
      continue;
    }
    const ymCompare = YM_RE.test(norm.displayKey) ? norm.displayKey : `${norm.year}-01`;
    if (fromYM && ymCompare < fromYM && !(norm.year === fromYM.slice(0, 4) && !YM_RE.test(norm.displayKey))) continue;
    if (toYM && ymCompare > toYM) continue;
    items.push({sortKey: norm.sortKey, key: norm.displayKey, year: norm.year, dated: true, count: g.count});
  }

  // Match catalog Browse() ordering on date_key (empty string '' sorts before dated keys in ASC, after in DESC).
  items.sort((a, b) => {
    if (a.dated !== b.dated) {
      if (direction === 'desc') return a.dated ? -1 : 1;
      return a.dated ? 1 : -1;
    }
    const cmp = a.sortKey.localeCompare(b.sortKey);
    return direction === 'desc' ? -cmp : cmp;
  });

  const totalCount = items.reduce((sum, item) => sum + item.count, 0);
  if (totalCount <= 0) {
    return {segments: [], yearMarks: [], totalCount: 0};
  }

  const segments: ScrubberSegment[] = [];
  const rawYears: ScrubberYearMark[] = [];
  const seenYears = new Set<string>();
  let cursor = 0;

  for (const item of items) {
    const startIndex = cursor;
    const endIndex = cursor + item.count - 1;
    const startRatio = startIndex / totalCount;
    const endRatio = (cursor + item.count) / totalCount;
    segments.push({
      key: item.key,
      label: formatYearMonth(item.key),
      year: item.year,
      count: item.count,
      startIndex,
      endIndex,
      startRatio,
      endRatio,
    });
    if (item.dated && !seenYears.has(item.year)) {
      seenYears.add(item.year);
      rawYears.push({year: item.year, ratio: startRatio, startIndex});
    }
    cursor += item.count;
  }

  // Thin year marks vertically so labels never overlap when a library spans 15+ years.
  const minGap = rawYears.length > 1 ? 1 / Math.max(4, maxYearLabels) : 0;
  const yearMarks: ScrubberYearMark[] = [];
  for (let i = 0; i < rawYears.length; i++) {
    const mark = rawYears[i]!;
    const prev = yearMarks.at(-1);
    const isLast = i === rawYears.length - 1;
    if (!prev || mark.ratio - prev.ratio >= minGap) {
      yearMarks.push(mark);
    } else if (isLast && yearMarks.length > 1) {
      // Prefer showing the final year if it's close to the bottom.
      if (1 - prev.ratio >= minGap * 0.7) {
        yearMarks[yearMarks.length - 1] = mark;
      }
    }
  }

  return {segments, yearMarks, totalCount};
}

export function scrubberSegmentAtRatio(timeline: ScrubberTimeline, ratio: number): ScrubberSegment | null {
  if (!timeline.segments.length) return null;
  const clamped = Math.max(0, Math.min(1, ratio));
  for (const seg of timeline.segments) {
    if (clamped <= seg.endRatio) return seg;
  }
  return timeline.segments.at(-1) ?? null;
}

export function scrubberTargetIndex(timeline: ScrubberTimeline, ratio: number, gridTotal: number): number {
  const effectiveTotal = Math.max(gridTotal, timeline.totalCount);
  if (effectiveTotal <= 1) return 0;
  const clamped = Math.max(0, Math.min(1, ratio));
  return Math.max(0, Math.min(effectiveTotal - 1, Math.round(clamped * (effectiveTotal - 1))));
}

export function scrubberSegmentAtIndex(timeline: ScrubberTimeline, photoIndex: number): ScrubberSegment | null {
  if (!timeline.segments.length) return null;
  const idx = Math.max(0, photoIndex);
  for (const seg of timeline.segments) {
    if (idx <= seg.endIndex) return seg;
  }
  return timeline.segments.at(-1) ?? null;
}

// Builds a continuous chronological month scale (minYear-minMonth .. maxYear-maxMonth)
// for the minimalist dual-thumb date range scrubber.
export function buildRangeScale(groups: ViewGroupDTO[], maxVisibleLabels = 6): RangeScale {
  const counts = new Map<string, number>();
  let minY = Infinity, minM = 12, maxY = -Infinity, maxM = 1;
  for (const g of groups) {
    if (g.count <= 0) continue;
    const m = YM_RE.exec(g.key);
    if (!m) continue;
    const y = Number(m[1]);
    const mo = Number(m[2]);
    if (y < 1900 || y > 2100 || mo < 1 || mo > 12) continue;
    counts.set(g.key, (counts.get(g.key) ?? 0) + g.count);
    if (y < minY || (y === minY && mo < minM)) {
      minY = y;
      minM = mo;
    }
    if (y > maxY || (y === maxY && mo > maxM)) {
      maxY = y;
      maxM = mo;
    }
  }
  if (!Number.isFinite(minY) || !Number.isFinite(maxY)) {
    return {months: [], yearMarks: [], maxCount: 0};
  }
  // Cap span to at most 1200 months (100 years) defensively.
  const totalMonths = Math.min(1200, (maxY - minY) * 12 + (maxM - minM) + 1);
  const months: RangeMonthSlot[] = [];
  let maxCount = 0;
  for (let i = 0; i < totalMonths; i++) {
    const absM = minY * 12 + (minM - 1) + i;
    const year = Math.floor(absM / 12);
    const month = (absM % 12) + 1;
    const ym = `${String(year).padStart(4, '0')}-${String(month).padStart(2, '0')}`;
    const count = counts.get(ym) ?? 0;
    if (count > maxCount) maxCount = count;
    months.push({
      ym,
      year,
      month,
      label: formatYearMonth(ym),
      count,
      ratio: totalMonths > 1 ? i / (totalMonths - 1) : 0,
    });
  }

  const allYears: {year: number; index: number; ratio: number}[] = [];
  const seen = new Set<number>();
  for (let i = 0; i < months.length; i++) {
    const slot = months[i]!;
    if (!seen.has(slot.year) && (slot.month === 1 || i === 0)) {
      seen.add(slot.year);
      allYears.push({year: slot.year, index: i, ratio: slot.ratio});
    }
  }
  const labelBudget = Math.max(2, maxVisibleLabels);
  const step = Math.max(1, Math.ceil(allYears.length / labelBudget));
  const yearMarks: RangeYearMark[] = allYears.map((y, idx) => ({
    ...y,
    showLabel: idx === 0 || idx === allYears.length - 1 || idx % step === 0,
  }));
  // Avoid collision between the penultimate label and the last label.
  const minEndGap = Math.min(0.18, 0.85 / labelBudget);
  if (yearMarks.length >= 2) {
    const last = yearMarks[yearMarks.length - 1]!;
    for (let i = yearMarks.length - 2; i >= 0; i--) {
      const m = yearMarks[i]!;
      if (m.showLabel && last.ratio - m.ratio < minEndGap) {
        m.showLabel = false;
      }
      if (m.showLabel) break;
    }
  }
  return {months, yearMarks, maxCount};
}

export function dateToRangeIndex(scale: RangeScale, isoDate: string, bound: 'start' | 'end'): number {
  const maxIdx = Math.max(0, scale.months.length - 1);
  if (!scale.months.length) return 0;
  if (!isoDate || isoDate.length < 7) return bound === 'start' ? 0 : maxIdx;
  const ym = isoDate.slice(0, 7);
  if (ym <= scale.months[0]!.ym) return 0;
  if (ym >= scale.months[maxIdx]!.ym) return maxIdx;
  for (let i = 0; i < scale.months.length; i++) {
    if (scale.months[i]!.ym >= ym) return i;
  }
  return maxIdx;
}
