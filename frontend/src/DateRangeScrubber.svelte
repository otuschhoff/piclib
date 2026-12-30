<script lang="ts">
  import type {ViewGroupDTO} from './contracts';
  import {validDateRange} from './browseFilters';
  import {buildRangeScale,dateToRangeIndex,monthEndDate,monthStartDate,type RangeScale} from './timelineScrubber';

  let {
    groups,
    dateFrom = '',
    dateTo = '',
    onchange,
  }: {
    groups: ViewGroupDTO[];
    dateFrom?: string;
    dateTo?: string;
    onchange: (from: string, to: string) => void;
  } = $props();

  let trackEl = $state<HTMLDivElement | null>(null);
  let trackWidth = $state(0);
  let pickerOpen = $state(false);
  let exactFrom = $state('');
  let exactTo = $state('');
  let exactError = $state('');
  let activeThumb = $state<'start' | 'end' | null>(null);
  let draftStart = $state(0);
  let draftEnd = $state(0);
  let dragScale = $state.raw<RangeScale | null>(null);

  const maxYearLabels = $derived(trackWidth > 0 ? Math.max(4, Math.floor(trackWidth / 44)) : 6);
  const liveScale = $derived(buildRangeScale(groups, maxYearLabels));
  const scale = $derived(activeThumb && dragScale ? dragScale : liveScale);
  const showMonthTicks = $derived(trackWidth > 0 ? scale.months.length <= Math.max(60, Math.floor(trackWidth / 3)) : scale.months.length <= 180);
  const maxIdx = $derived(Math.max(0, scale.months.length - 1));
  const propStartIdx = $derived(dateToRangeIndex(scale, dateFrom, 'start'));
  const propEndIdx = $derived(dateToRangeIndex(scale, dateTo, 'end'));
  const startIdx = $derived(activeThumb ? Math.max(0, Math.min(maxIdx, draftStart)) : propStartIdx);
  const endIdx = $derived(activeThumb ? Math.max(startIdx, Math.min(maxIdx, draftEnd)) : Math.max(propStartIdx, propEndIdx));
  const startPct = $derived(maxIdx > 0 ? (startIdx / maxIdx) * 100 : 0);
  const endPct = $derived(maxIdx > 0 ? (endIdx / maxIdx) * 100 : 100);
  const hasRange = $derived(Boolean(dateFrom || dateTo));

  const rangeLabel = $derived.by(() => {
    if (activeThumb && scale.months.length) {
      const a = scale.months[startIdx]?.label ?? '';
      const b = scale.months[endIdx]?.label ?? '';
      return a === b ? a : `${a} – ${b}`;
    }
    if (!dateFrom && !dateTo) return 'All dates';
    if (dateFrom && dateTo && scale.months.length) {
      const a = scale.months[propStartIdx];
      const b = scale.months[propEndIdx];
      const exactStart = a && dateFrom === monthStartDate(a.ym);
      const exactEnd = b && dateTo === monthEndDate(b.ym);
      if (exactStart && exactEnd) return a.label === b.label ? a.label : `${a.label} – ${b.label}`;
    }
    return `${dateFrom || 'Start'} – ${dateTo || 'End'}`;
  });

  function commitRange(s: number, e: number, refScale: RangeScale = scale): void {
    if (!refScale.months.length) return;
    const limit = Math.max(0, refScale.months.length - 1);
    const lo = Math.max(0, Math.min(s, e));
    const hi = Math.min(limit, Math.max(s, e));
    if (lo === 0 && hi === limit) {
      onchange('', '');
      return;
    }
    const from = lo === 0 ? '' : monthStartDate(refScale.months[lo]!.ym);
    const to = hi === limit ? '' : monthEndDate(refScale.months[hi]!.ym);
    onchange(from, to);
  }

  function onStartInput(event: Event): void {
    const raw = Number((event.currentTarget as HTMLInputElement).value);
    if (!activeThumb) {
      dragScale = liveScale;
      draftEnd = Math.max(propStartIdx, propEndIdx);
    }
    activeThumb = 'start';
    const clamped = Math.max(0, Math.min(raw, draftEnd));
    draftStart = clamped;
    (event.currentTarget as HTMLInputElement).value = String(clamped);
  }

  function onEndInput(event: Event): void {
    const raw = Number((event.currentTarget as HTMLInputElement).value);
    if (!activeThumb) {
      dragScale = liveScale;
      draftStart = propStartIdx;
    }
    activeThumb = 'end';
    const clamped = Math.min(maxIdx, Math.max(raw, draftStart));
    draftEnd = clamped;
    (event.currentTarget as HTMLInputElement).value = String(clamped);
  }

  function onSliderCommit(): void {
    if (!activeThumb) return;
    const s = draftStart;
    const e = draftEnd;
    const captured = dragScale ?? liveScale;
    activeThumb = null;
    dragScale = null;
    commitRange(s, e, captured);
  }

  function onTrackClick(event: MouseEvent): void {
    if (event.target instanceof HTMLInputElement || !trackEl || maxIdx <= 0) return;
    const rect = trackEl.getBoundingClientRect();
    if (rect.width <= 0) return;
    const ratio = Math.max(0, Math.min(1, (event.clientX - rect.left) / rect.width));
    const clicked = Math.round(ratio * maxIdx);
    const s = propStartIdx;
    const e = Math.max(propStartIdx, propEndIdx);
    if (Math.abs(clicked - s) <= Math.abs(clicked - e)) {
      commitRange(Math.min(clicked, e), e, liveScale);
    } else {
      commitRange(s, Math.max(clicked, s), liveScale);
    }
  }

  function togglePicker(): void {
    pickerOpen = !pickerOpen;
    if (pickerOpen) {
      exactFrom = dateFrom;
      exactTo = dateTo;
      exactError = '';
    }
  }

  function applyExact(event: SubmitEvent): void {
    event.preventDefault();
    if (!validDateRange(exactFrom, exactTo)) {
      exactError = 'Choose a valid start and end date (start on or before end).';
      return;
    }
    exactError = '';
    pickerOpen = false;
    onchange(exactFrom, exactTo);
  }

  function clearExact(): void {
    exactFrom = '';
    exactTo = '';
    exactError = '';
    pickerOpen = false;
    onchange('', '');
  }
</script>

<div class="date-range-control" data-date-range-scrubber>
  <div class="date-range-header">
    <span class="date-range-label" class:filtered={hasRange || !!activeThumb}>{rangeLabel}</span>
    <div class="date-range-btns">
      {#if hasRange}
        <button type="button" class="quiet date-mini-btn" aria-label="Clear date range" title="Clear date range" onclick={() => onchange('', '')}>×</button>
      {/if}
      <button
        type="button"
        class="quiet date-mini-btn"
        data-open-exact-date-picker
        aria-expanded={pickerOpen}
        aria-haspopup="dialog"
        title="Pick exact start and end dates"
        onclick={togglePicker}
      >Exact dates</button>
    </div>
  </div>
  {#if scale.months.length >= 2}
    <!-- svelte-ignore a11y_click_events_have_key_events -->
    <!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
    <div
      class="date-scrubber-track"
      role="group"
      aria-label="Date range timeline"
      bind:this={trackEl}
      bind:clientWidth={trackWidth}
      onclick={onTrackClick}
    >
      <div class="date-rail"></div>
      <div class="date-fill" style:left={`${startPct}%`} style:width={`${Math.max(0, endPct - startPct)}%`}></div>
      {#each scale.months as slot (slot.ym)}
        {#if slot.month === 1}
          <span class="date-tick year" style:left={`${slot.ratio * 100}%`} aria-hidden="true"></span>
        {:else if showMonthTicks}
          <span
            class="date-tick month"
            class:has-photos={slot.count > 0}
            style:left={`${slot.ratio * 100}%`}
            aria-hidden="true"
          ></span>
        {/if}
      {/each}
      {#if activeThumb === 'start'}
        <span class="dot-tip" style:left={`${startPct}%`}>{scale.months[startIdx]?.label}</span>
      {:else if activeThumb === 'end'}
        <span class="dot-tip" style:left={`${endPct}%`}>{scale.months[endIdx]?.label}</span>
      {/if}
      <input
        type="range"
        class="date-range-input"
        class:top-layer={startIdx >= maxIdx - 1}
        data-date-thumb="start"
        aria-label="Start date"
        aria-valuetext={scale.months[startIdx]?.label ?? ''}
        min={0}
        max={maxIdx}
        step={1}
        value={startIdx}
        oninput={onStartInput}
        onchange={onSliderCommit}
        onpointerup={onSliderCommit}
        onblur={onSliderCommit}
      />
      <input
        type="range"
        class="date-range-input"
        class:top-layer={startIdx < maxIdx - 1}
        data-date-thumb="end"
        aria-label="End date"
        aria-valuetext={scale.months[endIdx]?.label ?? ''}
        min={0}
        max={maxIdx}
        step={1}
        value={endIdx}
        oninput={onEndInput}
        onchange={onSliderCommit}
        onpointerup={onSliderCommit}
        onblur={onSliderCommit}
      />
    </div>
    <div class="date-years" aria-hidden="true">
      {#each scale.yearMarks as mark (mark.year)}
        {#if mark.showLabel}
          <span class="date-year-mark" style:left={`${mark.ratio * 100}%`}>{mark.year}</span>
        {/if}
      {/each}
    </div>
  {/if}
  {#if pickerOpen}
    <form class="exact-date-popover" data-exact-date-popover onsubmit={applyExact}>
      <div class="exact-date-fields">
        <label>From <input type="date" bind:value={exactFrom} aria-label="Exact start date"/></label>
        <label>To <input type="date" bind:value={exactTo} aria-label="Exact end date"/></label>
      </div>
      {#if exactError}<p role="alert" class="exact-date-err">{exactError}</p>{/if}
      <div class="exact-date-actions">
        <button type="submit" class="primary">Apply dates</button>
        <button type="button" class="quiet" onclick={clearExact}>Clear</button>
        <button type="button" class="quiet" style="margin-left:auto" onclick={() => { pickerOpen = false; }}>Close</button>
      </div>
    </form>
  {/if}
</div>

<style>
  .date-range-control {
    position: relative;
    display: flex;
    flex-direction: column;
    gap: 2px;
    flex: 1 1 260px;
    min-width: 210px;
    padding: 2px 6px;
  }
  .date-range-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 6px;
    font-size: 11px;
    line-height: 1.2;
  }
  .date-range-label {
    color: var(--muted);
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .date-range-label.filtered {
    color: var(--text);
    font-weight: 700;
  }
  .date-range-btns {
    display: inline-flex;
    align-items: center;
    gap: 2px;
    flex-shrink: 0;
  }
  button.date-mini-btn {
    margin: 0;
    padding: 1px 6px;
    min-height: 22px;
    font-size: 11px;
    border-radius: 999px;
    color: var(--muted);
  }
  button.date-mini-btn:hover {
    color: var(--text);
  }
  .date-scrubber-track {
    position: relative;
    height: 18px;
    margin: 0 7px;
    cursor: pointer;
    user-select: none;
  }
  .date-rail {
    position: absolute;
    left: 0;
    right: 0;
    top: 50%;
    height: 3px;
    transform: translateY(-50%);
    border-radius: 999px;
    background: var(--line);
    pointer-events: none;
  }
  .date-fill {
    position: absolute;
    top: 50%;
    height: 3px;
    transform: translateY(-50%);
    border-radius: 999px;
    background: var(--accent);
    pointer-events: none;
  }
  .date-tick {
    position: absolute;
    top: 50%;
    transform: translate(-50%, -50%);
    pointer-events: none;
  }
  .date-tick.year {
    width: 1.5px;
    height: 10px;
    background: color-mix(in srgb, var(--text) 45%, transparent);
  }
  .date-tick.month {
    width: 1px;
    height: 4px;
    background: color-mix(in srgb, var(--muted) 30%, transparent);
  }
  .date-tick.month.has-photos {
    height: 6px;
    background: color-mix(in srgb, var(--muted) 58%, transparent);
  }
  input[type="range"].date-range-input {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    min-height: 0;
    box-sizing: border-box;
    margin: 0;
    padding: 0;
    border: 0;
    background: transparent;
    -webkit-appearance: none;
    appearance: none;
    pointer-events: none;
    z-index: 2;
  }
  input[type="range"].date-range-input.top-layer {
    z-index: 3;
  }
  input[type="range"].date-range-input::-webkit-slider-runnable-track {
    height: 18px;
    background: transparent;
    border: 0;
  }
  input[type="range"].date-range-input::-moz-range-track {
    height: 18px;
    background: transparent;
    border: 0;
  }
  input[type="range"].date-range-input::-webkit-slider-thumb {
    -webkit-appearance: none;
    appearance: none;
    pointer-events: auto;
    width: 14px;
    height: 14px;
    margin-top: 2px;
    border-radius: 50%;
    border: 2px solid var(--surface);
    background: var(--accent);
    box-shadow: 0 1px 4px rgba(0, 0, 0, .3);
    cursor: grab;
  }
  input[type="range"].date-range-input::-webkit-slider-thumb:hover,
  input[type="range"].date-range-input::-webkit-slider-thumb:active {
    transform: scale(1.2);
    background: var(--accent-hover, var(--accent));
    cursor: grabbing;
  }
  input[type="range"].date-range-input::-moz-range-thumb {
    pointer-events: auto;
    width: 14px;
    height: 14px;
    border-radius: 50%;
    border: 2px solid var(--surface);
    background: var(--accent);
    box-shadow: 0 1px 4px rgba(0, 0, 0, .3);
    cursor: grab;
  }
  .dot-tip {
    position: absolute;
    bottom: 20px;
    transform: translateX(-50%);
    padding: 2px 7px;
    border-radius: 999px;
    font-size: 11px;
    font-weight: 700;
    white-space: nowrap;
    background: var(--surface);
    color: var(--text);
    border: 1px solid var(--accent);
    box-shadow: 0 3px 10px rgba(0, 0, 0, .2);
    pointer-events: none;
    z-index: 4;
  }
  .date-years {
    position: relative;
    height: 13px;
    margin: 0 7px;
    pointer-events: none;
  }
  .date-year-mark {
    position: absolute;
    top: 0;
    transform: translateX(-50%);
    font-size: 9.5px;
    font-variant-numeric: tabular-nums;
    color: var(--muted);
    white-space: nowrap;
  }
  .exact-date-popover {
    position: absolute;
    top: calc(100% + 6px);
    right: 0;
    z-index: 20;
    width: min(320px, calc(100vw - 24px));
    padding: 12px;
    border: 1px solid var(--line);
    border-radius: 10px;
    background: var(--surface);
    box-shadow: 0 8px 28px rgba(0, 0, 0, .24);
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .exact-date-fields {
    display: grid;
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
    gap: 8px;
  }
  .exact-date-fields label {
    display: flex;
    flex-direction: column;
    gap: 3px;
    font-size: 12px;
    color: var(--muted);
    min-width: 0;
    max-width: none;
  }
  .exact-date-fields input {
    padding: 5px 7px;
  }
  .exact-date-err {
    margin: 0;
    font-size: 12px;
    color: #dc2626;
  }
  .exact-date-actions {
    display: flex;
    align-items: center;
    gap: 6px;
  }
</style>
