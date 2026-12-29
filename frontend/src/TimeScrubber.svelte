<script lang="ts">
  import type {ViewGroupDTO} from './contracts';
  import {buildScrubberTimeline,scrubberSegmentAtIndex,scrubberSegmentAtRatio,scrubberTargetIndex} from './timelineScrubber';

  let {
    groups,
    total,
    currentIndex,
    direction = 'desc',
    sort = 'date',
    dateFrom = '',
    dateTo = '',
    onjump,
  }: {
    groups: ViewGroupDTO[];
    total: number;
    currentIndex: number;
    direction?: 'asc' | 'desc';
    sort?: string;
    dateFrom?: string;
    dateTo?: string;
    onjump: (index: number, ensureDateSort: boolean) => void;
  } = $props();

  let trackEl = $state<HTMLDivElement | null>(null);
  let hovering = $state(false);
  let dragging = $state(false);
  let pointerRatio = $state(0);
  let rafId = 0;
  let queuedIndex = -1;

  const timeline = $derived(buildScrubberTimeline(groups, direction, dateFrom, dateTo, 14));
  const visible = $derived(total > 0 && timeline.segments.length >= 2);
  const currentRatio = $derived(total > 1 ? Math.max(0, Math.min(1, currentIndex / (total - 1))) : 0);
  const activeRatio = $derived(dragging ? pointerRatio : currentRatio);
  const activeSegment = $derived(
    dragging
      ? scrubberSegmentAtRatio(timeline, pointerRatio)
      : hovering
        ? scrubberSegmentAtRatio(timeline, pointerRatio)
        : scrubberSegmentAtIndex(timeline, currentIndex),
  );
  const tooltipRatio = $derived(dragging || hovering ? pointerRatio : currentRatio);

  function ratioFromClientY(clientY: number): number {
    if (!trackEl) return 0;
    const rect = trackEl.getBoundingClientRect();
    if (rect.height <= 0) return 0;
    return Math.max(0, Math.min(1, (clientY - rect.top) / rect.height));
  }

  function scheduleJump(ratio: number, ensureDateSort: boolean): void {
    const idx = scrubberTargetIndex(timeline, ratio, total);
    queuedIndex = idx;
    if (rafId) return;
    rafId = requestAnimationFrame(() => {
      rafId = 0;
      if (queuedIndex >= 0) {
        onjump(queuedIndex, ensureDateSort);
      }
    });
  }

  function onPointerDown(event: PointerEvent): void {
    if (event.button !== 0 || !trackEl) return;
    event.preventDefault();
    dragging = true;
    pointerRatio = ratioFromClientY(event.clientY);
    trackEl.setPointerCapture(event.pointerId);
    scheduleJump(pointerRatio, sort !== 'date');
  }

  function onPointerMove(event: PointerEvent): void {
    const next = ratioFromClientY(event.clientY);
    pointerRatio = next;
    if (dragging) {
      event.preventDefault();
      scheduleJump(next, sort !== 'date');
    }
  }

  function onPointerUp(event: PointerEvent): void {
    if (!dragging) return;
    dragging = false;
    if (trackEl?.hasPointerCapture(event.pointerId)) {
      trackEl.releasePointerCapture(event.pointerId);
    }
    const finalRatio = ratioFromClientY(event.clientY);
    pointerRatio = finalRatio;
    if (rafId) {
      cancelAnimationFrame(rafId);
      rafId = 0;
    }
    onjump(scrubberTargetIndex(timeline, finalRatio, total), sort !== 'date');
  }

  function onKeydown(event: KeyboardEvent): void {
    const step = event.shiftKey ? 0.1 : 0.025;
    let next: number | null = null;
    if (event.key === 'ArrowDown' || event.key === 'PageDown') next = Math.min(1, currentRatio + step);
    else if (event.key === 'ArrowUp' || event.key === 'PageUp') next = Math.max(0, currentRatio - step);
    else if (event.key === 'Home') next = 0;
    else if (event.key === 'End') next = 1;
    if (next === null) return;
    event.preventDefault();
    pointerRatio = next;
    onjump(scrubberTargetIndex(timeline, next, total), sort !== 'date');
  }
</script>

{#if visible}
  <div
    class="time-scrubber"
    class:active={hovering || dragging}
    class:dragging
    data-time-scrubber
  >
    {#if (hovering || dragging) && activeSegment}
      <div
        class="scrubber-bubble"
        style:top={`${Math.max(4, Math.min(96, tooltipRatio * 100))}%`}
        aria-live="polite"
      >
        <strong>{activeSegment.label}</strong>
        <span>{activeSegment.count.toLocaleString()}</span>
      </div>
    {/if}
    <div
      class="scrubber-track"
      bind:this={trackEl}
      role="slider"
      tabindex="0"
      aria-label="Timeline scrubber"
      aria-orientation="vertical"
      aria-valuemin={0}
      aria-valuemax={Math.max(0, total - 1)}
      aria-valuenow={Math.min(total - 1, Math.max(0, currentIndex))}
      aria-valuetext={activeSegment?.label ?? ''}
      onpointerenter={() => { hovering = true; }}
      onpointerleave={() => { if (!dragging) hovering = false; }}
      onpointerdown={onPointerDown}
      onpointermove={onPointerMove}
      onpointerup={onPointerUp}
      onpointercancel={onPointerUp}
      onkeydown={onKeydown}
    >
      <div class="scrubber-rail"></div>
      {#each timeline.segments as seg (seg.key)}
        <span
          class="scrubber-month-tick"
          style:top={`${seg.startRatio * 100}%`}
          aria-hidden="true"
        ></span>
      {/each}
      {#each timeline.yearMarks as mark (mark.year)}
        <span
          class="scrubber-year"
          style:top={`${Math.max(2, Math.min(96, mark.ratio * 100))}%`}
          aria-hidden="true"
        >
          <span class="scrubber-year-label">{mark.year}</span>
          <span class="scrubber-year-dot"></span>
        </span>
      {/each}
      <span
        class="scrubber-thumb"
        style:top={`${activeRatio * 100}%`}
        aria-hidden="true"
      ></span>
    </div>
  </div>
{/if}

<style>
  .time-scrubber {
    position: absolute;
    top: calc(var(--grid-header-height, 0px) + 12px);
    right: 6px;
    bottom: calc(var(--grid-actions-height, 0px) + 16px);
    width: 54px;
    z-index: 6;
    pointer-events: none;
    user-select: none;
    touch-action: none;
  }
  .scrubber-track {
    position: relative;
    width: 100%;
    height: 100%;
    pointer-events: auto;
    cursor: ns-resize;
    outline: none;
  }
  .scrubber-track:focus-visible .scrubber-thumb {
    box-shadow: 0 0 0 3px var(--accent);
  }
  .scrubber-rail {
    position: absolute;
    top: 0;
    bottom: 0;
    right: 5px;
    width: 2px;
    border-radius: 999px;
    background: color-mix(in srgb, var(--line) 80%, transparent);
    transition: background .15s, width .15s;
  }
  .time-scrubber.active .scrubber-rail {
    width: 3px;
    right: 4.5px;
    background: color-mix(in srgb, var(--accent) 45%, var(--line));
  }
  .scrubber-month-tick {
    position: absolute;
    right: 4px;
    width: 4px;
    height: 1px;
    background: color-mix(in srgb, var(--muted) 45%, transparent);
    opacity: 0;
    transition: opacity .15s;
    pointer-events: none;
  }
  .time-scrubber.active .scrubber-month-tick {
    opacity: .75;
  }
  .scrubber-year {
    position: absolute;
    right: 0;
    transform: translateY(-50%);
    display: inline-flex;
    align-items: center;
    gap: 5px;
    pointer-events: none;
  }
  .scrubber-year-label {
    font-size: 10px;
    font-weight: 700;
    font-variant-numeric: tabular-nums;
    letter-spacing: .01em;
    padding: 1px 5px;
    border-radius: 999px;
    color: var(--muted);
    background: color-mix(in srgb, var(--surface) 84%, transparent);
    backdrop-filter: blur(4px);
    opacity: .72;
    transition: opacity .15s, color .15s, background .15s;
  }
  .time-scrubber.active .scrubber-year-label {
    opacity: 1;
    color: var(--text);
    background: color-mix(in srgb, var(--surface) 95%, transparent);
    box-shadow: 0 1px 4px rgba(0, 0, 0, .14);
  }
  .scrubber-year-dot {
    width: 6px;
    height: 6px;
    margin-right: 3px;
    border-radius: 50%;
    background: var(--muted);
    transition: background .15s, transform .15s;
  }
  .time-scrubber.active .scrubber-year-dot {
    background: var(--accent);
  }
  .scrubber-thumb {
    position: absolute;
    right: 1px;
    transform: translateY(-50%);
    width: 10px;
    height: 24px;
    border-radius: 999px;
    background: var(--accent);
    box-shadow: 0 1px 6px rgba(0, 0, 0, .28);
    pointer-events: none;
    transition: width .12s, height .12s;
  }
  .time-scrubber.dragging .scrubber-thumb {
    width: 12px;
    height: 30px;
  }
  .scrubber-bubble {
    position: absolute;
    right: 60px;
    transform: translateY(-50%);
    display: inline-flex;
    align-items: center;
    gap: 7px;
    padding: 6px 12px;
    border-radius: 999px;
    background: var(--surface);
    color: var(--text);
    border: 1px solid var(--accent);
    box-shadow: 0 6px 20px rgba(0, 0, 0, .24);
    white-space: nowrap;
    pointer-events: none;
    font-size: .86rem;
  }
  .scrubber-bubble strong {
    font-weight: 700;
  }
  .scrubber-bubble span {
    font-size: .78rem;
    color: var(--muted);
    font-variant-numeric: tabular-nums;
  }
  @media (max-width: 640px) {
    .time-scrubber { width: 42px; right: 2px; }
    .scrubber-year-label { font-size: 9px; padding: 1px 3px; }
    .scrubber-bubble { right: 46px; }
  }
</style>
