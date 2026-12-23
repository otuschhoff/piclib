export function formatBytes(raw: string): string {
  const n = Number(raw);
  if (!Number.isFinite(n) || n < 0) return `${raw} B`;
  if (n < 1024) return `${n} B`;
  const units = ['KiB', 'MiB', 'GiB', 'TiB'];
  let v = n / 1024;
  let u = 0;
  while (v >= 1024 && u < units.length - 1) {
    v /= 1024;
    u++;
  }
  return `${v.toFixed(v >= 100 ? 0 : v >= 10 ? 1 : 2)} ${units[u]}`;
}

export function formatDuration(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds < 0) return '';
  const total = Math.round(seconds);
  if (total < 1) return '< 1s';
  if (total < 60) return `${total}s`;
  const hours = Math.floor(total / 3600);
  const minutes = Math.floor((total % 3600) / 60);
  const secs = total % 60;
  if (hours > 0) return minutes > 0 ? `${hours}h ${minutes}m` : `${hours}h`;
  return secs > 0 ? `${minutes}m ${secs}s` : `${minutes}m`;
}

export function estimateRemaining(
  processed: number,
  total: number,
  startedAtMs: number,
  nowMs: number,
): { remainingSeconds: number; ratePerSecond: number; label: string } | null {
  if (!Number.isFinite(processed) || !Number.isFinite(total) || processed <= 0 || total <= processed) return null;
  if (!Number.isFinite(startedAtMs) || !Number.isFinite(nowMs)) return null;
  const elapsedSeconds = (nowMs - startedAtMs) / 1000;
  if (elapsedSeconds < 0.5) return null;
  const ratePerSecond = processed / elapsedSeconds;
  if (!Number.isFinite(ratePerSecond) || ratePerSecond <= 0) return null;
  const remainingSeconds = (total - processed) / ratePerSecond;
  const rateLabel = ratePerSecond >= 10 ? `${Math.round(ratePerSecond)}/s` : `${ratePerSecond.toFixed(1)}/s`;
  return {
    remainingSeconds,
    ratePerSecond,
    label: `~${formatDuration(remainingSeconds)} remaining (${rateLabel})`,
  };
}

export function estimateBytesRemaining(
  processedBytesRaw: string | number,
  totalBytesRaw: string | number,
  startedAtMs: number,
  nowMs: number,
  initialBytes = 0,
): { remainingSeconds: number; bytesPerSecond: number; percent: number; label: string } | null {
  const processed = Number(processedBytesRaw);
  const total = Number(totalBytesRaw);
  if (!Number.isFinite(processed) || !Number.isFinite(total) || total <= 0 || processed < 0) return null;
  const percent = Math.min(100, Math.round((processed / total) * 100));
  if (processed >= total || !Number.isFinite(startedAtMs) || !Number.isFinite(nowMs)) return null;
  const deltaBytes = processed - Math.max(0, initialBytes);
  const elapsedSeconds = (nowMs - startedAtMs) / 1000;
  if (deltaBytes <= 0 || elapsedSeconds < 0.5) return null;
  const bytesPerSecond = deltaBytes / elapsedSeconds;
  if (!Number.isFinite(bytesPerSecond) || bytesPerSecond <= 0) return null;
  const remainingSeconds = (total - processed) / bytesPerSecond;
  return {
    remainingSeconds,
    bytesPerSecond,
    percent,
    label: `~${formatDuration(remainingSeconds)} remaining (${formatBytes(String(Math.round(bytesPerSecond)))}/s)`,
  };
}

export function parseMinMiBToBytes(value: string | number | null | undefined): string {
  if (value === null || value === undefined) return '';
  const text = String(value).trim();
  if (!text) return '';
  const n = Number(text);
  if (!Number.isFinite(n) || n <= 0) return '';
  return String(Math.floor(n * 1024 * 1024));
}
