export interface ErrorGuidance {
  title: string;
  hint: string;
  action: 'rescan' | 'refresh' | 'recovery';
  raw: string;
}

export function explainOperationError(raw: string): ErrorGuidance {
  const detail = raw.trim();
  const lower = detail.toLowerCase();
  if (!detail) {
    return {
      title: 'Operation stopped before completing',
      hint: 'Inspect per-file outcomes below or open Recovery & purge for full details.',
      action: 'recovery',
      raw: detail,
    };
  }
  if (lower.includes('source_changed') || lower.includes('source_hash_changed') || lower.includes('identity changed')) {
    return {
      title: 'A source file changed on disk since the last scan',
      hint: 'Rescan the source folder to refresh its checksum, then generate a fresh preview.',
      action: 'rescan',
      raw: detail,
    };
  }
  if (lower.includes('permission denied') || lower.includes('operation not permitted') || lower.includes('read-only')) {
    return {
      title: 'macOS or filesystem permissions blocked writing',
      hint: 'Grant folder write permissions in macOS (or switch to Clone / copy if the unmanaged folder is read-only).',
      action: 'refresh',
      raw: detail,
    };
  }
  if (lower.includes('no space') || lower.includes('enospc') || lower.includes('lacks space')) {
    return {
      title: 'Not enough free disk space on the destination volume',
      hint: 'Free up space (or place the managed folder on the same APFS volume for zero-copy clones) and retry.',
      action: 'refresh',
      raw: detail,
    };
  }
  if (lower.includes('write approval') || lower.includes('write authority')) {
    return {
      title: 'Managed folder write consent is not enabled',
      hint: 'Approve writes for the managed destination in the Folders tab, then generate a fresh preview.',
      action: 'refresh',
      raw: detail,
    };
  }
  if (lower.includes('conflict') || lower.includes('revision') || lower.includes('destination_changed')) {
    return {
      title: 'Library or destination changed while the job was queued',
      hint: 'Completed file checkpoints were kept. Generate a fresh preview for any remaining files.',
      action: 'refresh',
      raw: detail,
    };
  }
  if (lower.includes('shared_inode') || lower.includes('hard link')) {
    return {
      title: 'Files share the same physical inode (hard link)',
      hint: 'Choose an independent copy as the keeper before retiring or cloning.',
      action: 'recovery',
      raw: detail,
    };
  }
  return {
    title: 'Operation needs review',
    hint: 'Completed checkpoints were retained safely. Inspect the per-file outcomes below before retrying or undoing.',
    action: 'recovery',
    raw: detail,
  };
}
