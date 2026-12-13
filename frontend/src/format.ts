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

export function parseMinMiBToBytes(value: string | number | null | undefined): string {
  if (value === null || value === undefined) return '';
  const text = String(value).trim();
  if (!text) return '';
  const n = Number(text);
  if (!Number.isFinite(n) || n <= 0) return '';
  return String(Math.floor(n * 1024 * 1024));
}
