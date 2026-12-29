# Mass Duplicate Detection & Safe Space Reclamation Plan

> **Audience**: Engineering & autonomous coding agents (LLMs). Each phase below is self-contained with exact target files, data structures, invariants, edge cases, and verification commands.

---

## 1. Executive Summary

`piclib` already provides cryptographically verified exact-duplicate inspection, perceptual similarity scoring, metadata merging, and journaled recovery-area retirement. However, **reducing duplicates at library scale (hundreds to tens of thousands of files) and actually reclaiming disk space is currently impractical**:

1. **Exact duplicate triage is unprioritized and single-file**: Groups are ordered by SHA-256 hash rather than reclaimable bytes, and cleanup requires retiring one file per operation with multiple manual confirmations.
2. **Perceptual similarity cannot triage large libraries**: Descriptor extraction runs 8 files per manual click, discovery is anchor-only (one selected photo at a time), and 8-bit LSH bands saturate the `1,000,000` comparison budget on large catalogs.
3. **Retirement reclaims zero disk space**: Retired files are renamed into root-local recovery on the same volume, and the 30-day recovery purge has not been implemented yet.

This document specifies a **5-phase implementation plan** to deliver fast, high-confidence mass duplicate detection and safe disk-space reclamation while preserving all existing `piclib` safety guarantees:

- **Phase 1**: Ranked/filtered exact-duplicate triage + multi-file batch cleanup operations with single-pass verification.
- **Phase 2**: Guarded recovery purge (actual disk-space reclamation with live-keeper re-verification, cooling-off window, and optional OS Trash).
- **Phase 3**: Safe batch metadata, tag, and album consolidation prior to exact-copy retirement.
- **Phase 4**: Background similarity analysis job, 16-bit LSH band indexing for `resized_recompressed` matches, and a global ranked near-duplicate/low-res review queue.
- **Phase 5 (Optional / macOS APFS & CoW)**: Zero-loss Copy-on-Write clone deduplication (`clonefile`) for same-volume exact copies where the user wants to keep all paths intact.

---

## 2. Codebase Findings

All findings below were verified against the current repository state.

### 2.1 Exact Duplicate Discovery & Triage
- **Arbitrary ordering, no savings ranking, no filters**:
  - [internal/catalog/duplicates.go](./internal/catalog/duplicates.go) (`ExactGroups`, `exactGroupsQuery`) orders groups by `o.sha256` in fixed pages of 50. It does not compute reclaimable bytes (`(count(*) - 1) * min(f.size_bytes)`), cannot filter to `managed`-only actionable groups, and cannot scope by root, folder prefix, or minimum file size.
- **Single-file UI workflow**:
  - [frontend/src/DuplicateReview.svelte](./frontend/src/DuplicateReview.svelte) requires clicking each SHA-256 group, picking one keeper radio, picking one remove radio, checking two approval boxes, and submitting one cleanup request per duplicate copy.

### 2.2 Cleanup Execution & I/O Bottlenecks
- **Hard 1-file operation limit**:
  - [internal/operations/cleanup.go](./internal/operations/cleanup.go) (`Engine.cleanup`) rejects any plan with `len(op.Plan.Files) != 1`.
  - [internal/catalog/duplicate_cleanup.go](./internal/catalog/duplicate_cleanup.go) (`CleanupGuard`) stores only a single `File ObservedFile` rather than per-file or per-group keeper guards.
- **Redundant disk reads per retired file**:
  - [internal/operations/cleanup.go](./internal/operations/cleanup.go) calls `keeper()` (which runs `source.Verifier.Verify` to re-hash the entire keeper file) **three times** per retired file (initial check, pre-rename check, post-checkpoint check), plus hashes the removed copy, plus optionally reads both files again in `compareCopies`. For a 40 MB RAW, retiring one copy reads ~240 MB from disk.

### 2.3 Space Reclamation Gap
- **Zero bytes freed by retirement**:
  - `Engine.cleanup` moves the retired file to `f.Recovery` via `src.RecoverRename` on the same volume.
  - [internal/catalog/recovery.go](./internal/catalog/recovery.go) (`RecoverySummary`) already tracks `TrackedBytes` and 30-day `EligibleBytes` (`recovered_at <= unixepoch() - 2592000`), and [frontend/src/FileOperations.svelte](./frontend/src/FileOperations.svelte) displays them, explicitly stating *"After 30 days it is eligible for a separately designed purge, not deleted."*
  - No purge operation, endpoint, or UI action exists yet.

### 2.4 Metadata & Relationship Preservation
- **Manual, field-by-field, single-pair merge only**:
  - [internal/catalog/duplicates.go](./internal/catalog/duplicates.go) (`MergeDuplicateMetadata`) copies 1–5 explicitly chosen `metadata_values` rows (`description`, `tags`, `rating`, `capture_date`, `location`) from one photo to another.
  - It does not union `tags` (it overrides), does not transfer `album` memberships, and does not classify exact groups as "zero-loss / conflict-free" for safe batching.

### 2.5 Perceptual Similarity Scaling Limits
- **Manual 8-file stepping**:
  - [frontend/src/SimilarityReview.svelte](./frontend/src/SimilarityReview.svelte) calls `client.library.analyzeSimilarity({after: cursor, limit: 8})` only on explicit button clicks; there is no background job in `internal/jobs`.
- **Anchor-only UX**:
  - Users must select a photo in the library grid and click *"Inspect selected picture's candidates"* (`POST /api/v1/duplicates/candidates`). There is no global queue of `resized_recompressed` or `low_resolution_candidates` clusters, even though [internal/catalog/statistics_similarity.go](./internal/catalog/statistics_similarity.go) already flags those categories.
- **8-bit LSH band saturation**:
  - [internal/catalog/migrations/010_similarity.sql](./internal/catalog/migrations/010_similarity.sql) stores `similarity_bands(recipe, band, value, file_id)` with `band BETWEEN 0 AND 7` and `value BETWEEN 0 AND 255`.
  - At `N = 50,000–100,000` photos, each 8-bit bucket averages `200–400` entries, causing [statisticsSimilarity](./internal/catalog/statistics_similarity.go) to exceed `statisticsSimilarityBudget = 1_000_000` and fail atomically.
- **Per-pixel interface dispatch in descriptor extraction**:
  - [internal/similarity/descriptor.go](./internal/similarity/descriptor.go) (`FromImage`) invokes `img.At(x, y).RGBA()` inside a 4-level nested loop over the `24×24` grid and `9×8` hash grid.

---

## 3. Non-Negotiable Safety & Build Invariants

Every phase **must** preserve these repository invariants:

1. **No automatic or silent deletion**: Every retirement, metadata consolidation, or recovery purge requires an explicit user preview and confirmation token/flags bound to the current catalog/source revisions.
2. **Unmanaged roots remain strictly read-only**: Only `kind = 'managed'` roots with active explicit write authority (`write_authorities`) may be modified, retired from, or purged.
3. **Live verification before destructive or rename boundaries**: File identity (`source.Signature`) and SHA-256 must be revalidated against live storage before retiring or purging.
4. **Visual similarity never authorizes automatic exact-style deletion**: Near-duplicates/low-res copies always require explicit side-by-side human review before queuing retirement.
5. **Reversible first, permanent second**: Duplicate reduction always retires to root-local recovery first; permanent space reclamation happens only via the guarded recovery purge flow (or zero-loss CoW clone on supported filesystems).
6. **Idempotent, conflict-safe APIs**: Mutating operations use canonical UUID `requestId` values with request-digest idempotency (`ErrConflict` on payload mismatch or stale catalog/source revision).
7. **Build & contract discipline**:
   - `CGO_ENABLED=0` with `-tags="purego,production"`.
   - Any DTO change in `internal/runtimehost` requires running `make generate` so [frontend/src/contracts.ts](./frontend/src/contracts.ts) stays in sync (`make contracts-check`).
   - Database migrations are strictly sequential (`035_*.sql`, `036_*.sql`, …) in [internal/catalog/migrations/](./internal/catalog/migrations).

---

## 4. Implementation Phases (LLM Execution Spec)

---

### Phase 1: Ranked Exact-Duplicate Triage & Multi-File Batch Cleanup

#### Objective
Enable users to find the largest actionable exact-duplicate savings immediately and retire dozens/hundreds of verified exact copies in a single resumable, cancellable, undoable journaled operation with 3–4× less disk I/O.

#### 1.1 Backend — Catalog Queries & Batch Plan Model
- **Files**:
  - [internal/catalog/duplicates.go](./internal/catalog/duplicates.go)
  - [internal/catalog/duplicate_cleanup.go](./internal/catalog/duplicate_cleanup.go)
  - [internal/catalog/operations.go](./internal/catalog/operations.go)
- **Changes**:
  1. **Extend `ExactGroups` query** (add `ExactGroupQuery` struct or new method `ExactGroupsPage`):
     - Support `Sort`: `"reclaimable_desc"` (default for triage), `"copies_desc"`, `"sha256_asc"` (preserve backward compatibility).
     - Support filters:
       - `ManagedOnly bool` (at least 1 copy in a `managed` root and at least 1 `present` keeper overall),
       - `RootID ID` (optional: groups containing at least one file in this root),
       - `PathPrefix string` (optional: groups with at least one file matching relative path prefix),
       - `MinBytes int64` (optional: `min(f.size_bytes) >= ?`).
     - Compute per-group `ReclaimableBytes = (Copies - 1) * Bytes` and `ManagedCopies` count (files in `managed` roots with `status='present'`).
     - Return aggregate `ExactSummary`: `TotalGroups`, `TotalExtraCopies`, `TotalReclaimableBytes`, `ActionableManagedBytes`.
     - Use deterministic keyset or offset pagination consistent with the chosen sort (`ORDER BY reclaimable DESC, o.sha256 ASC`).
  2. **Add dry-run Batch Cleanup Planner** (`Store.PreviewBatchExactCleanup`):
     - Input: filter/selected SHA-256 hashes (capped, e.g. up to 500 groups / 2,000 files per batch), keeper rule:
       - `"score"` (existing `ExactMembers` ranking),
       - `"prefer_root"` (with `PreferredRootID`),
       - `"prefer_prefix"` (with `PreferredPrefix`),
       - `"shortest_path"`.
     - For each group:
       - Choose 1 keeper (`status='present'`, active authorized root, no extraction warnings).
       - Mark other `present` copies in `managed` roots as candidates to retire.
       - **Skip & record explicit reason** for any candidate that:
         - is in an `unmanaged` root (`"unmanaged_root"`),
         - has extraction warnings (`"extraction_warnings"`),
         - belongs to a distinct photo with non-empty metadata/tags/albums/comments that differ from the keeper (`"metadata_differs"` — until Phase 3 consolidation is opted in),
         - belongs to an accepted non-trivial version unless `AllowVersionRemoval` is set (`"version_member"`).
     - Return a deterministic preview: `Items []BatchCleanupItem` (each with `Keeper`, `Remove`, `Bytes`, `SHA256`), `Skipped []BatchCleanupSkip`, `TotalReclaimableBytes`, `CatalogRevision`.
  3. **Extend `CleanupGuard` & `OperationPlan` for multi-file cleanup**:
     - Keep existing single-file `CleanupGuard.File` JSON-compatible for historical operations already in SQLite.
     - Add `CleanupGuard.Keepers map[string]ObservedFile` (keyed by `SHA256` or `OperationFile.Ordinal`) and `KeeperRoots map[ID]AuthorizedRoot` (or embed `Keeper` + `KeeperRoot` per `OperationFile` when `Mode == "cleanup"`).
     - Update `operationDestinationAuthority` and `checkCleanup` in [internal/catalog/duplicate_cleanup.go](./internal/catalog/duplicate_cleanup.go) to validate read authority for every referenced keeper root, write authority for every removed file's managed source root, and live catalog state for every keeper file.

#### 1.2 Backend — Multi-File Cleanup Engine & Single-Pass I/O
- **File**: [internal/operations/cleanup.go](./internal/operations/cleanup.go)
- **Changes**:
  1. Remove the `len(op.Plan.Files) != 1` restriction; iterate over `op.Plan.Files` using `entries[i]` (1-based `ordinal := i + 1`) following the same checkpoint/cancellation/crash-recovery pattern as multi-file move/copy in [internal/operations/engine.go](./internal/operations/engine.go).
  2. **Eliminate redundant hashing without weakening safety**:
     - Cache verified keeper `(fileID, signature, sha256)` within a single batch execution so if 3 copies share 1 keeper, the keeper's full bytes are hashed once (while `permit()` still re-checks `Inspect(keeper) == signature` at every rename boundary).
     - When `ByteCompare` is enabled, compute both files' SHA-256 **in the same streaming pass** as `compareCopies` (using `io.TeeReader` into two `sha256.New()` hashers) instead of running `Verify(keeper)` + `Verify(remove)` + `compareCopies(keeper, remove)` separately.
  3. Ensure `undo` in [internal/operations/undo.go](./internal/operations/undo.go) restores all retired entries in a multi-file cleanup operation cleanly.

#### 1.3 Backend — HTTP API & Typed Contracts
- **Files**:
  - [internal/runtimehost/duplicates.go](./internal/runtimehost/duplicates.go)
  - [internal/runtimehost/gentypes/main.go](./internal/runtimehost/gentypes/main.go) (if new DTOs need registration)
- **Endpoints**:
  - Extend `POST /api/v1/duplicates/exact` to accept optional `sort`, `managedOnly`, `rootId`, `pathPrefix`, `minBytes` and return `summary` + `reclaimableBytes`/`managedCopies` per group.
  - Add `POST /api/v1/duplicates/cleanup/preview` (owner-only, read-only dry run returning preview + signed/revision-bound plan token or exact item list).
  - Add `POST /api/v1/duplicates/cleanup/batch` (owner-only, requires `requestId`, `expectedRevision`, `confirmed`, `versionRemovalConfirmed`, `byteCompare`, and exact list of `(keeper, keeperRevision, remove, removeRevision)` pairs).
- Run `make generate` to update [frontend/src/contracts.ts](./frontend/src/contracts.ts).

#### 1.4 Frontend — Bulk Exact-Duplicate Triage UI
- **File**: [frontend/src/DuplicateReview.svelte](./frontend/src/DuplicateReview.svelte)
- **Changes**:
  - Add summary banner showing total exact groups and actionable managed reclaimable bytes (human-readable MB/GB).
  - Add sort selector (`Largest space savings`, `Most copies`, `Hash order`) and filters (`Managed actionable only`, `Root`, `Folder prefix`, `Min size`).
  - Add **"Batch cleanup planner"** section:
    - Keeper policy selector (`Highest score`, `Prefer root`, `Prefer folder prefix`, `Shortest path`).
    - **"Preview batch plan"** button → renders a review table of planned retirements (keeper path → retired path, bytes) and a collapsible list of skipped files with exact skip reasons.
    - Explicit approval checkboxes + **"Queue batch retirement to recovery"** button, linking to Activity / File recovery for progress and undo.

#### 1.5 Phase 1 Verification & Acceptance Criteria
- **Unit & crash tests to add**:
  - `internal/catalog/duplicates_test.go`: sort by reclaimable bytes, managed-only filter, root/prefix/min-size filters, batch planner skip reasons (unmanaged, warnings, metadata conflict, version member).
  - `internal/operations/cleanup_test.go`: multi-file batch cleanup (e.g. 5 files across 2 SHA-256 groups), crash-point recovery (`before_retire`, `source_renamed`, `retired`) at ordinal 2, safe cancellation mid-batch, and full batch undo.
  - `internal/runtimehost/duplicates_test.go`: HTTP auth (non-owner rejected), stale revision `409`, idempotent replay on same `requestId`, payload mismatch `409`.
  - `frontend/src/DuplicateReview.test.ts`: sort/filter controls, batch preview rendering, skipped reasons display, disabled submit until confirmations checked.
- **Commands**:
  ```sh
  make generate && make contracts-check
  go test -tags="purego,production" ./internal/catalog ./internal/operations ./internal/runtimehost -run 'Duplicate|Cleanup|Exact'
  npm --prefix frontend test -- DuplicateReview
  ```

---

### Phase 2: Guarded Recovery Purge (Actual Disk-Space Reclamation)

#### Objective
Allow the library owner to safely and permanently reclaim disk space from retired recovery files while guaranteeing no last remaining copy of a photo is accidentally destroyed.

#### 2.1 Database Migration & Catalog Model
- **New migration**: `internal/catalog/migrations/035_recovery_purge.sql`
  - Add purge tracking columns on `operation_entries` (or a dedicated `recovery_purges` + `recovery_purge_items` audit table so `operation_entries` retains historical manifests):
    - `purged_at INTEGER NOT NULL DEFAULT 0`
    - `purge_mode TEXT NOT NULL DEFAULT '' CHECK(purge_mode IN ('','trash','unlink'))`
    - `purge_operation_id TEXT NOT NULL DEFAULT ''`
  - Update [internal/catalog/recovery.go](./internal/catalog/recovery.go) (`RecoverySummary`) to exclude entries with `purged_at > 0` from `TrackedBytes` and `EligibleBytes`, and optionally report `PurgedBytes`.
- **Catalog queries** ([internal/catalog/recovery.go](./internal/catalog/recovery.go)):
  - `RecoveryItems(ctx, filter)` listing unpurged retired/undo recovery entries with: `OperationID`, `Ordinal`, `RootID`, `RecoveryPath`, `OriginalPath`, `SHA256`, `SizeBytes`, `RecoveredAt`, `AgeDays`, `Eligible30d bool`, and **`LiveKeeperCount int`** (count of `file_instances` with `status='present'`, active root, `p.deleted=0`, and matching `o.sha256`).
  - `MarkRecoveryPurged(ctx, opID, ordinal, purgeOpID, mode, purgedAt)` updating the entry state cleanly while preserving manifest metadata.

#### 2.2 Backend — Guarded Purge Engine
- **Files**:
  - New: `internal/operations/purge.go`
  - [internal/source/](./internal/source) (add verified `RemoveRecovered(ctx, relPath, expectedSig, expectedSHA256, permit)` and optional macOS Trash helper using `purego` / safe AppleScript/NSFileManager or `os.Remove` with explicit mode)
- **Safety rules in `Engine.purgeRecovery`**:
  1. Require owner role + active `write_authorities` on the recovery file's managed root.
  2. Inspect `entry.Recovery` and verify `source.Signature` matches `entry.Recovered` (and optionally verify SHA-256 matches `entry.SHA256` before unlinking).
  3. **Live-keeper check (mandatory)**:
     - If the entry came from a `cleanup` operation (duplicate retirement): verify at least one live keeper with matching `SHA256` exists in the catalog **and** is currently `Inspect`-able on disk with matching signature.
     - If no live keeper is currently reachable (e.g., keeper root is offline or file changed), **abort that item with an explicit error** unless the user passed `AllowUnverifiedKeeper: true` for that specific item in the confirmed purge request.
  4. **Cooling-off check**:
     - Default filter only selects items with `recovered_at <= now - 30 days`.
     - Immediate purge (`OverrideCoolingOff: true`) requires an explicit separate boolean confirmation in the API command.
  5. Execute `trash` or `unlink`, checkpoint `purged_at` in SQLite, and emit reclaimed byte total in the operation result.
  6. Ensure `undo` on an operation whose recovery files have been purged returns a clear conflict error (`"recovery files already purged"`) instead of failing opaquely.

#### 2.3 Backend — HTTP API & Contracts
- **Files**:
  - [internal/runtimehost/operations.go](./internal/runtimehost/operations.go) (or `duplicates.go` / `http.go`)
- **Endpoints**:
  - `POST /api/v1/operations/recovery/items` (owner-only, lists unpurged recovery items with `liveKeeperCount`, `eligible30d`, `bytes`).
  - `POST /api/v1/operations/recovery/purge` (owner-only, idempotent `requestId`, `items []{operationId, ordinal}`, `mode: "trash" | "unlink"`, `overrideCoolingOff`, `allowUnverifiedKeeper`, `confirmed`).
- Run `make generate`.

#### 2.4 Frontend — Recovery Space Reclamation UI
- **File**: [frontend/src/FileOperations.svelte](./frontend/src/FileOperations.svelte)
- **Changes**:
  - In the `File operation recovery` section, show:
    - Total recoverable bytes (`TrackedBytes`), 30-day eligible bytes (`EligibleBytes`), and a button **"Inspect recovery items to reclaim space"**.
    - Table/list of recovery items showing original path, size, age, and a clear badge: `Keeper verified (N live copies)` vs `Keeper offline/missing`.
    - Quick-select: *"Select all 30-day eligible with live keeper"* or *"Select all retired duplicates with live keeper (override 30-day wait)"*.
    - Mode choice: *"Move to OS Trash"* (when supported on desktop) vs *"Permanently delete to free X GB"*.
    - Explicit confirmation checkbox showing exact file count and byte total + link to export recovery manifests before purging.

#### 2.5 Phase 2 Verification & Acceptance Criteria
- **Tests to add**:
  - `internal/operations/purge_test.go`:
    - Purging 30-day eligible duplicate succeeds, physically removes file from recovery directory, decrements `RecoverySummary.TrackedBytes` to 0, and preserves operation manifest.
    - Purging <30-day item fails without `OverrideCoolingOff: true`, succeeds with it.
    - Purging when keeper is missing/offline fails by default, protecting against data loss.
    - Attempting `undo` after purge returns clear conflict error.
    - Unmanaged root or revoked write authority is rejected.
  - `frontend/src/FileOperations.test.ts`: recovery list rendering, keeper-status badge, cooling-off override checkbox, purge submission.
- **Commands**:
  ```sh
  make generate && make contracts-check
  go test -tags="purego,production" ./internal/catalog ./internal/operations ./internal/runtimehost -run 'Recovery|Purge|Undo'
  npm --prefix frontend test -- FileOperations
  ```

---

### Phase 3: Zero-Loss Batch Metadata, Tag & Album Consolidation

#### Objective
Unblock bulk retirement of exact duplicates that currently get skipped due to differing tags, album memberships, or partially populated metadata — without ever silently overwriting conflicting user edits.

#### 3.1 Backend — Conflict-Free Consolidation Analysis & Execution
- **Files**:
  - [internal/catalog/duplicates.go](./internal/catalog/duplicates.go)
  - [internal/catalog/albums.go](./internal/catalog/albums.go)
- **Changes**:
  1. **Add `AnalyzeDuplicateMetadata(ctx, sourcePhotoID, targetPhotoID)`**:
     - Compare `description`, `tags`, `rating`, `capture_date`, `location`, album memberships, and comment counts.
     - Classify into:
       - `Identical` (no action needed),
       - `AutoConsolidatable` (keeper is missing fields that source has, and/or source has extra tags or album memberships; zero conflicting scalar values and zero unique comments on source),
       - `HasConflicts` (both have different non-empty `description`/`rating`/`capture_date`/`location`, or source has comments that would remain on the retired photo).
  2. **Add `ConsolidateDuplicatePhoto(ctx, from, to, fromRevision, toRevision)`**:
     - Runs in a single SQLite write transaction:
       - Propagates `private = 1` if `from` is private (same privacy invariant as `MergeDuplicateMetadata`).
       - Unions `tags` (deduplicated, preserving order/normalization via existing tag machinery).
       - Adds `to` to all albums containing `from` (preserving `album_items` idempotently).
       - Copies any scalar field (`description`, `rating`, `capture_date`, `location`) that is currently unset on `to` and accepted on `from`, recording provenance `source_revision = "duplicate-consolidate:<from>:<valueID>"`.
       - Rejects with `ErrConflict` if any scalar field has a genuine conflict (never silently overwrites).
  3. **Wire into Phase 1 Batch Preview & Execution**:
     - Add `ConsolidateNonConflicting bool` to batch preview/cleanup commands.
     - In `PreviewBatchExactCleanup`, show exact consolidation summary per group (e.g. `"+2 tags, +1 album, +location"`), while still skipping `HasConflicts` groups with reason `"metadata_conflict"` for manual review.
     - Execute `ConsolidateDuplicatePhoto` atomically before retiring the source copy (or as an explicit pre-step inside the batch job).

#### 3.2 Frontend
- **File**: [frontend/src/DuplicateReview.svelte](./frontend/src/DuplicateReview.svelte)
- Add checkbox in batch planner: *"Automatically copy missing metadata, tags, and album memberships to the keeper when there are no conflicts (conflicting groups stay skipped for manual review)"*.
- Display per-item consolidation badges in the preview table.

#### 3.3 Phase 3 Verification & Acceptance Criteria
- **Tests to add**:
  - `internal/catalog/duplicates_test.go`: tag union, album membership transfer, missing-field fill, privacy propagation (`private=1`), rejection on scalar conflict, comment-presence holdout.
  - `internal/runtimehost/duplicates_test.go`: end-to-end batch preview + consolidation + retirement verifying keeper retains unioned tags/albums and conflicting group is skipped.
- **Commands**:
  ```sh
  make generate && make contracts-check
  go test -tags="purego,production" ./internal/catalog ./internal/runtimehost -run 'Duplicate|Consolidate|Merge'
  ```

---

### Phase 4: Scalable Visual / Near-Duplicate Detection & Low-Res Reduction Queue

#### Objective
Make perceptual similarity work smoothly on 50k–100k+ photo libraries without hitting budget caps or manual 8-file clicking, and give users a fast side-by-side queue to retire lower-resolution recompressed duplicates.

#### 4.1 Faster Descriptor Extraction & 16-Bit Band Indexing
- **Files**:
  - [internal/similarity/descriptor.go](./internal/similarity/descriptor.go)
  - New migration: `internal/catalog/migrations/036_similarity_clusters.sql`
  - [internal/catalog/similarity.go](./internal/catalog/similarity.go)
  - [internal/catalog/statistics_similarity.go](./internal/catalog/statistics_similarity.go)
- **Changes**:
  1. **Optimize `FromImage` pixel reads**:
     - Fast-path `*image.RGBA`, `*image.NRGBA`, and `*image.YCbCr` direct slice reads (falling back to `img.At` for other `image.Image` types). Verify bit-identical `Descriptor` output against existing tests in [internal/similarity/descriptor_test.go](./internal/similarity/descriptor_test.go).
  2. **Add 16-bit band table for near-identical retrieval** (in `036_similarity_clusters.sql`):
     - `similarity_bands16(recipe TEXT, band INTEGER CHECK(band BETWEEN 0 AND 3), value INTEGER CHECK(value BETWEEN 0 AND 65535), file_id INTEGER REFERENCES similarity_descriptors(file_id) ON DELETE CASCADE, PRIMARY KEY(recipe, band, value, file_id)) STRICT, WITHOUT ROWID`.
     - Add `Bands16() [4]uint16` to `similarity.Descriptor`.
     - By pigeonhole principle, any pair with `HashDistance <= 3` shares at least one 16-bit band; for `HashDistance == 4`, either use 5 overlapping 12-bit/13-bit bands or check `band` + 1-bit neighbors on one band. Prefer **4×16-bit bands** for `HashDistance <= 3` plus **5×12-bit bands** (values `0..4095`, 16× smaller buckets than 8-bit) so `HashDistance <= 4` has **100% guaranteed recall** with minimal fan-out.
     - Keep `similarity_bands` (8-bit) for single-anchor loose `similar` queries (`HashDistance <= 18`), or pre-filter loose matches by aspect ratio bucket.
  3. **Materialized Near-Duplicate Clusters Table** (in `036_similarity_clusters.sql`):
     - `similarity_clusters(cluster_id INTEGER PRIMARY KEY, recipe TEXT, kind TEXT CHECK(kind IN ('resized_recompressed','near_identical')), member_count INTEGER, max_pixels INTEGER, reclaimable_bytes INTEGER, updated_ns INTEGER) STRICT`
     - `similarity_cluster_members(cluster_id INTEGER REFERENCES similarity_clusters(cluster_id) ON DELETE CASCADE, file_id INTEGER REFERENCES file_instances(id) ON DELETE CASCADE, pixel_area INTEGER, size_bytes INTEGER, is_highest_res INTEGER, PRIMARY KEY(cluster_id, file_id)) STRICT, WITHOUT ROWID`
     - Populate/refresh clusters incrementally during the background similarity job (excluding exact-SHA256 duplicates already handled by exact cleanup and excluding `rejected` pairs in `similarity_reviews`).

#### 4.2 Background Resumable Similarity Job
- **Files**:
  - [internal/jobs/](./internal/jobs) & [internal/runtimehost/duplicates.go](./internal/runtimehost/duplicates.go)
- **Changes**:
  - Add a new job type `"similarity-analyze"` managed by `internal/jobs` (supports start, pause/cancel, resume, progress `processed/total`, and failure ledger).
  - Run descriptor extraction with bounded worker concurrency (respecting `scan_worker_limit` settings) and refresh `similarity_clusters` at job completion.
  - Keep the existing synchronous `POST /api/v1/duplicates/analyze` route working for small/test batches.

#### 4.3 Ranked Low-Res / Near-Duplicate Review & Retirement Flow
- **Files**:
  - [internal/runtimehost/duplicates.go](./internal/runtimehost/duplicates.go)
  - [internal/operations/cleanup.go](./internal/operations/cleanup.go)
  - [frontend/src/SimilarityReview.svelte](./frontend/src/SimilarityReview.svelte)
- **Changes**:
  - Add `POST /api/v1/duplicates/clusters` returning paginated `resized_recompressed` clusters sorted by `reclaimable_bytes DESC` (with member previews, dimensions, format, file size, EXIF capture date, and similarity metrics).
  - Support retiring a **human-approved** lower-resolution copy into recovery:
    - Add `Mode: "cleanup-similar"` (or `CleanupGuard.RequireEqualHash bool`, defaulting to `true` for exact duplicates and `false` for explicitly reviewed near-duplicates).
    - Still verifies live signature + SHA-256 of both keeper and removed copy, requires active managed write authority, and moves the lower-res copy to root-local recovery (never permanent delete).
  - Update [SimilarityReview.svelte](./frontend/src/SimilarityReview.svelte):
    - Replace manual 8-file clicking with **"Run background similarity scan"** (with live job progress + cancel/resume).
    - Add **"Near-duplicate & lower-res queue"** tab alongside the existing anchor comparison, showing side-by-side previews (`High-res keeper` vs `Lower-res copy`, resolution diff, bytes saved) with explicit actions: **Retire lower-res to recovery**, **Group as version**, or **Not a duplicate (reject)**.

#### 4.4 Phase 4 Verification & Acceptance Criteria
- **Tests to add**:
  - `internal/similarity/descriptor_test.go`: bit-exact equivalence of fast-path `FromImage` for RGBA/YCbCr, plus `Bands16` / 12-bit band recall test for all `HashDistance <= 4`.
  - `internal/catalog/statistics_similarity_test.go`: benchmark/scale test with 10k+ descriptors confirming retrieval stays well under budget without failing.
  - `internal/operations/cleanup_test.go`: `cleanup-similar` retires lower-res copy to recovery while verifying higher-res keeper exists and matches its own SHA-256; undo restores it.
  - `frontend/src/DuplicateReview.test.ts` (or `SimilarityReview.test.ts`): background job trigger, cluster queue rendering, side-by-side retirement confirmation.
- **Commands**:
  ```sh
  make generate && make contracts-check
  go test -tags="purego,production" ./internal/similarity ./internal/catalog ./internal/operations ./internal/runtimehost -run 'Similarity|Cluster|Cleanup'
  npm --prefix frontend test
  ```

---

### Phase 5 (Optional): Instant Zero-Loss CoW Clone Deduplication (macOS APFS)

#### Objective
Allow owners on APFS (macOS ARM64, the current primary build target) to reclaim disk space from same-volume exact duplicates **immediately** without retiring or removing any file paths.

#### 5.1 Backend — Verified APFS `clonefile` Operation
- **Files**:
  - `internal/source/clone_darwin.go` (pure Go using `golang.org/x/sys/unix` `Clonefile` — no CGO required)
  - `internal/source/clone_other.go` (returns `ErrUnsupported`)
  - `internal/operations/dedupe_clone.go`
- **Safe replacement protocol** (must never overwrite in place without recovery):
  1. Verify both `keeper` and `target` are on the **same APFS volume** (`Statfs` / volume identity) and `target` is in a `managed` root with active write authority.
  2. Verify live signatures and full SHA-256 (plus optional byte-for-byte comparison) match.
  3. Clone `keeper` to a temporary sibling path `target.piclib-clone-tmp` via `unix.Clonefile(keeperPath, tmpPath, unix.CLONE_NOFOLLOW)`.
  4. Verify `tmpPath` signature/size and atomically swap or move `target` to recovery and rename `tmpPath` → `target` (then unlink recovery only after explicit verification, or retain briefly if requested).
  5. Update `file_instances` signature/inode in SQLite so the next scan does not treat the cloned file as externally modified.
- **UI**: Offer as an explicit mode in exact-duplicate batch cleanup when both keeper and copy share an APFS volume: *"Deduplicate in place (APFS clone — keeps both paths, frees space immediately)"*.

#### 5.2 Phase 5 Verification & Acceptance Criteria
- Test on an APFS temp directory (skip on non-APFS): create two identical 4 MB files, verify distinct block allocation before clone, run `dedupe-clone`, verify both paths read identically, catalog scan reports no conflicts, and disk blocks are shared.
- Command:
  ```sh
  go test -tags="purego,production" ./internal/source ./internal/operations -run 'Clone|Dedupe'
  ```

---

### Phase 6: High-Volume Triage UX & Staged Visual Batch Cleanup

#### Objective
Make triaging hundreds to thousands of exact and near-duplicate clusters fast and low-friction without compromising any safety invariant (explicit review, reversible recovery, unmanaged read-only boundaries, or privacy fencing).

#### 6.1 Backend — Filtered Cluster Summaries, Rich Member Metadata & Batch Near-Duplicate Retirement
- **Files**:
  - [internal/catalog/similarity.go](./internal/catalog/similarity.go)
  - [internal/runtimehost/similarity.go](./internal/runtimehost/similarity.go)
  - [internal/runtimehost/duplicates.go](./internal/runtimehost/duplicates.go)
  - [internal/runtimehost/gentypes/main.go](./internal/runtimehost/gentypes/main.go)
- **Capabilities**:
  1. `Store.SimilarityClustersPage(ctx, SimilarityClusterQuery)` filters clusters by `Kind` (`resized_recompressed` | `near_identical`), `ManagedOnly`, `MinReclaimableBytes`, and safe `PathPrefix`, computing privacy-scoped `SimilarityClusterSummary` aggregates (`TotalClusters`, `ResizedClusters`, `NearIdenticalClusters`, `TotalReclaimableBytes`, `ActionableManagedClusters`, `ActionableManagedBytes`).
  2. Each `SimilarityClusterMember` now includes `CaptureDate`, `TagCount`, `AlbumCount`, `CommentCount`, `HasLocation`, and `HasDescription` so reviewers can spot bursts vs. re-encodes and metadata-rich keepers at a glance.
  3. `POST /api/v1/duplicates/cleanup/similar/batch` (owner-only `AdminLibrary`) accepts up to 500 explicitly reviewed `(keeper, remove)` pairs per batch using the existing multi-file `CleanupGuard{AllowDifferentHash: true}` journaled recovery engine:
     - Enforces canonical UUID `requestId` idempotency (`409` on payload mismatch), disjoint keeper/remove sets, hard-link rejection, and live signature/SHA-256 verification at retirement boundaries.
     - Special case for `ConsolidateNonConflicting`: when `requireSameHash == false` (near-duplicates), non-conflicting metadata/tags/albums are consolidated onto the keeper, while conflicting fields leave the keeper's existing metadata intact rather than aborting an explicitly human-reviewed retirement.

#### 6.2 Frontend — Keyboard Focus Triage, Blink Compare & Folder-Pair Grouping
- **Files**:
  - [frontend/src/duplicateTriage.ts](./frontend/src/duplicateTriage.ts)
  - [frontend/src/SimilarityReview.svelte](./frontend/src/SimilarityReview.svelte)
  - [frontend/src/DuplicateReview.svelte](./frontend/src/DuplicateReview.svelte)
- **Capabilities**:
  - **Focus triage mode (default)** in `SimilarityReview.svelte`: single-cluster full-width view with keyboard hotkeys (`K` stage lower-res to retire, `N` mark not a duplicate, `Space` blink-compare overlay, `←`/`→`/`S` navigate, `Z` undo), **Swap keeper**, capture-time delta badges (`Same second` vs. `±Ns (possible burst)`), megapixel/pixel-area diffs, metadata richness badges, auto-polling background scan status, and a **Staged Review Tray** requiring explicit two-step approval before queuing one reversible recovery batch.
  - **Exact-copy batch scaling** in `DuplicateReview.svelte`: **By folder pair** grouping (`removeFolder → keeperFolder`) with group-level include/exclude checkboxes, plus clickable skip-reason filter pills and **Inspect group →** links on skipped exact copies.

---

## 5. Execution Checklist for LLM Agents

When executing any phase from this plan:

1. **Pre-flight**:
   - Inspect current `git status` and confirm the latest migration number in [internal/catalog/migrations/](./internal/catalog/migrations) before creating a new `.sql` file.
   - Read the exact files listed in the phase before editing.
2. **Implementation loop**:
   - Apply schema/catalog changes first, then operation engine, then HTTP handlers, then run `make generate`, then update Svelte components.
   - Keep every phase backward-compatible with existing SQLite databases and existing operation JSON payloads.
3. **Validation gate before finishing a phase**:
   - Run targeted Go tests for modified packages.
   - Run `make contracts-check` and `npm --prefix frontend test`.
   - Run `make check` before committing the completed phase.
4. **Stop / escalate conditions**:
   - Never weaken write-authority checks, unmanaged read-only guards, or live-keeper verification to make a test pass.
   - If a migration or API contract change impacts existing tests outside the phase's scope, update only tightly coupled callers/fixtures and document why.
