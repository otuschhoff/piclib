# Piclib

Local-first personal photo management in Go and Wails, with a Svelte frontend.
The [design specification](DESIGN.md) defines the product and implementation
phases.

## Current scope

Phases 00-03 supply a reproducible CGO-free Wails application, embedded Svelte
UI, one shared Go HTTP service, runtime desktop/server/combined selection,
protected browser sessions, isolated pure-Go ORF imaging, read-only go-exif
inspection, verified pure-Go SQLite capabilities, and a real-photo virtualized
grid decision prototype. That explicit fixture prototype remains separate from
the production catalog and the Phase 09 browser.
The [current imaging design](DESIGN.md#6-imaging-olympus-raw-and-metadata)
uses [libraw-go](https://github.com/otuschhoff/libraw-go) instead of native
LibRaw, with ORF as the only RAW format in scope. Both RAW processing and
go-exif parsing run directly in the main Piclib process, without decoder spawns.
There is no C++ RAW worker, native LibRaw dependency, or native fallback.
Upstream's active E-M5/S0036 scope is not a promise of general ORF support.
Phase 04 adds a standalone, read-only Apple package inspector and a tested
safety/unsupported-compatibility matrix. No real Aperture or Photos catalog
schema has a verified metadata adapter yet.

Phase 05 adds the internal durable catalog, ownership/ID repositories,
metadata provenance, and explicit date policies. Both desktop and server
startup open it; the opt-in grid still uses disposable memory-only records.
Phase 06 adds the versioned production catalog query/timezone API, generated
validated TypeScript client, owner password setup/change/reset, revocable
sessions, immediate event expiry, and direct HTTPS or loopback reverse-proxy
deployment. Phase 06 exposed real catalog metadata; Phase 09 now supplies the
production grid and viewer.

Phase 07 adds persistent jobs, explicitly authorized read-only source roots,
full-file SHA-256 verification, interruption recovery, cancellation/retry,
and a shared desktop/browser job center.

Phase 08 adds explicit reference-only scans of authorized roots, durable per-file
inventory/hash/extraction checkpoints, conservative rename reconciliation and
manual review, real catalog queries, and protected on-demand cached thumbnails.
JPEG, PNG, TIFF and Olympus ORF are supported; detected Apple packages are excluded.

Phase 09 adds actual virtualized production browsing, global search, source/
format/state filters, sorting, selection, unified grid browsing,
protected zoomable viewing and unchanged-original downloads. Durable manual and
conservative automatic RAW/JPEG links can be expanded without merging identities.
Desktop chooser/drop opens a named-files-only import intent; browser drop explains
the separate explicit staging workflow without automatically transferring bytes.

Phase 10 adds catalog-only description/date/tag/rating/location editing with
provenance and revision-conflict drafts, plus read-only UTC organization/naming
previews with source/sidecar/destination checks and signed stale-plan rechecks.

Phase 11 adds photo/version-scoped plain-text and safe Markdown comments with
recoverable deletion, revision history, literal-source JSON export and FTS search;
explicit version grouping/previews, stable aliases, title/preference/order,
side-by-side comparison, restorative detach and conditional undo; and manual/
smart albums, nested folders, custom order and internal-ID membership drops.
These are shared catalog operations in both desktop and authenticated server mode.

Phase 12 adds approved verified copy imports and physical organization, recoverable
source-retiring moves, resumable/checksummed browser staging, explicit duplicate
and add-as-version decisions, durable operation manifests, and conditional undo.
Write consent is separate from read-root authorization and is never implicit.

Phase 13 adds indexed exact-copy review, explainable keeper suggestions,
explicit catalog metadata comparison/merge, recovery-area exact-file cleanup,
and versioned perceptual candidate review. Exact bytes, lower-resolution editions
and merely similar burst frames are separate evidence levels, never automatic
permission to remove files or merge photo/version identities.

Phase 14 adds real UTC timeline groups/navigation, precision-aware unknown and
review groups, indexed location queries and a linked offline coordinate atlas,
manual place names, opt-in cached map tiles/reverse geocoding, and manual people
with representation-scoped face rectangles and reversible identity merge/split.
Search, filters, selection and grid sort/scroll state survive navigation.

Phase 15's **user-approved shared infrastructure scope** adds bounded normalized
migration previews, verified copy/recovery, durable source mappings, missing-file
completion, explicit reuse, metadata conflict review and saved preservation
reports. **Real Aperture/Photos schema adapters and the full Phase 15 exit remain
blocked** pending complete, consented, fixture-backed schema verification.

Phase 16 adds opt-in local CPU face detection and encrypted recognition
suggestions, bounded unknown clusters, explicit per-face confirmation, and
biometric erasure. It is validated on macOS ARM64 only; no models, runtime or
photographs are downloaded at startup or bundled.

Phase 17 adds native-catalog portable export/import, conflict-aware XMP sidecar
synchronization, separately consented and recoverable JPEG XMP replacement,
and consistent private catalog backup/offline restore. The real Apple-adapter
round-trip blocker remains; these features do not add an Aperture/Photos adapter.

Phase 18 adds discovery-first unmanaged directories, an explicit managed
destination/default, selected-physical-file imports with stable identities,
verified same-representation reuse, and enforced read-only unmanaged originals.
Discovery and virtual organization do not require managed storage.

Phase 19 adds named owner/editor/viewer access to the shared library, owner
user administration, attributed comments/jobs and a recent-activity audit,
principal-bound staging/previews/work, and revocation of active requests,
streams and jobs. Both server-only and combined mode use the same permission
checks; shared edits retain their revision-conflict safeguards.

Phase 20 adds scoped enrollment/API tokens, persistent revocable browser devices,
a configurable 30-day absolute session lifetime, and trusted desktop approval
with browser-bound three-number matching. Native bootstrap remains separate.

Phase 21 adds persisted mixed-source collection boundaries, inherited Google
Photos Takeout JSON interpretation, reviewed reference/managed-copy imports,
and owner-private, bounded multipart ZIP staging. Unsupported Apple packages
remain isolated boundaries; this does not add an Apple schema adapter.

Phase 22 adds reviewed two-way synchronization of selected managed directories
with ordinary Google Drive, including approved portable metadata, conditional
writes, durable conflict review and resumable recovery.

Phase 23 adds the top-bar Settings sheet, coherent cached photo/storage/Drive
accounting, effective UTC capture-year breakdowns and exact contributor
drilldowns. Both desktop and authenticated server browsers use the same queries.
Phase 24 completes the Tags tab and photo/bulk label workflows described below.
P25.1 now applies the photo-first visual direction directly to production:
window-filling browsing, quieter navigation/tools and an image-first viewer.

There is **no permanent photo deletion or automatic recovery purge yet**.
Scans and catalog edits never rewrite ORFs; only a separately approved,
recoverable orientation commit may update their existing EXIF orientation.
The explicitly labeled runtime-only counter is a small
in-memory service probe, not a catalog. The desktop and browser use the same
HTTP API and authenticated event stream; no Wails API is exposed to browsers.

### Settings and storage accounting (Phase 23)

#### Simple browser sharing

On the trusted desktop, open **Settings → Server / Remote**. Choose **Localhost**
(this computer only), **All interfaces**, or a detected interface/address from
the **Share on** dropdown. Refresh the interface list after changing networks.
Detected loopback adapters are omitted in favor of the single Localhost choice.
Interface labels include the OS-reported hardware/link type where available
(for example `Wi-Fi (en0: 192.0.2.4)`), with tunnel-type hints when the OS does
not supply a hardware name. A red status and dot mean sharing is off; green
means sharing is on.
The initial selection is localhost; simply opening Settings never starts a server.

The proposed **HTTP port is 4444**, with **HTTPS on the next port (4445)**.
**Allow HTTP**, **Enable HTTPS**, and **Force HTTPS** initially are checked.
With Force HTTPS, HTTP only redirects to the equivalent HTTPS URL, preserving
the path and query; sign-in and photos are not served over plaintext HTTP.
Turning off a protocol closes its port. Stop sharing before editing settings.
LAN exposure requires an owner password and explicit confirmation; unencrypted
LAN HTTP requires an additional warning confirmation. If the owner password is
not yet configured, the sharing pane links directly to its setup form.
Remote starts use a visible in-page confirmation with Cancel and an explicit
unencrypted-HTTP approval when needed; no native JavaScript dialog is required.

HTTPS uses an automatically generated, durable self-signed certificate for the
computer's actual local hostname (for example `my-mac.local`), not a wildcard
`*.local` certificate. Localhost sharing advertises a loopback address instead.
Local name resolution depends on the network and the operating system's mDNS
service. Browsers initially show a certificate warning: explicitly trust the
public certificate on each connecting device if desired, after checking the
SHA-256 fingerprint shown in **Certificate & local network details**. Piclib
never installs trust automatically. Only the public certificate is downloadable;
the private key remains in protected local library storage.

**Save settings** persists the stopped configuration without opening ports.
**Start sharing** saves and starts it; **Stop sharing** closes both ports and
revokes browser sessions for those addresses. Saved settings do not automatically
expose the library after a restart. Existing explicit command-line TLS,
custom-certificate, public-origin and reverse-proxy deployments remain supported;
an active startup-configured listener must be stopped before applying the simple
desktop settings. These GUI defaults do not change CLI defaults.

#### Storage accounting

Open **Settings** in the photo browser's top bar. Overview and Storage distinguish
logical photos from active physical file instances, managed from unmanaged files,
recorded payload bytes from unique verified content, and exact-duplicate
participants from estimated non-keeper redundant bytes. Missing/offline bytes are
last observed; unknown sizes are excluded from known bytes, not treated as empty
files. Category rows overlap and must not be summed into a grand total.
Exact duplicate keepers are the lowest numeric active instance IDs, including
qualifying missing/offline evidence; the policy does not prefer managed files.
Similar and low-resolution candidates are separate indexed-evidence counts,
not exact duplicates or byte-savings estimates. Low-resolution counts include
only the smaller endpoint of a resized/recompressed suggestion. Unanalyzed/stale
evidence is excluded, not proof of dissimilarity.

Select a capture year, including **Unknown**, or inspect the per-year table.
Every instance follows its owning photo's effective UTC capture year, including
date precision/assumptions. Additive year values reconcile to each all-years
category. **Show files** opens the exact contributors in bounded 100-row pages;
**Open photo** uses current library authority, not a cached filesystem bypass.
Counts and bytes are exact decimal values; sizes show raw B and labeled binary
units without JavaScript floating-point rounding.

An owner must confirm **Rebuild statistics** to publish the first snapshot or
re-observe auxiliary storage. The protected rebuild endpoint returns HTTP 202
with a durable operation ID. Rebuilds are bounded and publish atomically;
previous complete totals remain visible with explicit stale/error state.
After initial publication, bounded SQL-only maintenance follows recorded
catalog and synchronization revisions. **Refresh statistics** reads the cache.
Opening or refreshing Settings never hashes originals, traverses source roots,
calls Google, or silently starts an initial rebuild.

Auxiliary sidecars, portable manifests, cache, staging, recovery and backup usage
are separate from photo payloads. Their timestamps are last observations, not
continuous disk monitoring. Incomplete observations show known subtotals;
unavailable and unobserved storage is **Unknown**, never a success-shaped zero.
Automatically refreshed SQL totals retain the last auxiliary observations until
an explicit rebuild. These figures are not Google Drive quota/revision usage or
a promise of reclaimable disk space.

Public Drive accounting reports selected, verified, pending, conflicted and
failed payloads, metadata divergence, connection state and last verification.
Selection counters count records; selected-file categories require enabled,
consented managed JPEG/ORF/PNG/TIFF instances up to 128 MiB. Disabled selections
are excluded from payload-state categories, but retained in the disabled counter
and historical last-verification timestamp. Recorded connection/verification is
not a live provider connectivity probe.
Owners also get Drive, Users & sessions and Server administration tabs. Other
roles see explanations rather than private controls, and cannot rebuild through
the API. The modeless sheet stays open during background refresh/browsing;
arrow keys, Home/End and Escape support keyboard navigation and focus restoration.

Validation commands:

```sh
make check
make typecheck
make test-browsing             # actual native WebKit; unlocked macOS GUI required
make test-statistics-browser   # owner/editor/viewer, accessibility and real revocation
make test-usability-performance # serial physical production and authenticated HTTP budgets
make test-native
make test-preservation
PICLIB_STATISTICS_PERF=1 go test ./internal/runtimehost \
  -run '^TestStatisticsAuthorizedHTTPReferenceP95$' -count=1 -v
```

The native gate independently checks 3 photos / 3 physical files / 14,780,744
payload bytes, then runs retained photo/import/preservation workflows. Chrome
checks real rendered totals/year contributors, unchanged source inventories,
viewer permission denial, keyboard navigation and delayed contributor requests
not overwriting a newer viewer choice. These gates certify the tested macOS
ARM64 environment, not Linux/Intel packaging or all browser/provider accounts.
The authenticated HTTP reference gate uses 10 warmups and 200 samples per real
generated catalog, including overview/year JSON and authorization. Warm-cache
p95 was 2.050 ms for 20,000 photos / 30,000 files and 1.607 ms for the
100,000 / 150,000 stretch catalog, against a 300 ms limit, on darwin ARM64,
Go 1.27.4 and 10 CPUs. These are measured thresholds, not a speedup comparison.

### Undo and redo catalog changes

Use the app-wide **Undo** and **Redo** controls, or **Cmd/Ctrl+Z** and
**Cmd/Ctrl+Shift+Z**, outside text editors. The stack belongs to the signed-in
account and follows it between desktop and browser. A new edit clears the redo
branch. A conflicting stack step stays in place without applying a partial undo
or redo. Label batches sent by a single Apply are grouped when they commit
consecutively.

Open **History** in the photo viewer to see what changed, who changed it, and
when. This is separate from **Versions**, which lists image editions. Restoring a
description or version title from History creates a new catalog edit; it does not
revert other fields or modify the original image.

Open **Activity → My changes** in the desktop app or browser. Owners and
editors can undo a specific change they made and redo what its undo restored.
The history survives restarts and is available from other sessions for the
same account. Filter by action or by photo, label, or album ID.

History covers label assignments made with **Edit labels**, additions and
removals from manual albums, and edits to photo descriptions and version
titles. Undo checks current access and skips conflicting photos. Album
membership restores the previous position only when doing so won't disrupt
later edits. Bulk label changes are recorded per server batch; redo applies
only the subset that undo actually restored. Older edits without recorded
history cannot be undone here. No original files are renamed or modified;
use file-operation recovery for eligible filesystem changes.

### Photo labels

Right-click a grid thumbnail or a viewer-filmstrip thumbnail (or press
**Shift+F10** on it) and choose **Labels** to search and toggle existing
labels immediately. The label menu and sidebar share a sort choice. In the
sidebar, use the **A–Z / Count** control. **A–Z** sorts numbers
naturally (`Trip 2` before `Trip 10`),
and **Count** ranks labels by the number of photos you can see.
Owners and editors can use **+** to the right of the label sort control to
create a label without assigning it to a photo or changing their filters.
On a selected thumbnail, the action applies to the
whole selection. A partially assigned label can be added to the remaining
photos or removed from the selection. These changes support global Undo/Redo.

In the viewer, choose **Add labels** or **Edit labels** next to the photo's
labels. In the grid, select photos and choose **Edit labels**. The editor opens
directly to search, shows recently used labels first, and tells you how many
selected photos already have each label. Use the arrow keys to reach results.
Type a new name and choose **Create and apply**, or stage additions and removals
of existing labels. Review the pending list and apply the changes together
without opening Settings.

Open **Settings → Labels** to search by name and see photo counts. Choose
**Show photos** to filter the grid, **Rename** to keep assignments under a new
name, or **Merge into another label** and choose the label you want to keep.
Merge and delete require an impact preview. History and recovery are available
separately. Labels are flat: `/` and other punctuation do
not create a hierarchy. Lookup trims whitespace, applies Unicode NFC and full
Unicode case folding, while preserving the chosen display spelling. Empty,
control-character and display or normalized labels over **256 UTF-8 bytes** are rejected
explicitly. A normalization collision preserves the draft and existing tag:
find/select that existing identity, or explicitly review a merge.

Labels belong to logical photos. One photo can retain many labels and one label
can apply to many managed or unmanaged photos. The editor does not replace
unrelated labels. Existing representation/version keywords and their
provenance remain separate from explicit logical-photo overrides. The advanced
metadata editor's full tag override/reset controls retain revision conflict
review. A full replacement with an empty list explicitly masks source keywords;
resetting reveals existing scoped authority, not a union of every source's
keywords. Neither action rewrites embedded keywords. Deleted tag identities and
aliases remain reserved; extraction/rescan cannot silently resurrect them.

Bulk changes process at most **100 selected photos per request**. Changing the
selection does not retarget pending or in-progress edits. The result shows how
many photos changed and which need review. Already completed changes remain
recorded if a later request fails. **Undo last apply** reverses confirmed
assignment changes only where the relevant revisions still match; a label
created during the apply remains available in Settings.

**Filter by labels** offers **All selected**, **Any selected** and **Exclude selected**
matching, using stable identities rather than label text.
Choosing a tag in another mode moves that tag between modes rather than creating
a contradictory duplicate. Tag labels also participate in global search.
Clearing tag filters preserves source/date/location/people filters.

Rename retains the stable tag identity. Merge previews both source/target
revisions and assignment impact; deletion previews only the tag/assignment
impact. Both require explicit confirmation. Neither operation deletes photos,
files, versions or albums. Read paginated recoverable history and conditionally
restore a prior assignment/rename/merge/delete operation. Concurrent changes
can block restoration; no current state is overwritten automatically. History
pages are ordered by ascending event ID: select the intended action, not an
arbitrary first row. Restoring requires the current tag revision and unchanged
affected-photo/involved-tag fences.
Owners/editors can mutate tags; viewers have read-only picker/history controls
and server-enforced mutation denial.

Catalog tag edits require no managed destination, hashing, filesystem write or
provider connection. Writing selected tags to XMP/JPEG still requires the
existing separately approved managed-file conflict/recovery workflow; unmanaged
discoveries and ORF originals remain read-only. Portable export offers an
explicit logical-tag option, selected by default in the UI; tag recovery history
additionally follows the history option. API exports with `tags` omitted or
false exclude the logical tag projection. Selected originals are never redacted:
embedded keywords can remain in their bytes. Portable stable identities/aliases
and approved history cover only selected photos. Cross-selection history events
are omitted completely with disclosure, and historical global membership counts
are zeroed rather than exposing excluded photos.

Drive's separate **logical tags** consent defaults to off, including older
selections without that flag. Approved metadata uses the same tag projection.
An omitted/legacy incoming tags field preserves local assignments; an explicitly
approved empty list clears the logical assignments. Local tag workflows remain
usable without Drive or a network connection.

Validation reuses `make check`, `make typecheck`, `make test-browsing`,
`make test-statistics-browser`, `make test-native` and `make test-preservation`.
The final frontend suite has **163 tests in 34 files**. Catalog/transport tests
cover 1,107 assignments across pagination/restart, 1,101 legacy metadata chips,
1,100-tag portable restoration and untruncated 299-photo management/recovery.
The actual native WebKit gate and isolated Chrome exercise production tag
controls; Chrome additionally verifies normalization conflicts, mixed bulk
changes, filters/search, rename/merge/history restoration and viewer mutation
denial. Original inventories, hashes and mtimes remain unchanged.

Focused race tests pass. Approved XMP/JPEG publication and exact undo, actual
isolated Drive Service roundtrip/removal/history recovery, and same-executable
backup/portable restoration pass. This is macOS ARM64 and isolated provider
evidence, **not new live-Google certification or Linux/Intel release support**.
Phase 25 is the photo-first GUI usability redesign in DESIGN section 10.7;
P25.1-P25.3 are delivered under the user's direct-production scope amendment below.
Phase 26 owns final release hardening; its Apple-fixture and target-platform
gates are not waived by these results.

### Photo-first interface (P25.1-P25.7 automation)

The user explicitly asked to skip an exhaustive old-GUI inventory and isolated
prototype approval and change the working interface instead. The production
app now opens with photos, not a stack of administrative forms.

- Search is always at the top; **Cmd/Ctrl+K** focuses it, including in the viewer.
- There are only two browsing modes: the **photo grid** and **single-photo viewer**.
  Time, location, people, source folders, tags and albums are combinable filters,
  not separate rendering modes. On narrow screens, **Menu** opens the sidebar.
  Albums remain manageable in the sidebar and support multiple selections in
  Filters, including manual and smart albums. Album folders expand/collapse for
  every role. Closing the viewer retains filters, selection and the grid anchor;
  resizing preserves the logical photo position without reusing old searches.
  Background scan refreshes retain the visible photo window until its new
  pages are ready; slow or failed reads do not blank the grid. Failed refreshes
  report that retained photos may be out of date and offer retry. Source
  authorization changes still clear cached photos and selection.
- **Filters** combines filename, inclusive capture-date range, geographic
  center/radius, source, multiple people, tags/labels and multiple albums.
  A responsive drawer keeps results visible beside it on wide screens and
  provides a persistent result count and **Show photos** action on small ones.
  Collapsible categories show selected counts. Name, dates, selection and
  location changes update results live; there are no separate Apply steps.
  Typing is debounced and stale searches cannot replace newer choices.
  People, albums and tags use the same searchable checkbox picker; people
  and tag searches cover the full collection, not just the loaded page.
  Normal mode requires **all** selected values (AND), including every selected
  person/album/tag. **More matching options** offers independent **All selected /
  Any selected**
  choices for people, albums and tags; different categories always combine with
  AND. Returning to normal mode converts OR selections to ALL without dropping
  them. Advanced filters also retain format, availability and tag exclusions.
  Clear all filters also clears album scope, never the explicit photo selection.
  Active conditions remain visible; selection actions appear only when photos
  are selected. Sort, thumbnail size and fit stay in the compact toolbar.
  Browsing defaults to **Date taken**, **Newest** first; manually ordered albums
  retain their explicit album order. The shorter date label does not change UTC
  date resolution or timeline grouping.
  Thumbnail tiles show their extensionless filename on the left and file type
  on the right of the same row, with details over the bottom of the picture
  on a translucent dark pane with opaque light text, without a separate caption
  strip below. Long labels truncate; hovering shows the full title/path.
  JPEG and Olympus ORF photos with exactly matching filename stems and resolved
  capture times **less than five seconds apart** share one **JPEG+ORF** tile,
  even across different folders or sources. Matching must be unique in both
  directions across the whole library; unknown/partial dates and ambiguous
  candidates remain separate. The JPEG supplies the default thumbnail and
  preview. If filters match only one member, that member remains a standalone
  result. Grouping happens before counting and paging; explicit RAW/JPEG unpair
  decisions are respected.
  The viewer's **JPEG / ORF** buttons switch the exact photo and source used for
  preview, information, comments, rotation and original download without adding
  a second filmstrip stop. Unsaved edits are guarded when switching. These are
  display associations, not merges: catalog identities and files stay independent.
  Grid selection and ordinary bulk actions target only the visible representative
  (JPEG for a combined tile). Privacy is an explicit exception: **Make private**
  and **Make public** change both available JPEG/ORF variants together.
  Owners can right-click a thumbnail (including the viewer filmstrip), or press
  **Shift+F10** on a focused photo, then choose **Visibility** to make it
  private or public. Opening this menu
  on a selected picture applies the action to the entire selection; an unselected
  picture changes only itself. Selection-bar privacy actions also update all
  selected pictures, including their available JPEG/ORF variants. Each atomic
  change supports up to 200 photo records including variants; larger selections
  are rejected without partial changes. The viewer's **Make private / Make public**
  button changes only the currently viewed picture and its variants.
  Private actions use a reddish lock; public actions use a greenish open lock.
  Private pictures have a small
  lock badge in the overview and filmstrip. Save or discard unsaved inspector
  edits before changing privacy.
  Date/location/people and other chips can be removed independently. **Clear
  filters** clears album choices too, but preserves selected photos; a no-match result
  offers filter recovery rather than incorrectly suggesting an import.
- **Add photos** and **Sources & imports** offer two explicit choices:
  **Scan a folder** leaves originals in place and needs no managed storage;
  **Copy into managed storage** selects exact files, reviews a fresh plan,
  separately approves copies and follows their job progress. Opening the panel
  starts no scan, upload or write. A new library offers Add photos; an empty
  search offers filter/search recovery instead.
  Desktop owners can authorize a read-only folder explicitly. Browsers and
  editors use already-authorized server folders; a local chooser or drop only
  records intent, never server-path or write authority.
  Copy at most 100 selected photos / 200 exact physical files per discovery
  batch, preserving photo IDs and annotations. The owner must explicitly
  configure a separate managed destination and grant writes; choosing copy
  never converts a source or grants permission. Selection, destination or
  authorization changes invalidate the old preview and approval.
  **Files from your computer or an authorized folder** supports private staging,
  upload/resume IDs, inspect-only duplicate review and separately approved
  individual copies. Staging alone never adds a photo. Copy jobs expose current
  progress and actor-scoped cancellation/retry; closing the panel does not
  cancel work or discard completed checkpoints.
  **Source management & scan history** holds source roles, offline counts,
  cancellation, detailed outcomes and identity review. An offline or incomplete
  scan never treats unobserved files as missing. Unknown source-read state is
  reported as unavailable with retry, not as empty storage.
  Activity and the current intake job show scan phases and actual per-file
  counts (found, cataloged, unchanged, pending, ready, review, failed and
  excluded). The single durable inventory job item is not a file-count
  completion estimate; while inventory is incomplete, its final count remains
  explicitly unknown.
  **Google Takeout, archives & Apple libraries** retains evidence/coverage review,
  partial batches, private multipart staging and separate managed-copy consent.
  Aperture/iPhoto/Photos packages remain detected but unsupported; export their
  originals separately. Archive stages never become permanent reference sources.
  Task navigation presents one workflow at a time while retaining mounted
  drafts, comparison choices, approval snapshots and progress.
- **Duplicates** separates **Exact copies**, **Similar photos** and **Versions**.
  Exact-file cards show source-specific previews, paths, format, dimensions and
  availability; full identities and keeper evidence remain expandable.
  Keeper choice survives bounded location pages. Similarity analysis is local,
  explicit and bounded, with side-by-side source/candidate images. Acceptance
  waits for both previews; failed previews have an explicit retry and obsolete
  image attempts cannot enable acceptance. Suggestions remain pairwise:
  no automatic version grouping, cleanup or space-savings claim.
  **Versions** leads to deliberate catalog grouping: compare editions, choose
  retained identity/metadata/preferred edition, review conflicts, then confirm.
  A changed selection or stale catalog preview invalidates consent. Grouping
  receipts survive selection refresh, with conditional owner undo retained.
- **Advanced tools** keeps normalized migrations, preservation and permitted
  metadata synchronization outside ordinary browsing. Limitations and role
  requirements remain explicit. **Imports, uploads & file recovery** and
  duplicate review's **Open File recovery** route to the same mounted copy and
  recovery flow, including manifests, per-file outcomes and conditional undo.
  Opening these panels grants no write consent and starts no operation.
- Double-click a photo or use **Open selected** to fill the app window with the
  viewer. This does not enter system or browser fullscreen. Press **Esc** or
  use the close button to return to the grid.
  Common toolbar actions use consistent outlined symbols: settings, close,
  photo information, previous/next, rotation, zoom and Fit. Icon-only buttons
  have descriptive accessible names and hover tooltips; keyboard shortcuts,
  disabled states and focus indicators remain available. Views, import,
  organization and metadata actions keep text beside their icons. File-write
  confirmations remain explicit text, not ambiguous symbols.
  **Info** shows common photo information, unchanged-original download, tags
  and comments. **More details & editing** contains versions, catalog metadata
  and provenance, exact source selection, RAW/JPEG links and permitted
  synchronization controls. Technical IDs/history remain available, not at
  the top of ordinary inspection.
  Fit shows the entire bounded preview; 25%-800% zoom is relative to Fit, not
  RAW sensor pixels. The controls can overlay a zoomed photo without changing
  the Fit scale. Left/right navigate, +/minus zoom, **0** fits and **I**
  toggles Info; typing in inspector fields never navigates photos.
  When zoomed in, drag the image with the mouse or a finger to pan, or use
  the trackpad or overlay scrollbars. The scrollbars take up no preview space
  and appear while panning or when you hover or focus them. A small overview outlines the visible
  viewport; click it to jump to another part of the picture. Focus the preview
  and use **Shift+arrow keys** to pan without changing photos. Zoom and Info-panel
  resizing preserve the viewed image center; Fit and opening another source
  reset the viewport.
  **Rotate left/right** saves 90-degree turns in the catalog, including mirrored
  EXIF orientations. The displayed representation and its physical copies share
  the setting; other versions and separately selectable RAW/JPEG members do not.
  Thumbnails, filmstrip images and previews use rotation-aware cache identities.
  Originals remain unchanged until the owner uses the small **Save to file**
  button and approves its exact-target preview. This separately backed-up JPEG /
  ORF operation requires a managed source with existing write approval; reference
  sources remain read-only. Only orientation is committed, not other catalog
  metadata. ORF commits patch an existing, valid IFD0 orientation without moving
  MakerNotes or sensor data; rotated RAW viewing uses calibrated sensor rendering
  rather than guessing embedded JPEG orientation. Unsupported RAW rendering,
  unsafe/missing orientation tags, competing XMP orientation and ambiguous
  containers fail explicitly. Complete originals remain in file recovery for
  conditional undo. Undoing the file commit retains the catalog rotation.
  The filmstrip centers the active photo. Use Left/Right or scroll the strip
  and click a thumbnail to browse all results in the album or filter you
  opened, regardless of which photos are selected. Thumbnails load in a
  rolling window, with nearby thumbnails prepared before they enter the
  strip. Global search in the viewer updates the
  library behind it without switching the filmstrip to a different filter.
  If the results change and the next page can no longer be loaded safely,
  reopen the viewer. When the preview is zoomed, its percentage appears over
  the overview (or on its own if the preview fits).
  Navigation, zoom, and rotation share the viewer header with global search.
  Privacy, Undo, and Redo are icon buttons on the right, shown according to
  your role. On narrow windows the header wraps into rows. When you zoom in,
  the translucent header and bottom filmstrip sit over the photo without
  shrinking the preview area. In Fit mode both sit outside the photo, and
  the filmstrip stays in the same position when you zoom.
  Scroll or pinch over the photo to zoom around the pointer or fingers.
  Double-click or double-tap to toggle between Fit and 200%. Drag to pan
  when zoomed, or swipe left or right on a touchscreen to browse in Fit mode.
  Hold **Alt** while scrolling to pan instead of zooming.
  When the current photo
  finishes loading, Piclib prepares the previous and next viewer previews in
  the background. Consecutive moves in one direction grow that lookahead to
  four photos, nearest first, with one photo kept ready in the other direction.
  Reversing direction, pausing between moves, or jumping to a thumbnail resets
  the lookahead. Piclib does not download the originals or retain extra
  browser copies of the previews.
  In **About this photo**, use **Location** to add or change a pin without
  rewriting the original. Drag to pan, scroll or double-click to zoom around
  the pointer, or click or tap to place a pin. The picker opens on OpenStreetMap
  without provider setup and falls back to the offline outline if the device
  is offline or no visible street tiles can be loaded. City search works
  offline using [GeoNames](https://www.geonames.org/) data.
  The viewer shows a saved place name or city first; for GPS-only photos it
  shows a nearby locality or country when the bundled data can identify one.
  This estimate is computed offline and does not change photo metadata.
  In the location picker, **Save this pin as a named location** creates a
  preset shared with catalog editors. Pick it under **Named locations** and
  select **Use location**, then **Save location** to apply it to a photo.
  Removing a preset does not change photos that already use it. If you back up
  the catalog directory manually, include `named-places.json` when present.
  For satellite imagery, configure an XYZ provider that supplies satellite or
  hybrid tiles in **Optional tiles / geocoding**, then choose **Configured
  tiles** in the picker. Broader online place search uses the separately
  enabled geocoder and sends only the submitted query.
  Same-photo source changes and Info toggles retain drafts. Leaving checks
  unsaved comments, metadata and version titles; conflicts require explicit
  refresh/reapplication. Source-specific write previews reset on file changes.
  Failed previews show an error, never a substitute image; **Retry preview**
  rereads that exact source and rejects obsolete image completions.
- **Settings** opens with an Overview of photos, physical files, exact known
  bytes, capture years, storage kinds and recorded Drive counts. **Storage**
  retains every accounting category, exact per-year metric, auxiliary
  observation and bounded contributing-file page. Unknown, stale and failed
  observations are not converted into zero or fresh-verification claims.
  **Show files** focuses the contributors; their **Open photo** action opens
  that exact source with current authorization. Tables scroll independently
  on narrow screens and support keyboard horizontal scrolling.
  Overview and Storage share one model and retain the year/contributor
  selection across other sections and closing/reopening. Visited account/tag
  forms retain nonsecret drafts in the signed-in Settings session. Passwords,
  show-once tokens and OAuth receipts clear when leaving their section or
  closing Settings; late replies cannot restore the cleared credentials.
  Drive connection/write approvals and accounting rebuild confirmation reset
  separately from drafts. Private sections initialize only when visited;
  restricted roles receive explanations, not private account/server controls.
  Opening Settings reads cached accounting, never starts a scan, hash, rebuild
  or provider connection. Only an explicitly confirmed owner rebuild publishes
  new accounting. The header, section tabs and Close stay reachable while
  content scrolls; closing restores focus without blocking background browsing.
- Sidebar **Activity** and **Account & activity** open summary-first background jobs, with a separate
  **Account & connection** tab. Errors remain
  visible even when that panel is collapsed; moving controls grants no new role
  permissions or filesystem authority.
  Desktop and browser editors can open **Activity → My changes** to review their
  recorded label, album, and title changes. Filter by change type, photo ID, or
  album or label ID, and use **Older changes** to page back. Undo and redo appear
  only when available and report how many items changed or were skipped.
  Its compact Activity summary reuses event-driven job snapshots and describes only
  the latest bounded page, not all jobs. Observation failures show unavailable/
  retry rather than false zero counts. Viewers do not receive job controls or
  editor/owner summary state.
  Job rows show actual processed/completed/failed/cancelled/running counts,
  attribution and current states. Select a job for failed-item guidance, evidence
  and permitted cancellation/retry. Closing/reopening retains selection and
  checkpoints; Escape closes only the focused Activity panel and restores its
  opener. The collapse control stays reachable while scrolling outcomes.
  Read-only integrity verification and native-only source authorization are
  deliberate advanced disclosures, not the first thing in Activity.

Sign-in presents the actual account fields, with alternative-method/privacy
detail disclosed below, rather than disabled placeholders for future photo
features. Settings uses shared light/dark surface, primary, disabled, fieldset
and focus styles. Connection diagnostics and technical tag-matching rules remain
available without leading ordinary tasks.

Light/dark and narrow layouts use shared surface/control/focus styles. Actual
Chrome 157 owner/editor/viewer checks measure grid height at **82.3%** of the remaining
post-view-bar height at 1440x900 and **78.7%** at 1024x768 (70% required), with no
outer-page scrolling or horizontal page overflow at 390x844. Real macOS ARM64
native WebKit additionally exercises the retained workflows and unchanged source
inventories/hashes/mtimes. All 191 frontend tests in 39 files and type checks pass; the same
packaged executable passes restart/assets and backup/portable restore checks.
An independent actual Chrome navigation scenario checks owner/editor/viewer
against 243 generated files, including real records beyond the 200-record
window, resize/rapid-switch restoration, album folders/scopes, filter recovery
and failed/recovered Activity observation. The additional 240 files reuse
synthetic JPEG bytes; they are not 240 distinct natural photographs. Source
inventories, SHA-256 hashes and modification times remain unchanged.
An independent viewer scenario additionally checks owner/editor/viewer
annotation/conflict/navigation flows, exact source/download hashes, stable
filmstrip/source identity across catalog refresh, blocked preview/lookup retry,
stale image events, readonly mutation denial and metadata-read recovery.
The photo-variants scenario uses the checksum-pinned CC0 Olympus E-M5 ORF from
`make setup-fixtures` and a generated JPEG in separate sources. Across all three
roles it checks combined captions, JPEG-default thumbnails/previews, actual RAW
preview switching, exact inspector/download identity, stable opening filmstrip
through filtered refreshes, draft protection and RAW-only filtering. Both source
inventories, hashes and modification times must remain unchanged.
A fourth scenario starts with an empty library and no managed storage, then
checks actual owner/editor/viewer guided scans, explicit destination role/write
consent, revocation invalidation, fresh exact copies, private staging and
inspect/approve/copy, retained resume IDs and job progress. It also checks failed
source-read recovery, direct viewer denials and narrow Activity clearance.
A fifth scenario checks all three roles against 241 identical file locations:
bounded exact comparison/keeper retention, explicit similarity analysis and
preview failure/retry, visual catalog grouping, stale approval rejection, owner
undo, recovery/advanced routes and real failed-job retry. Catalog review leaves
source grants and write consent unchanged. Viewer mutations are denied.
All six Chrome scenarios, including the P25.7 access scenario below, pass twice
consecutively; light/dark desktop/narrow
screenshots and actual native workflows also pass. Native WebKit explicitly
scans without managed storage before configuring a destination and copying.
The Settings scenario now exercises all three roles, unavailable first reads,
retained published totals after failure, explicit retry/rebuild, retained
account/tag drafts and capture-year/contributor state, show-once token
issue/clearing/revocation, password clearing, obsolete close events and keyboard
table scrolling at 390px. A configured-Drive consent presentation check uses an
owned offline response stub and makes no provider connection; it is not live
Google certification. Model tests fence delayed OAuth URLs/receipts and drop
queued private revision reads when the Drive section becomes hidden.
Reopening Settings retains cached totals without inserting a loading paragraph
that shifts them. Slow-response regression checks hold an actual scan-triggered
browse response beyond a refresh interval and a Settings response after reopening;
photos, scroll and cached totals stay visible, and a failed photo refresh can
be retried without discarding the current window.

Run `make test-browsing` and `make test-statistics-browser`. To save screenshots,
layout/engine measurements and a bounded three-generated-photo frame baseline:

```sh
PICLIB_GUI_EVIDENCE=/absolute/generated-fixture-output make test-statistics-browser
```

Only the isolated generated-fixture browser is captured, never the personal
desktop; populated password forms and Settings show-once token outputs are
refused. This small-fixture baseline is
**not** 20k/100k production performance certification or a before/after speedup.
P25.7 adds a sixth Chrome scenario: real server-side owner/editor/viewer device
revocation while an authorized statistics response is delayed. The interface
returns to sign-in; releasing the obsolete response cannot restore private
controls. Anonymous reads, mutations and an actual previously readable media
URL are denied by the server, not just hidden by the interface. Sign-in and
the four shell viewport/theme cases also check exposed accessible control
names, rendered text contrast, keyboard focus and reduced-motion behavior.

Run `make test-usability-performance` separately from builds or other tests.
It measures authenticated 200-photo first-page responses and exact statistics
at 20k/30k and 100k/150k indexed photo/file counts, then exercises the actual
production binary and Chrome UI against independently written physical files:
Sixteen physical copies of one checksum-pinned CC0 Olympus E-M5 ORF and copies
of a generated JPEG make up each fixture.
The catalog graphs and observations are seeded with real source signatures,
sizes and hashes; this is not a full ingestion/RAW-decode throughput benchmark.
The production run checks existing-catalog startup, 20 warm 100-thumbnail
samples, 120 timeline frames while real source inventory advances, cooperative
cancellation, bounded mounted cells, backend RSS, and every original's
inventory/hash/mtime. It is separate from the native prototype grid test.
The large thumbnail viewport is 2560x1600 at size 120; the ordinary responsive
gates retain 1440x900, 1024x768 and 390x844.
On the tested M1 Max/macOS ARM64 host, authenticated browse p95 was
44.42/211.26 ms at 20k/100k photos, below the unchanged 300-ms budget.
Warm 100-thumbnail p95 was 34.30/34.50 ms; timeline frame p95 was 16.70 ms
during advancing source inventory. DESIGN records the full workload,
measurements and hardware limitations; these are not reference-hardware or
LAN certification.

**Human usability acceptance remains blocked.** The user approved completing
automation without recruiting participants. No participant results are claimed:
at least three unfamiliar people must each complete four of the five tasks
and explain scan versus managed copy without procedural coaching. See the
P25.7 acceptance record in DESIGN. Phase 25 is not fully accepted and Phase 26
does not become ready merely because automated checks pass.
The existing
Vite 500-kB bundle advisory remains visible. Linux/Intel and real Apple adapter
release gates are unchanged.

### Google Drive OAuth operator setup (Phase 22)

Drive authorization is distinct from Google Photos Takeout import. The trusted
startup operator supplies a local OAuth client configuration with
`--drive-oauth-config=/absolute/private/google.json`. This path is not a browser
setting, is not saved in the catalog, and cannot be set by remote users.
Protect the file and its containing directory from other local users; the file
must not be group/world readable or writable. Never commit it, paste its contents
into chat, or include it in a library export.

Stored grants use a separate canonical `0700` directory, with `0600` secret
files. By default this is a sibling of the library, named `.piclib-drive-`
followed by the first 24 hexadecimal characters of SHA-256 of the canonical
library path. A trusted operator can select another private location with
`--drive-secrets-dir=/absolute/private/drive-grants`; it must remain outside
the library, managed payloads and backup/export trees. Neither this override
nor the OAuth configuration path is accepted from a browser or saved in JSON
runtime settings. When backing up a whole parent directory independently of
Piclib, explicitly exclude this credential directory.

Enable the Google Drive API in the client's Google Cloud project, configure the
OAuth consent screen, and add the owner as an allowed test user when the project
is in testing. Use only `https://www.googleapis.com/auth/drive.file`: this grants
access to app-created or explicitly app-selected files, **not** arbitrary
existing Drive directories merely because their IDs are known. Shared drives,
Google-native documents, and shortcuts are not photo payloads.

For a Web OAuth client, register the exact callback URI, including scheme,
hostname, port, and `/auth/callback` path. Select it with the trusted
`--drive-oauth-redirect-uri` flag when necessary. A remote browser's `localhost`
means that browser's machine, not the Piclib server. Do not configure a remote
deployment with a loopback callback unless authorization actually takes place
on the server's machine. Never broaden Drive scopes to work around an inaccessible
folder or a callback configuration error.

The opt-in provider feasibility command requires both `--live` and
`--confirm-create-disposable-folder`:

```sh
go run ./internal/drivelive \
  --oauth-config /absolute/private/google.json \
  --live --confirm-create-disposable-folder
```

It uses the system-browser OAuth flow and a new disposable Drive folder with
generated content only. Do not run it against personal originals. A failed
conditional-write capability check is a failed acceptance gate, not evidence
that overwrite, rename, or trash is safe. Provider feasibility alone does not
certify application two-way synchronization.

For the full generated-only provider scenario, add `--scenario full
--probe-v2-etag --token-cache /absolute/private-test/live-grant.json`. The
cache directory must already be canonical, owned by the current user and
`0700`. The grant file is `0600`, expires after two hours, and is bound to the
new generated root printed by that run. It is not a production credential
export or a reusable grant for arbitrary Drive folders.

The application-level native/catalog/jobs gate reuses that already-consented
grant, creates only new generated children under its bound root, and requires
all four explicit environment values:

```sh
PICLIB_DRIVE_SERVICE_LIVE=generated-only \
PICLIB_DRIVE_OAUTH_CONFIG=/absolute/private/google.json \
PICLIB_DRIVE_LIVE_CACHE=/absolute/private-test/live-grant.json \
PICLIB_DRIVE_LIVE_ROOT=generated-root-id-from-provider-run \
make test-drive-live
```

Missing opt-in inputs fail before the live test starts. The application gate
uses real Drive operations, native inspection, catalog transactions and durable
jobs. Its test-only private cached-session seed is **not** evidence of OAuth
callback authentication: real Google authorization is covered by the provider
gate, and the original-session callback/receipt/replay/logout protocol has
separate HTTP tests. Routine native UI tests never initiate Google consent.
Delete the specific ephemeral grant file when finished; never include it in
test reports, source control or backups.

#### Owner connection and review workflow

Open **Runtime and browser access → Settings — Google Drive synchronization**.
Only the authenticated library owner sees Drive administration; editors and
viewers cannot connect accounts, inspect grants or configure selections.
Connecting is an explicit action, not an effect of opening Settings. Piclib
opens Google's consent page in the system browser for desktop sessions and
provides an official Google authorization link for browser sessions. After
consent, return to the **original Piclib owner session**, check the completed
authorization, and explicitly finish connecting. The callback stores only a
short-lived private receipt in memory; it does not weaken the application's
strict session cookies or exchange credentials from an unrelated browser.

An HTTP loopback callback can use a dedicated socket, or the configured browser
listener when its address/port are compatible. Piclib never silently changes a
registered callback port. If the callback port is occupied by another process,
startup fails explicitly; choose a different runtime `--listen` port or register
a different callback with Google. HTTPS callbacks require a matching
`--public-url` and an active browser server.

Create a new app-authorized Drive folder in Settings, or supply an existing
folder already accessible to this OAuth app. Select a managed root and relative
subdirectory. The connection binds account, root, subtree and remote folder
identities rather than names. Review the original-file privacy disclosure:
embedded metadata travels with the original bytes and is not scrubbed.
Portable comments, album membership, edition/representation relationships,
and people/face geometry have separate explicit controls; biometric vectors
and keys are never included.

Preview is read-only. Compare each payload and metadata change, select the
intended conflict decision, and explicitly apply the exact preview. Deletion
and rename decisions require separate approvals. Local removals use recoverable
operations; remote removals use Drive trash, never permanent deletion. A missing
file, inaccessible folder, incomplete listing or absent first-sync baseline
does not authorize deletion. Disable individual selections or disconnect to
fence further work; neither action deletes photos.

The initial supported provider is ordinary **My Drive** with JPEG, Olympus ORF,
PNG, TIFF and XMP payloads. Transfers are bounded to **100 payloads, 128 MiB per payload,
and 1 GiB per run**; use smaller nonoverlapping selections when necessary.
Uploads use resumable chunks and durable stable IDs. Downloads use private
staging, full content verification and native inspection before recoverable
managed publication. RAW bytes are not converted or rewritten.

Drive v3 does not reliably supply an ETag. Piclib therefore explicitly selects
the tested native-v2 conditional mutation adapter rather than treating a v2
validator as interchangeable with a v3 validator. Genuine stale validators
must produce a conflict. Conditional in-place content updates are limited to
small objects; larger replacements are staged under a new stable remote ID,
preserving the old object. Hash-linked metadata generations are published only
after verified payloads; forks require review rather than timestamp-based
winner selection. MD5 and SHA-256 are identified separately, never relabeled.

Pause/retry and transfer/error/last-verified state are visible in Settings and
the durable job system. Retry is explicit, respects provider backoff and
revalidates authority. Credentials are excluded from catalog backups and
portable exports. Restored selections remain disabled until reconnect and
fresh account/folder confirmation.

### Google Photos Takeout and mixed sources (Phase 21)

In **Sources and managed storage**, discover an authorized parent, then open
**Mixed collections and Google Photos Takeout**. Ordinary branches, unsupported
Aperture/Photos/iPhoto packages, ambiguous Google-named directories and verified
Google Photos collections have separate persisted scopes. A multi-product
`Takeout` wrapper is not itself Google Photos. Collection ownership is inherited:
once claimed, descendants are never switched to a different adapter, including
misleading internal Apple database markers. Changed signature evidence needs
rediscovery and fresh explicit review; namespaces survive unchanged reimports.
No browser-supplied path grants filesystem access.
Signature probing is bounded to 4,096 entries per directory and 32 immediate
album candidates beneath a Google Photos hint. A verified signature establishes
ownership without probing the remainder; exhausting those bounds without
evidence stays explicitly ambiguous and requires a narrower authorized source.

Approve current collection evidence before inventory or metadata interpretation.
**Discover this collection in place** indexes supported media without moving
originals. Reference-mode metadata imports require independently verified,
already indexed media and do not require a managed destination. Managed mode
requires separately write-approved storage and really copies unmanaged media;
it never silently treats an unmanaged original as a managed copy. Promotion
retains an already indexed photo/representation and its local annotations.
Unambiguous verified managed bytes may be reused, and repeated source mappings
are idempotent. Different logical duplicate candidates are not arbitrarily
collapsed; source annotations and conflicts remain independently preserved.

The bounded adapter supports fixture-evidenced legacy `photo.jpg.json` and
`photo.jpg.supplemental-metadata.json`, conservative title fallback in a complete
bounded inventory, and explicit manual sidecar/media choices for ambiguous or
truncated names. Capture time comes from `photoTakenTime`, never upload
`creationTime`; valid supported dates/locations and description map to catalog
metadata. Raw JSON, hashes, unsupported fields, ambiguity and album/folder
provenance remain in saved coverage and normalized preservation reports.
Conflicting native values are reviewed under **Portable migration**, not silently
overwritten. Byte-for-byte source JSON and image originals remain untouched.
Fixture provenance and full upstream MIT licenses are retained in the
[Takeout adapter](internal/importers/takeout/): pinned metadata examples from
`KRaffael/google-photo-takeout-exif` (`a0566cb43a2c29a3b571865de4a9b2bbfc752fa1`)
and `paultuckey/ptsync` (`f3c13d6c313fa116d6fdd02e754d1e0a2c0b986e`).
These examples are format evidence, not a claim of compatibility with every
past/future Takeout export, video format or proprietary relationship.

Each normalized batch supports at most 100 assets, 400 inventoried files,
64 KiB per JSON sidecar and 512 KiB cumulative JSON. List media 50 paths at a
time and explicitly select up to 100 for larger collections. Selected batches
disable title-only inference because omitted candidates could make a title
appear falsely unique. They always report **partial/batch coverage**, never
complete-collection coverage. Review the saved associations, raw provenance,
reuse and every gap, prepare the exact batch/mode, then separately commit it.
All selected source signatures, hashes, grants and JSON are fenced through
approval and apply. Copy jobs use existing recovery/retry and immutable reports;
the existing migration-aware-undo limitation still applies.

**Privately stage multipart Takeout ZIP archives** separately declares a
numbered set, streams explicitly mapped files, and requires another approval
before extraction. Missing/interrupted/failed sets stay visibly incomplete or
failed and never become completed imports. Limits are 16 independent ZIP files,
64 MiB per file, 128 MiB compressed total, 512 MiB expanded, four active sets
globally and two per owner. ZIP64, encrypted/split-disk ZIPs, links, traversal,
case/Unicode collisions, duplicate names, invalid CRCs and excessive
entry/depth/expansion budgets are rejected. Larger exports must be independently
extracted into an authorized source directory; this is deliberately not an
unbounded archive service.

Verified private extraction is **not photo import**. Explicitly classify the
stage using the same inherited discovery, refresh detected collections, review
the Takeout evidence/coverage, and choose managed mode. Stages cannot become
managed destinations or permanent references, and shared editors/viewers cannot
adopt them. Explicit discard deletes only the owned journaled private stage and
revokes its source grant; active copies block discard. Already managed copies
and immutable reports remain. Staging is neither sync nor backup; Google Drive
synchronization uses the separate Phase 22 owner connection and reviewed plans.

### Shared users (Phase 19)

The existing account migrates to the fixed, always-enabled username `owner`;
its password and library contents are retained. The trusted native desktop
remains the local owner. In **Settings**, the owner can create named users,
assign editor/viewer roles, disable/re-enable users, reset their passwords,
and explicitly load recent attributed activity. Usernames are immutable
lowercase ASCII, 3-64 characters, matching `[a-z][a-z0-9._-]*`; passwords
use the existing Argon2id policy. Existing accounts can use the secondary
password sign-in option; the normal visitor screen uses owner approval and a PIN.
Omitting the username in older API clients still selects `owner`.

| Role | Shared-library access |
|---|---|
| Owner | All workflows, access administration, source/write grants, global policy, backup, synchronization and recovery |
| Editor | Browse/download, annotations, albums, versions, people, permitted scans, staged imports and approved copy organization |
| Viewer | Browse/search, view metadata/comments/people, edit descriptions on visible photos, and download originals |

Editors cannot move originals, approve filesystem writes, change access/root/AI/
map policy, synchronize metadata into files, or run cleanup/undo/preservation
administration. Existing root/read/write grants remain additional requirements;
a role never grants filesystem access by itself. Albums are shared, not private
ACL boundaries. View preferences remain client-local, not shared global policy.
The API enforces these rules independently of hidden/disabled UI controls;
unknown endpoints default to owner-only access.

The **Owner** role is the library administrator. Only the owner can mark a
picture **private** or make it public again. Existing pictures are public by
default; public means visible to authenticated library users, not anonymous
internet access. Private-picture access is enforced by the server, including
direct thumbnail, preview and original URLs, rather than only hidden in the UI.
Non-owner browsing, related records and photo statistics exclude private
pictures. Owner-only auxiliary storage measurements are omitted from non-owner
statistics with an explanatory note, rather than exposing private storage totals.
Scan history and activity counts also exclude discoveries matching private file
identities, root-scoped paths or known content hashes. These checks use per-query
membership sets rather than a full file-catalog scan for every discovery, so
large inventories do not monopolize the shared catalog connection.
Changing privacy does not modify EXIF, move files, or encrypt originals. It
cannot revoke copies already downloaded or protect files from people who have
independent filesystem access. Non-owner views clear loaded pictures and image
caches when notified of a privacy change; privacy persists across app restarts.

Uploads and saved import previews belong to their initiating principal.
Approval tokens remain bound to the exact browser session. Editors see only
their own operation requests and can control only their own jobs; the owner
can inspect/recover operations and control jobs. Reusing another user's job
request key fails rather than returning their result. Historical records
without an actor are not retroactively assigned an author. Comments show the
editing username; jobs show their initiating username; the owner activity
view records committed action/resource references without request bodies,
passwords or signed tokens.

Named-user administration updates require the current user revision.
Changing a named user revokes all their sessions and streams, cancels active
requests, cancels queued jobs, and fences running work at existing safe
checkpoints. An interrupted filesystem operation remains explicitly reviewable;
revocation never authorizes deleting originals or silently completing it as the
owner. Retrying work whose initiating principal revision was revoked is denied:
create and approve a fresh request instead. Private backup restores preserve
attribution but disable named users until the owner explicitly re-enables them.
Portable archives never contain access credentials or the access roster.

Admission is bounded per principal: twelve ordinary active requests, one mutating request
and one expensive preview/comparison at a time, two active original/preview requests
(additional full-media requests wait within the twelve-request bound). Thumbnails
have a separate 256-request allowance shared by that principal's windows/listeners,
so loading photos does not consume ordinary browsing or full-preview slots. Other limits are two event
streams, four sessions per listener, eight active jobs,
and four retained staging reservations totaling at most 8 GiB. Global limits
also apply. Requests that exceed admission return an explicit retryable error;
they do not bypass the single catalog writer or existing root/file exclusions.
Independent-root scans can proceed during a copy; scanning a mutation-locked
root returns busy rather than racing that operation.
Each principal occupies at most one worker per pool; least-recently scheduled
actors take priority within each job kind rather than one user's batch consuming
every worker or repeatedly jumping ahead of another actor.

#### Headless owner administration

Stop the running library process first. Offline administration requires the
same exclusive library lock as the application and cannot be combined with
server, restore, inspection or configuration flags:

```sh
./bin/piclib --library=/absolute/private/state --users-list
./bin/piclib --library=/absolute/private/state \
  --user-name=alice --user-role=editor --user-password-stdin \
  < /private/new-password.txt
./bin/piclib --library=/absolute/private/state \
  --user-name=alice --user-status=disabled --user-revision=1
```

Supply stdin from a secret manager or an owner-private password file, never
a literal password argument or a committed file. One terminal line ending is
removed; the password itself is otherwise preserved. Listing prints usernames,
roles, disabled state and current revisions, never hashes. Existing-user role,
status and password changes require `--user-revision` from the current listing.
The same stdin flow can reset `--user-name=owner`, using its current principal
revision; the owner role/name/enabled state cannot change.

### Remote enrollment and devices (Phase 20)

The owner's **Remote access** Settings lists token metadata and browser devices,
including assigned principal/role ceiling, origin, issuance, exact expiry and
last activity. Create a token for an enabled principal with either `enroll`
(browser exchange) or `api` (explicit bearer use) scope. Its role ceiling cannot
exceed that user's current role. Tokens are shown **once**, on creation or
rotation, and are not saved in browser storage, URLs or application logs.
Keep them in a secret manager; closing the result clears the displayed value.
Rotation requires the current token revision and invalidates the old verifier
and its browser devices. Revocation does the same without issuing a replacement.
Enrollment tokens may enroll devices until expiry or revocation; they are not
the single-use desktop challenge.

Browser ticket validation uses a read-only catalog snapshot rather than the
writer queue. Last-activity timestamps are updated at most once per minute;
if the writer is busy, that timestamp update is deferred until a later request
without denying an otherwise valid session. Expiry, origin binding, principal
changes and revocation are still checked on every request.

The normal browser login screen asks only for the name the visitor wants the
owner to see. With an existing valid browser ticket, no prompt is shown.
Without one, submit the name and wait for an owner to approve on the desktop
or in an authenticated owner browser. Approval defaults to **Viewer**; the
owner can choose **Editor** instead. This flow never grants Owner access and
never treats a supplied name as an existing authenticated account.

After approval, the owner sees a random **four-digit PIN**, including any
leading zeroes. Give it to the visitor verbally or through another trusted
channel; it is not shown to the requesting browser. The browser then asks for
that PIN. A correct answer grants access and a persistent, HttpOnly **30-day**
browser ticket (or a shorter lifetime if an explicit owner policy requires it).
There are **three PIN attempts** per approved request. Three wrong answers lock
the request; starting again requires a fresh request and another approval.
Declined, expired and cancelled requests do not grant access. Never approve
requests from people you do not recognize.

**Sign in with a password** remains a small secondary option for existing
accounts and owner administration, including server-only deployments.
The existing token and private-local-code APIs remain available for explicit
legacy integrations rather than appearing as competing login-screen choices.
Remote access
still requires the existing explicit HTTPS configuration and owner setup.
An API token uses `Authorization: Bearer <token>` instead of a cookie and cannot
be exchanged for a browser session. Supply the exact configured `Origin` on API
writes as well; cookie-authenticated writes additionally require the session
CSRF header. Revoke API tokens explicitly rather than using cookie logout.

The legacy desktop enrollment API remains compatible for existing integrations:
with the native desktop available, a browser may **request connection**.
It receives three different two-digit numbers, not an account assignment.
The native window is brought forward and displays the correct number, unverified
browser label and origin. The owner must explicitly choose a principal and
permitted role and approve; the browser must select the matching number.
Either action may happen first, but **both** must belong to that same request.
Never approve unsolicited requests or relay numbers to someone claiming to
provide support. Number guessing alone grants nothing.

Requests expire after two minutes, permit one answer and are browser-cookie/
origin bound. Wrong answers, rejection, cancellation, expiry and listener
stop consume them. The owner may cancel an approved request until the browser
consumes it. There are at most eight retained pending challenges, three starts
per client IP/minute, and additional global/attempt bounds. Server-only mode or
an expired/unavailable native owner session returns an explicit token/password
alternative; it never auto-approves.

Browser sessions now default to **30 days**, with an owner-configurable absolute
maximum from **1 hour to 90 days**. Activity does not slide expiry. Reducing the
maximum permanently caps existing devices too; raising it does not resurrect
expired sessions. Browser account controls display the exact expiry. At most
four browser devices per principal and 32 globally are retained; owner Settings
can revoke individual devices immediately. Active API credential caching is
also bounded per principal and globally.

Ordinary process shutdown/restart preserves unexpired browser sessions at the
same public origin. Explicitly stopping browser access, logout, token revocation
and user credential/role changes invalidate affected sessions and active streams.
Native desktop sessions remain session-only, eight-hour, restart-ephemeral and
cannot be obtained with an enrollment token. Protected browser signing keys,
token verifiers and device records are removed from private backup copies and
excluded from portable archives; restoring a backup cannot revive remote access.
The library state directory is private access-control material, not a shareable
photo source.

For server-only enrollment, stop the running application and use offline owner
administration (exclusive library lock; no runtime/config/restore combinations):

```sh
./bin/piclib --library=/absolute/private/state --access-list
./bin/piclib --library=/absolute/private/state \
  --access-token-issue=alice --access-role=viewer --access-scope=enroll \
  --access-label='Travel tablet' --access-lifetime=72h
./bin/piclib --library=/absolute/private/state \
  --access-token-rotate=TOKEN_ID --access-revision=1
./bin/piclib --library=/absolute/private/state --access-token-revoke=TOKEN_ID
./bin/piclib --library=/absolute/private/state --access-device-revoke=DEVICE_ID
./bin/piclib --library=/absolute/private/state \
  --remote-session-max-age=720h --access-revision=1
```

Token creation/rotation prints the secret once to stdout; do not capture it in
shared terminal logs or commit redirected output. Listing never prints secrets
or verifier/signing material. Token lifetimes accept 1h through 2160h and default
to 24h; the browser device's expiry is additionally bounded by token expiry and
the configured session maximum. Policy and rotation require their respective
current revisions from `--access-list`.

### Discover first, import later (Phase 18)

Open **Sources: discover in place and import selected discoveries** in the
library. Managed directories and unmanaged discoveries are listed separately,
with photo/file counts, last-observed bytes, availability, missing instances,
last successful scan and current scan status. Detailed inventory progress,
unsupported files, errors and identity decisions remain in **Manage sources
and scans**. Statistics here describe catalog observations, not current free
space or reclaimed bytes; the later Settings/year statistics phase is separate.

- Desktop: enter an explicit absolute directory path and choose **Discover in
  place**. Discovery authorizes and scans supported files without moving them.
- Server: register each directory using `--authorize-root=/absolute/path`.
  The authenticated owner can then discover/rescan those roots in the browser.
  Browser-supplied paths never authorize access to arbitrary server directories.
- Discover any number of separate unmanaged roots before choosing managed
  storage. Repeated registration is idempotent. Nested/case/Unicode-equivalent
  overlapping registrations are rejected rather than scanned twice.
- Albums, comments, tags, metadata overrides, version relationships and duplicate
  comparisons operate on the catalog. They do not rename, move, rewrite, create
  sidecars beside, or retire unmanaged originals. Byte-identical files belonging
  to different photos retain independent identities and annotations.
- Pause a scan, retain completed observations, and rescan to continue. Removing
  an unmanaged discovery revokes access but retains its offline catalog.
  Reconnect only reauthorizes its previously registered path. After work settles,
  **Forget catalog references** retires those file instances, not source files;
  annotations and history remain, including photos with no remaining files.
- **Discover / rescan** immediately shows its start request and switches to scan
  progress. Source management also shows recent scans' phases and per-file
  counters when reopened. Rescan is disabled while that source has an active
  scan; closing the panel does not cancel it. A scan outside the bounded recent
  history page can still be inspected in Activity.
- Owners can choose **Settings → Performance → Concurrent scan workers**.
  The persistent library setting defaults to **4**, accepts **1-128**, and is
  shared by desktop and server modes. A scan snapshots the setting when its
  execution starts; changing it does not restart or resize a running scan.
  Directory branches use `github.com/otuschhoff/cwalk` with descriptor-relative
  filesystem access. Hashing, image-header and EXIF/tag extraction, and
  missing-file probes use the same bounded worker limit in their respective
  stages, including for a source containing a single flat directory. Hashing
  and extraction start as files are discovered, while the crawl continues.
  An unbuffered handoff backpressures traversal when the readers are busy;
  completed hashes and metadata become durable staged checkpoints, not
  published photos. Interrupted crawls reuse unchanged ready checkpoints.
  The full crawl, collection checks and directory validation must succeed
  before missing-file reconciliation or photo publication. A failed crawl
  never treats an incomplete inventory as authoritative. Discovery/checkpoint
  writes, photo/duplicate identity reconciliation and RAW/JPEG pairing remain
  coordinated and ordered.
  Once inventory validation succeeds, missing-file updates and their derived
  indexes are committed in pages of at most 100 files, releasing the catalog
  between pages so progress and browsing remain responsive. Each page rechecks
  source availability, authorization and the scan epoch. Cancellation or an
  unavailable source stops further pages; already committed pages from the
  validated inventory remain checkpoints. The normal five-second transaction
  limit is not increased for a large scan.
  File-identity reconciliation looks up each ready entry through the indexed
  volume/inode/birth identity, rather than repeatedly scanning the inventory
  for every cataloged file. Moves, including path swaps and cycles, remain
  atomic and retain identity-ambiguity and destination-signature checks.
  Active scan progress shows **files/s (smoothed)** from newly completed
  inventory entries, including exclusions and failures. A time-based
  exponential average samples at least one second apart, uses a five-second
  smoothing constant and decays on zero-progress updates. Discovery alone and
  later catalog publication do not count as additional completed files. Each
  progress view measures from its
  first observation, not the job's lifetime total; a new view or retry
  starts a fresh baseline rather than inventing a speed from old checkpoints.
  Queued and finished scans do not show a live rate.
  Full image rendering retains its separate memory and admission limits;
  increasing scan workers does not authorize more simultaneous pixel decodes.
  Settings are native library configuration (retained by full backups), not
  portable photo metadata.

Owners can separately configure **Settings -> Performance -> Thumbnail performance**:

- **Concurrent thumbnail fetches:** default **64**, range **1-128**, per browsing
  window. The saved policy is loaded before the first thumbnail request, including
  for editors and viewers. Transport/browser HTTP/1 connection limits can reduce
  simultaneous network transfers below the number of admitted fetch tasks.
- **Concurrent thumbnail generation workers:** default **16**, range **1-128**,
  shared across desktop/browser users and viewer previews. Missing, currently
  requested derivatives are generated concurrently. An adaptive background pass
  also fills missing 320-pixel thumbnails throughout the existing library and for
  new scans/imports. It uses spare configured generation capacity after two
  seconds without interactive requests, pauses new work during requests or running
  jobs, and lets admitted renders finish. Status reads and event streams do not
  prevent warming. Catalog changes and foreground/render-capacity transitions
  wake the warmer; offline/error sources use scheduled retries rather than idle
  readiness polling. Larger viewer previews remain on demand. Cache hits bypass the generation pool, and
  concurrent requests for the same derivative share one render.
- Changes are revision-checked, persist across restarts/full backups, and apply
  live without restarting or aborting active work. A lower limit drains active
  work before admitting more. Other windows receive the new fetch policy through
  the normal library invalidation refresh. Only the owner can change limits.
- Pixel decoding, orientation and scaling share a **1 GiB working-reservation
  budget**, weighted by image dimensions. Oversubscribed work waits with
  cancellation rather than allocating one full image per configured worker.
  The separate **256 MiB RAW budget** is unchanged: embedded extraction/decoding
  and sensor rendering retain a serialized RAW stage; embedded-preview
  orientation/scaling can overlap other work after extraction. Heavy sensor
  pixels retain their RAW admission until released. These are live buffer/work
  reservations, not a hard Go heap or RSS limit.
- Cache publication and LRU touches use bounded, cancellation-aware backpressure
  instead of flooding the catalog writer when many thumbnails finish together.
  Original/preview HTTP admission, scan worker settings, source authorization,
  revision checks, offline-cache behavior and the 64-entry backend/240-URL
  browser cache limits remain separate and unchanged.

The **ready** count is a staged queue, not a cumulative success total. It
decreases during reconciliation as files become cataloged, unchanged, review
or failed outcomes. A completed scan with files needing review has not
published those files.

On supported local macOS filesystems, newly recorded source signatures include
the descriptor-probed volume UUID. At startup, a known UUID and unchanged root
directory inode allow Piclib to refresh a mount-local device number without
changing the authorization revision. Different volumes and root directories
are not adopted. Legacy roots acquire a UUID only while their old device and
inode still match. A disconnect/remount during a running session still stops
unsafe work; fully quit and reopen Piclib before rescanning.

The browsing sidebar separates **Sources**, **Duplicates** and **Activity**;
advanced tools and account controls live under **More tools**. **+ Add photos**
opens only the scan/copy choices, not source administration. Sources shows
compact folder cards, with configuration and detailed/manual scan history
behind explicit disclosures. Workflow panels show only the selected task;
**Other tasks** switches tasks without exposing every form at once.

For legacy observations that report **`replaced_path`** after a device-number
change, an owner can open **Sources** (or **+ Add photos**) and click
**Repair source identities**. This opens a focused **Repair a source** view
and moves keyboard focus to its heading. Choose one source; only that source's
verification and approval controls are shown. Repair remains available
regardless of recent scan history or review counts; unavailable sources explain
why repair cannot yet start. Explicitly approve and choose
**Verify and repair changed device IDs**. This starts a new, cancellable scan
with forced full hashing, bound to the approved source authorization revision.
Only the same path, inode, nonzero birth time, size, timestamps, mode and stored
SHA-256 qualify for catalog-only repair. Photo/file IDs, comments and album
associations are retained, and originals are never written. Other differences,
including an already-known different volume, remain in review; old scan history
is retained. The source must first be available and have a trusted volume UUID.
If its legacy root binding itself changed, verify and explicitly reconnect the
intended source as described below, then rescan and approve file repair.
Metadata parser deadline warnings are separate from device-identity repair.

If every thumbnail reports **HTTP 409 / `root_changed`**, the folder currently
at a registered path has a different filesystem identity from the authorized
one. A remount, restored folder or replacement directory may cause this.
This is not a decoder error; refreshing or retrying thumbnails does not
reauthorize a source. Verify the intended drive/folder before trusting it.
For an unmanaged source, the owner can use **Sources**: approve folder
configuration changes, open the folder's **Folder settings**, choose **Remove ..., retain
offline catalog**, then **Reconnect ...**, and rescan. Do not choose **Forget
catalog references**. Reconnection trusts the directory now at that registered
path; rescan revalidates the files and may require explicit identity review.
For managed storage, the local operator must explicitly revoke and reauthorize
the registered root before rescanning; do not change its role or approve writes
just to restore previews. Original files are not changed by this recovery.
Thumbnail errors include the server's actual message/code so source identity,
availability, file changes and decoding failures are distinguishable in the
desktop app without browser developer tools.

When ready to import, authorize a **separate, non-overlapping** directory and
explicitly make it managed. The selected managed directory becomes the default;
other managed roots remain available. A role change invalidates old approvals
and clears write consent. Separately approve verified publications in the chosen
managed destination; managed status alone never grants writes.

Select photos, then choose the exact unmanaged physical files in Sources.
All their available versions/representations can be selected independently:
up to 100 photos and 200 files per import. Review the signed naming/space/
sidecar preview and separately approve **Import selected discoveries into managed
storage**. It always copies, retaining original paths, bytes and modification
times. The managed file joins the existing representation; photo/version/
representation IDs, comments, albums and metadata remain attached to the same
objects. Existing XMP is preserved byte-for-byte, not silently synchronized.

Repeated import reuses a currently verified managed file **within the same
representation and chosen destination root**, rather than publishing another
copy. Source and keeper bytes are fully hashed again. Missing/changed keepers
and missing/divergent managed XMP block reuse with explicit errors; inspect
metadata and rescan/review before retrying. Identical bytes on unrelated photos
are not silently merged. Hash-only missing-file rename recovery is confined to
one root; cross-root bytes alone cannot transfer identity or annotations.
Strong same-volume file-identity reconciliation and deleted-photo review remain.
Folder filters select a physical instance inside the selected root, including
managed copies of otherwise preferred unmanaged originals. Normal browsing
prefers an authorized present instance within the preferred representation when
an original discovery is disconnected.

The recovery panel exposes durable per-file copy/reuse/sidecar states and errors.
Existing job cancellation/retry/restart and conditional undo apply; undoing reuse
never removes its keeper. Exact cleanup and file metadata synchronization require
managed instances and separate approval. An unmanaged instance may be a read-only
duplicate keeper, but never a cleanup target. Google Drive synchronization is
the separate Phase 22 workflow and never expands access to unmanaged originals.

**Upgrade safety:** schema 015 does not silently promote historical reference
roots. It disables their historical write consent and invalidates corresponding
grant snapshots. Explicitly classify intended managed storage and approve fresh
writes. Root-role changes require idle roots; unresolved partial-operation
recovery locks are retained, never bypassed to make reclassification succeed.
Historical plans invalidated by an authority change are not automatically
rebound or resumed. Inspect their saved outcomes/manifests and preserve recovery
files for operator-assisted reconciliation rather than editing the live catalog.
For legacy overlapping registrations, revoke and forget redundant unmanaged
references after work settles, keeping the desired root and all original bytes.

### Preservation and metadata synchronization (Phase 17)

Expand **Portable export, metadata synchronization and private backup** for
selection export, saved-artifact discovery, explicit artifact deletion, private
backup and isolated restore verification. Export offers preferred, selected or
all version payloads. The manifest retains version descriptors, native IDs and
counter high-water marks; unavailable originals are reported, never replaced by
previews. Comments/history, albums, RAW/JPEG relationships, structured locations,
manual people/face annotations and unchanged full-filename sidecars are separate
opt-ins. Embeddings/scores, permissions and jobs are not portable.

**Filtering manifest fields does not sanitize original/sidecar bytes or arbitrary
text.** Those bytes may still disclose GPS, names and private metadata; explicit
disclosure approval is mandatory. Portable archives are gzip/tar, not encrypted.
Copy jobs survive restart, expose progress/errors and can retry from the frozen
intent with fresh disclosure approval. Changed bytes or changed root grants
require a fresh scan/export. At most 16 export runs and 16 backups are retained;
download and explicitly discard an older settled artifact before creating more.

The selected photo and viewer expose **Conflict-aware XMP / JPEG metadata
synchronization**. Choose the actual physical file/version and selected fields.
Review current/proposed XMP, the saved baseline and competing readable EXIF.
Unchecked/unset fields remain external; external metadata is not automatically
imported into catalog edits. Resolve it in the editor or leave it unchecked.
Caption is photo-wide; other selected fields use the chosen file's version/
representation scope. Preview creates no files. Applying requires current read
and separate write authority, exact-target/conflict approvals, and extra JPEG
consent. Existing XMP namespaces/comments/unknown properties are preserved.

Only standard supported XMP is updated: description, rating, tags, capture date,
latitude/longitude and optional Piclib provenance. EXIF/IPTC are not rewritten;
face/MWG export, conventional stem-name output and broad metadata interoperability
remain unsupported. Full-filename sidecars avoid RAW/JPEG stem ambiguity.
JPEG writes prove every non-XMP byte unchanged, including compressed scans,
EXIF/MakerNotes and ICC. Durable forward/inverse checkpoints and private root-local
backups enable conditional undo. External edits fail closed. Ordinary permissions
and bounded xattrs are retained; ACLs, BSD flags/special modes and unsupported
filesystems are rejected rather than silently discarded.

Private backups contain the SQLite online snapshot, user history/source artifacts,
recovery journals and completed uploads, **not originals or external recovery
files**. Finish/cancel active jobs and receiving uploads first. Back up originals
and external recovery files separately. The archive includes the owner credential
hash and sensitive catalog text. Biometric vectors/key are excluded by default;
including both requires separate consent, and their authentication is verified.
Protect archives with independently managed encrypted storage. Saved sessions,
access tokens, TLS material, image caches and optional model/runtime files are
not restored. Removing data from the live library does not erase older backups.

Restore only into new destinations with the stopped same executable:

```sh
piclib --restore-backup /safe/private.tar.gz --library /new/library
piclib --restore-portable /safe/portable.tar.gz --library /new/library \
  --restore-originals /new/photo-copies
piclib --restore-backup /safe/private.tar.gz --library /new/library \
  --restore-watermark /safe/newer-same-library-manifest.json
```

Retain the high-water manifest with newer backups: an older archive cannot infer
IDs allocated afterward. Wrong-library watermarks and existing destinations are
rejected. Restore validates all members/hashes, schema, integrity, foreign keys,
upload bindings and included biometric ciphertexts before adoption. All imported
read/write grants and AI are disabled. Backup originals start offline; portable
copied payloads are verified but ungranted, and unavailable/excluded payloads
remain missing until fresh authorization/rescan. Unsettled operations remain
fenced for review.
The isolated verifier never follows archived external root paths. Separate
sample-hash verification reads only freshly authorized current roots.

Portable import publishes verified originals before the catalog. If interrupted
between publications, keep the archive and verified copies; do not overwrite or
delete them as a recovery shortcut. Retry into another fresh pair of destinations,
verify the result, then explicitly decide which redundant copies to retain.
Archives have bounded inventories (6,000 members, 64 GiB total, 16 MiB manifest);
portable selections are bounded to 200 photos and 20,000 graph nodes. Unsupported
metadata/source preservation envelopes are reported, not silently invented.
Acceptance and packaging remain macOS ARM64 only; Linux/Intel and real Apple
schema-adapter acceptance remain blocked.

### Optional local face AI (Phase 16)

In **People**, expand **Optional local face AI**. Read the model/runtime licenses
and explicitly download the optional components. Download permission does not
enable analysis. Enable detection separately; recognition additionally requires
biometric consent for the subjects. Manual people remains independent of AI.
Select 1-200 source files and explicitly queue analysis. The existing Job center
provides analysis progress, cancellation and retry; interactive work can pause
the single inference lane. Originals and EXIF are never changed.

Unknown faces use representation/source-revision-specific normalized boxes.
Inspect the matching source/boxes before confirming a suggested identity.
Unknown RAW preview crops remain representation-preview geometry, not asserted
full-original coordinates. Matches use only fresh, user-confirmed same-model
references, cosine >=0.5 and a >=0.08 competing-identity margin. Unknown grouping
is complete-link at >=0.58, never a transitive merge or an identity assignment.
Review pages and the confirmed gallery are each bounded to 200 faces; a limited
gallery is explicitly labeled. Source changes require reanalysis.

The same binary runs short-lived CPU workers, limited to 60 seconds wall time,
45 seconds CPU, one inference thread/lane, 1350x1350 input, 32 faces, bounded IPC,
and a sampled 1 GiB RSS watchdog. Models and retained licenses are checksum
verified; runtime telemetry is disabled. No photos or embeddings go to a cloud.
Optional downloads contact GitHub/OpenCV/Microsoft hosts only after consent.

Embeddings are AES-256-GCM encrypted with face/model/source-bound authentication.
The private key is outside SQLite at `optional-ai/embeddings.key` inside the
library. A database-only backup cannot restore embeddings without that key.
Disabling retains data. Erasing embeddings disables AI, deletes vectors and the
key, and keeps native annotations. **Erase all annotations** also deletes all
native people/faces/history, including manual work, never photos. Model removal
disables analysis but retains annotations/vectors. Backups, copied keys, WAL
and SSD storage prevent any guarantee of forensic erasure.

Research calibration used only explicitly downloaded Face Research Lab London
Set v5 adult frontal neutral/smiling pairs (DeBruine/Jones, CC BY 4.0,
[consented research dataset](https://doi.org/10.6084/m9.figshare.5047666.v5)).
Detection found 204/204 faces. Identity-disjoint training/holdout sets had 51
identities each; held-out matching was 51/51 with 0/2550 tested impostor pairs.
This is controlled research evidence, not a population error-rate guarantee or
consent to analyze other people. No demographic inference is performed.

Explicit research setup and reproducible validation:

```sh
make setup-ai-fixtures  # licensed model/runtime + consented research downloads
make test-ai           # real same-binary worker and full calibration; no downloads
```

### Normalized migration infrastructure (Phase 15 subset)

In the production library, expand **Normalized migration infrastructure - Apple
adapters blocked**. This developer/adapter boundary accepts a normalized JSON
file or pasted JSON, **not an Apple package, an Apple database, or an arbitrary
folder**. `/api/v1/migrations/adapters` explicitly reports Apple support as false.
Unknown adapter formats are rejected; there is no file-only success fallback.
No personal library was inspected to implement or validate this infrastructure.

Authorize source roots explicitly and separately approve a destination for
writes in **Verified imports**. Source and destination roots must be disjoint;
neither may contain the other. Present resources require a read-authorized root
ID, safe relative path and expected full-file SHA-256. Piclib verifies resource
bytes independently and rechecks source/reused-target signatures and grant
revisions at approval and finalization. It does not infer a grant from a path,
resolve aliases by basename, fetch cloud originals, or write source bytes.

For example, replace **all** illustrative identity, hash and root values below
with values for your own explicitly authorized fixture. `snapshot` is the
adapter's asserted source-catalog fingerprint; it is **not** independently
verified against an Apple database. `sha256` is independently verified against
the actual resource bytes.

```json
{
  "format": "piclib-normalized-v1",
  "library": "11111111-1111-4111-8111-111111111111",
  "application": "Owned normalized export",
  "schema": "my-export-v1",
  "snapshot": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  "assets": [{
    "id": "source-asset-1",
    "title": "Original caption",
    "fields": [
      {"name": "rating", "value": 4},
      {"name": "tags", "value": ["holiday"]},
      {"name": "source.favorite", "value": true}
    ],
    "versions": [{
      "id": "source-version-1",
      "title": "Camera original",
      "resources": [{
        "id": "source-resource-1",
        "kind": "media",
        "availability": "present",
        "root": "REPLACE_WITH_AUTHORIZED_SOURCE_ROOT_ID",
        "path": "camera/original.jpg",
        "sha256": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
        "format": "jpeg",
        "role": "original"
      }],
      "preserved": {"proprietaryRecipe": {"uninterpreted": true}}
    }]
  }],
  "albums": [{
    "id": "source-album-1",
    "name": "Holiday",
    "kind": "manual",
    "assets": ["source-asset-1"]
  }]
}
```

Keep the library UUID and per-kind source object IDs stable across batches and
reimports. Use a new resource ID when bytes, kind, role or format change, and a
new version ID for a distinct source version. JPEG/PNG/TIFF/ORF media can retain
separate original/raw/rendered/preview representations. `artifact` and
`companion` resources preserve arbitrary binary data durably, outside thumbnail
caches, under `Migration artifacts/<library>/`. Unsupported image formats may be
preserved as artifacts rather than falsely advertised as viewable media.
`missing`, `cloud_only`, `unresolved_reference` and `unsupported` remain explicit
availability states. A known expected hash remains binding when an unavailable
original later becomes present.

Asset titles map to descriptions. Valid `capture_date`, `tags`, `rating` and
`location` fields use existing catalog metadata/date rules; native null values
are rejected, not invented as empty/zero metadata. Unknown source fields and
opaque `preserved` JSON at manifest, asset, version, resource and album scopes
remain in source snapshots/reports. People/geometry, favorites, proprietary
recipes and source-specific relationships are **preserved, not claimed as
native mappings**. Album parents must be preceding folders and members must
belong to this batch.

Prepare does not copy files. It reserves stable IDs without exposing new photos,
versions or representations in ordinary browsing/search; abandoned IDs are not
recycled. Review the snapshot, counts, unavailable resources and explicit reuse
choices, then confirm approval. Ten-minute prepared leases and one unfinished
migration per source library prevent overlapping source plans. Expired previews
must be prepared again; an unexpired persisted preview can be resumed after a
restart with a freshly session-bound token. Changes after preview require fresh
approval rather than silently accepting a stale catalog plan.

Copies run through the existing verified operation/job engine. Retry interrupted
or failed jobs in **Verified imports**, then refresh migration history. New file
associations and reserved graphs become visible with annotation finalization;
completed file checkpoints survive abrupt process death and resume without
duplicate mappings. Cancellation retains recovery state and can be retried; an
approved unfinished source migration continues to block another source plan.
**Generic file undo is deliberately disabled for migration jobs** because it
cannot roll back annotations/shared mappings safely. Migration-aware rollback
and abandonment of an approved migration are not implemented.

Identical reimport does not copy already verified mapped bytes. Missing-original
completion keeps existing identities and adds only newly available resources.
There is no automatic hash-based photo identity collapse. An explicit
`reuseFile` selects an existing catalog file with matching verified bytes for a
single-version, single-media asset; this shares the existing logical photo and
representation, retains its native role, and keeps independent source provenance
and annotation review. It is not a physical copy into the selected destination.

Existing version/album titles and hierarchy stay local on reimport, album
memberships are additive, and source removals never delete native objects.
Deleted mapped objects or regrouped versions must be restored before reimport;
a changed source album kind requires a new source album ID rather than an
impossible in-place conversion of the local album.
Conflicting changed source metadata never silently replaces local edits.
**Keep local** records the decision; **Use source** explicitly creates a
photo-wide user override that can affect every version and retains metadata
history. Saved completion reports remain immutable after review decisions.
Reports contain the complete normalized snapshot, stable mappings, batch
asset/version/resource/availability/copy/reuse/field counts and initial conflicts.
Counts reconcile the supplied batch, **not independently audited Apple totals**;
native-field counts describe supported inputs, not forced application of
conflicting values. Current conflict decisions are available separately.

Limits: strict UTF-8/known structural properties, one JSON value, 768 KiB input,
1-100 assets, at most 200 versions/resources, 512 fields and 100 albums per batch;
the HTTP command envelope is limited to 1 MiB and the durable publication plan
to 8 MiB. A photo cannot exceed the existing 200-edition action limit, even across
batches. Split larger exports into stable-ID batches. Authentication,
Origin/CSRF checks, bounded inspection and explicit write consent apply equally
in desktop and server modes. Local acceptance is macOS ARM64 only.

### Time, location, people and album filters

The left navigation has **Albums**, **Labels**, **Places**, and **People**
sections. Click a heading to collapse or expand it. Drag the horizontal
divider under an open section up or down to change its height. Drag the
vertical divider at the sidebar's right edge to change its width. You
can also focus either divider and use the arrow keys. Resizing and
collapsing don't clear active photo filters.

Use **Places** to filter by **Country**, **City**, or a named **Place** such
as a beach or flat. These filters combine with the other grid filters and
apply before the grid counts and pages the matching photos.
Country and city inferred from GPS use offline data. The city is the nearest
listed locality in the inferred country within 10 km, not a municipal
boundary match. Some photos will have no inferred city or country.
To correct them or name a place, open a photo's **Catalog metadata editor
and provenance**. The corrections stay in Piclib; the original photo
isn't changed. GPS coordinates aren't sent to an online service.
Offline inference uses [Natural Earth](https://www.naturalearthdata.com/about/terms-of-use/)
1:10m Admin 0 country boundaries (public domain) and a reduced
[GeoNames](https://www.geonames.org/) cities500 dataset
([CC BY 4.0](https://creativecommons.org/licenses/by/4.0/)).

These are combinable conditions on one grid, not separate view modes.
**Time** accepts inclusive From/Through capture dates. Resolved instants use UTC,
including offset-driven date/year boundaries; stored partial precision, unknown
dates and unresolved/conflicting metadata are never silently invented.
Partial, unknown, conflicting and unresolved dates do not match a date range.
Legacy timeline-group and geographic-bounds APIs remain compatible.

**Location** starts with one place search covering offline major cities and
authorized saved photo locations automatically. Choose a result, then set the
radius; the filter updates live. **Choose on world map** opens a zoomable,
pannable offline map with keyboard pin placement, optional coordinate entry
and a 0.1–20,015 km radius. Counts and pages
use exact great-circle distance, including date-line and polar cases.
Search the bundled 1,251 major cities or saved, authorized photo locations;
choose a result or place a pin and adjust the radius. **Done** closes the map;
it is not an approval step. Invalid coordinates/radii retain the last valid
filter and show an explanation. The offline index
is intentionally not a complete street/town gazetteer. Land geometry and city
data are public-domain [Natural Earth](https://www.naturalearthdata.com/):
[110m land](https://github.com/nvkelso/natural-earth-vector/blob/master/geojson/ne_110m_land.geojson)
and [50m populated places](https://github.com/nvkelso/natural-earth-vector/blob/master/geojson/ne_50m_populated_places.geojson),
projected to a compact equirectangular SVG path and searchable place records.
The map asset loads only when searching locations or opening the map. Saved-place lookup excludes
private photos for non-owners. No online provider is needed for normal filtering.

Select multiple **People**, **Tags** and **Albums** in Filters. Normal matching
requires every selection; advanced matching allows independent OR groups.
Manual and smart albums can be combined. Sidebar album management, face
annotations/AI review and version comparison remain accessible tools.
The sidebar and drawer share album selections and checked state. Choosing one
album in the sidebar replaces only the album choices; other filters remain.
A single manual album retains its explicit photo order from either entry point.
People search uses `GET /api/v1/people/list?q=...&after=...`: a literal
case-insensitive substring, at most 256 UTF-8 bytes with no controls, and
bounded 100-person cursor pages. Unknown/repeated parameters are rejected,
and existing private-person visibility and scoped face counts are preserved.

Opening the photo location picker loads visible tiles directly from
OpenStreetMap in the browser or desktop webview, sharing the
requested area, client IP and app origin (not photo data or credentials).
The layer uses the browser's HTTP cache and does not prefetch tiles.
The photo picker's expanded offline index is a compact extract of the
[GeoNames cities15000 dataset](https://download.geonames.org/export/dump/),
licensed under [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/).
It keeps city names, ASCII variants, country codes and coordinates, ordered
by population. See [the import script](frontend/tools/import-geonames.mjs)
to regenerate it.

Custom services require separate explicit consent. In **Optional tiles / geocoding**, configure
an XYZ PNG/JPEG URL containing literal `{z}`, `{x}`, `{y}` placeholders and/or
a reverse-geocoder URL containing `{lat}`, `{lon}`. The geocoder must return
JSON with a `display_name` string. Enter required provider attribution and
confirm the disclosure before enabling either service. No request is made just
by saving settings: **Preview configured world tiles** loads four overview tiles;
reverse geocoding additionally confirms disclosure of the selected coordinates.
Review the returned label before applying it to the photo; coordinates are
rechecked and provider/attribution are retained with the catalog metadata history.
Online location-name search uses a configured Nominatim-compatible `/reverse`
provider's sibling `/search` endpoint on the same host and requires confirmation
for the typed query. No public geocoder is selected automatically. It returns
up to eight validated choices; choosing one fills the same offline pin/radius
filter and never edits a photo's metadata.

Configured tiles disclose requested areas and the server's IP; reverse geocoding discloses
coordinates (to seven decimal places); forward search discloses the typed query.
No photos, face data, session cookies or
application credentials are sent. Providers must use HTTPS, except explicitly
configured HTTP loopback services. Redirects and ambient HTTP proxies are not
used; TLS verification is never disabled. Provider URL query tokens, if needed,
remain in the private catalog/settings API: choose a provider you trust and honor
its terms, attribution and rate limits. Requests have a five-second network
timeout, two active slots, at most eight admitted requests and a fifteen-second
overall budget. Tiles are limited to PNG/JPEG, 512 KiB and 1024 x 1024 pixels;
labels to 256 UTF-8 bytes. The private persistent cache retains at most 256 tiles
and 256 normalized geocoder results; offline hits need no network. Cache misses
and provider errors are explicit, not successful empty results. Disabling or
changing configuration clears these caches and invalidates old request revisions.

**People** works manually without models, AI or network access. Create/rename an
identity, select a photo, and draw a face rectangle on its actual preview or use
the normalized numeric controls. Adjust/remove regions and choose **Unknown
person**, **Ignore**, **Not a face**, or an explicitly confirmed identity.
Person cards filter the same grid. Merge into a selected identity, or check face
regions and split them into a newly named identity. Deleting an identity marks
its faces unknown; it never deletes photos or source files.

Regions belong to a representation, so photo/version grouping and its undo do
not detach them from their pixels. Their source token, render recipe, dimensions,
orientation and crop provenance are retained. Known mappings use upright full-image
coordinates. Unknown orientation or RAW-preview crop mappings stay attached to
that representation's preview and are flagged for review, never projected onto
the full image by guessing. Source/transform changes hide stale overlays and
require explicit redraw. Cached offline previews remain viewable, but saving new
geometry requires a current original. Face edits use optimistic revisions.

People changes have durable, conservative undo in **Recent reversible people
changes**. Later catalog changes prevent an older undo from overwriting them.
Ordinary backups and recoverable history retain earlier names/regions; removal is
not a claim of biometric-data erasure. People lists are paged at 100 identities,
group navigation at 200 groups, and face display/identity operations are bounded
to 1000 regions with explicit overflow errors. No face data is written to originals,
exported as face metadata, or included in application logs.

Schema 11 backfills effective date/location projections, then maintains only
affected photos inside catalog transactions. Initial upgrades and explicit
library-timezone changes have a two-minute maintenance budget (a measured 100,000
photo rebuild took about 23 seconds on the acceptance machine). Ordinary writes
retain their five-second budget. Errors/cancellation roll back policy and derived
indexes together; existing source metadata and ambiguous coordinates are preserved.

Protected API additions:

- `GET /api/v1/library/browse` also accepts `bucket`, `bounds`, `cell`,
  `noLocation`, `place`, `person`, `faceState`; `groups=timeline|places`,
  `level=year|month|day`, `after` return bounded group pages.
  Returned `partial:YYYY` and `partial:YYYY-MM` keys select exact imprecise
  groups; ordinary calendar keys select their complete year/month/day.
- Unified filters add `name`, `dateFrom`, `dateTo` (`YYYY-MM-DD` inclusive UTC),
  `near=latitude,longitude,radiusKm`, `albumAll`, `albumAny`, `personAll` and
  `personAny`. Multi-value parameters contain comma-separated stable album IDs
  or canonical person UUIDs. Each category permits at most 100 selected IDs;
  at most eight selected albums may be smart. Categories and independently
  supplied ALL/ANY groups combine with AND; totals and variant coalescing use
  the same predicates as pages. Dates with no resolved UTC instant are excluded
  from date ranges. Name filtering targets the filename, not its parent folders.
- `GET /api/v1/people/list?after=…`, `GET /api/v1/people/photos/<id>`.
- `POST /api/v1/people/context`, `/people/face`, `/people/edit` share the
  authenticated CSRF-protected transport and string ID/revision contracts.
- `GET|POST /api/v1/maps/provider`, `GET /api/v1/maps/tile`,
  `POST /api/v1/maps/reverse`; old provider revisions and unapproved requests
  are rejected even when a cached result exists.
- `GET /api/v1/maps/places?q=...` returns at most 20 distinct, authorized saved
  place coordinates without an external request. `POST /api/v1/maps/search`
  accepts `{query,confirmed,revision}` and returns bounded configured-provider
  choices. Both return `{results:[{label,latitude,longitude}],attribution,provider,cached}`.

### Duplicate and related-edition review

Use **Review duplicates and related editions** in the sidebar. Exact groups use
full SHA-256 plus equal observed size, show every non-retired location in bounded
pages, and preserve photo, version, representation, format and source-state
distinctions. Keeper ordering favors present files, no extraction warnings,
explicit user preferences, RAW availability and metadata field coverage. Equal
bytes have equal image resolution; these explanations are not a corruption
certificate or permission to remove anything.

Choose a keeper and one exact location to retire. Compare the photos' preferred
metadata first; copy only explicitly selected fields as catalog user overrides.
Both histories and the original source value IDs remain available. Existing
comments, albums and metadata are not moved or erased by cleanup; sidecars stay
untouched. Different editions of one photo already share photo-level metadata.
Resolve source conflicts in Metadata before merging. No embedded metadata is
rewritten.

Only a managed instance can be retired. Approve writes to that managed root in
the verified-operations panel; unmanaged instances remain read-only.
The keeper only needs current read authorization. Separately approve the exact
file removal, including its version membership; an accepted version relationship
never makes a file disposable. The worker verifies both current full hashes,
optionally compares all bytes, rechecks identities/grants/catalog revisions,
and exclusively renames the removed file to its own root's
`.piclib-recovery/<operation>/exact/` area. No keeper bytes are written, no file
is permanently deleted, and no disk space is reclaimed by this recovery rename.
Hard-linked paths already share one physical inode; cleanup refuses that keeper/
removal pair and requires an independent retained copy rather than moving a link
and falsely treating it as an independent recovery backup.
Use operation progress/manifests, retry/cancellation and conditional undo in the
recovery panel. Later catalog edits or changed/occupied paths block undo rather
than overwrite data. A crash or outside filesystem change retains bytes for
review; arbitrary external programs cannot be atomically locked out.

Similarity analysis runs only on explicit request, up to eight files per HTTP
page, sequentially, with a 20-second page budget and 10-second per-file budget.
Progress and individual failures are visible; interrupted responses retain a
resume cursor. Restart explicitly to retry failed/earlier files. One analysis
page can run at a time per host. Unavailable sources are not analyzed from an
offline cached thumbnail.
Unknown-orientation RAW renders are explicitly reported as analysis failures,
not indexed with a guessed rotation; byte-exact review and manual RAW/JPEG/version
relationships remain available.

The versioned recipe `rgb24-area-dhash64-v2` uses orientation-normalized rendered
pixels, fractional-area 24×24 RGB sampling and a 64-bit difference hash; its full
identity also pins the thumbnail and extraction recipes. Eight indexed 8-bit
band lookups retrieve bounded candidates, then RGB/aspect distances rerank only
that page. This is approximate retrieval, not exhaustive all-pairs matching.
The UI examines at most six indexed IDs per candidate page; pages can be empty
and still have a continuation cursor. Order is by stable file ID across pages,
with distance ranking only within a page.

`resized_recompressed` is only a suggestion: near-identical pixels must have
known, different orientation-independent dimensions and no contradictory
embedded capture-time evidence or RAW/JPEG/exact-SHA evidence. Same-size
recompression and quiet bursts remain `similar` with explicit ambiguity evidence.
RAW/JPEG links, version membership and exact SHA matches are displayed separately.
Normalized hash/RGB/aspect distances and evidence accompany every candidate.
Accept/reject records a pairwise, revision-checked catalog decision, not a version
merge or file-removal decision. Decisions survive restart; changed observations
make prior evidence stale, and a new recipe never silently inherits old decisions.
Rescan/reanalyze changed files. No similarity control offers cleanup; use the
separately approved, current-byte-verified exact workflow.

The authenticated POST API exposes `duplicates/exact`, `duplicates/compare`,
`duplicates/merge`, `duplicates/cleanup`, `duplicates/analyze`,
`duplicates/candidates` and `duplicates/review` under `/api/v1/`. Exact-group
pages contain at most 50 groups or 100 locations and carry a catalog revision.
IDs, file sizes and revision counters use validated string transport.

### Comments, editions and albums

Each photo has one shared Markdown **Description** in the photo inspector.
Owners, editors, and signed-in viewers can edit the description of any photo
they can see. This does not grant viewers permission to edit other metadata
or comments. The editor offers **Visual** and **Source** modes, just like
comments. Search matches only the current description; previous descriptions
remain in **History** and can be restored without touching the original file.

Open a picture or use Details for comments, versions and metadata. Under
**Comments**, type in **Visual** mode and use the compact formatting toolbar,
or switch to **Source** to edit the Markdown directly. For plain-looking
comments, type without formatting. Drag the divider to the left of the photo
inspector to make more room, or focus it and use the Left and Right arrows.
Raw HTML and Markdown image requests are disabled. Saved links require
activation and allow only HTTP, HTTPS and mailto. Existing plain-text comments
remain readable and save as Markdown when edited in the app.
Comments retain their saved source, stable scope, author, timestamps and history.
Conflicting saves retain the draft and require an explicit refresh/reapply.
Choose **Delete comment** and confirm under the comment. This hides it without
deleting its source or history. Use **Show recoverable deleted comments** in
**Comment options** to restore it. To remove an album without deleting its
photos, choose **Remove album** in Album options and confirm there. JSON export
contains current sources/scopes, including deletions; full history remains in
the catalog and backups. Drafts are not autosaved; leaving a picture warns before
discarding, and browser reload/close uses the unsaved-changes warning.
If the photo grid times out after a confirmed comment deletion, use
**Retry photo grid** to update the results. This does not repeat the deletion.

Select independent photos and expand **Group selected photos as versions**.
Choose the retained identity, photo-level metadata source, preferred edition,
titles and ordering; review the preview and explicitly confirm conflicts.
Version, representation and file IDs survive. Imported editions receive new
`vN` labels; labels are never assigned to a different edition, and presentation
order is independent. Retired photo IDs redirect to the live photo. RAW/JPEG
pairing remains a separate relationship and survives grouping.

Detach restores a recoverable single-edition original photo identity when
possible; otherwise it creates a new photo. Version comments follow their edition;
other photo-level comments stay, except restored-origin comments return to that
origin. Memberships are copied. Recent group/detach history survives restart.
Undo requires an unchanged **whole catalog**, so unrelated later edits can disable
it rather than overwrite newer work. Entity revisions and version counters never
roll back.

Use **Settings → Appearance** to change sidebar item size and spacing
independently. Changes apply immediately and are saved in the current browser
or desktop app. Sidebar sections can still be collapsed or resized.

Use **+** beside **Albums** in the sidebar to create a manual album, smart
album, or folder. Use a folder's chevron to expand or collapse it independently
of its details. Select an album and open its gear in the sidebar or next to its
title above the grid to see the description,
parent, sort position, and photo count or saved rules. Editors can also change the
details, manage and reorder selected photos in manual albums, or remove the album.
The **Labels** section below **Albums** shows one searchable row per label.
Choose a row to toggle its filter while keeping your other filters. This does
not change any label assignments. Smart search
uses the same literal search as global search, with optional format, source-local
capture year and minimum explicit catalog-override rating. Only manual albums
have custom membership order. Internal picture drops add membership only; OS file
drops still open an import intent, never authorize paths. Removing membership or
an album never deletes a picture.

Bounded initial limits: 500 comments per photo including recoverable deletions,
64 KiB UTF-8 per comment, 200 editions per version operation, 2–20 photos per
group, 500 visible albums, 64 folder levels, and 1,000 memberships per ordering/
edit request. History is paged in batches of 100; version operation history shows
the latest 20 entries. Metadata/membership/alias grouping snapshots are bounded
to 10,000 rows each. No action in this phase writes originals or sidecars.

## Development priority

**Only macOS ARM64 (Apple Silicon) builds for now.** Features, CI, and initial
release acceptance target macOS 15+ ARM64. Intel macOS and Linux remain
intended platforms, but their builds, integration, GUI certification, and
packaging are deferred. Keep core services and storage portable.

Previous Intel/Linux bootstrap results remain historical evidence, not an
active build matrix or certification of new photo-management features. See the
execution policy in [the design](DESIGN.md#45-required-platform-support).

## Prerequisites

- Go **1.27.3**. Builds and tests use `CGO_ENABLED=0` with the experimental
  Wails `purego` backend and `production` tag; building the Go host does not
  require a C compiler.
- Node.js **26.13.0**, recorded in `.node-version`, and npm **11.x**.
- GNU/POSIX-compatible Make.
- macOS ARM64: native AppKit/WebKit system frameworks. The validated
  target baseline is macOS 15; CI covers Apple Silicon only. This is a
  runtime support baseline, not a claim about a CGO linker deployment flag.
  Packaging/signing prerequisites are separate and belong to later phases.
- Native imaging setup additionally requires Apple's Command Line Tools
  (`clang`, `clang++`, Make). No ExifTool or Perl is required.
  Full Xcode and Homebrew packages are not required.

Wails is pinned to **v3.1.0**. The frontend does not load Wails runtime bindings:
native lifecycle capabilities are restricted to authenticated desktop HTTP
sessions on a separate private listener.
The Wails CLI is not required: Make directly builds the module. Svelte,
Vite, test tooling, and all direct npm versions are exact, with transitive
versions/integrities in `frontend/package-lock.json`. Go dependencies and
checksums are in `go.mod`/`go.sum`. TypeScript **6.0.3** is intentional:
the pinned `svelte-check` does not accept TypeScript 7.

The purego backend is experimental upstream. Real GUI smoke tests are required
on each supported platform; compiling without CGO does not establish native
runtime correctness. The native suite inspects the actual executable's Go
build information and fails if CGO was enabled, purego/production tags are
missing, or Wails is not the pinned version. No silent CGO fallback is used.
libraw-go v0.2.0 and go-exif run in-process with bounded concurrency,
cooperative context cancellation and read-only descriptor handling.
The libraw-go adapter uses shared live-buffer accounting; this is not a
heap/RSS cap or the former killable-child isolation.

## Fresh checkout

```sh
make setup
make check
./bin/piclib --version
make run
```

`make setup` restores dependencies using `go mod download` and `npm ci`; it
does not upgrade them. `make build` type-checks and bundles the frontend
before compiling it into `bin/piclib`. The executable does not need
`frontend/dist` or Node.js at runtime, but still needs native system libraries.
Assets and executables are generated and intentionally not committed.

Go's embed directive deliberately requires a real frontend build. Running
`go test ./...` in an untouched checkout before building assets fails rather
than embedding placeholder HTML. Use `make test`; direct Go commands must also
select `CGO_ENABLED=0` and `-tags=purego,production`.

For frontend-only iteration, run `make dev`; this starts a loopback-only
Vite server without a backend, so runtime connection/pairing requires the
actual Go-served UI. Rebuild with `make run` for working native capabilities.
Hot reload for the Wails host belongs to later work.

## Persistent read-only verification jobs

Start a server with an explicit source grant (repeat the flag for more sources):

```sh
./bin/piclib --server --library=/absolute/private/piclib-state \
  --authorize-root=/absolute/photo/source
```

In the job center, select that source and enter **relative file paths**, one per
line. This verifies only those files; authorization itself does not scan anything.
Desktop sessions can grant/revoke roots using the explicit directory-path form.
Browser sessions cannot authorize arbitrary server paths. The authenticated
owner can remove an already registered unmanaged discovery by ID in Sources.
For headless administration, stop the process and start with
`--revoke-root=<root-ID>`; this repeatable flag is applied **before workers resume**.
Combining revocation and authorization of the same path explicitly creates a new
grant revision. Grants persist until revoked; omitting a previous startup flag
does not revoke it. Do not grant sensitive directories. These flags are rejected
in inspection/version, prototype, and smoke-test workflows; help initializes nothing.

Current source support is deliberately limited to **local APFS/HFS+ directories**.
Network mounts and unknown filesystem profiles fail explicitly. Case sensitivity
is queried read-only with the OS; a comparison-policy mismatch is not silently
adopted or re-keyed. NFC/full-case-fold catalog keys remain a conservative logical
comparison policy, not an exact emulation of every filesystem Unicode rule.
The application-state tree, its ancestors, and Apple library packages are excluded.
Trusted root aliases are resolved once; subsequent reads use descriptor-relative,
no-follow traversal with pinned root device/inode and file signatures.
Symlinks, hardlinks, special files, mount crossings, and detected dataless/cloud
placeholders are rejected. There is no deliberate cloud hydration; keep sources
fully local. Granting access does not override macOS permissions or privacy controls.

- Verification accepts 1-200 distinct files, at most **8 GiB each**. Physical path
  aliases within a request are rejected. At most 64 jobs may be active, including
  retried jobs. Registered source configurations have no fixed 128-root cap;
  per-file inspection, request sizes and active work remain bounded.
- The production I/O pool has two workers. Static internal handlers support
  separate RAW (one), metadata (two), and inference (one) pools; no standalone
  RAW-decode jobs are exposed. Optional face AI uses the inference lane.
  Reference scans use the metadata lane for a single identity-safe coordinator,
  with configurable concurrent directory and per-file processing pools inside
  that coordinator. Inference can be interrupted for interactive work without
  consuming a failure attempt. Metadata reads no longer queue behind full-image
  rendering; both retain separate bounded admission and shared RAW byte budgets.
- Each item has a two-minute execution context and bounded streaming memory.
  Cancellation is checked between 128 KiB reads and while waiting for a per-file
  identity lock. A kernel filesystem call is not forcibly interruptible; network
  filesystems are therefore unsupported, not promised a hard cancellation bound.
- Every outcome, lease, attempt, and accepted byte-progress checkpoint is durable.
  Transient failures retry after two/four seconds, with at most three attempts.
  Permission errors, replaced sources, unsafe files, and invalid worker output
  require intervention. A partial job is `completed_with_errors`, never a
  completely verified job.
- Completed items survive restart and are not repeated. The interrupted current
  file is reread from its beginning; partial SHA state is not persisted.
  Killed workers lose their leases, not completed outcomes. Cancel/retry commands
  require the latest job revision, and persisted cancellation wins over a late
  worker result.
- Manual retry retains submitted root/file identities. Restoring the same
  temporarily unavailable root can resume work; replacing/remounting it with a
  different identity requires explicit revoke/reauthorize and a **new job**.
  Likewise, a file missing at submission, newly created, replaced, or modified
  afterward requires a new job rather than silently adopting different bytes.
- A request key plus identical intent returns the same durable job, including
  after a lost response/restart. Reusing the key for another intent conflicts.
  Separate explicit integrity checks intentionally reread files: an old digest
  is not proof of current integrity. Future extraction/model pipelines must add
  file-revision/recipe/model-specific work reuse.

Verification commands have a 64 KiB JSON-body limit, in addition to the item/path
limits. The authenticated API provides `GET /api/v1/roots`, `GET /api/v1/jobs?before=<ID>`,
`GET /api/v1/jobs/<ID>?after=<ordinal>`, `POST /api/v1/jobs/verify`, and
`POST /api/v1/jobs/<ID>/cancel|retry`. Native-only commands are
`POST /api/v1/desktop/roots/authorize` and `POST /api/v1/roots/<ID>/revoke`.
Existing Origin/CSRF/session protections apply. IDs, revisions, and byte counts
remain strings; only bounded counts/ordinals are numbers. History pages contain
50 jobs and item pages 100 items; summary/items share one read snapshot.
The job center requeries authoritative state on mount, explicit actions and
catalog invalidations, including reconnect snapshots; there is no polling
fallback. Progress invalidations are coalesced to at most 4 Hz.
No endpoint exposes absolute source paths or original file contents.

### Event-driven refresh and background work

The authenticated SSE stream distinguishes catalog invalidations from runtime-only
changes such as listener connection counts. Its 15-second heartbeat is an SSE
comment, not a catalog refresh. Each connection/reconnect sends current state;
the frontend revalidates capabilities and authoritative catalog state on reconnect.
Refresh queues retain at most one running pass and one dirty follow-up, reading
the latest state rather than accumulating stale promise chains. A short on-demand
batching delay absorbs event bursts without any idle refresh timer. Identical
overlapping GETs share transport work within one authenticated client; completed
results are not cached and writes are never coalesced.
Failed event refreshes display an explicit retry action; they do not start a
polling retry loop. A successful retry or later invalidation clears that failure.

Activity, scan/discovery progress, source/pair details, rotation-file completion,
library settings and owner approvals refresh from state transitions rather than
one- or two-second intervals. Visitor and legacy enrollment waiting screens use
separate request-scoped SSE streams bound to their existing cookies and origins;
those streams carry public connection state, never owner PINs or authentication
tickets. Explicit POST approval/answer/completion checks remain authoritative.

Catalog commit notifications wake statistics maintenance and thumbnail candidate
work only after the relevant durable clocks change. Job workers wake on queued
work and state changes; all workers reconcile durable state at startup.
Foreground renderer resource releases also wake idle thumbnail work; speculative
background attempts do not wake themselves. Expiry
deadlines, request timeouts, retry backoff, SSE keepalives and the external AI
process's memory watchdog remain timers intentionally: they are scheduling or
safety mechanisms, not repeated catalog-read loops.

## Durable catalog foundation

Normal desktop, server, and combined startup initialize
`<library-state>/catalog.sqlite` before any listener. `--library` is a private
application-state directory, **not a directory of source photographs**.
Help/version and standalone imaging/Apple inspection do not initialize it.

- Catalog state must be on a local, non-cloud-synchronized filesystem with
  reliable locking. macOS network mounts are rejected. The state directory
  must be private (0700), the database/SQLite companions private regular files
  (0600); symlinks, hardlinks, and dataless database files are rejected.
  Checking local mount/availability flags does not detect every cloud sync
  client: do not put the database in a synchronized folder.
- A process-wide library `flock` remains held until catalog shutdown. SQLite
  foreign keys, WAL, FULL synchronous/fullfsync, and a 3-second busy timeout
  are explicit. One connection serializes catalog access; at most 16 writer
  operations (including the active writer) may enter the writer queue.
  Repository operations have a 5-second deadline; opening/migrating has a
  15-second deadline. Cancellation/queue overflow/conflicts fail explicitly.
- Transactional, checksummed migrations establish the core ownership graph,
  provenance, access controls, and jobs. Known older schemas upgrade; unknown databases, newer
  schemas, changed migration history, invalid library settings, and detected
  integrity/foreign-key corruption fail startup instead of being adopted or
  silently repaired. Each migration commits its DDL and ledger/version
  together; a failed migration rolls back, retaining earlier committed ones.
- A library has a stable UUID and revisioned timezone setting. Photo, version,
  representation, and file-instance counters are independent positive signed
  64-bit SQLite AUTOINCREMENT namespaces. `internal/catalog.ID` exposes only
  canonical lowercase Crockford Base32 strings, including variable-length
  `z` -> `10`, `zz` -> `100`, and `zzz` -> `1000`. Zero, leading zeros,
  uppercase/ambiguous symbols, numeric JSON IDs, and overflow are rejected.
  No ID/result is published from a failed create transaction.
- Photo deletion retains a tombstone; it never recycles published IDs.
  Descriptions, recorded file relocation, and preference edits retain IDs.
  Version numbers are unique within a photo; composite foreign keys constrain
  preferred pointers and version/representation-scoped metadata to their
  actual owners. Expected entity revisions guard mutations. Creating a
  descendant of a deleted photo fails. Grouping/alias histories are later
  features, not an available grouping command in this phase.
- Root registrations explicitly describe case comparison and `none`/NFC
  normalization. Comparison keys use pinned Unicode full case folding where
  insensitive; original paths remain unchanged. Active present/missing/offline
  instances cannot occupy the same root-relative comparison key. Retired
  instances retain history but release that location. Paths with traversal,
  ambiguous separators, NUL, or invalid UTF-8 are rejected. Local filesystem
  tests compare real case/normalization/expansion collisions (including
  `ß`/`ss`) against catalog keys. Other filesystem comparison profiles are
  not certified by these tests. Root authorization, volume identity/probing,
  overlap checks, and safe physical file operations belong to Phase 07:
  inserting a repository root is **not** authorization to read or move files.

`internal/catalog` is the repository contract, not a new unprotected HTTP API.
It supports point reads, revision-checked graph creation/preferences, logical
deletion/retirement, catalog-only location changes, immutable metadata
extraction/edit history, effective-value queries, and online backup. New
backup destinations must not exist; backup includes committed WAL data.
On open, counter reconciliation preserves the maximum of stored sequences
and restored row IDs. `ReconcileCounters` can additionally advance past
published IDs recovered from manifests/history, never lower a counter.
Restoring an old backup cannot infer IDs published *after* that backup:
reconcile any recovered high-water values **before** accepting new writes.
Do not copy a live SQLite main file alone. A user-facing restore/recovery
workflow is delivered by Phase 17's private backup/offline restore tools.

### Provenance and dates

Extracted metadata is separate from the effective value. Every appended value
retains its exact timestamp text where applicable, parsed precision, source
kind/reference/revision, acceptance state, optional confidence, and creation
time. Version/representation scopes are explicit; no implicit inheritance is
invented. Metadata JSON is bounded to 64 KiB and canonicalized for comparison.
History reads are bounded to 128 values and fail, rather than truncate, if a
paged query is needed. Effective queries select the latest **accepted** value
per source, independently of total history length, bounded to 128 current
sources per subject/field.

Authority is user override > accepted sidecar > accepted source catalog >
embedded > inferred > filesystem. Unaccepted later extraction does not
displace the last accepted value. Competing highest-authority values from
different sources return a conflict and its candidates, not an arbitrary
winner. A generic `source_catalog` category does **not** certify an Apple
adapter. No IPTC/XMP extraction or write capability is added here.

`DateInput` preserves original text (including camera NUL/space padding),
parsed wall-clock text, year/month/day/
minute/second/subsecond/unknown precision, and optional source offset or
explicit source/camera timezone. Floating dates use the library timezone,
default UTC with `assumedUTC=true`; the machine's `Local` timezone is never
used. Known offsets convert to UTC even across calendar boundaries.
Year/month/day/unknown values never acquire an invented midnight instant.
Minute ordering uses the start of the minute while retaining minute precision;
subsecond text retains its original fractional digits.

DST gaps and repeated times are never silently normalized. Valid unresolved
source dates remain in history, but effective-date queries explicitly fail
until the timezone/value or earlier/later choice is resolved. Tests include
half-hour DST and a skipped date-line day. Changing a revision-checked library
timezone recomputes effective dates without rewriting source metadata,
renaming files, or changing identities. Effective dates include source
provenance and policy revision, so filesystem timestamps remain explicitly
identifiable as fallbacks, not measured capture times. Typed timeline/search
projections and UI conflict review are later production-query/metadata work.

Run the focused, display-free foundation gate with:

```sh
make test-catalog
```

The full existing `make check` includes these tests. `make test-native` also
verifies that the actual server executable initializes, exclusively owns, and
reopens the same durable catalog. A separate disposable subprocess test kills
a writer with committed WAL data and an uncommitted transaction, then verifies
identity, committed records, rollback, and counter recovery after reopening.
This tests process-death recovery, not physical power-loss/hardware behavior.

Local macOS ARM64 validation passed: `make check package-native test-native
test-apple test-imaging test-performance`, native GUI desktop/combined tests,
three repetitions of catalog/storage/runtime race tests, and 68,269 ID fuzz
executions. Both actual native WebKit grid sizes passed twice with the
benchmark kept visible: warm p95 33-34 ms, frame p95 18 ms, 42 mounted cells
within a 48-cell limit. An earlier 20k run hit the animation-frame visibility
guard while the session was unlocked; that run is not counted as a pass.
After the user confirmed benchmark visibility, both repeated runs passed
without changing the grid code, relaxing limits, or bypassing macOS settings.
No remote CI result or deferred Intel/Linux certification is claimed.

## Reference-only source scanning

After explicitly authorizing a source, use **Reference-only scans** in either
desktop or browser. Authorization alone never starts a scan. Start an incremental
pass or select **Rehash unchanged files** to bypass signature/pipeline reuse.
The history and paged inventory show pending/ready/cataloged/unchanged/review/
failed/excluded counts, per-file attempts and stable error codes. The job center
can cancel the controller; start a new incremental pass instead of retrying an
old scan. Interrupted controllers resume their durable entry checkpoints.

Scanning reads originals in place and writes only the private application
database, including thumbnails. It never renames, copies, imports, writes EXIF,
or deletes source files. Supported candidate extensions are `.jpg`, `.jpeg`,
`.png`, `.tif`, `.tiff`, and `.orf`, with format/dimensions identified from bytes.
Full SHA-256 is mandatory before initial catalog association. Incremental reuse
requires an exact device/inode/birth/size/mtime/ctime/mode signature and successful
extraction-pipeline match; partial metadata failures are retried on the next pass.
Force-rehash rereads even matching files.

EXIF uses the isolated compiled-in go-exif reader, including PNG eXIf chunks.
Valid images whose EXIF cannot be interpreted remain catalogable, explicitly
warned with null extraction; thumbnails fail rather than guess orientation.
IPTC/XMP interpretation and MakerNotes editing remain deferred. `.xmp`, `.aae`,
and `.thm` sidecars are hashed and recorded but not interpreted. Other known image
formats are explicit unsupported outcomes. Apple package extensions and known
database markers in renamed directories are excluded, not passed to an
unverified migration adapter.

Same-volume device/inode plus nonzero birth time can preserve all graph IDs
through renames, folder moves, and rename cycles. A unique missing full-hash
candidate can reconnect only when its old authorized root is available and the
old path is confirmed absent. Copies get independent identities. Different
identity at an occupied path, ambiguous missing hashes, and deleted-photo
matches require explicit review. **Keep as new** allocates new IDs, retiring
the old active path without transferring annotations. **Relink** requires the
existing missing/same-path file-instance ID and preserves that graph's IDs and
annotations; it is an explicit user identity decision even if bytes differ.
No photo is automatically resurrected from a tombstone.

Only a completely traversed, still-authorized and available root can mark absent
files missing. Missing means a retained database record, never source deletion.
Disconnected drives, changed roots, incomplete traversal and unsafe paths cannot
trigger missing cleanup. Reauthorization/relinking is explicit when volume
identity changes. Open a catalog record's **Source details and thumbnail** for
relative paths, file-instance IDs, current availability, hash, dimensions,
warnings and preserved extraction. These details are available from the
production viewer and Details view.

Visible on-demand thumbnails precede queued background native inspections;
an already-running native operation is not preempted. Concurrent requests for
the same file/source/recipe revision coalesce, sharing failures as well as successes
rather than starting a render for each waiting request. The private disk cache
retains every generated 320-pixel thumbnail for both managed and reference-only
photos across browsing and app restarts, with one thumbnail per file/source/recipe
revision and at most 2 MiB per JPEG. Larger viewer previews have a separate
64-entry LRU budget (at most 128 MiB of preview payloads). Thumbnail storage
therefore grows with the number of pictures; it is not globally limited to 64.
Migration 029 associates existing valid cached derivatives with their catalog
files without opening originals, including offline sources, and discards orphaned
or superseded legacy cache entries.
Migration 030 moves JPEG payloads out of SQLite into private, hash-sharded files:

```text
<library-state>/cache/thumbnails/<first-two-key-characters>/<cache-key>.jpg
<library-state>/cache/previews/<first-two-key-characters>/<cache-key>.jpg
```

The catalog retains only keys, source ownership/revision, derivative kind,
payload size/checksum, provenance and preview access times. Directories use mode
0700 and payloads 0600; symlink storage is rejected. Payload publication uses a
synced temporary file and atomic rename before committing its metadata. Each
legacy JPEG is written and verified before its database BLOB is deleted, with
bounded memory and a separate commit per image. A failed/interrupted upgrade
resumes on restart, including offline sources; do not delete the catalog or cache
to recover. Startup waits for this one-time upgrade, logs progress, and honors
cancellation; each image uses a separate bounded catalog transaction rather than
imposing the normal two-minute startup budget on the entire cache. Temporarily
allow room for both the old BLOBs and new files.

Private catalog backups exclude both derivative files and disposable cache index
rows. Restored libraries regenerate them when originals are available. Startup
reconciles missing payloads and removes orphaned/partial derivative files without
touching other application caches. Reads verify payload size and SHA-256; missing
or corrupt payloads become cache misses and regenerate on demand.

Migrating payloads makes freed SQLite pages reusable, but does **not** automatically
shrink an existing catalog file. Compaction is deliberately separate from startup:
after a successful upgrade, create a private backup, quit Piclib completely, and,
if the SQLite CLI is available, run:

```sh
sqlite3 "/absolute/library-state/catalog.sqlite" 'VACUUM;'
```

Allow additional temporary disk space up to roughly the catalog's size.
Do not run compaction while Piclib is running. New JPEG payloads no longer grow
the database.
Previously cached previews work while a root is unavailable; an unavailable
original or changed signature never silently generates a fresh derivative.
Revoked grants and deleted photos cannot serve cached bytes.
Confirmed missing files, retired files, catalog-deleted photos and changed
catalog source revisions invalidate the cache index transactionally and enqueue
disk deletion in that same transaction. The serialized writer drains this durable
queue after commit; unlink failures are logged and retained for retry on subsequent
writes or restart. A stale queued deletion cannot remove a currently indexed
replacement.
A request that confirms a missing/changed file under an available root also
purges that source revision's cached derivatives. A disconnected root, network
error or permission failure does not count as deletion. External deletions are
detected by source scans or the next derivative request, not a filesystem watcher.
The grid also revokes its in-memory thumbnail URL when a catalog refresh reports
a missing file.

Current bounds: depth 128, one million directory entries per pass, one actual
scan at a time, two minutes and three durable attempts per file (transient
backoff 100/200 ms), a 24-hour controller context, and at most 16 admitted
thumbnail requests with 45-second contexts. Native-operation and uninterruptible
kernel-call caveats still apply. The UI lists the latest 50 scans and pages
100 inventory entries; photo source details explicitly fail rather than truncate
above 100 instances. Extraction snapshots are capped at 3 MiB. Metadata history
retains superseded source values; removed source tags no longer remain current.
Valid EXIF original dates preserve subsecond precision and explicit offsets.
If `DateTimeOriginal` is absent/invalid, valid `DateTimeDigitized` and then IFD0
`DateTime` are considered before filename inference, with their own subsecond
and offset tags.
When no accepted explicit capture date exists, Piclib infers one from the
filename (not parent directories): `YYYY-MM-DD` anywhere in the basename,
`Photo on M-D-YY at hh.mm`, `Photo on DD.MM.YY at hh.mm`,
`YYYYMMDD_hhmmss`, or WhatsApp `IMG-YYYYMMDD-WA<number>`. Two-digit years
00-68 mean 2000-2068; 69-99 mean 1969-1999. Invalid calendar dates and
conflicting filename dates remain unknown. Date-only names retain day precision;
floating times use the library timezone policy, never the machine timezone.
These values are labeled `inferred` with the original date text and file provenance;
user, sidecar, source-catalog and embedded dates take precedence.
On library open, an idempotent, paged catalog-only backfill applies these rules
to existing non-retired files of non-deleted photos, including offline sources.
No photo files are read or modified, no filesystem timestamps are substituted,
and existing filename inferences survive subsequent managed renaming.

Protected API additions (normal production mode only):

- `GET /api/v1/scans`
- `POST /api/v1/scans/start` with `rootId`, printable-ASCII `requestKey` (8-128
  bytes), and `forceHash`
- `GET /api/v1/scans/{jobId}/entries?after={entryId}`
- `POST /api/v1/scans/entries/{entryId}/resolve` with `expectedRevision`,
  `targetFileId`, and `asNew`
- `GET /api/v1/library/photos/{photoId}/files`
- `GET /api/v1/media/files/{fileId}/thumbnail?revision={sourceRevision}`

All commands retain authentication, Origin and CSRF checks. Browser callers
cannot choose absolute filesystem roots. The fixture prototype and bootstrap
smoke never enable the scanner or production media. The separate explicit
production-library test harness uses an already seeded disposable catalog.

## Production library browsing (Phase 09)

Open the app normally, authorize a read-only source, run a reference scan, then
browse the actual catalog. The same UI works in the native window and a paired
browser. Top global search matches descriptions, relative filenames, extracted
camera names, source-local/UTC capture dates, saved place names, confirmed person
names, comments, version titles and exact photo IDs. `%`, `_` and
backslash are literal search characters, not query syntax. SQLite LIKE supplies
ASCII case-insensitivity, not Unicode case folding; comment/version/title FTS uses
the existing literal-term tokenizer.

The photo grid and single-photo viewer share stable-ID selection and combinable
filters. Time uses an inclusive capture-date range; locations use an exact
great-circle radius rather than a rectangular approximation. The source dropdown
scopes by authorized root, not a nested folder tree. People management, version
comparison and optional map-service configuration remain tools, not grid modes.
Closing the viewer preserves the filtered grid's scroll position; state is not
saved across app restarts.
The grid heading, photo count, and toolbar become translucent as you scroll down.
The bottom selection bar is translucent while more photos remain below; with
nothing selected, a subtle fade marks that edge instead. At the ends of the
grid, the first and last rows sit clear of the controls.
Cmd/Ctrl-click toggles individual photos. Shift-click adds a range, even if
some of its pages have not loaded yet. **Select all matching photos** (or
Cmd/Ctrl+A with the grid focused) replaces your selection with all results
for the current search and filters; without filters it selects the whole
browsable library. Large selections show progress and can be canceled without
changing the previous selection. Some actions, such as changing privacy or
grouping versions, still have their own limits. Arrows/Space/Enter provide
keyboard navigation. The viewer filmstrip mounts up to 48 browse results
and prepares up to 12 more on each side so scrolling can continue before
reaching the edge of the loaded strip.

Production windows contain at most 200 records. The virtualizer uses fixed
overscan, two concurrent window requests, six cached windows, configurable
thumbnail fetch concurrency (default 64) and 240 cached object URLs in tested
viewports. Thumbnail readahead extends one viewport beyond the mounted overscan
on either side, fetching nearest neighbors first with a bias toward the scroll
direction. Required catalog pages and visible images precede speculative work,
including across 200-record page boundaries. While catalog pages are loading or
refreshing, thumbnail transfers pause and release their HTTP connections so slow
images cannot keep library requests queued behind the browser's connection limit.
Cached images remain visible, and wanted thumbnail transfers resume automatically
after page requests settle, at the configured concurrency. Prefetches wait for
required image requests to settle and use at most a quarter of
the configured fetch slots (at least one), can be canceled for visible work, and
share the existing URL cache budget rather than enlarging the DOM or cache.
An in-flight prefetch is reused when its photo becomes visible; failed prefetches
retry when first needed on screen. Invalidations refresh authoritative
data at most once per 1.5 seconds while preserving selection and scroll.
Source-grant changes clear local picture URLs, selection and the viewer.
Search/sort/filter changes cancel obsolete requests; stale revisions refresh
instead of mixing windows. Page failures and thumbnail errors are visible and
retryable. Catalog state filters use observations; actual offline/root and
changed-file errors remain visible through browsing and source details.
Scroll-canceled requests stay canceled even if their rejection arrives after
the original deadline; returning to those photos starts fresh requests instead
of caching false timeout errors. Actual page and thumbnail deadlines still
report explicit timeout messages and allow retrying.
If a resumed thumbnail request joins a render whose previous requester was
canceled, it retries under its own live request after that render settles;
genuine decoder failures and internal operation timeouts remain explicit.

Session cookie names are stable per library state directory and listener role;
signing/encryption keys and session authority remain independent per listener.
Native desktop cookies are session-only (the server still enforces eight-hour
expiry). This prevents random-port native launches from accumulating persistent
cookies until WebKit shows HTTP 431. Normal requests retain a 16-KiB application
header budget. A bounded 64-KiB parsing envelope permits legacy-cookie recovery:
after Host/Origin checks, oversized requests expire at most 128 old random-name
Piclib cookies and redirect the initial page to reload. It preserves current
library/role cookies and unrelated local-app cookies. Old-version Piclib browser
sessions sharing that hostname may need pairing again after this one-time
migration; unrelated oversized headers still fail with 431.

The viewer uses an oriented **1280-pixel JPEG preview**, fit/zoom/scroll-pan,
source metadata and explicit RAW-preview labeling. RAW viewing prefers an
embedded JPEG, falling back to supported libraw-go ORF rendering; it is not original RAW pixel
editing. Preview and thumbnail recipes share the existing private 64-entry,
2-MiB-per-entry SQLite derivative cache. Cached derivatives can be used offline
only while still authorized; original downloads always require the actual
verified source. No substitute derivative is downloaded as an original.

Originals are protected, no-store attachments with exact source bytes and HTTP
byte-range support. Admission is four transfers with two-minute contexts/write
deadlines. Each at-most-128-KiB read rechecks session, photo/source revision and
the active grant. Safe descriptor verification checks signatures before/after
access. Concurrent external writes cannot be turned into an atomic snapshot:
an interrupted/changed transfer fails or is logged as incomplete, rather than
being declared a successful immutable export.

RAW/JPEG pairs are **associations between independent pictures/file instances**,
not merges or version grouping. Expand a pair in the viewer, open either member,
or explicitly pair selected RAW/JPEG records using their file revisions.
Existing pair decisions are never overwritten. Automatic association happens
after scan reconciliation, in batches of at most 100 RAW candidates. It requires
one ORF and one JPEG with matching exact parent/stem under one active root,
matching make/model/valid original date, matching subsecond and/or UTC-offset
evidence, and compatible dimensions. Filename alone is insufficient. Long/short
side aspect ratios must agree within 0.5%, and JPEG dimensions may exceed RAW
by at most 1%. Both optional time refinements may not be absent. Ambiguity,
deleted/retired/missing files and inactive grants reject association. Explicit
unpair persists and suppresses automatic reassociation of the same file IDs.
Neither pairing nor unpairing changes source bytes, annotations or graph IDs.

Protected API:

- `GET /api/v1/library/browse?q=...&sort=added|name|date&direction=asc|desc`
  with optional `format`, catalog `status`, root ID, `at`, `limit`, and
  catalog `revision`. Offsets are 0-1,000,000; limits are 1-200; search is at
  most 256 UTF-8 bytes. Unknown/repeated parameters fail. A stale revision
  returns 409. Counts/offsets are bounded integers; IDs/revisions stay strings.
  Unified grid filters also accept filename `name`, inclusive UTC `dateFrom`
  and `dateTo`, `near=latitude,longitude,radiusKm`, and comma-separated
  `albumAll`, `albumAny`, `personAll`, `personAny` IDs (100 per category,
  at most eight smart albums). Categories combine with AND; each ANY group
  requires at least one match, and each ALL group requires every selection.
- `GET /api/v1/maps/places?q=...` searches authorized saved coordinates offline.
  `POST /api/v1/maps/search` with `{query,confirmed,revision}` explicitly queries
  the configured online geocoder. Both return
  `{results:[{label,latitude,longitude}],attribution,provider,cached}`.
- `GET /api/v1/media/files/{fileId}/preview?revision={sourceRevision}`
- `GET /api/v1/media/files/{fileId}/original?revision={sourceRevision}`
- `GET /api/v1/library/photos/{photoId}/pairs`
- `POST /api/v1/library/pairs` with `rawFileId`, `jpegFileId`,
  `expectedRawRevision`, `expectedJpegRevision`
- `POST /api/v1/library/pairs/{pairId}/remove` with `expectedRevision`
- Native only: `GET /api/v1/desktop/import-intent` and
  `POST /api/v1/desktop/import-intent/choose`.

All commands retain Origin/CSRF checks. Media remains session protected,
including derivative responses after rendering. Native chooser/drop keeps only
up to 200 basenames in a transient intent. It does not read photo bytes, grant
roots, scan, copy, or import. Browser file drop opens an explanation, not an
upload endpoint. Dismiss/Escape closes the focus-trapped intent dialog.

`make test-browsing` runs the packaged macOS ARM64 executable against an isolated
real reference scan of two generated JPEGs and a licensed CC0 ORF, then checks
the actual native WebKit UI: DOM file-drop intent, grid selection and viewer,
pairing/expansion/unpair, RAW viewing/zoom/original access, search and invalidation
state. The unified grid retains the 70% height and no-overflow gates, live UTC
date filtering (including exclusion of the offset-shifted local day), combined
date/place filters, offline saved-place lookup and world map, source choices,
and contextual people management linked back to grid filters.
It also exercises actual normalized migration UI preview, explicit approval,
verified copy, immutable report display and idempotent no-copy reimport, while
asserting that Apple adapters remain unsupported.
The combined-mode harness also verifies actual native connection approval,
ordinary browser number matching/exchange, and show-once token
issue/rotation/revocation in Settings. Run native GUI gates in an unlocked
macOS console session: locking the console can suspend WebKit timers. A
locked-session timeout is not a passing result and must be rerun after unlocking.
`--library-smoke-test` is only for that explicitly seeded disposable harness,
not a mode for a personal catalog. OS native-drop callbacks additionally have
transport tests; this gate does not simulate Finder's OS drag gesture.
The unchanged 20k/100k native prototype performance gate remains separate.
Native packaging uses atomic `install -S` replacement so macOS does not retain
an invalid cached code-signing state after an in-place executable overwrite.

## Metadata editing and organization previews (Phase 10)

Open a picture in the viewer (or select it in Details) and expand **Catalog
metadata editor and provenance**. Changes are atomic catalog overrides, never
EXIF/MakerNote, original, or sidecar writes. Description is limited to 2,048
UTF-8 bytes; tags to 32 distinct case-folded names of 64 bytes each, with NFC
normalization; rating is 0-5. Locations require explicit latitude and longitude,
including legitimate zero coordinates; altitude is optional and in metres.

Capture-date edits retain original text, local calendar/time precision and an
explicit offset or IANA timezone. Unknown offsets are not inferred from the
machine timezone: library UTC is labeled assumed. Ambiguous DST times need an
explicit earlier/later choice; nonexistent times fail. Minute precision stays
minute precision even though names use `00` seconds as a formatting placeholder.
The manual editor defaults a blank original-text field to the entered local
date. Resets remove only Piclib overrides and preserve source/history.

Photo and timezone-policy revisions guard edits. A conflict preserves the draft
and displays current authoritative values; explicitly adopt the latest revision
before resubmitting selected changes, or discard/reload. Provenance includes
competing values, scope, source/revision, and the latest 20 history entries per
field, with an explicit older-history indicator. Malformed stored source values
remain visible as review issues and can be overridden without inventing values.
Effective-date browsing follows the same source precedence and does not choose
an arbitrary conflicting date.

Select photos and expand **Organization and naming preview**. Choose an existing
authorized destination root and a safe relative folder. This is read-only
inspection, **not write authorization or execution by itself**. Phase 12 adds
separately approved copy/move execution described below. Previews include every non-retired physical instance
across the selected photos' versions and representations; limits are 100 photos,
500 pictures and 1,000 picture/XMP destination paths. The planner retains full
variable-length IDs, readable case/spaces, UTC calendar rollover, partial/unknown
dates, and structural version/representation/copy qualifiers. It shortens only
description text, first to 60 Unicode characters, then to fit conservative
255-byte component / 1,023-byte absolute-path limits. Impossible paths fail.

Preflight checks pinned no-follow source signatures and grants, conservative
case-folded/NFC destination collisions, existing directories, write-access
constraints, local-volume/read-only status, and currently available bytes.
Required space is a full-copy total, not a reservation or clone/dedup estimate.
Filesystem allocation/directory overhead and future quota changes require
additional headroom at later approval.
Rows without verified observations are blocking and their byte totals must not
be relied on. Existing full-filename XMP (case-insensitive `.xmp` suffix) is
accounted for and planned unchanged as `<destination image>.xmp`; catalog edits
are **not synchronized** into it. Stem-only, competing, AAE/THM and unsafe
sidecars require explicit review rather than guessed association.

Source sibling directories are bounded to 10,000 names per sidecar discovery.
Destination inspection permits 10,000 names per directory / 50,000 total and
128 relative path components; no directory is created to probe access. Large
or unsafe trees fail explicitly. Previews admit two concurrent requests and
have a 20-second deadline. Tokens expire after ten minutes, are session-bound,
and are invalid after process restart. **Recheck preview** regenerates the
snapshot; catalog/policy/grant/source/sidecar/destination changes return 409.
Inputs/selection changes invalidate the UI preview; catalog changes are
authoritatively detected on recheck. Volatile free-space fluctuations alone do
not invalidate a token, but a change in space sufficiency does. Approval and
the durable operation journal are supplied by Phase 12, below.

Protected API (both host modes; POST retains Origin and CSRF checks):

- `GET /api/v1/library/photos/{photoId}/metadata`
- `POST /api/v1/library/photos/{photoId}/metadata`, with string
  `expectedRevision` and `expectedPolicyRevision`; nullable `description`,
  typed `date`, `tags`, `rating`, `location`, plus `clear`.
- `POST /api/v1/organization/preview`, with `photos`, destination `rootId`,
  relative `prefix`, `labelOriginal`, and empty `token`.
- `POST /api/v1/organization/recheck`, with the same inputs and returned token.

Bodies are bounded to 32 KiB and reject unknown/duplicate members. Catalog
schema 007 adds metadata current/history indexes without changing older
migration checksums. `make test-browsing` now exercises actual native metadata
editing, UTC minute naming, retained revision-conflict drafts, preview/recheck
and stale-plan handling, and verifies unchanged source inventory, hashes and
modification times. Linux/Intel and personal-library certification remain
deferred.

## Verified imports, physical organization and recovery (Phase 12)

The active target is macOS ARM64. Open **Verified imports, write approvals and
recovery**. Authorizing a root for reference scans does **not** authorize writes:
first explicitly classify intended storage as managed, then separately approve
each destination root, and also each managed source root for moves. Unmanaged
discoveries cannot receive write consent; use Sources to import managed copies.
Consent is tied to the current read-grant revision. Revocation or replacement
invalidates the consent and stops operations at their next safe checkpoint.

Organization defaults to copying. Generate/recheck a naming preview, review all
image/XMP paths and hashes, then approve the exact copy. Moving requires a second
source-retirement confirmation. Existing full-filename XMP is copied byte-for-byte;
ambiguous sidecars block execution. Reserved Piclib namespaces cannot be chosen
as destination prefixes. No EXIF, XMP or original-image content is rewritten.

For an explicit import, choose a source root and safe relative filename, or use
a completed browser upload ID. **Inspect only** shows dimensions, actual format,
full SHA-256 and exact existing matches. Then explicitly choose **Skip**, a
**separate photo**, another file on an **exact existing representation**, or a
new **version** of a selected photo. Prepare the preview and separately approve
the verified copy. There is no implicit duplicate collapse or deletion.
Abandoned preparations retain hidden tombstoned reservation IDs; IDs and version
number high-water marks are never recycled.

Browser staging hashes the selected file incrementally, then streams chunks of
at most 8 MiB with individual checksums. The server persists offsets only after
durable writes, checks the expected full-file hash and actual decoded dimensions/
format, and never loads a whole ORF into memory for upload. Resume with the saved
upload ID and the same selected file/checksum; an uncommitted tail is rewritten
only on the owned inode. Limits are 8 GiB/file, 16 sessions and 16 GiB reserved
staging. Sessions expire after 24 hours; explicitly discard expired/completed
staging to reclaim quota. Staging pinned by an incomplete operation cannot be
discarded. Upload disposal never removes originals or recovery files.

The publication protocol streams into an exclusively created sibling temporary,
flushes/F_FULLFSYNCs it, rereads its hash, rechecks identities/grants and publishes
with Darwin's exclusive no-replace rename. The catalog association and item
checkpoint commit together. All destinations must verify before a move retires
any source. Retirement is an exclusive verified rename into that source root's
`.piclib-recovery/<operation-id>/source/`, including across-volume operations:
publication copies across devices, but recovery renames stay root-local.
Unsupported durability, ENOSPC, changed files, symlinks, conflicts, revocation
and cancellation retain data and report errors instead of claiming success.
Reads/writes cannot atomically lock out arbitrary external filesystem programs;
identity/hash checks bracket mutations, and detected races retain data for review.

Recent operations show durable item progress, actual job state, errors and
downloadable JSON manifests (all original names/paths, hashes, grants and
owned-inode checkpoints). Cancel safely, resolve the reported problem and retry,
or approve conditional undo. Undo restores moved sources without replacing an
occupied path, and renames published/partial owned copies into destination-local
recovery rather than unlinking them. Undo is deliberately conservative: later
catalog changes, stale grants, changed file identities/content or occupied
restoration paths block it. Resolve retained-path conflicts using the manifest;
do not bypass ownership checks or delete originals to force a retry. A crash
before an inode's first ownership checkpoint requires manual review; an unrelated
equal-content file is never adopted or deleted.

Recovery counters are journal-tracked bytes, not a physical disk-usage scan.
Retention eligibility begins at the recorded recovery checkpoint and defaults
to 30 days. Nothing is automatically purged, and no permanent-photo-delete
endpoint is enabled. Library backup/restore and a separately confirmed
recovery-purge workflow remain later phases.

Additional owner-authenticated API routes (same Origin/CSRF policy):

- `GET /api/v1/operations/roots`, `POST /api/v1/operations/approval`
- `POST /api/v1/organization/apply`: signed `preview`, canonical UUID `requestId`,
  `copy`/`move` mode and explicit `confirmed`
- `POST /api/v1/imports/preview`, `POST /api/v1/imports/apply`
- `POST /api/v1/uploads`, `GET /api/v1/uploads/{id}`,
  `POST /api/v1/uploads/{id}/chunk`, `/complete`, `/expire`
- `GET /api/v1/operations`, `GET /api/v1/operations/{id}/manifest`,
  `POST /api/v1/operations/undo`; existing job cancellation/retry routes apply

Import JSON is bounded to 128 KiB; organization JSON to 32 KiB. Chunk POST uses
`application/octet-stream`, exact Content-Length, `X-Piclib-Offset`,
`X-Piclib-SHA256` and the session CSRF header. Upload creation requires a full
expected SHA-256. UUID replay is idempotent; reuse with changed intent conflicts.
Durable path locks prevent conflicting operations and scans from racing
publication/catalog association; unsuccessful operations retain their locks.

`make test-operations` runs the restart/undo/ownership matrix and mounts only an
owned disposable 128 MiB APFS image for real cross-device and ENOSPC tests, then
detaches it. `make test-browsing` includes actual WebKit write consent, incremental
browser hashing, staged import, conditional undo and explicit staging cleanup;
the original read-only fixture inventory/hashes/mtimes must stay unchanged.
Only synthetic/public licensed fixtures are used, not personal photos.

## Pure-Go ORF imaging and metadata

Restore the locked host dependencies first, then explicitly stage the Go
dependency notices and fetch the licensed test data:

```sh
make setup-native setup-fixtures
make test-imaging
make package-native
./bin/piclib --inspect=/absolute/photo.orf --preview-out=/new/path/preview.jpg
./bin/piclib --inspect=/absolute/photo.orf --raw-decode
```

`--inspect` is a standalone, read-only local-file command: it does not start
Wails, a listener, or a library/catalog. It prints structured JSON metadata
and preview provenance. `--preview-out` optionally creates a new 0600 JPEG,
never overwriting an existing file or the original. No metadata-write API,
or arbitrary browser filesystem access is exposed by this inspection command.
Reference scans are a separate explicitly authorized production workflow.

**github.com/otuschhoff/libraw-go
v0.2.0** is compiled into Piclib and pinned in
`go.mod`/`go.sum`; `native/dependencies.json` records its matching version,
module checksums and LGPL-2.1-only license. Metadata uses
**github.com/dsoprea/go-exif/v3 v3.0.1**, unchanged by the RAW migration.
Setup verifies cached/downloaded Go module sources; runtime never downloads
dependencies. No C/C++ toolchain, native LibRaw library or external RAW
executable is needed.

The public CC0 **E-M5 colour-chart fixture (raw.pixls.us entry 1084)** supplies
verified metadata, embedded JPEG, sensor decode and calibrated rendering
evidence. This is not certification of every E-M5 mode or every ORF.
The earlier C7070WZ fixture is rejected as `raw_unsupported`; E-P3 is rejected
as `raw_corrupt` because this parser does not accept its numeric tag shape.
These are decoder results, not a claim that the original photographs are
damaged. Both remain explicit rejection/immutability tests. Recognized
partial-support files retain separate metadata/preview/raw/render capabilities
and reasons in catalog extraction data. Rejected files expose precise scan
failure codes and remain untouched; no other decoder is substituted.

Go EXIF parsing runs directly in the **main CGO-free Piclib process**, using
context-aware, bounded reads of the open source descriptor. There is no
metadata/RAW child mode, separate executable, ExifTool fallback or Perl
dependency. Metadata and decoding share one open source descriptor;
renaming the path cannot switch the source mid-job. Reads preserve its
current offset. JPEG parsing
uses the EXIF APP1 segment; TIFF/ORF uses file-relative IFD offsets, with
ORF signature normalization only in a private header copy.

Reports identify the library/version and EXIF presence, retain IFD-qualified
typed tags, suffix duplicate keys with `#2`, `#3`, etc., and preserve rational
numerator/denominator pairs and raw ASCII padding. Invalid/conflicting
main-image orientation is an error; missing EXIF/orientation is explicit.
**Coverage is EXIF-only**, not ExifTool-equivalent: IPTC/XMP, composite tags,
and vendor MakerNotes are not decoded. Unknown tags may be omitted and
unsupported fields produce coverage/omission warnings. Originals remain
unchanged. Separate IPTC/XMP adapters and lossless container writing remain
future gates; no metadata writes are enabled.

`make package-native` stages the standalone `piclib` executable, verified
`libraw-go-source.zip`, current `Piclib-source.tar.gz` (including prebuilt
frontend assets), license texts, upstream third-party notices and ARM64 Go
rebuild/modified-library instructions in `bin/native/darwin-arm64/`.
Distribute the complete directory to retain the source/notices; no adjacent
tools are required to run the executable. Packaging removes the obsolete
C++ worker, object/archive/source and license artifacts, and the old
ExifTool directory. The retired `--native-dir` flag is rejected, not ignored.
`setup-native` remains a compatibility name for Go source/notice staging,
not a native compilation step. macOS frameworks remain runtime prerequisites.
This is a feasibility bundle, not a signed/notarized `.app` release or a
legal certification; review static LGPL and other distribution obligations
before release.

### Rendering contract and limits

- RAW and EXIF actions are synchronous in-process calls using borrowed,
  read-only source descriptors. The retired `--internal-orf-worker` and
  `--internal-exif-worker` modes are rejected. Controlled parser failures,
  context cancellation and quota violations return explicit errors, never
  success-shaped placeholders.
- Embedded RAW preview is preferred. A missing/unsupported thumbnail or a
  preview smaller than the requested edge triggers actual full sensor
  decode, with the reason recorded. `--raw-decode` forces sensor decode.
- Go applies orientations 1-8 once. Sensor rendering preserves orientation
  inside libraw-go, then Piclib applies the reported sensor transform.
  Embedded previews use only their own verified orientation, never an
  assumed sensor transform. If the preview transform is unknown but the sensor
  needs rotation/mirroring and supports calibrated rendering, Piclib decodes the
  sensor and applies its verified transform once. Otherwise stored JPEG pixels
  remain unchanged with `orientationKnown: false` and an explicit basis/diagnostic.
  The updated cache recipe replaces older thumbnails/previews as sources become available.
  Raster inputs still use go-exif's main-image orientation. Provenance records
  decoder/version, separate capabilities, calibration origins, diagnostics,
  sensor/active/derivative dimensions, recipe and aspect discrepancy.
- Embedded-preview sensor crop mapping remains **unknown**, even if aspect
  ratios match. Sensor output maps to libraw-go's verified active area; additional
  camera-specific default crops and Apple edit recipes are not applied.
  The full-resolution sensor recipe uses the library's calibrated Bayer
  rendering, as-shot white balance, zero EV and sRGB, without invented
  calibration or estimated white levels. The closeable 16-bit sRGB image is
  consumed directly by Piclib's orientation/resizing pipeline and encoded
  as JPEG quality 90; there is no RGB transport copy. Ordinary JPEG input assumes sRGB;
  ICC color management and faithful master development are later work.
- Sources must be nonempty regular files up to 512 MiB and images at most
  64 million pixels. Requested preview edges are 32-4096 pixels (CLI: 1024).
  One complete imaging operation runs at a time per tools instance, with a
  45-second context deadline including queue time; EXIF also has a 20-second
  context deadline. The ORF adapter sets
  a 32768 dimension limit, 16 MiB metadata, 64 MiB preview and 256 MiB
  per-operation working-allocation limits; these can reject files below 64 MP.
  One shared 256 MiB libraw-go Budget accounts for simultaneous live Open,
  RAW-plane and rendered-image reservations. File, Preview, RawImage and
  RenderedImage handles are closed on success/error/cancellation; rendered
  output remains charged until Piclib finishes consuming it. Borrowed metadata
  diagnostics are cloned before closing their owner.
- Go metadata parsing limits recognized tags/root entries and container
  segments/chunks to 4096, each decoded value to 256 KiB, accumulated encoded
  tag values/keys to 1 MiB, total JSON output to 2 MiB, thumbnail allocation
  to 16 MiB, and source reads to 32 MiB/65536 calls. Reads are split into
  at most 32 KiB chunks with cancellation checks. Opaque MakerNotes are skipped
  with a warning rather than materialized; large Olympus MakerNotes do not
  prevent ordinary EXIF extraction.
- Live-buffer accounting is **not a Go heap or RSS limit**. Caller-owned
  snapshots, EXIF data, JPEG/raster decoding, orientation/resizing and Go
  runtime/GC overhead are outside the libraw-go quota and separately bounded
  by the limits above. There is no decoder subprocess crash/OOM containment,
  hard kill or RSS sampler. Context cancellation cannot interrupt a blocked
  file read or every synchronous codec/scaling operation; work returns only
  after it reaches a cooperative checkpoint. These are feasibility bounds,
  not a hostile-input security certification.

SQLite uses **modernc.org/sqlite v1.62.0**, with foreign keys, WAL, a 3000 ms
busy timeout, and one connection per pool. Tests prove FTS5 and the real
online-backup API, including uncheckpointed committed WAL pages and a
separate writer transaction. Failed/cancelled backups remove partial
destinations and existing files cannot be overwritten. This establishes
capabilities only; production catalog schema/migrations belong to phase 05.

## Photo-grid decision prototype

```sh
make setup-native setup-fixtures
make build
./bin/piclib --prototype-fixtures="$PWD/.native-cache/fixtures"
# Same frontend and authenticated API, in a browser:
./bin/piclib --server --listen=127.0.0.1:8080 \
  --prototype-fixtures="$PWD/.native-cache/fixtures" --prototype-count=100000
make test-grid
```

Pair browser clients as described below. The prototype defaults to 20,000
synthetic records; only 20,000 and 100,000 are accepted. It verifies the
manifest's explicitly render-certified CC0 E-M5 ORF before/after rendering,
then uses three real-image derivatives (center landscape, portrait and
panorama crops of that colour-chart source), not 100,000 distinct
photographs. Versions cycle these fixture derivatives. Fixture IDs are
prototype-only base36 ordinals, not the later production ID allocator.
Nothing scans directories, imports files, writes photo metadata, or creates
a durable photo catalog. Album/selection state disappears on shutdown.

The shared authenticated API serves at most 200 records per page, with
query/revision-bound cursors and bounded random-window seeks. Expired cursor
conflicts explicitly trigger a fresh seek, not an empty success. Selection
is stable-ID, session-isolated, and supports ranges across unloaded pages.
Grid/List, query, scope, selection and scroll state survive in-app navigation;
preferences are not persisted across reloads. Other view destinations are
visibly disabled. Keyboard arrows/Home/End, Space, Command/Ctrl modifiers,
Enter and Escape supplement pointer interaction and modal focus return.
Alt+A adds selected fixtures to Review album; Alt+O chooses files.

Grid cells use fixed slots, with aspect-preserving letterboxing or square
cropping. Two rows of overscan above/below bound mounted cells to
`(ceil(viewportHeight / rowHeight) + 5) * columns`, independent of dataset
size. The client keeps at most six DTO pages, two active page requests, six
active image requests and 240 cached object URLs in tested viewports.
Grid requests use 320-pixel JPEGs, viewer requests 1024-pixel derivatives;
no endpoint accepts source paths or serves originals. Obsolete requests are
aborted; errors/timeouts expose retry controls; evicted URLs are revoked.
Internal album drops and external names-only intents are implemented.
Desktop chooser/drop paths remain in Go and are reduced to basenames;
browsers use file inputs/File objects without pretending to have local paths.

**Decision: retain Svelte 5.** Historical production-artifact results before
the libraw-go/colour-chart fixture switch, on
2026-11-12, Apple M1 Max (10 cores, 64 GiB), macOS 26.6.2:

| Host / viewport | Records | Warm 100 visible JPEGs p95 | Scroll frame p95 | Max mounted / bound |
| --- | ---: | ---: | ---: | ---: |
| Wails purego WebKit / 1100x850 window | 20,000 | 35 ms | 18 ms | 42 / 48 |
| Wails purego WebKit / 1100x850 window | 100,000 | 34 ms | 18 ms | 42 / 48 |
| VS Code browser Chromium 150 / 1280x900 | 20,000 | 20.4 ms | 9.3 ms | 64 / 72 |
| VS Code browser Chromium 150 / 1280x900 | 100,000 | 30.3 ms | 9.1 ms | 64 / 72 |

Each gate samples five actual 100-image mounts through JPEG decode and two
animation frames. The native smoke window is 1100×640 to exercise short
viewports; all 100 thumbnails must fit inside the viewport in every sample.
The gate also samples 200 scrolling frames with 13-14 simulated progress
updates and 14 catalog invalidations received. It checks row continuity, resize anchor, query/scope/
view state, cross-page range selection, keyboard viewer/focus, version stacks,
DOM drag/drop intents, cancellations and resource bounds. Native final gates
also passed three consecutive runs per dataset (warm p95 33-35 ms, frame
p95 18 ms). All runs remain below 1,000 ms warm / 33 ms frame limits.
The 100k filtered first-page benchmark measured 7.67 ms (20k: 1.58 ms),
well below the 300 ms search budget; this is a fixture linear scan, not
production indexing evidence.

Browser fault injection confirmed visible HTTP 503 page/thumbnail errors
and successful user retries. Actual browser keyboard selection and viewer
focus return were also exercised. ARIA grid indices, roving focus, modal
dialogs, labels, dark styling and responsive sizing are included; automated
Svelte accessibility diagnostics are clean, but no screen-reader audit is
claimed. No extra grid/component dependency or React prototype was needed.

Limits: these are loopback results on a more powerful machine than the
design's 8-core/16-GiB reference, not reference-LAN or broad Safari/Firefox
certification. Native OS Finder drag delivery and physical chooser interaction
are wired but not certified by synthetic DOM drop tests. A pre-instrumentation
native launch stalled without a report; bounded frame/decode waits and native
stage diagnostics now make stalls explicit; the final full gate and six
repeated native runs passed. Keep the benchmark window visible; background
webview throttling is not a valid foreground performance measurement.
Linux/Intel and production UI/catalog features remain deferred.

## Read-only Apple package inspection

Quit Photos/Aperture and supply a **separate closed copy** of the whole
package, including catalog/WAL files. Select only a package you authorize
Piclib to read. Inspection never launches an Apple application or silently
falls back to importing an image directory.

```sh
make build
./bin/piclib --inspect-apple="/absolute/path/to/copied.photoslibrary" \
  --apple-closed-copy > apple-inspection.json
# Exit 2 means a valid inspection report with incomplete/unverified compatibility.
# Exit 1 means an I/O, integrity, unsafe-source, budget or cancellation failure.
make test-apple
```

The JSON report uses `formatVersion: 1`. It records:

- Resource **file** counts/bytes, plist header-format hints and SHA-256s.
  These are not logical asset counts or validated plist contents.
- SQLite catalogs recognized by their actual header, even with unexpected
  names/extensions; non-SQLite `.sqlite`/`.db`/`.apdb` candidates are explicitly
  unsupported. Package extensions are hints, not schema recognition.
- Catalog/WAL hashes, schema fingerprints, application/user version PRAGMAs,
  table/column inventories, and index/view/trigger counts. These PRAGMAs are
  not assumed to be the Apple application version.
- A whole-package file-byte/entry-mode inventory fingerprint and
  `sourceUnchanged` only after a second complete verification pass.
- Explicit `unverified` coverage for 14 migration field groups. Library
  identity, application version, expected asset count and required import
  space remain **null**, not zero, when no adapter establishes them.

Current statuses are `incomplete-package`, `unsupported-schema`,
`unsupported-catalog-format`, and `unrecognized-package`. None permits
metadata migration. No real Apple catalog row values are queried or exported.
Inspection reports can still contain private relative filenames/table names;
keep them local and out of Git unless deliberately sanitized. There is no
inspection HTTP endpoint or browser ability to name arbitrary server paths.

### Source and snapshot safety

The source is opened through a confined Go filesystem root with read-only,
nonfollowing/nonblocking file opens. Symlinks and special files are rejected,
not followed; embedded aliases and referenced-original paths are not resolved.
On macOS, dataless entries are rejected before file-content reads rather than
intentionally triggering iCloud hydration. Permission failures are explicit;
grant access through normal macOS Files and Folders/privacy settings rather
than changing the source package or bypassing system protections.

All regular source files are SHA-256 hashed twice; entry identity, size, mode,
mtime and root identity are compared. Any observed change aborts inspection.
Extended attributes/access times are not part of this proof, and a stable
incomplete copy cannot prove historical consistency/completeness. The
`--apple-closed-copy` declaration is a user prerequisite, not an OS-wide lock
or an automatic guarantee that Photos/Aperture is closed.

SQLite **never opens the source**. Only verified catalog and WAL bytes are
copied into a private mode-0700 temporary directory, with mode-0600 files.
Source SHM is not reused; SQLite can create its own private WAL index.
The copied WAL header, page size, salts, length and running checksums are
validated before SQLite opens the snapshot with `mode=ro`, `query_only=1`
and `trusted_schema=0`. Committed WAL data is included; uncommitted changes
are excluded by SQLite. Nonempty rollback journals, damaged/truncated or
stale-tail WALs fail conservatively: obtain a clean closed copy using the
source application, never repair/checkpoint/upgrade the source through Piclib.
This is a **verified-closed-copy** path, not a live-library backup facility.
Nonempty WALs must pair with a main database that declares WAL mode; an
otherwise valid WAL is not silently ignored against a rollback-mode catalog.

Redirect reports **outside the package**. Piclib refuses regular output files
that alias a source entry, including outside hardlinks. Shell redirection can
create/truncate a target before Piclib starts, and downstream pipe commands
are outside Piclib's control; never point either at a source package file.

Staging must be outside the source and is removed on success/failure;
cleanup errors are failures. Cancellation is supported, with a ten-minute
CLI deadline. Limits are 100,000 entries, depth 32, 256 GiB source bytes per
inventory pass, 32 catalog candidates, 512 MiB per copied catalog/WAL, and
2 GiB aggregate copied catalog/WAL bytes (plus SQLite's temporary WAL index).
Schema inventory allows 1,000 objects, 1 MiB per DDL, 8 MiB aggregate schema
text, and 10,000 columns. Budget failures do not produce partial success.
Large packages incur two full sequential reads; this favors preservation
evidence over fast discovery. Archives, external referenced roots, automatic
downloads, metadata extraction and actual migration are not implemented.

### Phase 04 compatibility matrix and fixture provenance

| Evidence | Tested result | Metadata adapter |
| --- | --- | --- |
| Consented local partial Photos package with Masters/resources and no SQLite catalog | 14,851 regular files / 63,810,598,320 bytes; complete before/after hashes unchanged; report remains local, not bundled | Unverified |
| Generated SQLite fixture under Photos/Aperture/migrated/renamed package names | Structural inventory; explicit `unsupported-schema`, no extension-based identification | None |
| Generated known-content catalog (3 synthetic records, versions/albums, local/cloud/referenced/trash cases) | No row-value extraction or invented asset counts; all migration coverage unverified | None |
| Generated WAL fixture, including committed-only schema/data and a pending transaction | Private snapshot reads committed WAL data, excludes uncommitted data; source hashes unchanged | Not an Apple schema |
| Generated 64-KiB-page, big-endian-checksum WAL | Validated and independently read by SQLite | Not an Apple schema |
| Malformed catalog/WAL, nonempty rollback journal, symlink, source mutation, offline flag, budget/cancellation cases | Explicit rejection; no partial compatibility success | None |

Synthetic fixtures are generated in disposable test directories by
`internal/importers/apple/*_test.go`; their table names intentionally say
`synthetic`, not invented Apple schema names. Unit tests cover repeatability,
read-only SQL, source hashes and path confinement. `make test-apple` drives
the actual compiled binary, checking exit 2, strict standalone options,
private staging cleanup, no source changes, no native GUI initialization,
and no runtime-library state. CI uses these synthetic cases only and has no
access to personal libraries.

**Scope decision:** the only authorized personal package initially lacked
a database directory/catalog. The user explicitly approved proceeding with
safe inspection and incomplete/unsupported results instead of providing
another complete package. Real Photos and Aperture schema compatibility,
expected logical counts, metadata/resource mappings and cloud/reference
semantics therefore remain unverified. This completes the agreed safety
inspector packet, **not** the original real-schema compatibility prerequisite
for Apple migration. Complete consented fixtures with independent known
counts/metadata are still required before adding any supported adapter.
The authorized package was inspected twice in full, with identical inventory
fingerprints, file counts and byte totals. Full local ARM64 regressions and
three repeated focused race runs pass. A final native grid rerun initially
stalled when macOS reported the session locked; after the user unlocked it,
both GUI lifecycle and 20k/100k grid gates passed again (34 ms warm p95,
18 ms frame p95). Locked-session runs are not counted as passes.

## Runtime modes and configuration

The **same** `bin/piclib` executable supports:

```sh
./bin/piclib                                 # auto: desktop on macOS
./bin/piclib --mode=desktop
./bin/piclib --mode=desktop --serve
./bin/piclib --server --listen=127.0.0.1:8080
./bin/piclib --mode=server --library=/absolute/private/state
```

Mode selection happens before creating a Wails application. Server-only mode
never initializes the native GUI or opens a window. On macOS, use `--server`
explicitly for SSH/daemon operation; missing Linux display variables do not
change macOS auto mode. Pure mode-resolution tests cover both X11 and
Wayland-only environments, but further Linux feature work remains deferred.

`--config=/path/settings.json` reads an explicit saved-settings file:

```json
{
  "mode": "desktop",
  "serve": false,
  "listen": "127.0.0.1:8080",
  "library": "/absolute/private/piclib-state"
}
```

Explicit CLI values (including `--serve=false`) override that file, which
overrides defaults. Unknown settings, invalid JSON, contradictory mode flags,
and malformed/unsafe exposure settings fail explicitly. `--server` overrides
a saved mode but conflicts with an explicit non-server `--mode`. No config
file is loaded implicitly and UI changes are not persisted to it.
Relative library paths resolve against the process working directory.

The default library state directory is the OS user configuration directory
plus `piclib/library` (on macOS, `~/Library/Application Support/piclib/library`).
`--library` names **application state, not a folder of photos**. It is created
with mode 0700; an existing group/world-accessible state directory is rejected.
An OS-held advisory lock prevents a second Piclib process from opening the
same library. The durable SQLite catalog resides here. Help/version do not create state.

### Browser access and authentication

Command-line browser access defaults to private HTTP at `127.0.0.1:8080`.
CLI bind addresses must be literal IPs. Explicit CLI remote deployments require
the HTTPS gates below. The desktop's simplified sharing settings instead propose
HTTP 4444 / HTTPS 4445 and discover assigned interfaces, as described above.
Port `0` explicitly requests an OS-assigned port on private listeners;
ordinary bind failures never silently select another address/port. A
server-only bind failure exits nonzero. A combined-mode failure is reported
in the UI while the desktop remains usable.

Start/Stop browser access from the desktop's **Settings → Server / Remote**
section. It shows sharing state/errors and connection addresses, with certificate
details for automatically configured HTTPS. Stop access before editing settings,
then restart it; desktop transport and shared service state remain intact.
Closing the native window with browser access active offers **Keep server
running**, **Quit everything**, or **Cancel**. Keep hides the window but
retains the process; reopen it from the Dock. Without browser access, closing
the window quits. Explicit Quit or SIGINT/SIGTERM gracefully closes listeners,
event streams, sessions, and the library lock.

For first setup, run the desktop or a private loopback server. Open the reported
browser URL, select **Private local pairing code**, and enter the one-time `code` from
`browser-access.json` in the private library state directory. This mode-0600
file also records the URL. Each successful pairing consumes its code and
atomically publishes a fresh one for another browser. Codes are never printed
in application logs or included in browser URLs. Stop/shutdown removes the
file. Explicit listener stop revokes browser devices; ordinary shutdown retains
unexpired devices. The next library owner removes stale codes left
by an ungraceful exit. Browser session cookies default to a 30-day absolute lifetime. Browser
sessions can pair again using the current private file; an expired desktop
session explicitly requests quitting/reopening Piclib, not browser pairing.
Pairing/login/account operations are limited to ten attempts per minute per
listener. There are at most four sessions per principal and 32 per listener, and two admitted
authentication operations process-wide (one actual password KDF at a time).

Use **Create owner password** to save an Argon2id password hash in the catalog.
Passwords require at least 12 Unicode characters and at most 1024 UTF-8 bytes.
No plaintext password is stored. Subsequent browsers can select password
login and supply a named username (the existing account is `owner`);
remote listeners never accept pairing codes or initial setup.
Local pairing remains an explicit OS-file-possession alternative, not a bypass
available to remote clients. Browser password changes require the old password.
All browser sessions and active event streams are revoked on password changes;
logout revokes only the current session. Browser session records and protected
cookie signing keys survive ordinary restart at the same origin; native
sessions and catalog cursor-signing keys remain restart-ephemeral.
Successful re-login retires the prior session from that browser.

For forgotten-password recovery, stop the server, then open the same library
with `./bin/piclib --mode=desktop --library=/absolute/private/state`
(without a remote saved config). The trusted local desktop can reset the owner
password without the old password. Local OS access is the recovery authority;
there is no remote recovery endpoint or plaintext-password command-line
argument. Offline stdin-based administration is described above.

The desktop instead receives a single-use 60-second bootstrap code in a URL
fragment, removes the fragment immediately, and exchanges it for its own
HttpOnly/SameSite=Strict cookie. Desktop and browser listeners have independent
session stores. Mutations require the exact Origin, JSON content type, and
a session-bound CSRF token. Host checks block DNS rebinding; events require
authentication. Browser listeners do not expose desktop bootstrap, native
window commands, or `/wails` bindings.

Cookies use gorilla/sessions signed/encrypted opaque-ID envelopes plus a bounded
server-side revocation registry (durable for browsers), not self-authorizing cookie contents.
HTTPS cookies are Secure and `__Host-` scoped. Authentication also covers the
reserved `/media`, `/uploads`, and `/downloads` trees; they return authenticated
404s until implemented. Expiry/logout closes already-open SSE connections.

### Direct HTTPS deployment

Configure the owner privately **before** starting an externally reachable
listener. Use a valid certificate chain for the exact public hostname; clients
must trust its issuer. The key must be owner-only (0600 or stricter).
TLS files are regular files bounded to 1 MiB, and the leaf certificate must be
currently valid and match the configured origin. Minimum TLS version is 1.3.

```sh
./bin/piclib --server --library=/absolute/private/state \
  --listen=0.0.0.0:8443 --public-url=https://photos.example.test:8443 \
  --tls-cert=/absolute/fullchain.pem --tls-key=/absolute/privkey.pem \
  --allow-remote
```

Non-loopback binds require explicit `--allow-remote` on **each launch**;
confirmation cannot be persisted in JSON. The public origin must be canonical:
lowercase ASCII/punycode host, no trailing slash/dot, user info, query or fragment,
no explicit `:443`, and no leading-zero ports. Direct TLS ports must match.
Piclib does not obtain public-CA certificates or live-reload custom certificate
files; restart browser access after renewing a supplied certificate.

Saved settings may include
`"server":{"publicURL":"https://photos.example.test:8443","tlsCert":"/absolute/fullchain.pem","tlsKey":"/absolute/privkey.pem"}`.
CLI flags override these fields individually. Custom TLS paths and public
origins are configured at startup; the normal desktop UI uses automatic local
certificates rather than asking for these paths. Changing sharing settings is
refused while browser access is running.
Stopping/reconfiguring/restarting it leaves desktop and catalog state alive.
The desktop's Start confirmation authorizes non-loopback exposure for that
start; it is not permanent consent.

### HTTPS reverse proxy with a loopback-only backend

Terminate trusted HTTPS at a proxy and bind Piclib **only** to literal loopback:

```sh
./bin/piclib --server --library=/absolute/private/state \
  --listen=127.0.0.1:8080 --public-url=https://photos.example.test
```

Example Caddy configuration (DNS and certificate issuance must work):

```caddyfile
photos.example.test {
    reverse_proxy 127.0.0.1:8080 {
        header_up Host photos.example.test
        flush_interval -1
    }
}
```

Preserve the public Host and browser Origin; do not strip/replace Origin.
Proxy `/api/v1/events` without buffering or short read timeouts. Do not mount
under a subpath, rewrite cookie paths, or add permissive CORS.
Piclib validates its configured public authority/origin exactly and ignores
forwarded headers for authorization. Direct requests with the backend Host fail.
Even requests carrying the public Host still require owner authentication and
CSRF: proxy authentication is never a substitute. The backend must never be
published or forwarded to another machine. Private local pairing is disabled
on this deployment profile. The native desktop remains a separate private host.

### Production API contract

Authenticated `/api/v1/capabilities` advertises supported operations.
`GET /api/v1/library`, `GET /api/v1/library/photos?limit=60&cursor=...`, and
`GET /api/v1/library/photos/{id}` query real catalog metadata, never file paths.
Page limits are 1-200; pagination uses a signed, ten-minute, library-bound
seek cursor. Catalog changes return 409 `stale_cursor`; refresh from the first
page instead of silently skipping or duplicating records. Restart invalidates
cursors. `POST /api/v1/library/timezone` accepts
`{"expectedRevision":"1","zone":"Europe/Berlin"}`; a stale revision returns
409 `revision_conflict`. IDs are canonical Base32 strings and revisions are
decimal strings, preserving the full signed-64-bit range in JavaScript.
Errors contain `error`, stable `code`, and `requestId`, matching the response
request-ID header. JSON commands reject unknown/duplicate members and bodies
over 4096 bytes (8192 for password replacement, allowing both full-length
passwords with JSON escaping). General photo creation/import remains deferred;
reference scanning, browsing, pairing and protected media APIs are described
above.

`make generate` regenerates TypeScript DTO validators and the production
command/query client from Go definitions. Builds reject stale generated output;
runtime validators reject malformed DTO shapes without numeric ID coercion.

## Validation suites

| Command | What it establishes | Required environment |
| --- | --- | --- |
| `make check` | Go formatting, Svelte diagnostics, TypeScript, unit tests, vet, CGO-free executable build | Locked dependencies; no C compiler or display |
| `make test-catalog` | Catalog migrations/restart/backup/crash, ID invariants/concurrency/restoration, ownership/path constraints, provenance and date policies | macOS ARM64; no C compiler or display |
| `make test` | Go unit tests and actual Svelte component rendering tests | Locked dependencies; no display |
| `make test-native` | Actual CGO-free artifact, shared HTTP assets, same-executable server-only API/events, process lock and signal shutdown | Locked dependencies; no display |
| `make test-gui` | Actual desktop/combined Svelte rendering, shared browser state after hiding the native window, listener restart, explicit quit, and bind-error survival | Working graphical session |
| `make test-imaging` | Real Olympus embedded/sensor decode, orientation pixels, metadata, corruption/cancellation/recovery, complete native bundle, packaged CLI and executable mixed-tree reference scan/rename/restart/offline-cache/source-preservation gate | `make setup-native setup-fixtures`; macOS ARM64 |
| `make test-grid` | Actual rendered WebKit interactions, warm/scroll budgets, DOM and request bounds at 20k and 100k | `make setup-native setup-fixtures`; visible macOS ARM64 graphical session |
| `make test-apple` | Actual packaged closed-copy inspection, unsupported exit codes, no source/state changes and staging cleanup | Generated synthetic packages; no display or personal library |
| `make test-performance` | Named allocation/throughput benchmark for reading the embedded index | No display |

The native, GUI, and performance suites use separate Go build tags
(`integration`, `gui`, `performance`, `imaging`, `grid`, `apple`) in addition to `purego,production`, and
explicit Make targets. Unit-test
success does not certify these suites. Requested GUI checks **fail**, rather
than skip, if the binary/display is missing or the frontend fails to
acknowledge readiness. A process merely starting or exiting zero is not a
successful GUI test.

`--smoke-test` is harness-only and requires an explicit disposable `--library`.
It drives the rendered native client through browser Start, shared-service
probe, native Close/Keep, listener Stop/Start, and explicit Quit. The parent
test independently pairs a browser and probes the same service while the
native window is hidden. Native completion has a 35-second deadline; a
zero-exit process without all acknowledgements is not a pass. `--help` and
`--version` do not open a window or create library state.

The bootstrap benchmark is **not** a photo-grid performance claim. See the
separate prototype results above. Apple schema compatibility and production
release performance certification remain later gates.

## Safe test data

`internal/testutil` provides:

- `NewLibrary(t)`: isolated, private source/managed/state directories under
  `t.TempDir()`, cleaned automatically after the owning test.
- `Fixture(t, name)`: a read-only temporary copy of a manifest-listed
  synthetic fixture, checked against its recorded SHA-256 both when loaded
  and at test cleanup.
- `WritableFixture(t, name)`: a separate disposable copy for tests that
  deliberately mutate data. It never aliases the protected copy.
- `VerifySHA256`: explicit detection of fixture changes or missing files.

The embedded fixture manifest records provenance and integrity. Updating a
fixture means reviewing both its content and hash, not regenerating expected
hashes during a test. No personal photographs or proprietary Apple packages
are bundled. The shared `internal/fixturedata/manifest.json` pins three
real CC0 Olympus ORFs from raw.pixls.us (E-M5, C7070WZ and E-P3), with source-entry
provenance and hashes. `make setup-fixtures` explicitly fetches them into
ignored `.native-cache/fixtures`; `NativeFixture` protects temporary copies
and checks originals/copies again at cleanup. Neither ORFs nor their previews
ship in the app. Orientation-only RAW derivatives and synthetic JPEGs are
created solely in disposable test directories.

## Continuous integration

`.github/workflows/ci.yml` defines separate native-imaging,
build/unit/native/benchmark, and GUI-smoke jobs for **macOS 15 ARM64 only**.
Each job asserts the actual runner architecture. Actions are
pinned to immutable commit hashes, toolchains are explicit, dependencies
are restored from lockfiles, jobs have timeouts, and permissions are
read-only. CGO is disabled; GUI execution uses WindowServer. Missing native/display
prerequisites fail the relevant job instead of silently reducing coverage.
The native-imaging job also executes the real 20k/100k WebKit grid gate.
The build-and-test job executes the packaged synthetic Apple inspection gate.
No remote Phase 03 CI run is claimed until these changes are pushed and run.
Likewise, Phase 04 workflow configuration is not evidence of a remote pass.

Historical Ubuntu bootstrap CI used an exact-executable AppArmor `userns`
allowance so WebKit could create its bubblewrap sandbox, without disabling
that sandbox or changing global policy; see
[Ubuntu's user namespace guidance](https://discourse.ubuntu.com/t/ubuntu-24-04-lts-noble-numbat-release-notes/39890).
Those Linux jobs and all Intel jobs are now disabled, not silently counted
as coverage for new phases.

CI configuration is not evidence that a remote run passed. A release must
retain actual results from every required OS/architecture; local Apple
Silicon or emulated Linux results do not prove native Intel Mac support.

### Phase 00 validation record

The implementation was re-evaluated with these results on 2026-11-11:

| Environment/check | Result |
| --- | --- |
| macOS Apple Silicon, `make check test-native test-gui test-performance` | Passed, including actual rendered native frontend and `CGO_ENABLED=0` artifact inspection |
| Intel macOS artifact/tests under Rosetta, same targets with `GOARCH=amd64` | Passed; translated execution, not a native Intel/macOS 15 runner certification |
| Clean Ubuntu 24.04 x86-64 container, `make setup` then check/native/performance targets | Passed with CGO disabled and runtime-only GTK/WebKit packages |
| Ubuntu container GUI under D-Bus/Xvfb | Blocked: container policy denies WebKit/bubblewrap namespace creation; not counted as passed |
| Browser bootstrap at narrow viewport | Rendered top search, seven explicitly disabled view destinations, and accurate bootstrap scope |
| Missing native artifact / zero-exit fake GUI process | Correctly rejected; neither can create false-positive suite success |
| Protected fixture mutation in an isolated child test | Correctly fails the child test during cleanup; the parent verifies rejection |
| Workflow syntax/semantic checks | Passed YAML parsing and actionlint v1.7.12 |
| Production npm dependency audit | No reported vulnerabilities; development-only advisory below remains |
| Native GitHub CI: Ubuntu 24.04, macOS 15 Apple Silicon, macOS 15 Intel | All six jobs passed: build/unit/native/benchmark and real rendered-frontend GUI on each platform |

The [successful native CI run](https://github.com/otuschhoff/piclib/actions/runs/43103354756)
validated commit `3d73f5a64e0dd686f7859a01a38d7f6d5fc9a7d0` from clean checkouts
and closes the Phase 00 platform-verification gap. Its Linux GUI job uses the
exact-executable AppArmor namespace allowance described above; WebKit's
sandbox and system-wide namespace restrictions remain enabled. The earlier
container GUI limitation remains recorded, not misreported as a pass.
An additional isolated guest execution attempt was unavailable locally and
was cleaned up.

### Phase 01 validation record

Re-evaluated on 2026-11-11:

| Environment/check | Result |
| --- | --- |
| Local macOS Apple Silicon, check/native/GUI/performance | Passed; same CGO-free binary in desktop, server-only, and combined modes |
| Local Intel macOS artifact under Rosetta, native/GUI suites | Passed; translated execution, not native Intel hardware certification |
| Configuration and concurrent HTTP host race tests | Passed, five repetitions; only the race-instrumented test harness uses CGO, not production artifacts |
| Listener/session lifecycle stress tests | Passed, twenty repetitions after fixing incomplete-connection shutdown deadlines |
| Real browser at 375px | Pairing, shared probe, authenticated reload, no horizontal overflow, and no native controls verified |
| Negative boundary tests | Bootstrap replay/expiry, anonymous events, Host/Origin/CSRF, strict/oversized JSON, session transplantation, bind conflicts, second library process rejected |
| Dependency/workflow checks | Go module verification and actionlint passed; production npm audit reports no vulnerabilities |
| Native CI: macOS 15 Apple Silicon and Intel | Both build/unit/native/benchmark and real desktop/combined GUI jobs passed |
| Retained Ubuntu 24.04 regression CI | Build/unit/native/benchmark and GUI jobs passed; broader Linux delivery remains deferred |

Re-evaluation fixed shutdown deadlines for incomplete requests, unexpected
listener-failure reporting/cleanup, stale access files after crashes, ordered
frontend event handling, and distinct desktop-expiry/browser-pairing UX.
The [successful Phase 01 native CI run](https://github.com/otuschhoff/piclib/actions/runs/43107185750)
validated commit `0f4a52576a974351cf0b123a084509308df7601f` from clean checkouts:
all six jobs passed. This supplies independent native Apple Silicon/Intel
runner evidence beyond the local Rosetta checks. The Phase 01 macOS-first
exit gate is met; there are no outstanding findings in that scoped gate.

### Phase 02 validation record

Historical baseline re-evaluated on 2026-11-11, **macOS ARM64 only**.
This record predates both the go-exif adapter and libraw-go revisions:

| Environment/check | Result |
| --- | --- |
| Local Apple M1 Max, `make package-native check test-native test-gui test-imaging test-performance` | Passed; actual CGO-free host in desktop/server/combined modes, real WindowServer UI, packaged native tools |
| Real CC0 C7070WZ and E-P3 ORFs | Both identify correctly and produce nonblank embedded and full sensor derivatives; source/copy hashes remain unchanged |
| Orientation and fallback | JPEG orientations 1-8, real RAW orientation pixel comparison, active-area provenance, and small-preview sensor fallback pass |
| Failure isolation | Corrupt/truncated sources, stdout/stderr overflow, worker crash, timeout, RSS budget, queue cancellation, actual running sensor cancellation within one second, and recovery pass |
| Read-only packaged CLI | Default bundled-tool discovery, structured metadata, embedded/forced sensor output, no library initialization, new JPEG output and original overwrite rejection pass |
| SQLite | FTS5, foreign keys, WAL, 3000 ms timeout, committed uncheckpointed WAL backup with an active separate writer, snapshot integrity, overwrite rejection and cancelled-output cleanup pass |
| Focused race suite | Three repetitions of worker/nativebuild/storage/imaging pass; CGO is enabled only for the race harness, not production |
| Dependency/workflow checks | Go module verification, actionlint v1.7.12 and whitespace checks pass; production npm audit reports no vulnerabilities |
| Actual distributable | Host/worker/object are ARM64; worker links only system libc++ and libSystem; pinned source, relink inputs, and license notices present |
| Native GitHub Phase 02 CI, push and PR | All three ARM64-only jobs pass in both runs: native imaging/metadata/SQLite, build/unit/native/benchmark, and rendered desktop frontend |

Re-evaluation fixed shared-descriptor offset reuse between native tools,
the promoted `bytes.Buffer.ReadFrom` path bypassing output limits, active
overflow termination, and a recovery-test timeout too short for the race
runtime's exit delay. The active Phase 02 gate is complete; Intel/Linux
coverage is deferred. The real photo grid and catalog are not implemented.

The [branch run](https://github.com/otuschhoff/piclib/actions/runs/43116303470)
and [pull-request run](https://github.com/otuschhoff/piclib/actions/runs/43116347766)
validate Phase 02 commit `fb4a5c2d9dfb539181ecc0789c9252e7f91ab874`
on clean native macOS ARM64 runners. This supplies remote evidence beyond
the local acceptance results. See [PR #1](https://github.com/otuschhoff/piclib/pull/1)
for the baseline merge and checks on its final documentation update.

### Go EXIF adapter revision

The 2026-11-12 revision replaces ExifTool with go-exif and removes the
ExifTool distribution and Perl runtime requirement. Unit gates cover both
TIFF byte orders, ORF signatures, JPEG orientations 1-8, nested capture dates
and exact rationals, duplicate/conflicting/invalid orientation, malformed
offsets/segments, bounded values, missing EXIF, and unchanged descriptors
across rename. At that revision, the real imaging gate exercised
C7070WZ/E-P3 metadata and native LibRaw sensor/embedded derivatives, packaged CLI, metadata cancellation/deadline/
failure recovery, and absence of ExifTool from the bundle. Earlier remote
Phase 02 CI is historical evidence only, not validation of this revision.

Local macOS ARM64 validation passes: `make package-native check test-native
test-gui test-imaging`, three repeated race runs for metadata/imaging/
worker/nativebuild, module verification/tidy consistency, actionlint, and
the exact bundled MIT notice check. No new remote CI results are recorded
for this adapter revision.

### Historical pure-Go ORF worker revision

The initial 2026-11-12 migration removed native LibRaw production code and packaged
libraw-go `v0.0.0-20261112145508-48b2632c522e`. Go EXIF/raster paths remain
unchanged. Scan and derivative identities change, so previous native-backend
metadata/caches are not silently treated as results from the new decoder.

Local macOS ARM64 validation passes:

- `make check test-native test-imaging test-gui test-browsing test-grid test-apple`.
- Race checks for imaging, worker, nativebuild, runtimehost and scanning
  (CGO enabled only for the race harness).
- Real CC0 E-M5 metadata/embedded/sensor rendering, unknown embedded orientation,
  sensor rotation pixel comparison, preview-size fallback, truncation,
  active cancellation/recovery and unchanged originals.
- Explicit C7070WZ/E-P3 rejections, including durable precise scan failures.
- Running a copied binary alone without adjacent tools, rejecting the retired
  `--native-dir`, and inspecting without creating a catalog.
- Extracting the distributed application/library sources, replacing the Go
  module with that extracted library, rebuilding CGO-free and rendering the
  real E-M5 sensor image using only the rebuilt executable.
- Production native WebKit browsing, pairing, editing and organization previews.
  The new colour-chart grid dataset passes 20k/100k gates with warm p95
  34/33 ms, frame p95 18/18 ms and 42 mounted cells against a bound of 48.

No personal photographs were accessed. No new remote CI, Linux/Intel,
camera-wide or release-license certification is claimed.

### In-process context and budget revision

The follow-up pins libraw-go **v0.2.0**, passes context to `Open`, shares its
aggregate Budget across opening/decoding/rendering and closes every owned
handle at the correct lifetime boundary. Both libraw-go and go-exif now
execute directly in the main process. The former child dispatch, wire
protocol, process supervisor and RSS monitor are removed, not bypassed by
a fallback. Scan/cache identities change again for this pipeline.

The acceptance suite additionally exercises quota exhaustion, cleanup and
recovery across Open/DecodeRaw/Render, cancellation with live reservations,
queued cancellation, active source mutation, EXIF read/allocation budgets,
and rejection of retired decoder modes even with a valid source descriptor.
The previous subsection's subprocess isolation/RSS results are historical,
not guarantees of this in-process implementation.

macOS ARM64 validation passed: `make check test-native test-imaging test-gui
test-browsing test-grid test-apple`, plus affected imaging, metadata, packaging,
runtime and scanning race tests. Exact Open/DecodeRaw/Render quota failures
released every reservation, as did cancellation and source mutation; successful
retries confirmed recovery. A CGO-free executable rebuilt from the packaged
application archive and extracted v0.2.0 module source using a local replacement
successfully rendered the licensed E-M5 sensor fixture to a 1024x768 JPEG.
The 20k/100k native WebKit grid measured warm p95 34/33 ms, frame p95 18/17 ms,
and 42 cells against the 48-cell limit. Only synthetic/licensed public fixtures
were used; no personal photographs were accessed.

## Dependency advisory

At bootstrap, `npm audit` reports a low-severity `deepmerge` prototype-poisoning
advisory (GHSA-gcqx-w48m-w2h4) through the development-only Svelte Vite plugin,
with no fixed version available in its supported dependency graph. Build
configuration is repository-controlled; production does not run Vite or
process user-supplied configuration. Do not expose the dev server publicly.
Revisit the advisory when upgrading the plugin instead of forcing an
unsupported override or treating a failed audit as clean.
