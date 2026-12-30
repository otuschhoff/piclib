import {describe,it,expect} from 'vitest';
import type {BatchCleanupItemDTO,SimilarityClusterDTO,SimilarityClusterMemberDTO} from './contracts';
import {
  actionableClusterOthers,
  analyzeGroupDates,
  captureDeltaLabel,
  compareCatalogId,
  defaultClusterKeeper,
  exactGroupStillMatches,
  exactMatchReason,
  extractMeaningfulPhotoName,
  extractOriginalStemFromPath,
  formatMegapixels,
  groupBatchItemsByFolderPair,
  isPlausibleCaptureDate,
  isPlaceholderPhotoName,
  mergePreviewDetails,
  mergePreviewSummary,
  metadataBadges,
  parentFolder,
  photoNameTier,
  removeStagedRetirement,
  resolutionDeltaLabel,
  similarMatchReason,
  stageSimilarRetirements,
  totalStagedBytes,
  type StagedSimilarRetirement,
} from './duplicateTriage';

function makeMember(overrides: Partial<SimilarityClusterMemberDTO> = {}): SimilarityClusterMemberDTO {
  return {
    fileId: '1',
    photoId: '10',
    versionId: '100',
    version: 1,
    format: 'jpeg',
    role: 'original',
    path: '2024/2024-06/photo.jpg',
    rootId: '3',
    rootName: 'Piclib',
    rootKind: 'managed',
    bytes: '4000000',
    width: 4000,
    height: 3000,
    pixelArea: '12000000',
    isHighestRes: true,
    sourceRevision: 'rev-1',
    candidateRevision: 'cand-1',
    captureDate: '2024-06-01T12:00:00Z',
    description: '',
    tagCount: 0,
    albumCount: 0,
    commentCount: 0,
    hasLocation: false,
    hasDescription: false,
    hashDistance: 0,
    pixelDistance: 0,
    matchPercent: 100,
    ...overrides,
  };
}

describe('duplicateTriage pure helpers', () => {
  it('groups exact-copy batch items by folder pair sorted by total reclaimable bytes', () => {
    const items: BatchCleanupItemDTO[] = [
      {sha256: 'a', bytes: '1000', keeper: '1', keeperPath: '2024/a.jpg', keeperRootName: 'Piclib', keeperRevision: 'rk1', remove: '2', removePath: 'Inbox/a.jpg', removeRootName: 'Piclib', removeRevision: 'rr1', consolidationSummary: ''},
      {sha256: 'b', bytes: '5000', keeper: '3', keeperPath: '2023/b.jpg', keeperRootName: 'Piclib', keeperRevision: 'rk2', remove: '4', removePath: 'Imports/sub/b.jpg', removeRootName: 'Piclib', removeRevision: 'rr2', consolidationSummary: ''},
      {sha256: 'c', bytes: '2000', keeper: '5', keeperPath: '2024/c.jpg', keeperRootName: 'Piclib', keeperRevision: 'rk3', remove: '6', removePath: 'Inbox/c.jpg', removeRootName: 'Piclib', removeRevision: 'rr3', consolidationSummary: ''},
      {sha256: 'd', bytes: '500', keeper: '7', keeperPath: 'root.jpg', keeperRootName: 'Piclib', keeperRevision: 'rk4', remove: '8', removePath: 'dup.jpg', removeRootName: 'Piclib', removeRevision: 'rr4', consolidationSummary: ''},
    ];
    const groups = groupBatchItemsByFolderPair(items);
    expect(groups).toHaveLength(3);
    expect(groups[0]?.removeFolder).toBe('Imports/sub');
    expect(groups[0]?.keeperFolder).toBe('2023');
    expect(groups[0]?.totalBytes).toBe(5000);
    expect(groups[1]?.removeFolder).toBe('Inbox');
    expect(groups[1]?.items).toHaveLength(2);
    expect(groups[1]?.totalBytes).toBe(3000);
    expect(groups[2]?.removeFolder).toBe('(root)');
    expect(groups[2]?.keeperFolder).toBe('(root)');
    expect(parentFolder('/a/b/c.jpg')).toBe('a/b');
    expect(parentFolder('single.jpg')).toBe('(root)');
  });

  it('formats megapixels and resolution percentage deltas accurately', () => {
    expect(formatMegapixels(4000, 3000)).toBe('12.0 MP');
    expect(formatMegapixels(1600, 1200)).toBe('1.92 MP');
    expect(formatMegapixels(0, 0)).toBe('Unknown MP');
    expect(resolutionDeltaLabel({width: 4000, height: 3000}, {width: 1600, height: 1200})).toBe('-84% pixels');
    expect(resolutionDeltaLabel({width: 4000, height: 3000}, {width: 4000, height: 3000})).toBe('Same resolution');
    expect(resolutionDeltaLabel({width: 1600, height: 1200}, {width: 4000, height: 3000})).toBe('+525% pixels');
    expect(resolutionDeltaLabel({width: 0, height: 0}, {width: 1600, height: 1200})).toBe('');
  });

  it('distinguishes same-second re-encodes, short bursts, and longer capture deltas', () => {
    expect(captureDeltaLabel('2024-06-01T12:00:00Z', '2024-06-01T12:00:00Z')).toEqual({label: 'Same second', likelyBurst: false});
    expect(captureDeltaLabel('2024-06-01T12:00:00Z', '2024-06-01T12:00:04Z')).toEqual({label: '±4s (possible burst)', likelyBurst: true});
    expect(captureDeltaLabel('2024-06-01T12:00:00Z', '2024-06-01T12:00:45Z')).toEqual({label: '±45s', likelyBurst: false});
    expect(captureDeltaLabel('2024-06-01T12:00:00Z', '2024-06-01T12:15:00Z')).toEqual({label: '±15m', likelyBurst: false});
    expect(captureDeltaLabel('2024-06-01T12:00:00Z', '2024-06-03T12:00:00Z')).toEqual({label: '±2d', likelyBurst: false});
    expect(captureDeltaLabel('', '2024-06-01T12:00:00Z')).toEqual({label: 'Date unknown', likelyBurst: false});
  });

  it('renders singular and plural metadata richness badges', () => {
    expect(metadataBadges({hasLocation: true, hasDescription: true, tagCount: 1, albumCount: 2, commentCount: 1})).toEqual([
      'GPS', 'Caption', '1 label', '2 albums', '1 comment',
    ]);
    expect(metadataBadges({hasLocation: false, hasDescription: false, tagCount: 0, albumCount: 0, commentCount: 0})).toEqual([]);
  });

  it('respects keeper overrides and filters out read-only unmanaged members from actionable retirements', () => {
    const hi = makeMember({fileId: '1', isHighestRes: true, rootKind: 'managed'});
    const loManaged = makeMember({fileId: '2', isHighestRes: false, rootKind: 'managed', width: 1600, height: 1200});
    const loRef = makeMember({fileId: '3', isHighestRes: false, rootKind: 'reference', width: 1200, height: 900});
    const cluster: SimilarityClusterDTO = {
      clusterId: 'c1',
      kind: 'resized_recompressed',
      memberCount: 3,
      maxPixels: '12000000',
      reclaimableBytes: '2000000',
      members: [hi, loManaged, loRef],
    };
    expect(defaultClusterKeeper(cluster)?.fileId).toBe('1');
    expect(defaultClusterKeeper(cluster, '2')?.fileId).toBe('2');
    expect(defaultClusterKeeper(cluster, 'missing')?.fileId).toBe('1');
    expect(actionableClusterOthers(cluster, '1').map((m) => m.fileId)).toEqual(['2']);
    expect(actionableClusterOthers(cluster, '2').map((m) => m.fileId)).toEqual(['1']);
  });

  it('enforces disjoint keeper/remove sets when staging near-duplicate retirements', () => {
    const first: StagedSimilarRetirement = {
      clusterId: 'c1', keeperId: '1', keeperPath: 'a.jpg', keeperRevision: 'rk1',
      removeId: '2', removePath: 'b.jpg', removeRevision: 'rr2', removeRootName: 'Piclib', bytes: 2048,
    };
    const r1 = stageSimilarRetirements([], [first]);
    expect(r1.error).toBe('');
    expect(r1.staged).toHaveLength(1);
    expect(totalStagedBytes(r1.staged)).toBe(2048);

    // Reject retiring a file that is already staged as a keeper.
    const conflict1 = stageSimilarRetirements(r1.staged, [{...first, keeperId: '3', keeperPath: 'c.jpg', removeId: '1', removePath: 'a.jpg'}]);
    expect(conflict1.error).toContain('already staged as a keeper');
    expect(conflict1.staged).toHaveLength(1);

    // Reject keeping a file that is already staged for retirement.
    const conflict2 = stageSimilarRetirements(r1.staged, [{...first, keeperId: '2', keeperPath: 'b.jpg', removeId: '3', removePath: 'c.jpg'}]);
    expect(conflict2.error).toContain('already staged for retirement');
    expect(conflict2.staged).toHaveLength(1);

    // Reject self-retirement.
    const self = stageSimilarRetirements([], [{...first, removeId: '1'}]);
    expect(self.error).toContain('must be distinct');

    // Unstaging removes cleanly.
    const afterRemove = removeStagedRetirement(r1.staged, '2');
    expect(afterRemove).toHaveLength(0);
    expect(totalStagedBytes(afterRemove)).toBe(0);
  });

  it('summarizes exact and similar match reasons with checksum, size, date, and visual confidence', () => {
    const exactSame = exactMatchReason('d5c420c0be315043', '1289748', [
      {captureDate: '2017-02-02T12:22:54Z'},
      {captureDate: '2017-02-02T12:22:54Z'},
    ]);
    expect(exactSame.badge).toBe('Identical · 100%');
    expect(exactSame.tone).toBe('ok');
    expect(exactSame.details).toContain('checksum d5c420c0…');
    expect(exactSame.details).toContain('same date (2017-02-02 12:22)');

    const exactDiffDate = exactMatchReason('d5c420c0be315043', '1289748', [
      {captureDate: '2017-02-02T12:22:54Z'},
      {captureDate: '2019-05-01T08:00:00Z'},
    ]);
    expect(exactDiffDate.tone).toBe('warn');
    expect(exactDiffDate.details).toContain('Dates differ');
    expect(exactDiffDate.details).toContain('2017-02-02 12:22');

    const keeper = makeMember({captureDate: '2024-06-01T12:00:00Z'});
    const resized = makeMember({fileId: '2', captureDate: '2024-06-01T12:00:00Z', hashDistance: 1, pixelDistance: 0.008, matchPercent: 99});
    const simOk = similarMatchReason('resized_recompressed', keeper, [resized]);
    expect(simOk.badge).toBe('Similar · 99% confidence');
    expect(simOk.tone).toBe('ok');
    expect(simOk.details).toContain('resized / re-encoded');
    expect(simOk.details).toContain('RGB 99.2%');
    expect(simOk.details).toContain('dHash Δ1');
    expect(simOk.details).toContain('date: same (2024-06-01 12:00)');

    const burst = makeMember({fileId: '3', captureDate: '2024-06-01T12:00:03Z', hashDistance: 3, pixelDistance: 0.015, matchPercent: 97});
    const simBurst = similarMatchReason('near_identical', keeper, [resized, burst]);
    expect(simBurst.badge).toBe('Similar · 97–99% confidence');
    expect(simBurst.tone).toBe('warn');
    expect(simBurst.details).toContain('possible burst');
  });

  it('allows catalog-clock retry only when keeper and extra file sourceRevisions are unchanged', () => {
    const fresh = [
      {fileId: 'k1', sourceRevision: 'rev-k', status: 'present', rootStatus: 'available', rootKind: 'managed'},
      {fileId: 'r1', sourceRevision: 'rev-r', status: 'present', rootStatus: 'available', rootKind: 'managed'},
    ];
    expect(exactGroupStillMatches(fresh, {fileId: 'k1', sourceRevision: 'rev-k'}, [{fileId: 'r1', sourceRevision: 'rev-r'}])).toBe(true);
    expect(exactGroupStillMatches(fresh, {fileId: 'k1', sourceRevision: 'rev-k'}, [{fileId: 'r1', sourceRevision: 'stale-rev'}])).toBe(false);
    expect(exactGroupStillMatches([{...fresh[0]!, status: 'missing'}, fresh[1]!], {fileId: 'k1', sourceRevision: 'rev-k'}, [{fileId: 'r1', sourceRevision: 'rev-r'}])).toBe(false);
    expect(exactGroupStillMatches([fresh[0]!, {...fresh[1]!, rootKind: 'reference'}], {fileId: 'k1', sourceRevision: 'rev-k'}, [{fileId: 'r1', sourceRevision: 'rev-r'}])).toBe(false);
  });

  it('detects placeholder names and previews retained name and metadata merges', () => {
    expect(isPlaceholderPhotoName('(no name)')).toBe(true);
    expect(isPlaceholderPhotoName('(noname)')).toBe(true);
    expect(isPlaceholderPhotoName('IMG_20240601_120000')).toBe(true);
    expect(isPlaceholderPhotoName('Beach Sunset')).toBe(false);
    expect(extractMeaningfulPhotoName('(no name)', '2021/2021-08/2021-08-01 - 10-52-40 - Beach Sunset - v1 (abc).jpg')).toBe('Beach Sunset');
    expect(extractMeaningfulPhotoName('(no name)', '2021/2021-08/2021-08-01 - 10-52-40 - (no name) - v1 (def).jpg')).toBe('');
    expect(extractMeaningfulPhotoName('', 'UnknownDate/undated - (no name) (abc).jpg')).toBe('');
    expect(extractMeaningfulPhotoName('', '2023/2023-06/2023-06-17 - IMG-20230617-WA0003.jpg - v1 (8pa).jpg')).toBe('');
    expect(extractMeaningfulPhotoName('', 'UnknownDate/undated - Grandma Portrait (abc).jpg')).toBe('Grandma Portrait');

    const keeper = {fileId: 'f1', photoId: '1', description: '(no name)', path: 'UnknownDate/undated - (no name) (a).jpg', captureDate: '2021-08-01T10:52:40Z', tagCount: 0, albumCount: 0, commentCount: 0, hasLocation: false};
    const namedCopy = {fileId: 'f2', photoId: '2', description: 'Sunset at Santorini', path: '2021/Sunset.jpg', captureDate: '2021-08-01T10:52:40Z', tagCount: 2, albumCount: 1, commentCount: 1, hasLocation: true};
    expect(mergePreviewSummary(keeper, [namedCopy])).toBe('name "Sunset at Santorini", GPS, labels, album, 1 comment');
    expect(mergePreviewSummary(namedCopy, [keeper])).toBe('');
    const details = mergePreviewDetails(keeper, [namedCopy]);
    expect(details.incomingName).toBe('Sunset at Santorini');
    expect(details.incomingNameFromFileId).toBe('f2');
    expect(details.survivingName).toBe('Sunset at Santorini');
    const keptNamed = mergePreviewDetails(namedCopy, [keeper]);
    expect(keptNamed.incomingName).toBe('');
    expect(keptNamed.keeperRetainedName).toBe('Sunset at Santorini');
    expect(keptNamed.survivingName).toBe('Sunset at Santorini');

    // Tier 1 camera stem (e.g. P9040387) beats Tier 0 "(no name)" in merge & survival preview.
    expect(extractOriginalStemFromPath('2013/2013-09/2013-09-04 - 13-25-28 - P9040387 (2x0).orf')).toBe('P9040387');
    expect(photoNameTier('', '2013/2013-09/2013-09-04 - 13-25-28 - P9040387 (2x0).orf')).toEqual({tier: 1, name: 'P9040387'});
    expect(photoNameTier('', '2013/2013-09/2013-09-04 - 13-25-28 - (no name) (0008ec9c).orf')).toEqual({tier: 0, name: ''});
    const unnamedOrf = {fileId: 'f10', photoId: '101b', description: '', path: '2013/2013-09/2013-09-04 - 13-25-28 - (no name) (0008ec9c).orf', captureDate: '2013-09-04T13:25:28Z', tagCount: 0, albumCount: 0, commentCount: 0, hasLocation: false};
    const cameraOrf = {fileId: 'f11', photoId: '2x0', description: '', path: '2013/2013-09/2013-09-04 - 13-25-28 - P9040387 (2x0).orf', captureDate: '2013-09-04T13:25:28Z', tagCount: 0, albumCount: 0, commentCount: 0, hasLocation: false};
    const orfTransfer = mergePreviewDetails(unnamedOrf, [cameraOrf]);
    expect(orfTransfer.incomingName).toBe('P9040387');
    expect(orfTransfer.incomingNameFromFileId).toBe('f11');
    const orfKept = mergePreviewDetails(cameraOrf, [unnamedOrf]);
    expect(orfKept.incomingName).toBe('');
    expect(orfKept.keeperRetainedName).toBe('P9040387');
    expect(compareCatalogId('2x0', '101b')).toBeLessThan(0);
  });

  it('highlights differing dates and prefers the earlier plausible date while ignoring 1970', () => {
    const now = Date.parse('2026-12-29T15:00:00Z');
    expect(isPlausibleCaptureDate('1970-01-01T00:00:00Z', now)).toBe(false);
    expect(isPlausibleCaptureDate('1980-01-01T00:00:00Z', now)).toBe(false);
    expect(isPlausibleCaptureDate('2027-02-01T00:00:00Z', now)).toBe(false);
    expect(isPlausibleCaptureDate('2018-07-14T15:22:08Z', now)).toBe(true);

    const analyzed = analyzeGroupDates([
      {fileId: 'a', captureDate: '1970-01-01T00:00:00Z'},
      {fileId: 'b', captureDate: '2024-11-03T09:10:00Z'},
      {fileId: 'c', captureDate: '2018-07-14T15:22:08Z'},
    ], now);
    expect(analyzed.datesDiffer).toBe(true);
    expect(analyzed.preferredFileId).toBe('c');
    expect(analyzed.preferredDate).toBe('2018-07-14 15:22');
    expect(analyzed.byFileId['a']?.tag).toBe('implausible');
    expect(analyzed.byFileId['b']?.tag).toBe('later');
    expect(analyzed.byFileId['c']?.tag).toBe('earlier');

    const laterKeeper = {photoId: '1', description: 'Trip', path: 'a.jpg', captureDate: '2024-11-03T09:10:00Z', tagCount: 0, albumCount: 0, commentCount: 0, hasLocation: false};
    const earlierCopy = {photoId: '2', description: 'Trip', path: 'b.jpg', captureDate: '2018-07-14T15:22:08Z', tagCount: 0, albumCount: 0, commentCount: 0, hasLocation: false};
    expect(mergePreviewSummary(laterKeeper, [earlierCopy])).toBe('earlier date (2018-07-14 15:22)');

    const epochKeeper = {...laterKeeper, captureDate: '1970-01-01T00:00:00Z'};
    expect(mergePreviewSummary(epochKeeper, [earlierCopy])).toBe('plausible date (2018-07-14 15:22)');
  });
});
