# Changelog

All notable changes to `piclib` will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.0.3] - 2026-12-14

### Added
- **Direct Managed Folder Setup**: Added desktop/owner-only `POST /api/v1/desktop/roots/managed` (supporting `~/` expansion, optional directory creation, managed role promotion, default destination selection, and explicit write consent in one step) and an inline **Set up your first managed folder** / **Add or create a managed folder** card in the **Folders** tab.
- **Native macOS Folder Picker**: Added `POST /api/v1/desktop/roots/choose` backed by Wails directory selection with `CanCreateDirectories(true)` and **Choose folder…** / **Choose / create folder…** buttons in `Discovery.svelte`.
- **Desktop Folder Path Hints**: Exposed desktop-only shortened `pathHint` (`~/...`, omitted on remote browsers) on `RootDTO` and displayed it on every folder card.
- **Managed/Unmanaged Photo Migration & Per-Photo Badges**: Added `Managed` badge (`M`/`U`) on every photo card in `LibraryBrowser.svelte`, same-volume APFS copy-on-write clone fast-path in `source.Root.Publish`, and owner-confirmed unmanaged-to-managed move (`RetireUnmanaged`) with full undo.

### Changed
- **Sources Dialog UX Redesign**: Replaced nested outer disclosures with a flat top tab bar (**Add & migrate**, **Folders**, **Repair source identities**, **Recovery & purge**), separated **Link a new folder** vs **Rescan an existing folder** cards, added 1-click write-consent toggles and inline role unlock on folder cards, auto-hid write-consent approval once approved, formatted all byte counts human-readably, and streamlined `FileOperations.svelte` copy and migration preview lists.

### Fixed
- Fixed button and status-badge text readability in dark mode and disabled/pressed states in `frontend/src/style.css`.
- Fixed `minMB.trim is not a function` in `DuplicateReview.svelte` when Svelte 5 coerces `<input type="number">` values to `number | null`.
- Fixed CI `fmt-check`, `internal/nativebuild` test TLS client injection, `FileOperations.svelte` recovery undo checkbox ordering, and `libraryCheck.ts`/`viewCheck.ts` native browsing assertions.

## [0.0.2] - 2026-12-13

### Changed
- Preallocated slices across `internal/drivesync`, `internal/runtimehost`, and `internal/testutil`, and replaced `fmt.*` allocations with `strconv`, `hex.EncodeToString`, and `errors.New` across `internal/catalog`, `internal/orientation`, `internal/prototype`, and `internal/synchronization`.
- Configured `nilaway` in `.golangci.yml` with `exclude-test-files: true` to focus nil-safety analysis on production packages, removed unused `browseProjection`, and standardized formatting with `gofumpt` + `gci`.

### Fixed
- Replaced `http.DefaultClient` in `internal/nativebuild/download.go` with an explicit timeout-configured `http.Client` and tightened build output permissions (`0o750`/`0o600`).
- Guarded nil visitor session cookie dereference in `internal/runtimehost/visitor.go` and nil `FileInfo` in `internal/source/archives_darwin.go` surfaced by `nilaway`.
- Fixed wrapped-error checks (`errors.Is`/`errors.As`/`%w`), unchecked type assertions in `internal/annotations/markdown.go` and `internal/runtimehost/maps.go`, exhaustive `driveprovider.Kind` error switches, and ZIP header integer-bound checks in `internal/importers/takeoutarchive/extract.go`.

## [0.0.1] - 2026-12-13

### Added
- **Ranked Exact-Duplicate Triage & Multi-File Batch Cleanup (Phase 1)**:
  - `ExactGroupsPage` sorting (`reclaimable_desc`, `copies_desc`, `sha256_asc`), filtering (`managedOnly`, `rootId`, `pathPrefix`, `minBytes`), and aggregate `ExactSummary` totals.
  - Dry-run `PreviewBatchExactCleanup` with keeper rules (`score`, `prefer_root`, `prefer_prefix`, `shortest_path`) and explicit skip reasons.
  - Multi-file `Engine.cleanup` with per-item checkpoints, crash recovery, batch undo, keeper hash caching, and single-pass streaming SHA-256 + byte-for-byte comparison.
  - Owner-only `POST /api/v1/duplicates/cleanup/preview` and `POST /api/v1/duplicates/cleanup/batch` endpoints and batch cleanup planner UI in `DuplicateReview.svelte`.
- **Guarded Recovery Purge (Phase 2)**:
  - Migration `035_recovery_purge.sql` adding purge tracking to `operation_entries` and the idempotent `recovery_purges` audit table.
  - Verified `source.Root.RemoveRecovered` (`.piclib-recovery/` confinement, live SHA-256 verification, symlink-safe `unlinkat` and OS Trash support) and `Engine.PurgeRecovery` with 30-day cooling-off and live on-disk keeper verification.
  - Owner-only `POST /api/v1/operations/recovery/items` and `POST /api/v1/operations/recovery/purge` endpoints, undo-after-purge conflict guards, and recovery space reclamation UI in `FileOperations.svelte`.
- **Zero-Loss Batch Metadata, Tag & Album Consolidation (Phase 3)**:
  - `AnalyzeDuplicateMetadata` and atomic `ConsolidateDuplicatePhoto` (tag union, manual album transfer, missing scalar metadata fill, privacy propagation, and conflict/comment holdout).
  - `consolidateNonConflicting` opt-in wired through batch preview, batch execution, and `DuplicateReview.svelte`.
- **Scalable Visual Similarity & Lower-Res Reduction Queue (Phase 4)**:
  - Fast-path `similarity.FromImage` for RGBA/NRGBA/YCbCr, 5 disjoint 13/12-bit `BandsNear` buckets, migration `036_similarity_clusters.sql`, `RebuildSimilarityClusters`, and paginated `SimilarityClusters`.
  - Cancellable background similarity scan (`POST /api/v1/duplicates/analyze/job`), ranked cluster queue (`POST /api/v1/duplicates/clusters`), reversible lower-res retirement (`POST /api/v1/duplicates/cleanup/similar`), and side-by-side queue UI in `SimilarityReview.svelte`.
- **Instant Zero-Loss APFS CoW Clone Deduplication (Phase 5)**:
  - Pure-Go `source.Root.CloneDeduplicate` via `unix.Clonefileat` + atomic `unix.Renameat`, migration `037_clone_dedupe.sql`, `UpdateClonedFileSignature`, `Engine.CloneDeduplicate`, `POST /api/v1/duplicates/cleanup/clone`, and in-place APFS clone mode in `DuplicateReview.svelte`.
- **Linter & Repository Tooling**:
  - Configured `.golangci.yml`, `.golangci-report.yml`, and `.custom-gcl.yml` with `nilaway`, plus `make lint-setup`, `make lint`, and `make lint-report`.

### Changed
- Renamed Go module from `piclib` to `github.com/otuschhoff/piclib` across `go.mod` and all Go packages.
- Pooled scratch buffers in `similarity.FromImage` and `compareAndHashCopies`, replaced per-record maps with a zero-allocation stamp slice in `clusterNearDuplicates`, batched live-keeper counting in `RecoveryItems` via `json_each(?)`, deduplicated shared metadata/HTTP/frontend helpers, and decomposed high-complexity functions.

### Fixed
- Bound SQLite integer photo IDs (instead of public base-32 tokens) when filtering by Places in `internal/catalog/places.go`.
- Removed `PICLIB_TRASH_DIR` environment variable lookup from production `RemoveRecovered`, pre-checked managed root write authority before batch metadata consolidation, and fixed unchecked `rows.Close()` / `tx.Rollback()` error paths.
