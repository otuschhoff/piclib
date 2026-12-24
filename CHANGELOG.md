# Changelog

All notable changes to `piclib` will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [0.0.5] - 2026-12-24

### Added
- **Google Drive Sync Breakdown & Accurate Outstanding Progress Bar**:
  - Added `SyncedBytes` and `TransferBytes` (`Plan.ByteBreakdown()`) to `drivesync.Plan` and `DrivePlanDTO` so both new and already-running sync plans distinguish already-synced bytes from outstanding transfer bytes (excluding skipped items).
  - Updated `DriveSettings.svelte` so the progress bar and ETA track only the outstanding sync (`0% → 100%`) while displaying `Already synced` and `Complete total` (`overall%`) directly underneath.
- **Google Takeout Recursive Detection, Multiple Contained Takeouts & Truncated Sidecars**:
  - Extended `takeoutEvidence` (`internal/source/collections_darwin.go`) to probe recursively (up to 3 levels / 256 subdirectories per level) inside localized Google Photos folders (`Google Photos`, `Google Fotos`, etc.) and directly linked `Google Photos/` roots, while preserving multi-Takeout parent folders so each contained extracted Takeout is discovered as its own collection.
  - Added support for Google's truncated `.supplemental-met*.json` / `.suppl.json` / `.s.json` and numbered duplicate `(N).json` sidecar filenames in both `internal/source/collections_darwin.go` and `internal/importers/takeout/takeout.go`.
  - Added a quick **"Or rescan an already-linked folder"** selector and automatic collection list refresh on scan completion in `Discovery.svelte`.

### Fixed
- **Google Drive OAuth Token Self-Healing & Parallel Folder Walk**:
  - Switched `Session.expires` to wall-clock UTC (`Round(0)`) so macOS sleep (which pauses Go's monotonic clock) cannot mask expired access tokens, widened proactive refresh margin to 5 minutes, added singleflight reactive `401` refresh-and-retry in `Client.do`, and wired `Session.SetOnRefresh` to immediately persist rotated tokens to the `0600` secret file.
  - Added short-backoff retries for transient `Transport` / `5xx` errors on idempotent `GET` requests, parallelized `walkRemoteTree` level-by-level (8 workers), raised preview timeout to 5 minutes, and surfaced exact `driveprovider.Error` details in 502 logs and responses.
- **Overlapping Source Root Handling on Takeout Folder Scan**:
  - Updated `desktop/roots/discover` (`internal/runtimehost/jobs.go`) to transparently reuse an existing active covering reference root instead of failing with `directories overlap`, and to return actionable messages naming overlapping managed/child folders.
- **GitHub Actions macOS WindowServer & WebKit CI Stability**:
  - Aligned `AccessSettings.svelte`, `DriveSettings.svelte`, `StatisticsOverview.svelte`, `Collections.svelte`, and `Archives.svelte` with native WindowServer smoke-test assertions, eliminated `<details>` reactive `open` reset and UI/test races (`FileOperations.svelte`, `Discovery.svelte`, `Migrations.svelte`, `tagCheck.ts`, `libraryCheck.ts`), and calibrated CI runner budgets (`cmd/piclib/main.go`, `internal/testutil/runtime.go`, `internal/runtimehost/prototype.go`).

## [0.0.4] - 2026-12-23

### Added
- **Google Drive Sync Setup, Parallel Uploads, Subdirectory Mirroring & Private Photo Obfuscation**:
  - Added desktop-admin-only GUI OAuth credential setup (`POST /api/v1/drive/config` and `POST /api/v1/drive/config/clear` supporting `credentials.json` upload/paste or Client ID + Client Secret), live loopback callback startup/shutdown, and strict `403` enforcement for non-desktop sessions.
  - Added configurable parallel Google Drive uploads (`1–16` workers, default `6`, `POST /api/v1/drive/workers`), server-computed `SHA256Checksum` verification in `Preview()` and `verifyOwnUpload()`, and live progress bar + speed/ETA + stage spinner with one-click **Sync now** (auto-skipping conflicting files so uncontroversial uploads proceed uninterrupted).
  - Added local subdirectory mirroring (`remoteFolderTree` / `walkRemoteTree` / `ensureDir` in `internal/drivesync/subdirs.go`) so Google Drive preserves `YYYY/YYYY-MM/...` folder hierarchies without creating duplicate folders under parallel uploads.
  - Added self-contained reversible `PICLIBOBF1` AES-256-CTR obfuscation + opaque `priv-<hex>.bin` (`application/octet-stream`) naming for private photos synced to Google Drive (`internal/drivesync/obfuscate.go`), keeping private photos unreadable/un-thumbnailed in Drive while 100% recoverable.
- **Google Takeout Import UX & Default Tags/Album**:
  - Added a top-level **Import Google Takeout** flow in **Sources → Add & migrate** supporting both ZIP archive(s) and extracted Takeout directories, defaulting to direct import into a managed folder.
  - Added `DefaultTags` and `DefaultAlbum` support to `TakeoutPrepareCommand` (`internal/runtimehost/collections.go`) and `Collections.svelte` so imported Takeout photos can automatically receive default labels and album membership.
- **All Photos Directory & Storage Filtering**:
  - Added `dir` browse filter and `groups=dirs` directory discovery alongside grouped managed/linked folder and `storage=managed|unmanaged` filters.
- **Live Migration ETA & Large-Batch (10k-Photo) Migration Support**:
  - Added live remaining-time and throughput estimates (`formatDuration`, `estimateRemaining`, `estimateBytesRemaining`), searchable retired origin paths, bulk-selection mode (>200 photos), lazy-rendered paginated preview lists, and raised `/api/v1/organization/` body limit to `2 MiB` and `InspectDestination` path cap to `40,000`.

### Changed
- **Unified Settings UX Overhaul**: Standardized all 8 Settings panes (`Overview`, `Storage`, `Appearance`, `Google Drive`, `Users & sessions`, `Labels`, `Performance`, `Server`) on a shared card/row/pill visual system, added compact byte formatting with exact-byte tooltips, human duration presets for tokens/sessions, a 2-column master-detail Labels layout, a live sidebar preview in Appearance, Reset-to-defaults in Performance, and Copy-URL buttons in Server and Drive setup.

### Fixed
- Fixed Google Drive `CreateFolder` `404` under `drive.file` by omitting `"root"` as `parentID`, desktop OAuth callback cross-site `"Return to Piclib"` link error, `awaiting_review` preview-apply state mismatch, `Apply`/`Run` SQLite revision race, `MaxContentBytes` readback bound for obfuscated files, and SQLite single-connection starvation / `checkpoint_busy` aborts during multi-hour parallel Drive uploads.
- Fixed macOS volume device-number renumbering in `source.SameObject` and `tryCloneToTemporary`.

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
