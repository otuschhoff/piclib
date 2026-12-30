import type {BatchCleanupItemDTO,ExactMemberDTO,SimilarityClusterDTO,SimilarityClusterMemberDTO} from './contracts';
import {formatBytes} from './format';

export interface StagedSimilarRetirement {
  clusterId: string;
  keeperId: string;
  keeperPath: string;
  keeperRevision: string;
  removeId: string;
  removePath: string;
  removeRevision: string;
  removeRootName: string;
  bytes: number;
}

export interface FolderPairGroup {
  id: string;
  removeFolder: string;
  keeperFolder: string;
  removeRootName: string;
  keeperRootName: string;
  items: BatchCleanupItemDTO[];
  totalBytes: number;
}

export function parentFolder(relPath: string): string {
  const normalized = relPath.replaceAll('\\', '/').replace(/^\/+|\/+$/g, '');
  const idx = normalized.lastIndexOf('/');
  return idx > 0 ? normalized.slice(0, idx) : '(root)';
}

// Groups planned exact-duplicate retirements by (removeRoot/removeFolder ->
// keeperRoot/keeperFolder) ranked by total reclaimable bytes descending.
export function groupBatchItemsByFolderPair(items: BatchCleanupItemDTO[]): FolderPairGroup[] {
  const map = new Map<string, FolderPairGroup>();
  for (const item of items) {
    const removeFolder = parentFolder(item.removePath);
    const keeperFolder = parentFolder(item.keeperPath);
    const id = `${item.removeRootName}::${removeFolder}=>${item.keeperRootName}::${keeperFolder}`;
    let group = map.get(id);
    if (!group) {
      group = {
        id,
        removeFolder,
        keeperFolder,
        removeRootName: item.removeRootName,
        keeperRootName: item.keeperRootName,
        items: [],
        totalBytes: 0,
      };
      map.set(id, group);
    }
    group.items.push(item);
    group.totalBytes += Number(item.bytes) || 0;
  }
  return [...map.values()].sort((a, b) => b.totalBytes - a.totalBytes || b.items.length - a.items.length || a.id.localeCompare(b.id));
}

export function formatMegapixels(width: number, height: number): string {
  const pixels = width * height;
  if (!Number.isFinite(pixels) || pixels <= 0) return 'Unknown MP';
  const mp = pixels / 1_000_000;
  return mp >= 10 ? `${mp.toFixed(1)} MP` : `${mp.toFixed(2)} MP`;
}

export function resolutionDeltaLabel(keeper: Pick<SimilarityClusterMemberDTO, 'width' | 'height'>, other: Pick<SimilarityClusterMemberDTO, 'width' | 'height'>): string {
  const kArea = keeper.width * keeper.height;
  const oArea = other.width * other.height;
  if (kArea <= 0 || oArea <= 0) return '';
  if (kArea === oArea) return 'Same resolution';
  const pct = Math.round(((oArea - kArea) / kArea) * 100);
  if (pct === 0) return oArea < kArea ? '<1% smaller' : '<1% larger';
  return pct < 0 ? `${pct}% pixels` : `+${pct}% pixels`;
}

export function captureDeltaLabel(keeperDate: string, otherDate: string): { label: string; likelyBurst: boolean } {
  const a = keeperDate?.trim() ?? '';
  const b = otherDate?.trim() ?? '';
  if (!a || !b) return { label: 'Date unknown', likelyBurst: false };
  const ta = Date.parse(a);
  const tb = Date.parse(b);
  if (Number.isNaN(ta) || Number.isNaN(tb)) {
    return a === b ? { label: 'Same date', likelyBurst: false } : { label: 'Different dates', likelyBurst: false };
  }
  const diffSec = Math.round(Math.abs(ta - tb) / 1000);
  if (diffSec === 0) return { label: 'Same second', likelyBurst: false };
  if (diffSec <= 15) return { label: `±${diffSec}s (possible burst)`, likelyBurst: true };
  if (diffSec < 60) return { label: `±${diffSec}s`, likelyBurst: false };
  if (diffSec < 3600) return { label: `±${Math.round(diffSec / 60)}m`, likelyBurst: false };
  if (diffSec < 86400) return { label: `±${Math.round(diffSec / 3600)}h`, likelyBurst: false };
  return { label: `±${Math.round(diffSec / 86400)}d`, likelyBurst: false };
}

export function metadataBadges(member: Pick<SimilarityClusterMemberDTO, 'hasLocation' | 'hasDescription' | 'tagCount' | 'albumCount' | 'commentCount'>): string[] {
  const badges: string[] = [];
  if (member.hasLocation) badges.push('GPS');
  if (member.hasDescription) badges.push('Caption');
  if (member.tagCount > 0) badges.push(`${member.tagCount} ${member.tagCount === 1 ? 'label' : 'labels'}`);
  if (member.albumCount > 0) badges.push(`${member.albumCount} ${member.albumCount === 1 ? 'album' : 'albums'}`);
  if (member.commentCount > 0) badges.push(`${member.commentCount} ${member.commentCount === 1 ? 'comment' : 'comments'}`);
  return badges;
}

export function compareCatalogId(a: string, b: string): number {
  if (a.length !== b.length) return a.length - b.length;
  return a.localeCompare(b);
}

export function defaultClusterKeeper(cluster: SimilarityClusterDTO, overrideKeeperId?: string): SimilarityClusterMemberDTO | undefined {
  if (overrideKeeperId) {
    const picked = cluster.members.find((m) => m.fileId === overrideKeeperId);
    if (picked) return picked;
  }
  if (!cluster.members.length) return undefined;
  const highest = cluster.members.filter((m) => m.isHighestRes);
  const pool = highest.length ? highest : cluster.members;
  return [...pool].sort((a, b) => {
    const ta = photoNameTier(a.description, a.path).tier;
    const tb = photoNameTier(b.description, b.path).tier;
    if (ta !== tb) return tb - ta;
    const photoCmp = compareCatalogId(a.photoId, b.photoId);
    if (photoCmp !== 0) return photoCmp;
    return compareCatalogId(a.fileId, b.fileId);
  })[0];
}

export function actionableClusterOthers(cluster: SimilarityClusterDTO, keeperId: string): SimilarityClusterMemberDTO[] {
  return cluster.members.filter((m) => m.fileId !== keeperId && m.rootKind === 'managed');
}

// Stages one or more explicitly reviewed near-duplicate retirements while
// preventing a file from being both keeper and retired in the same batch.
export function stageSimilarRetirements(
  existing: StagedSimilarRetirement[],
  additions: StagedSimilarRetirement[],
): { staged: StagedSimilarRetirement[]; error: string } {
  const next = [...existing];
  for (const item of additions) {
    if (!item.keeperId || !item.removeId || item.keeperId === item.removeId) {
      return { staged: existing, error: 'Keeper and retired file must be distinct.' };
    }
    if (next.some((s) => s.keeperId === item.removeId)) {
      return { staged: existing, error: `Cannot retire ${item.removePath}: it is already staged as a keeper in another pair.` };
    }
    if (next.some((s) => s.removeId === item.keeperId)) {
      return { staged: existing, error: `Cannot keep ${item.keeperPath}: it is already staged for retirement in another pair.` };
    }
    const existingIdx = next.findIndex((s) => s.removeId === item.removeId);
    if (existingIdx >= 0) {
      next[existingIdx] = item;
    } else {
      next.push(item);
    }
  }
  return { staged: next, error: '' };
}

export function removeStagedRetirement(existing: StagedSimilarRetirement[], removeId: string): StagedSimilarRetirement[] {
  return existing.filter((s) => s.removeId !== removeId);
}

export function totalStagedBytes(staged: StagedSimilarRetirement[]): number {
  return staged.reduce((sum, item) => sum + (Number.isFinite(item.bytes) ? item.bytes : 0), 0);
}

export interface DuplicateMatchReason {
  badge: string;
  details: string;
  tone: 'ok' | 'warn';
}

function shortDate(iso: string): string {
  const s = iso?.trim() ?? '';
  if (!s) return '';
  return s.length >= 16 ? s.slice(0, 16).replace('T', ' ') : s;
}

export function parseCaptureDateMs(iso: string | undefined): number | null {
  const s = (iso ?? '').trim();
  if (!s) return null;
  const ms = Date.parse(s);
  return Number.isNaN(ms) ? null : ms;
}

// Mirrors catalog.IsPlausibleCaptureTime: rejects epoch/corrupt dates (<= 1970,
// FAT/ZIP 1980-01-01 00:00:00 UTC) and timestamps > 24h in the future.
export function isPlausibleCaptureDate(iso: string | undefined, nowMs = Date.now()): boolean {
  const ms = parseCaptureDateMs(iso);
  if (ms === null) return false;
  const d = new Date(ms);
  const year = d.getUTCFullYear();
  if (year <= 1970) return false;
  if (year === 1980 && d.getUTCMonth() === 0 && d.getUTCDate() === 1 && d.getUTCHours() === 0 && d.getUTCMinutes() === 0 && d.getUTCSeconds() === 0) {
    return false;
  }
  if (ms > nowMs + 24 * 3600 * 1000) return false;
  return true;
}

export interface MemberDateStatus {
  formatted: string;
  ms: number | null;
  plausible: boolean;
  isPreferred: boolean;
  tag: 'earlier' | 'later' | 'implausible' | 'unknown' | 'same';
  label: string;
}

export interface GroupDateAnalysis {
  datesDiffer: boolean;
  preferredDate: string;
  preferredFileId: string;
  summary: string;
  byFileId: Record<string, MemberDateStatus>;
}

export function analyzeGroupDates(
  members: { fileId: string; captureDate?: string }[],
  nowMs = Date.now(),
): GroupDateAnalysis {
  const formattedSet = new Set<string>();
  let earliestMs: number | null = null;
  let preferredDate = '';
  let preferredFileId = '';
  const parsed = members.map((m) => {
    const raw = (m.captureDate ?? '').trim();
    const formatted = shortDate(raw);
    const ms = parseCaptureDateMs(raw);
    const plausible = isPlausibleCaptureDate(raw, nowMs);
    if (formatted) formattedSet.add(formatted);
    if (plausible && ms !== null && (earliestMs === null || ms < earliestMs)) {
      earliestMs = ms;
      preferredDate = formatted;
      preferredFileId = m.fileId;
    }
    return { fileId: m.fileId, formatted, ms, plausible };
  });

  const datesDiffer = formattedSet.size > 1 || (formattedSet.size === 1 && parsed.some((p) => !p.formatted));
  const byFileId: Record<string, MemberDateStatus> = {};
  for (const p of parsed) {
    if (!p.formatted) {
      byFileId[p.fileId] = { formatted: '', ms: null, plausible: false, isPreferred: false, tag: 'unknown', label: 'No date' };
      continue;
    }
    if (!p.plausible) {
      byFileId[p.fileId] = { formatted: p.formatted, ms: p.ms, plausible: false, isPreferred: false, tag: 'implausible', label: `${p.formatted} · implausible (ignored)` };
      continue;
    }
    if (!datesDiffer) {
      byFileId[p.fileId] = { formatted: p.formatted, ms: p.ms, plausible: true, isPreferred: true, tag: 'same', label: p.formatted };
      continue;
    }
    const isEarliest = earliestMs !== null && p.ms === earliestMs;
    byFileId[p.fileId] = {
      formatted: p.formatted,
      ms: p.ms,
      plausible: true,
      isPreferred: isEarliest,
      tag: isEarliest ? 'earlier' : 'later',
      label: isEarliest ? `${p.formatted} · earlier (kept)` : `${p.formatted} · later`,
    };
  }

  let summary = '';
  if (datesDiffer) {
    const uniqueDates = [...formattedSet];
    const shown = uniqueDates.slice(0, 3).join(' vs ');
    summary = preferredDate ? `Dates differ (${shown}) · keeping earlier plausible date ${preferredDate}` : `Dates differ (${shown})`;
  }
  return { datesDiffer, preferredDate, preferredFileId, summary, byFileId };
}

export function exactMatchReason(
  sha256: string,
  bytes: string,
  members: Pick<ExactMemberDTO, 'captureDate'>[],
  nowMs = Date.now(),
): DuplicateMatchReason {
  const parts: string[] = [];
  if (sha256) parts.push(`checksum ${sha256.slice(0, 8)}…`);
  if (bytes) parts.push(`size ${formatBytes(bytes)}`);
  const analyzed = analyzeGroupDates(
    members.map((m, i) => ({ fileId: String(i), captureDate: m.captureDate })),
    nowMs,
  );
  const dates = [...new Set(members.map((m) => shortDate(m.captureDate)).filter(Boolean))];
  let tone: 'ok' | 'warn' = 'ok';
  if (!analyzed.datesDiffer && dates.length === 1) {
    parts.push(`same date (${dates[0]})`);
  } else if (analyzed.datesDiffer) {
    parts.push(analyzed.summary);
    tone = 'warn';
  }
  return {
    badge: 'Identical · 100%',
    details: parts.join(' · '),
    tone,
  };
}

export function similarMatchReason(
  kind: string,
  keeper: Pick<SimilarityClusterMemberDTO, 'captureDate' | 'matchPercent' | 'hashDistance' | 'pixelDistance'>,
  others: Pick<SimilarityClusterMemberDTO, 'captureDate' | 'matchPercent' | 'hashDistance' | 'pixelDistance'>[],
): DuplicateMatchReason {
  const scored = others.filter((o) => o.matchPercent > 0);
  const minPct = scored.length ? Math.min(...scored.map((o) => o.matchPercent)) : 0;
  const maxPct = scored.length ? Math.max(...scored.map((o) => o.matchPercent)) : 0;
  const pctLabel =
    scored.length === 0
      ? 'Visual match'
      : minPct === maxPct
        ? `${minPct}% confidence`
        : `${minPct}–${maxPct}% confidence`;

  const contentKind = kind === 'resized_recompressed' ? 'resized / re-encoded' : 'near-identical content';
  const parts: string[] = [];
  if (scored.length > 0) {
    const worst = scored.reduce((a, b) => (b.matchPercent < a.matchPercent ? b : a));
    const rgbPct = Math.max(0, Math.min(100, (1 - worst.pixelDistance) * 100));
    parts.push(`content: ${contentKind} (RGB ${rgbPct.toFixed(1)}%, dHash Δ${worst.hashDistance})`);
  } else {
    parts.push(`content: ${contentKind}`);
  }

  let tone: 'ok' | 'warn' = 'ok';
  if (others.length > 0) {
    const deltas = others.map((o) => captureDeltaLabel(keeper.captureDate, o.captureDate));
    const burst = deltas.find((d) => d.likelyBurst);
    if (burst) {
      parts.push(`date: ${burst.label}`);
      tone = 'warn';
    } else if (deltas.every((d) => d.label === 'Same second' || d.label === 'Same date')) {
      const d = shortDate(keeper.captureDate);
      parts.push(d ? `date: same (${d})` : 'date: same');
    } else {
      const firstKnown = deltas.find((d) => d.label !== 'Date unknown');
      if (firstKnown) {
        parts.push(`date: ${firstKnown.label}`);
        tone = 'warn';
      } else {
        parts.push('date: unknown');
      }
    }
  }

  return {
    badge: `Similar · ${pctLabel}`,
    details: parts.join(' · '),
    tone,
  };
}

// Verifies that the chosen keeper and every extra copy scheduled for retirement
// still exist with identical sourceRevision and present/available status in a
// freshly fetched exact-group snapshot before retrying across a catalog-clock bump.
export function exactGroupStillMatches(
  freshMembers: Pick<ExactMemberDTO, 'fileId' | 'sourceRevision' | 'status' | 'rootStatus' | 'rootKind'>[],
  keeper: Pick<ExactMemberDTO, 'fileId' | 'sourceRevision'>,
  extras: Pick<ExactMemberDTO, 'fileId' | 'sourceRevision'>[],
): boolean {
  const byId = new Map(freshMembers.map((m) => [m.fileId, m]));
  const freshKeeper = byId.get(keeper.fileId);
  if (!freshKeeper || freshKeeper.sourceRevision !== keeper.sourceRevision || freshKeeper.status !== 'present' || freshKeeper.rootStatus !== 'available') {
    return false;
  }
  return extras.every((extra) => {
    const fresh = byId.get(extra.fileId);
    return !!fresh && fresh.sourceRevision === extra.sourceRevision && fresh.status === 'present' && fresh.rootStatus === 'available' && fresh.rootKind === 'managed';
  });
}

const placeholderNames = new Set([
  '', '(no name)', '(noname)', 'no name', 'noname', 'unnamed', 'untitled', 'undated',
]);
const cameraStemRe = /^(?:img|pxl|dsc|dscn|dscf|mvimg|vid|mov|cimg|sam|wa|p\d{6,}|screenshot|bildschirmfoto|whatsapp\s*image|signal|burst|pano|hdr|raw)(?:[\s\-_.]*\d[\d\s\-_.]*(?:wa\d+|hdr|mp|burst\d*|cover)?)+(?:\s*\(\d+\))?$/i;
const dateOnlyRe = /^(?:19|20)\d{2}[\s\-_.:T]*(?:\d{2}[\s\-_.:T]*){1,6}(?:\(\d+\))?$/;
const hexOnlyRe = /^(?:[0-9a-f]{16,}|[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})$/i;
const trailingTokenRe = /(?:\s*-\s*v\d+)?\s*\([a-z0-9]{1,8}\)\s*$/i;
const trailingExtRe = /\.(?:jpe?g|png|tiff?|orf|heic|webp|gif)$/i;
const leadingDateRe = /^(?:(?:19|20)\d{2}[-_.]\d{2}[-_.]\d{2})(?:\s*[-_T ]\s*\d{2}[-_.:]\d{2}(?:[-_.:]\d{2})?)?\s*[-_ ]+\s*/;
const leadingUndatedRe = /^undated\s*[-_]+\s*/i;

export function isUnnamedPhotoName(value: string): boolean {
  const s = (value ?? '').trim().replace(trailingExtRe, '').trim();
  return placeholderNames.has(s.toLowerCase());
}

export function isPlaceholderPhotoName(value: string): boolean {
  const s = (value ?? '').trim().replace(trailingExtRe, '').trim();
  if (placeholderNames.has(s.toLowerCase())) return true;
  return cameraStemRe.test(s) || dateOnlyRe.test(s) || hexOnlyRe.test(s);
}

function cleanCandidateStemFromPath(relPath: string): string {
  const normalized = (relPath ?? '').replaceAll('\\', '/').trim();
  const base = normalized.slice(normalized.lastIndexOf('/') + 1);
  const dot = base.lastIndexOf('.');
  let candidate = (dot > 0 ? base.slice(0, dot) : base).trim();
  for (let i = 0; i < 3; i++) {
    const next = candidate.replace(trailingTokenRe, '').trim().replace(trailingExtRe, '').trim();
    if (next === candidate) break;
    candidate = next;
  }
  return candidate.replace(leadingDateRe, '').replace(leadingUndatedRe, '').replace(/^[\s\-_.,]+|[\s\-_.,]+$/g, '');
}

export function extractOriginalStemFromPath(relPath: string): string {
  const candidate = cleanCandidateStemFromPath(relPath);
  return isUnnamedPhotoName(candidate) ? '' : candidate;
}

export function extractMeaningfulPhotoName(description: string, relPath: string): string {
  const desc = (description ?? '').trim();
  if (!isPlaceholderPhotoName(desc)) return desc;
  const candidate = cleanCandidateStemFromPath(relPath);
  return isPlaceholderPhotoName(candidate) ? '' : candidate;
}

export function photoNameTier(description: string, relPath: string): { tier: 0 | 1 | 2; name: string } {
  const desc = (description ?? '').trim();
  if (!isPlaceholderPhotoName(desc)) return { tier: 2, name: desc };
  const humanPath = extractMeaningfulPhotoName('', relPath);
  if (humanPath) return { tier: 2, name: humanPath };
  if (!isUnnamedPhotoName(desc)) return { tier: 1, name: desc };
  const stem = extractOriginalStemFromPath(relPath);
  if (stem) return { tier: 1, name: stem };
  return { tier: 0, name: '' };
}

export interface MergeableMemberInfo {
  fileId?: string;
  photoId: string;
  description: string;
  path: string;
  captureDate?: string;
  tagCount: number;
  albumCount: number;
  commentCount: number;
  hasLocation: boolean;
}

export interface MergePreviewDetails {
  summary: string;
  incomingName: string;
  incomingNameFromFileId: string;
  keeperRetainedName: string;
  survivingName: string;
  otherItems: string[];
}

// Computes structured name/metadata survival details so both the KEEP and DELETE
// cards can clearly show that a named duplicate's title will survive on the keeper.
export function mergePreviewDetails(keeper: MergeableMemberInfo | null | undefined, extras: MergeableMemberInfo[]): MergePreviewDetails {
  const empty: MergePreviewDetails = {
    summary: '',
    incomingName: '',
    incomingNameFromFileId: '',
    keeperRetainedName: '',
    survivingName: '',
    otherItems: [],
  };
  if (!keeper || !extras.length) return empty;
  const keeperExplicit = !isPlaceholderPhotoName(keeper.description) ? keeper.description.trim() : '';
  const keeperPathName = !keeperExplicit ? extractMeaningfulPhotoName('', keeper.path) : '';
  const keeperOriginalStem = !keeperExplicit && !keeperPathName
    ? (!isUnnamedPhotoName(keeper.description) ? keeper.description.trim() : extractOriginalStemFromPath(keeper.path))
    : '';
  const keeperRetainedName = keeperExplicit || keeperPathName || keeperOriginalStem;
  const distinctExtras = extras.filter((e) => e.photoId !== keeper.photoId);
  if (!distinctExtras.length) {
    return { ...empty, keeperRetainedName, survivingName: keeperRetainedName };
  }
  const parts: string[] = [];
  const otherItems: string[] = [];
  let incomingName = '';
  let incomingNameFromFileId = '';
  if (!keeperExplicit) {
    const explicitSource = distinctExtras.find((e) => !isPlaceholderPhotoName(e.description));
    if (explicitSource) {
      incomingName = explicitSource.description.trim();
      incomingNameFromFileId = explicitSource.fileId ?? '';
      parts.push(`name "${incomingName}"`);
    } else if (!keeperPathName) {
      const pathSource = distinctExtras.find((e) => Boolean(extractMeaningfulPhotoName('', e.path)));
      if (pathSource) {
        incomingName = extractMeaningfulPhotoName('', pathSource.path);
        incomingNameFromFileId = pathSource.fileId ?? '';
        parts.push(`name "${incomingName}"`);
      } else if (!keeperOriginalStem) {
        const stemSource = distinctExtras.find((e) => !isUnnamedPhotoName(e.description) || Boolean(extractOriginalStemFromPath(e.path)));
        if (stemSource) {
          incomingName = !isUnnamedPhotoName(stemSource.description) ? stemSource.description.trim() : extractOriginalStemFromPath(stemSource.path);
          incomingNameFromFileId = stemSource.fileId ?? '';
          parts.push(`name "${incomingName}"`);
        }
      }
    }
  }
  if (!keeper.hasLocation && distinctExtras.some((e) => e.hasLocation)) {
    parts.push('GPS');
    otherItems.push('GPS');
  }
  const keeperMs = parseCaptureDateMs(keeper.captureDate);
  const keeperPlausible = isPlausibleCaptureDate(keeper.captureDate);
  let bestExtraMs: number | null = null;
  let bestExtraDate = '';
  for (const e of distinctExtras) {
    const ms = parseCaptureDateMs(e.captureDate);
    if (ms !== null && isPlausibleCaptureDate(e.captureDate) && (bestExtraMs === null || ms < bestExtraMs)) {
      bestExtraMs = ms;
      bestExtraDate = shortDate(e.captureDate ?? '');
    }
  }
  if (bestExtraMs !== null && (!keeperPlausible || (keeperMs !== null && bestExtraMs < keeperMs))) {
    const item = keeperPlausible ? `earlier date (${bestExtraDate})` : `plausible date (${bestExtraDate})`;
    parts.push(item);
    otherItems.push(item);
  } else if (!keeper.captureDate?.trim() && distinctExtras.some((e) => !!e.captureDate?.trim())) {
    parts.push('capture date');
    otherItems.push('capture date');
  }
  const extraTags = distinctExtras.reduce((n, e) => n + e.tagCount, 0);
  if (extraTags > 0) {
    const item = extraTags === 1 ? 'label' : 'labels';
    parts.push(item);
    otherItems.push(item);
  }
  const extraAlbums = distinctExtras.reduce((n, e) => n + e.albumCount, 0);
  if (extraAlbums > 0) {
    const item = extraAlbums === 1 ? 'album' : 'albums';
    parts.push(item);
    otherItems.push(item);
  }
  const extraComments = distinctExtras.reduce((n, e) => n + e.commentCount, 0);
  if (extraComments > 0) {
    const item = extraComments === 1 ? '1 comment' : `${extraComments} comments`;
    parts.push(item);
    otherItems.push(item);
  }
  return {
    summary: parts.join(', '),
    incomingName,
    incomingNameFromFileId,
    keeperRetainedName,
    survivingName: incomingName || keeperRetainedName,
    otherItems,
  };
}

// Summarizes what non-conflicting name and metadata will be retained from the
// retired duplicate copy(s) into the chosen keeper before executing cleanup.
export function mergePreviewSummary(keeper: MergeableMemberInfo | null | undefined, extras: MergeableMemberInfo[]): string {
  return mergePreviewDetails(keeper, extras).summary;
}
