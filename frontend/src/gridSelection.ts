import type { BrowseItem, BrowseResult } from './contracts';

export const browsePageSize = 200;
// The browse API accepts page offsets through 1,000,000.
const lastBrowseIndex = 1_000_000 + browsePageSize - 1;
export const selectionChanged = 'The photo results changed. Your previous selection was kept; try again.';

export async function resolveGridSelection(
  first: number, last: number, snapshot: Pick<BrowseResult, 'revision' | 'total'>,
  read: (offset: number) => BrowseResult | Promise<BrowseResult>,
  signal: AbortSignal, progress: (count: number) => void,
): Promise<Map<string, BrowseItem>> {
  const start = Math.min(first, last), end = Math.max(first, last);
  if (start < 0 || end >= snapshot.total) throw Error(selectionChanged);
  if (end > lastBrowseIndex) throw Error('This range exceeds the browse limit. Narrow the results with filters first.');
  const result = new Map<string, BrowseItem>();
  for (let offset = Math.floor(start / browsePageSize) * browsePageSize; offset <= end; offset += browsePageSize) {
    signal.throwIfAborted();
    const page = await read(offset);
    signal.throwIfAborted();
    if (page.revision !== snapshot.revision || page.total !== snapshot.total) throw Error(selectionChanged);
    if (page.offset !== offset || page.items.length !== Math.min(browsePageSize, snapshot.total - offset)) {
      throw Error('The server returned an incomplete photo range.');
    }
    for (const photo of page.items.slice(Math.max(start - offset, 0), end - offset + 1)) {
      if (!photo.id || result.has(photo.id)) throw Error('The server returned an invalid photo range.');
      result.set(photo.id, photo);
    }
    progress(result.size);
  }
  return result;
}
