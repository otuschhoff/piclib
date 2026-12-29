import type {BatchCleanupItemDTO,SimilarityClusterDTO,SimilarityClusterMemberDTO} from './contracts';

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

export function defaultClusterKeeper(cluster: SimilarityClusterDTO, overrideKeeperId?: string): SimilarityClusterMemberDTO | undefined {
  if (overrideKeeperId) {
    const picked = cluster.members.find((m) => m.fileId === overrideKeeperId);
    if (picked) return picked;
  }
  return cluster.members.find((m) => m.isHighestRes) ?? cluster.members[0];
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
