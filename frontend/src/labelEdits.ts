import {APIError,type Client} from './api';
import type {TagMembershipDTO, TagOutcomeDTO} from './contracts';
import {freezeTagSelection, type TagChoice, type TagTarget} from './tagSelection';

type Action = 'add' | 'remove';
type GroupedMutation = (input: Parameters<Client['library']['mutateTags']>[0], group: string) => ReturnType<Client['library']['mutateTags']>;
export type LabelEdit = {action: Action; label: string; tag?: TagChoice; count: number};
type SavedEdit = {action: Action; tag: TagChoice; photos: string[]};
export type LabelUndo = {edits: SavedEdit[]; revisions: Map<string, string>};
export type LabelResult = {edit: LabelEdit; changed: number; issues: TagOutcomeDTO[]; error?: string; nameTaken?: boolean};

function* batches<T>(items: readonly T[], size = 100) {
  for (let i = 0; i < items.length; i += size) yield items.slice(i, i + size);
}

function changeGroup(): string {
  // getRandomValues also works when the browser listener is on plain HTTP.
  const bytes = crypto.getRandomValues(new Uint8Array(16));
  bytes[6] = (bytes[6]! & 0x0f) | 0x40;
  bytes[8] = (bytes[8]! & 0x3f) | 0x80;
  const hex = Array.from(bytes, value => value.toString(16).padStart(2, '0')).join('');
  return `${hex.slice(0,8)}-${hex.slice(8,12)}-${hex.slice(12,16)}-${hex.slice(16,20)}-${hex.slice(20)}`;
}

export async function labelMembership(api: Client['library'], ids: string[], tags: TagChoice[]) {
  const counts = new Map<string, TagMembershipDTO>();
  const photos: TagTarget[] = [];
  let revision = '';
  for (const photoIds of batches(ids)) {
    const result = await api.tagSelection({photoIds, tagIds: tags.map(tag => tag.id), cursor: '', limit: '100'});
    if (result.conflicts.length || result.photos.length !== photoIds.length ||
        new Set(result.photos.map(photo => photo.photoId)).size !== photoIds.length ||
        result.photos.some(photo => !photoIds.includes(photo.photoId))) {
      throw Error('Some photos are no longer available. Review your selection before applying labels.');
    }
    if (revision && revision !== result.revision) throw Error('The library changed while reading labels. Refresh and try again.');
    revision = result.revision;
    photos.push(...result.photos.map(photo => ({id: photo.photoId, revision: photo.revision})));
    if (tags.length && (result.tags.length !== tags.length || new Set(result.tags.map(row => row.tagId)).size !== tags.length ||
        result.tags.some(row => !tags.some(tag => tag.id === row.tagId) || BigInt(row.total) !== BigInt(photoIds.length) ||
          BigInt(row.assigned) < 0n || BigInt(row.assigned) > BigInt(row.total)))) {
      throw Error('Could not verify label membership. Reload labels and try again.');
    }
    for (const row of result.tags) {
      const previous = counts.get(row.tagId);
      if (previous && previous.revision !== row.revision) throw Error('A label changed while loading. Refresh and try again.');
      counts.set(row.tagId, {...row, assigned: String(BigInt(previous?.assigned ?? '0') + BigInt(row.assigned)), total: String(ids.length)});
    }
  }
  if (tags.some(tag => !counts.has(tag.id))) throw Error('A label is no longer available. Refresh and try again.');
  return {counts, photos: freezeTagSelection(photos)};
}

export async function saveLabelEdits(
  api: Client['library'], edits: readonly LabelEdit[], targets: readonly TagTarget[],
  active: () => boolean, undo?: LabelUndo, mutate: GroupedMutation = input => api.mutateTags(input),
) {
  const group = changeGroup();
  const revisions = new Map(undo?.revisions ?? freezeTagSelection(targets).map(photo => [photo.id, photo.revision]));
  const saved: LabelUndo = {edits: [], revisions};
  const blocked = new Set<string>();
  const results: LabelResult[] = [];
  const work = undo ? [...undo.edits].reverse().map(({action,tag,photos}) => ({
    edit: {action: action === 'add' ? 'remove' : 'add', label: tag.label, tag, count: photos.length} satisfies LabelEdit, ids: photos,
  })) : edits.map(edit => ({edit, ids: targets.map(photo => photo.id)}));
  for (const {edit, ids} of work) {
    if (!active()) break;
    const result: LabelResult = {edit, changed: 0, issues: []};
    results.push(result);
    const applied: string[] = [];
    let tag = edit.tag;
    for (const id of ids) {
      if (blocked.has(id)) result.issues.push({photoId:id, revision:revisions.get(id)!, status:'conflict', message:'Skipped after an earlier change could not be verified.'});
    }
    try {
      const eligible = ids.filter(id => !blocked.has(id));
      if (!eligible.length) continue;
      tag ??= await api.createTag({label:edit.label});
      for (let offset=0;offset<eligible.length;offset+=100) {
        if (!active()) break;
        const batch=eligible.slice(offset,offset+100);
        const photos = batch.map(photoId => ({photoId, expectedRevision: revisions.get(photoId)!}));
        let receipt;
        try {
          receipt = await mutate({tagId:tag.id, expectedTagRevision:tag.revision, action:edit.action, photos}, group);
          if (receipt.tag.id !== tag.id || receipt.outcomes.length !== batch.length ||
              new Set(receipt.outcomes.map(row => row.photoId)).size !== batch.length ||
              receipt.outcomes.some(row => !batch.includes(row.photoId) || !['applied','unchanged','conflict','not_found'].includes(row.status) ||
                (['applied','unchanged'].includes(row.status) && !/^[1-9]\d*$/.test(row.revision)))) {
            throw Error('The server did not confirm every photo change.');
          }
        } catch (cause) {
          for (const photoId of batch) {
            blocked.add(photoId);
            result.issues.push({photoId, revision:revisions.get(photoId)!, status:'conflict', message:'Change not confirmed. Refresh before trying again.'});
          }
          for (const photoId of eligible.slice(offset+batch.length)) {
            result.issues.push({photoId,revision:revisions.get(photoId)!,status:'not_attempted',message:'Not attempted after the earlier batch failed.'});
          }
          throw cause;
        }
        tag = receipt.tag;
        for (const row of receipt.outcomes) {
          if (row.status === 'applied') { applied.push(row.photoId); result.changed++; }
          if (row.status === 'applied' || row.status === 'unchanged') revisions.set(row.photoId, row.revision);
          else { blocked.add(row.photoId); result.issues.push(row); }
        }
      }
    } catch (cause) {
      result.error = cause instanceof Error ? cause.message : String(cause);
      if (!tag && cause instanceof APIError && cause.status === 409) result.nameTaken = true;
      if (undo) for (const id of ids) blocked.add(id);
    }
    if (!undo && tag && applied.length) saved.edits.push({action:edit.action,tag,photos:applied});
  }
  return {results, undo: saved.edits.length ? saved : undefined};
}
