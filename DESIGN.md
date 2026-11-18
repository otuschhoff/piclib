# Piclib design specification

Status: requirements and execution plan; implementation evidence is recorded per phase

Date: 2026-11-13

## 1. Product intent

Piclib is a local-first personal photo library built with Go and Wails v3.
It brings scattered collections into a searchable catalog, helps identify
redundancy, and optionally consolidates files into a predictable directory
structure without sacrificing originals.

The same application core and frontend run in:

- **Desktop mode:** a native Wails window with local folder access, operating
  system file dialogs, and native drag/drop.
- **Server mode:** a headless process serving the interface to a browser.
  Photos and the catalog reside on the server; clients can upload photos or
  browse folders explicitly made available by the administrator.
- **Combined mode:** the desktop window and authenticated browser access run
  together in the same process, sharing one catalog and job scheduler.

Distribute one mode-capable `piclib` executable per supported OS/architecture.
Choose desktop, server-only, or combined operation at runtime, with Linux
headless autodetection. Native libraries and helper tools may still accompany
the executable; "one binary" does not mean a statically linked dependency-free
package. Runtime headless compatibility is a milestone-0 release gate.

The experience should feel familiar to users of Apple Photos, Google Photos,
Lightroom, and digiKam: a photo-first grid, a clear sidebar, fast full-screen
viewing, and an optional information panel. Use familiar interaction patterns,
not copied branding, icons, or proprietary assets.

### Success criteria

1. A user can catalog existing folders without moving or changing any photo.
2. Olympus ORF and JPEG files can be viewed together and paired when they
   represent the same capture.
3. Exact copies, lower-resolution derivatives, and merely similar pictures
   are clearly distinguished.
4. The user can preview and approve a clean physical organization plan.
5. Albums, timeline, places, and people offer complementary views over the
   same photos without requiring additional file copies.
6. File writes, moves, and duplicate cleanup are explicit, recoverable, and
   auditable.
7. Desktop and browser users share the same library features, with honest
   differences in filesystem access and native integration.
8. Users can write searchable plain-text or Markdown comments on a photo or
   a particular version without modifying image pixels.
9. Users can retain multiple versions and group previously imported pictures
   as v1, v2, and later versions without losing files or annotations.
10. macOS ARM64 is the initial tested platform for desktop and server use;
    Intel macOS and Linux support are deferred product targets.
11. Every discovered/imported photo receives a durable compact ID, independent
    of its path. Managed filenames contain capture date, the full photo ID,
    and a readable description.
12. Aperture and Apple Photos library imports recover available catalog
    metadata and organization, not just files, with an explicit preservation
    and loss report.
13. Multiple named users can browse and edit one shared library concurrently
    in server-only or combined mode, with enforced roles, attributable changes,
    visible edit conflicts, and no competing catalog processes.
14. Remote users can connect using an owner-issued token or an explicitly
    approved desktop number-matching request. Browser sessions last 30 days
    by default, with configurable expiry and immediate revocation.
15. Selected managed photo subdirectories can synchronize pictures and
    approved metadata in both directions with a Google Drive directory.
    Conflicts and deletions require review; unmanaged sources stay untouched.
16. Google Photos Takeout media and JSON metadata can be imported with
    conservative association, provenance, repeat-import reconciliation, and
    an explicit preservation/loss report.
17. Settings shows logical-photo/file counts and cumulative byte sizes for
    tracked, managed, unmanaged, Drive-synchronized, and duplicate categories,
    with a consistent per-year breakdown and drill-down.
18. Users can discover any number of authorized unmanaged directories in
    place, see their metadata and duplicates together, and freely organize
    albums without changing source files or paths. Only an explicit import
    creates or reuses a verified copy in the managed directory.
19. Each photo can have any number of user-assigned tags, independently of
    albums and physical storage, with searchable, batch-editable assignments.
20. The trusted local application/operator can always see the entire catalog
    and administer picture visibility. Named remote users can be denied
    selected pictures, including their versions, representations and known
    exact copies, without changing source files. Search, counts, downloads and
    direct API requests must enforce the same restrictions. This is planned
    Phase 27 work, not an existing authorization guarantee.

### Proposed defaults and boundaries

- One library and one backend writer process, serving multiple named users
  and concurrent browser/desktop sessions. One bootstrap owner administers
  access; shared-user behavior is planned in phases 19-20, not claimed by
  existing single-owner implementation evidence.
- Build and accept features only on macOS ARM64 (Apple Silicon) for now.
  Intel macOS and Linux desktop/server/container support are deferred, not
  removed from the design. Windows is an optional later target, not a
  release prerequisite.
- SQLite is embedded. No external database, cloud account, or internet
  connection is required for basic use.
- Expected library size is 10,000-20,000 logical photos. Optimize for that
  workload; larger catalogs are a stretch-test case, not a reason to lengthen
  picture IDs or complicate the initial architecture.
- UTC is the default timezone for timeline grouping, managed directories,
  and filenames. Preserve original timestamps, offsets, and assumptions.
- AI is optional and local by default. Manual people labeling always works.
- One configured managed directory is the normal import/organization
  destination; any number of separately authorized unmanaged directories
  supply reference-only discoveries. Existing multi-root records remain
  compatible, but root kind is explicit and never inferred from filenames.
- Discovered unmanaged originals stay in place and unchanged. Albums, tags
  and catalog corrections do not grant filesystem write authority. Import
  defaults to copying/verifying into managed storage, never source retirement.
- These are design recommendations; dependency versions and native packaging
  are confirmed by the feasibility milestone before implementation.

### Non-goals for the first release

Full RAW development, destructive image editing, general-purpose cloud storage,
automatic deletion, public sharing links, video management, and simultaneous
independent backend writers to the same catalog are out of scope. Selected
managed-folder Google Drive synchronization is in scope; synchronizing the live
SQLite catalog or unmanaged source trees is not. Piclib can export
rendered RAW previews, but is not a replacement for a color-managed RAW editor.

## 2. Core concepts

The domain must not confuse a path, a file, and a photograph.

| Concept | Meaning |
| --- | --- |
| Library | Catalog, configured roots, preferences, and managed storage |
| Source root | Authorized existing folder to scan and reference; unmanaged discovery does not grant writes |
| Managed root | Destination where Piclib may create an organized collection |
| Photo | A logical picture with one or more versions, displayed as one item unless expanded |
| Photo version | An explicit edition such as v1 or v2, with stable identity and its own representations |
| Representation | An ORF, camera JPEG, or other format of a particular version |
| File instance | A particular file at a particular filesystem location |
| Content blob | Identity of a byte sequence, described by size and SHA-256 |
| Sidecar | Associated metadata such as an XMP file |
| Derivative | Rebuildable thumbnail, preview, or analysis image |
| Album | An ordered virtual collection of photos |
| Tag | A reusable flat label with many-to-many logical-photo assignments, independent of paths and albums |
| Comment | Plain-text or Markdown annotation scoped to a photo or one version |
| Person | A user-managed identity associated with confirmed face regions |
| Operation | A durable, reviewable job that may affect files or catalog state |
| Principal | A named library user with role, credentials, sessions, and audit identity |
| Sync selection | An approved managed subtree paired with a specific Drive folder ID |
| Sync baseline | Last mutually verified local/remote content and metadata revisions |

Two byte-identical copies are separate file instances pointing to the same
content blob. A RAW and its camera JPEG normally belong to the same version
as different representations, not exact duplicates or automatically v1/v2.
An edited edition can be v2 with its own JPEG/TIFF representations. A resized
JPEG may be a derivative relationship, not proof that its source can be
discarded or that a new version should be created automatically.

Photo, version, and representation IDs remain stable when files move or
metadata writes change their bytes. Blob identities do not: a successful
file modification creates a new blob association and retains the prior
revision in the operation history. A comment or metadata revision is not a
new picture version.

### 2.1 Durable, compact picture IDs

- Assign an ID when a photo is first committed to the catalog, including
  reference-only discovery; managed import is not a prerequisite.
- Allocate monotonically increasing positive integer IDs, starting at 1.
  Store them as SQLite signed 64-bit integers; expose them in lowercase
  Crockford Base32 using `0123456789abcdefghjkmnpqrstvwxyz`, without leading
  zeros, padding, a checksum, or a fixed width.
- IDs 1-31 take one character, 32-1,023 take two, and 1,024-32,767 take three.
  Photo 10,000 is `9rg`; photo 20,000 is `kh0`. Most IDs in the expected
  10,000-20,000-photo library therefore fit in **three characters**, not 26.
  Automatically grow the encoding as the counter increases: `z` -> `10`,
  `zz` -> `100`, `zzz` -> `1000`, and so on. Photo 32,768 receives `1000`;
  there is no three-character cap or manual migration. Only newly allocated
  IDs gain characters: existing IDs and filenames are never padded,
  renumbered, or renamed because the library grows. All API validation,
  filename parsing, search, exports, and UI controls accept variable-length
  IDs within the stored integer range.
- Base32 avoids ambiguous `i`, `l`, `o`, and `u`, punctuation, and
  case-dependent distinctions. These short tokens are safe on Windows,
  Linux, and macOS. Randomness, cryptographic strength, and globally unique
  filenames are not requirements.
- Use the **full ID**, never a shortened display prefix, in managed filenames,
  exports, relationships, and APIs. The token encodes allocation order, not
  capture order, date, path, description, or a content hash. Clients treat it
  as an opaque string, never as a JavaScript number.
- Allocate and persist IDs transactionally through SQLite, using
  `INTEGER PRIMARY KEY AUTOINCREMENT` or an equivalent durable high-water
  counter. Concurrent jobs cannot allocate the same ID. Publish only after
  commit, never recycle published IDs after deletion/grouping, and allow gaps.
  Preserve tombstones/aliases and counters in backups and recovery.
  Reject zero, leading-zero/noncanonical tokens, and integer overflow.
- Versions, representations, and file instances use independent per-entity
  counters with the same encoding, so assigning these does not consume photo
  numbers. Entity type determines the ID namespace. None is a content hash.
- Rename, relocation, description/date edits, metadata synchronization,
  rescanning, and restart retain the assigned identities. Grouping preserves
  retired photo IDs as durable aliases, never reuses them, and keeps existing
  filenames resolvable until an explicit reorganization is approved.

Short IDs are unique **within a library**, not across unrelated libraries.
Keep a library UUID in manifests and portable metadata, but not in normal
managed filenames. Restoring the same library preserves IDs and advances
counters past all restored/reconciled IDs before writes resume. Importing
another library allocates local IDs and records `(source-library UUID,
source ID) -> local ID` mappings; it must not confuse two unrelated `(9rg)`
filenames or alter the source library's identities. Surface those remappings
in the import preview. Predictable IDs are not access tokens; all API/media
access still requires authorization.

The catalog is the primary identity authority. Preserve IDs and relationships
in backups and portable manifests; optionally synchronize them to documented
XMP identifier/relationship fields when metadata writes are enabled. Do not
modify referenced originals merely to assign an ID.

Reconcile external renames using filesystem identity on the same volume
where reliable, supported by current file signatures/content verification.
Across volumes or after missed watcher events, a unique compatible full-hash
match to a missing instance can reconnect the existing representation.
Filesystem IDs/inodes are hints, not durable public IDs, and can be reused.
Multiple identical candidates require copy/rename review rather than
arbitrarily stealing a file's identity.

A matching path, filename ID token, or partial hash alone never proves
identity. Validate managed filename IDs against catalog/manifest/sidecar
relationships and content evidence. External copies retain separate
file-instance identities. A replacement at the same path must not silently
inherit the old picture's comments or versions.

For an external rename combined with a content edit and no trustworthy
remaining linkage, offer explicit relinking and keep the old photo missing;
do not invent certainty. With the catalog lost and all identifiers stripped,
identity recovery cannot be guaranteed. Explain that limit in recovery UX.

## 3. Main user workflows

### 3.1 First run

1. Create a library and choose catalog storage.
2. Choose the managed destination now or defer until the first import.
3. Add existing folders using **Discover in place**; copying is a separate
   explicit **Import into managed library** action, not a scan side effect.
4. Explain that scanning does not move, edit, or delete originals.
5. Start scanning; allow browsing as results arrive.
6. Offer duplicate review and organization only after the initial inventory.

Server setup additionally establishes the owner account and authorized server
roots. A first-run bootstrap secret is generated locally and is not exposed
through an unauthenticated remote setup page.

### 3.2 Scan existing folders

- Recursively discover supported images and related sidecars.
- Detect Apple library packages before ordinary recursion and offer the
  dedicated library importer. Do not silently flatten their originals,
  previews, thumbnails, and edits into unrelated duplicate photos.
- Phase 21 extends this to type-aware discovery under a mixed parent root:
  classify ordinary folders, Apple libraries and Google Photos Takeout
  collections at their boundaries. Once a collection type is established,
  descendants inherit that type; do not recursively switch importers inside
  it. Sibling branches outside the collection remain independently classified.
- Default to ignoring symlinks, application storage, and Piclib recovery/cache
  directories. Detect traversal loops if following symlinks is later enabled.
- Inventory paths before expensive processing. Extract metadata, quick
  previews, full hashes, and similarity features in resumable stages.
- Assign durable IDs to new catalog entries and reconcile renamed/moved
  instances before inserting replacements. A provisional discovery record
  retains its ID as hashing/metadata work finishes; confirmed existing
  identity is linked without losing already-published IDs or annotations.
- Show per-root availability, progress, unsupported files, unreadable files,
  and changed-during-read warnings.
- Never infer deletion from a disconnected drive or incomplete scan.
- A file is eligible to become "missing" only after a successful scan of its
  available root; preserve its catalog entry and memberships.
- Filesystem watchers improve responsiveness but are advisory. Periodic
  reconciliation remains authoritative.

#### Discovery versus managed import

- Sources/Folders lists the managed directory separately from all unmanaged
  discoveries, with root kind, availability, photo/file counts, known bytes,
  last successful scan and current scan errors. Users can add, pause, rescan,
  reconnect or remove a discovery through desktop and authorized server UI.
  Removing a discovery never deletes source files; offer retain-offline or
  explicitly forget-catalog-reference choices, warning about sole instances.
- A managed destination is not required for discovery. Scanning catalogs
  eligible formats, read-only metadata and associated sidecars in place,
  assigning stable IDs and building previews/hashes/indexes in application
  storage only. Unsupported/unreadable files remain visible in scan reports.
  Never create a sidecar, rename, move, rewrite or retire an unmanaged source.
- Detect duplicate/overlapping root registrations and managed/unmanaged
  nesting before scanning. Reject ambiguous ownership rather than count the
  same physical path twice or accidentally treat managed content as unmanaged.
  Existing overlapping configurations require explicit reconciliation;
  discovery must not silently reclassify files or acquire write authority.
- Unmanaged photos participate fully in grid, global search, timeline,
  albums, tags, comments, version review and duplicate discovery. These are
  catalog operations, not source-folder organization. Duplicate evidence is
  available before import, but cleanup/retirement applies only to approved
  managed instances; never to discovered originals.
- **Import into managed library** accepts one photo or an explicit selection
  of versions/representations/files, shows required bytes, duplicate reuse,
  metadata conflicts and target names, then uses verified durable copy jobs.
  Keep the original unmanaged instance and all existing photo IDs,
  annotations, memberships and provenance. Retrying must not allocate another
  logical photo or create extra copies for already committed import items.
- A fully verified byte-identical managed instance may be reused after review.
  Filename, partial hash or a lower-resolution match is insufficient. Reuse
  preserves distinct annotations and source relationships; it never silently
  groups unrelated logical photos. Missing/disconnected managed copies are
  not successful reuse candidates. Partial imports report each item honestly.
- Subsequent organization, metadata-file synchronization, Drive sync and
  approved duplicate cleanup operate on the managed copies only. Unmanaged
  external edits are detected and reviewed through rescan, never overwritten.
  Existing low-level write-grant support is not permission for discovery to
  mutate a source; Phase 18 audits and gates these older command surfaces.

### 3.3 Add photos explicitly

- Desktop: drop files/folders, use a file picker, or choose a source folder.
  A drop opens an import sheet rather than silently moving anything.
- Browser: drop or select files for upload. Folder upload is progressive
  enhancement where supported; ordinary multi-file upload always works.
- Browser clients cannot supply arbitrary local paths for server access.
  A separate server-folder picker is confined to configured roots.
- Discovery options: reference eligible server/desktop files in place, add to
  albums and apply catalog tags. Managed import is a separately labeled action
  with copy/reuse approval and optional destination organization.
- Browser uploads always enter server staging first, then managed storage;
  "reference browser files in place" is not offered.
- Show expected bytes and available destination space before copying.
- Exact duplicate imports offer **Reuse verified managed copy**, **Keep another
  managed copy**, or **Skip import**. Album assignment is independent; skipping
  leaves the unmanaged discovery intact and is explicitly reported.
- Read-only or disconnected originals remain catalogable and viewable through
  cached previews where available.
- Offer **Import Apple library** for Aperture and Photos packages, including
  library directories copied from a Mac to a Linux host.

### 3.4 Organize a collection

Choose a destination and naming policy, inspect a dry-run plan, then approve
the operation. The plan lists every copy/move, collision, sidecar action,
unresolved date, required bytes, and source deletion.

The first release defaults to **copy and verify** into managed storage.
An explicit **move after verification** is available for already-managed
instances only through the same recoverable operation engine. Discovering or
importing an unmanaged directory is never permission to move its originals.

### 3.5 Review redundancy

Present separate review queues for:

- Exact copies.
- Likely resized/recompressed versions.
- Suggested RAW/JPEG pairs.
- Similar photographs, such as a burst.

Comparison supports synchronized zoom, dimensions, format, file size,
metadata, source location, and a "best available" suggestion with reasons.
No category triggers automatic source deletion. Discovery computes and
displays duplicate evidence across managed and unmanaged roots; actionable
cleanup is restricted to managed instances after explicit approval.

### 3.6 Enrich and browse

Users can correct dates, add a location, name a person, set a rating, tag
photos, and create albums. Changes immediately affect the catalog. A visible
metadata status shows whether each change is catalog-only, written to a
sidecar, pending file synchronization, or in conflict.

#### Photo tags

Tags are flat many-to-many labels on logical photos: a photo may have zero,
one or any number of tags, and a tag may label any number of photos. No small
fixed per-photo tag-count limit is imposed; paginate large sets and bound
individual requests rather than silently truncating assignments. Albums and
tags never imply source movement or duplicate file creation.

Provide a searchable tag picker with create/apply/remove, visible removable
chips in the inspector, and bulk add/remove on an explicit stable-ID selection.
Mixed selections distinguish tags shared by all from tags on some photos;
adding/removing one tag preserves every other assignment. Show conflict/error
states and preserve unsaved input. Tag management supports rename and explicit
merge with impact preview; deleting a tag removes its assignments only, never
photos, files or album memberships. Record actor/revision and support
recoverable assignment/rename/merge/delete history using existing patterns.

Normalize labels by trimming whitespace, Unicode NFC and Unicode case folding
for lookup/uniqueness, preserving the chosen display spelling. Reject empty,
control-character or oversized labels with an explicit error; use a documented
256-byte UTF-8 normalized-label bound. Normalization collisions require reuse
or an explicit merge decision, never silent loss of labels/provenance.
No implicit hierarchy is inferred from slashes or other punctuation.

Reuse existing tag/keyword records, metadata authority and search projections,
not a second competing tag store. Keep extracted version/representation
keywords and their provenance; explicit logical-photo assignments are catalog
state and do not silently rewrite version-specific embedded values. Reconcile
legacy tags and imported keywords without losing scope or user overrides.
Tag changes update global search and filters immediately, survive restart,
grouping/undo and portable export/import, and appear in approved Drive metadata.
Use any/all/exclude tag filters with paginated suggestions and keyboard access.
Writing tags to XMP/JPEG remains a separately approved managed-file operation.

### 3.7 Write comments

- Add multiple comments to a photo, or select a specific version as the target.
- Choose **Plain text** or **Markdown** per comment. Provide an editor and a
  rendered preview; plain text is displayed literally.
- Support creating, editing, and deleting comments, with timestamps and an
  author label. Keep revision history and a recoverable deletion record.
- Save explicitly with a visible saved/error state; retain an unsaved draft
  on a failed request and warn before navigating away from it.
- Concurrent edits use expected revisions and show a conflict rather than
  silently replacing another browser session's change.
- Comments are distinct from the single caption/description metadata field.
  Store their original source, format, scope, and history in the catalog.
  Include them in backups, global search, and portable exports.
- Do not embed a conversation or Markdown source in EXIF automatically.
  Export comments as documented JSON plus optional `.txt`/`.md` files keyed
  by stable photo/version IDs. Copying a selected comment to an XMP
  description is a separate explicit action.
- Render Markdown with raw HTML disabled and sanitized output. Disallow
  scripts, unsafe URL schemes, embedded frames, and automatic remote image
  loading. External links require explicit user activation; comments must
  not cause hidden network requests or execute native commands.

### 3.8 Manage versions and group pictures later

- A new independent photo starts with v1. Users can import a file using
  **Add as version** or select already-cataloged pictures and choose
  **Group as versions** later.
- The grouping preview lets the user choose the retained photo identity,
  order editions, assign labels such as v1/v2 and optional titles such as
  "Original" or "Color corrected", and choose a preferred version.
- Each version has a stable compact ID and a unique sequential number within its
  photo. Reordering affects presentation, not stable IDs or existing vN
  labels. Removing v2 does not renumber v3 or reuse v2's number.
- Support comparing versions, changing the preferred display/export version,
  and detaching a version into an independent photo. File deletion is a
  separate operation; grouping and ungrouping never move, rewrite, or delete
  source files.
- Grouping existing multi-version photos preserves their versions and format
  representations. The preview resolves number collisions and distinguishes
  creating a version from pairing RAW/JPEG formats within the same version.
- Preserve album memberships, tags, comments, face regions, provenance, and
  source IDs. Show conflicting photo-level fields and annotation scopes in
  the preview; require explicit choices rather than discarding or overwriting
  values. Preserve original memberships and mappings for undo.
- Retired source photo IDs redirect to the retained photo. Undo/detach uses
  recorded mappings to restore identity and annotations, with conflict review
  if subsequent edits prevent a lossless reversal.
- Similarity can suggest version relationships, but only the user confirms
  grouping. A version relationship never authorizes duplicate cleanup.

### 3.9 Import legacy Aperture and Apple Photos libraries

Treat these as structured migration sources, not ordinary image folders.
The source application's catalog often contains information absent from EXIF.
Implement version-aware, read-only adapters for Aperture and Photos, with a
shared normalized import plan and provenance model.

#### Discovery and source selection

- Accept Aperture `.aplibrary` and migrated library packages and Photos
  `.photoslibrary` packages. Detect actual package/database signatures rather
  than trusting extensions; copied directories may have been renamed.
- Recognize related iPhoto-era/migrated structures where identified, but
  explicitly report whether their schema has a tested adapter. Do not claim
  complete iPhoto support merely because media folders are readable.
- Inspect version/schema information, SQLite catalogs, XML/binary property
  lists, sidecars, and resource relationships as appropriate to that library.
  Directory names such as `Masters`, `Originals`/`originals`, `Versions`, or
  preview/resource folders are discovery hints, not a universal schema.
- Display source type/version, library identity, expected asset counts,
  original availability, metadata coverage, and required import space.
- Support multiple source libraries with overlapping images. Source library
  identity plus source object ID determines migration identity; filenames and
  album names alone do not.

#### Source safety and platform behavior

- Never write into, repair, upgrade, reorganize, or delete from an Apple
  library. Copy into Piclib-managed storage by default. Reference-only
  cataloging is optional and warns that Apple may relocate/remove resources.
  In reference mode, physical organization and metadata writes into the
  package remain disabled.
- Prefer a closed library or consistent filesystem snapshot. Ask the user
  to quit Photos/Aperture before taking a package copy. Snapshot necessary
  databases into Piclib staging using a valid read-only SQLite backup path
  that accounts for WAL, or read a verified closed snapshot. Do not copy only
  a live main database file and ignore its WAL.
- Opening an adapter must not checkpoint or migrate a source database.
  Check resource signatures against the snapshot when copying media; if
  the package changes or consistency cannot be established, stop/retry with
  an actionable instruction, not a misleading complete import.
- Required offline parsing runs on both Linux and macOS using versioned
  Go adapters for SQLite/plist/resources, without launching Apple apps or
  requiring Python. Keep SQLite queries read-only and parameterized.
- On macOS, explain necessary filesystem/privacy permissions. An optional
  macOS-assisted export/download path can use permitted system integrations,
  but is not a dependency for importing an already-complete copied library
  on Linux.
- Prefer desktop/server-folder selection for packages. Browser imports may
  accept a complete staged folder/archive only when supported, preserving
  relative paths and validating completeness; do not assume dragging a
  Finder package uploads all of its contents.
- External referenced originals require explicit authorized-root mappings.
  Resolve old volume paths/aliases conservatively; never follow an embedded
  reference outside authorized roots or guess another file with the same
  basename. Show unresolved references and offer manual relinking.

#### Preservation mapping

Recover each item only where supported by the source schema, retaining the
raw value/source object reference when conversion is incomplete:

| Source information | Piclib mapping |
| --- | --- |
| Managed and referenced originals, original names/paths | Representations/file instances, verified source provenance |
| Aperture masters and versions; Photos original/edited relationships | One logical photo with explicit versions and format representations |
| Aperture projects/folders/albums; Photos folders/albums | Source-scoped album hierarchy, memberships, and recoverable ordering |
| Smart album rules and evaluated membership | Equivalent smart album only if semantics match; otherwise static membership plus preserved rule |
| Titles, captions/descriptions, keywords | Description/caption and tags, preserving original text and field identity |
| Explicit source notes/comments, where present | Plain-text comments with imported provenance; do not fabricate authors or dates |
| Ratings, favorites, flags, rejected/hidden states | Native compatible fields or source attributes; do not equate favorite with a star rating |
| Capture dates, source date corrections, timezone/offsets, import dates | Provenance-aware fields, effective UTC values, separate import timestamps |
| GPS, assigned locations, place labels | Coordinates and source place metadata, distinguishing manual/source/inferred values |
| People labels and face regions | People/face annotations with source confidence, review state, and geometry transform |
| Stacks, picks, burst relationships, RAW/JPEG pairing | Typed grouping/representation links; preserve distinctions from versions |
| Adjustment recipes, crops, rotation, resources without a native equivalent | Preserved source artifacts and loss-report entries |

Use source relationships before filename/perceptual guesses. Assign stable
local Piclib IDs and map every source asset/version to them. Do not collapse
multiple Aperture versions solely because they share one master. Do not
reinterpret every thumbnail or Photos derivative as a new version.

Show original and available edited renderings separately. Preserve edit
recipes, but do not promise Piclib can replay proprietary Apple adjustments.
Use a full-quality source/exported rendering when available. If only a
preview of an edited version survives, label it **Apple preview only** with
its actual dimensions/quality; never substitute it silently for an original.
Preserve such a preview as a non-rebuildable imported representation, not an
evictable Piclib cache entry. If no rendering exists, keep the source version
record with an unavailable-rendering status and preserve its recipe.

Preserve face names and source review semantics without claiming recognition
has been rerun. Transform regions only when orientation/crop coordinate
conventions are verified; otherwise retain source geometry for review.
Do not silently treat an Apple machine-generated suggestion as user-confirmed.

#### Availability and unsupported resources

- iCloud-optimized Photos libraries may lack full-resolution local originals.
  Report cloud-only/missing assets distinctly from unreadable/corrupt files.
  Piclib never assumes an Apple thumbnail is the full original.
- Offer a metadata-only placeholder and optional available preview for a
  missing original; retain source identity so a later download/reimport fills
  the existing photo rather than creating a duplicate.
- Explain how to download originals or export unmodified originals on a Mac
  before retrying. Any assisted download requires explicit user consent,
  available macOS facilities, and progress/failure reporting. Linux cannot
  rely on Apple Photos/iCloud APIs to fill missing resources.
- HEIC/other undecodable originals are still inventoried and may be copied
  byte-for-byte as archival representations, marked **Unsupported decoder**.
  Use available supported previews without losing the source file; do not
  silently convert or claim native decoding support.
- Preserve Live Photo still/motion associations and other companion files
  as linked source resources when available. Still images participate in the
  photo library; video playback/management remains out of scope initially.
  Report standalone videos and unsupported media instead of silently
  omitting them, with an option to archive their original bytes.
- Exclude trashed/recently deleted assets from normal import by default.
  Count them separately; recovery is an explicit option and never empties
  the source trash.

#### Review, repeat imports, and completeness

Before commit, show photos, originals, edited renderings, previews,
unavailable items, albums, keywords, people, and unsupported fields/resources.
Let users choose photo-only versus metadata-rich import, originals/edits,
referenced-root mappings, and explicit handling of hidden/rejected items.

Persist source-library and source-object mappings, source snapshot revision,
adapter version, and import checkpoints. Repeating an import is idempotent:
reuse assigned local IDs and memberships, fill missing originals, and detect
new source edits without duplicating comments or replacing Piclib user edits.
Deleting something in Apple is not permission to delete it from Piclib.
Source changes that conflict with local corrections open metadata review.
Exact byte reuse must preserve distinct source relationships and annotations.

Produce a saved, exportable migration report with counts and itemized
statuses: imported, linked/reused, metadata-only, preview-only, missing,
unsupported, skipped by choice, and failed. Keep metadata-field coverage and
unsupported proprietary artifacts in a preservation ledger with provenance.
Do not report "complete" when assets or required fields were silently skipped.
Unknown schemas stop metadata migration with an explicit explanation; users
may choose a separately labeled file-only salvage scan, never a success-shaped
automatic fallback.

### 3.10 Import Google Photos Takeout

Select an explicitly authorized extracted Takeout directory, or bounded
archive parts staged privately. Preview media, JSON associations, dates,
descriptions, coordinates, albums, ambiguous matches, unsupported items and
metadata-only records before choosing reference-only cataloging or verified
copy into managed storage. Parsing never writes to the Takeout source.

#### Type-aware discovery and inherited collection scope

A user may instead select one authorized parent containing ordinary photo
folders, Apple libraries and extracted Google Photos Takeout collections.
While walking ordinary folders, use bounded, format-specific evidence to
identify collection boundaries: existing Apple package/database detection,
and fixture-evidenced Google Photos layout and JSON/media signatures. Folder
names alone are hints, not sufficient proof. A generic Google Takeout wrapper
may contain other Google products; establish Google Photos scope only at the
evidenced Photos collection, not across the whole multi-product export.

At an established boundary, hand the subtree to that collection's inspector/
adapter with an inherited source-type context. An Aperture library's deeper
directories remain Aperture-owned; a Google Photos Takeout collection's deeper
directories remain Takeout-owned. Do not rerun cross-format classification or
dispatch another importer below that boundary, even if an internal name or
file resembles another format. The owning adapter interprets its own albums,
resources and internal nesting, or reports unsupported entries. Ordinary
sibling folders outside the boundary continue normal discovery and independent
classification. This avoids duplicate traversal, nested importer dispatch and
flattening thumbnails/resources into unrelated photos.

These are logical collection scopes inside an authorized filesystem root,
not new overlapping root registrations or additional filesystem authority.
Inherited type never bypasses descriptor-relative access, symlink/mount/package
safety, cancellation, depth/entry limits or parser resource budgets. If an
adapter cannot safely inspect an internal path, report it rather than falling
back to an ordinary image scan.

Persist boundary identity, detected type, detection evidence/version and source
namespace for preview, resume and repeat scans. Show classified collections
alongside ordinary folders in desktop/browser discovery, with independent
progress and supported/unsupported/ambiguous status. Weak or conflicting
evidence at a candidate boundary requires explicit review; do not silently
choose an adapter. Changed evidence invalidates the affected classification/
preview before further commit. Unsupported Apple/iPhoto variants remain
visible boundaries requiring review, not an implied Apple import capability.
Unavailable Apple adapters must not prevent supported Takeout or ordinary
sibling branches from being inspected and explicitly imported.

#### Takeout parsing and preservation

Use the normalized migration/provenance machinery from Phase 15, without
requiring Apple schema adapters. Support fixture-evidenced Takeout variants,
including supplemental JSON names, repeated exports, duplicate media in
album directories, Unicode, truncated names and filename suffixes. Match by
validated relative context, title and available corroborating evidence;
never strip a suffix and silently pick the first same-named picture.
Ambiguities remain unassigned with a review UI and saved report.

Preserve original JSON, parser version, source-relative path and field-level
provenance. Map description, photo-taken time, coordinates and album membership
only where evidenced; keep creation/upload time separate from capture time,
preserve timestamp precision/offset and distinguish absent GPS from valid
zero coordinates. Do not equate every directory with an album or infer that
every duplicate filename is the same source object. URLs are retained as
inert source attributes, never fetched. People labels without verified face
geometry remain source attributes, not fabricated confirmed face regions.

Where Takeout lacks stable asset IDs, persist a source namespace and explicit
association evidence; exact byte reuse must not discard distinct annotations.
Repeat imports reuse mappings, expose changed metadata versus local edits,
and report imported/reused/ambiguous/missing/unsupported/skipped/failed items.
Unknown JSON fields survive in the source artifact; unknown variants are
reported rather than silently treated as a successful metadata import.

### 3.11 Synchronize managed subdirectories with Google Drive

An owner connects a Google account, chooses a Drive folder and one or more
non-overlapping managed subdirectories, then reviews direction, payloads,
privacy exposure and the initial reconciliation plan. The target is ordinary
Google Drive storage, not the Google Photos API. Basic library use remains
offline and does not require Google credentials.

Two-way synchronization includes selected originals/representations, associated
sidecars, and a versioned portable metadata manifest for approved catalog-only
fields such as comments, version relationships and albums. Show precisely
which names, dates, locations and annotations leave the machine. Person/face
annotations need separate opt-in; biometric embeddings and keys are never
part of folder sync. Metadata not representable in XMP stays in the manifest;
do not expand JPEG/ORF write support to implement sync.

Remote additions/changes download into private staging, pass path, size,
format and integrity checks, then enter an import/metadata review before
journaled publication into the selected managed subtree. An incoming ORF is
preserved byte-for-byte, never rewritten. Remote manifest edits are untrusted
input, not authority to change permissions, run operations or overwrite local
metadata. Unmanaged files cannot be upload sources or download destinations.

Use the last verified common baseline to distinguish local-only changes,
remote-only changes and concurrent divergence, including metadata-field
conflicts. First sync has no baseline: do not infer deletion or ownership.
Show keep-local, keep-remote and keep-both choices with exact byte/metadata
impact. Remote missing files, moves outside the target, unavailable mounts,
permission failures and incomplete listings are not deletion permission.
Local or remote deletions need a separate explicit reviewed plan; prefer
local recovery and Drive trash, never unattended permanent deletion.

Show queued, transferring, awaiting review, verified in sync, conflicted,
offline, authorization-expired and failed states, with byte progress, retry,
pause and last verification time. Disconnecting stops/fences network jobs
without deleting either side. Sync is not a replacement for independent
backup: remote collaborators and account loss can affect the remote copy.

### 3.12 Share a library and inspect its state

The owner creates named viewer/editor users, issues scoped access tokens or
approves desktop connection requests, and can revoke a user/device at once.
Users browse concurrently; conflicting edits show current and proposed
values rather than last-writer-wins loss. A headless server supports the
same user/session administration through owner-authenticated UI or CLI;
it never waits indefinitely for a desktop approval dialog.

Settings is available in desktop and browser modes. Overview shows current
library totals and per-year storage/category summaries; owners additionally
manage users/sessions, server access, Drive selections and credentials.
Viewers can inspect authorized non-sensitive statistics but cannot enable
network access, modify roots or grant themselves write authority.

## 4. Architecture and deployment

### 4.1 Shared application

```text
Shared Svelte 5 + TypeScript frontend (React fallback after grid spike)
        |
        +-- typed application commands and queries
        +-- protected media/upload/export HTTP endpoints
        +-- progress and invalidation events
        |
Optional Wails desktop host       Piclib Go HTTP server
  native dialogs/drop              embedded UI / API / media / events
        |                          |
        +---- shared HTTP API -----+
                                   |
         Shared Go application services
           library / import / search / organization
           metadata / duplicates / people / jobs
                        |
               Domain and policy layer
                        |
       SQLite | filesystem | go-exif | libraw-go | optional AI
```

Initial frontend choice: Svelte 5, TypeScript, Vite, accessible component
primitives, a virtualized grid/list, and a query cache. Use a static frontend
served by Go; SvelteKit, server-side rendering, and a Node.js production
server are not required. Keep library state on the backend; the frontend
owns navigation, selection, and temporary editing state. Use original styling
with light/dark themes and restrained chrome.

Validate Svelte with an early photo-grid prototype before implementing the
broader interface. React with TypeScript/Vite is the fallback if the prototype
reveals unresolved framework/component limitations against the milestone-0
criteria. Keep API contracts, generated clients, and domain rules independent
of either framework, and prefer maintained framework-independent imaging,
Markdown, and map libraries where practical. Do not build a generic UI
abstraction layer or maintain two production frontends.

The Go domain layer must not import native window APIs or require Wails for
unit tests. Desktop-specific operations sit behind a small host-capabilities
adapter. Domain logic is not duplicated between modes. The desktop webview
and browser use the same typed HTTP API; Wails bindings are limited to
desktop-only host capabilities.

### 4.2 Single executable, runtime modes, and Wails integration

Wails v3's documented built-in server mode uses a compile-time `server` build
tag. It does not by itself provide a runtime desktop/server switch or
simultaneous native windows and its headless server implementation. Therefore
Piclib uses its own `net/http` server instead of depending on that build tag
for the primary distribution.

- Embed one frontend asset bundle and expose a versioned, typed API for
  commands/queries, media, upload, export, and progress/invalidation events.
  Generate the TypeScript API client from the backend API contract.
- Resolve startup mode before creating a Wails application, initializing
  GTK/AppKit/WebKit, opening a window, or invoking native dialog APIs.
- Server-only mode starts the application services and HTTP server without
  initializing the Wails GUI. Desktop mode additionally initializes Wails on
  its required OS thread and loads the shared frontend into its webview.
- Desktop uses a loopback-only listener on an OS-assigned port, with an
  authenticated, short-lived bootstrap exchange for its webview session.
  Never place reusable credentials in URLs, logs, or embedded frontend code.
  Validate Host and Origin; do not rely on loopback alone for trust.
- An optional browser-access listener serves the same application handlers,
  using independent owner sessions. It can start/stop without restarting
  the catalog or desktop UI. Do not expose the desktop bootstrap mechanism
  or native host bindings through that listener.
- Isolate native dialogs, menus, reveal-in-folder, and filesystem drag/drop
  behind feature detection. Browser mode must never call unavailable native
  APIs.
- Treat events as change notifications, not the sole record of state.
  Clients requery jobs and library revisions after reconnecting.
- Both listeners share one service container, writer lock, scheduler, and
  authenticated event hub. Starting browser access never opens a second
  SQLite writer process.
- The unified executable can still link GUI libraries even in server-only
  mode. On Linux this may require installing WebKitGTK/GTK libraries, but
  must not require a running X11/Wayland display server. A small dependency
  footprint is not guaranteed by the one-binary requirement.

Pin a tested Wails v3 release or commit. Milestone 0 must prove that imported
native libraries do not require a display before mode selection and that the
webview can use the protected shared HTTP origin with native integration.
Do not present the runtime switch as verified before these tests pass. If a
pinned version performs unavoidable eager GUI initialization, resolve that
integration or explicitly revisit the one-binary requirement; a separately
compiled server is not an equivalent implementation of this requirement.

#### Startup controls

```text
piclib                                  # auto: desktop when a GUI is available
piclib --server                         # alias for --mode=server
piclib --mode=desktop                    # require a desktop session
piclib --mode=desktop --serve            # desktop plus browser access
piclib --server --listen=127.0.0.1:8080   # explicit server-only listener
```

`--mode=auto|desktop|server` defaults to `auto`. `--serve` requests browser
access alongside the desktop; when auto resolves to server-only it starts
only the server listener. `--server` conflicts with an explicit non-server
mode. Reject contradictory flags and malformed listen addresses with clear
CLI errors. Also support `--library` and `--config`.

Explicit CLI values override saved configuration, which overrides defaults.
The browser-access listener defaults to loopback port 8080; a bind failure
reports the address and exits nonzero in server-only mode. In combined mode
it reports a visible server-start error while preserving the desktop session.
Do not silently choose another browser port or broaden the bind address.

#### Linux headless autodetection

| Requested mode / environment | Behavior |
| --- | --- |
| Explicit server | Start server only, regardless of display variables |
| Explicit desktop | Attempt GUI startup; fail clearly if unavailable |
| Auto, both `DISPLAY` and `WAYLAND_DISPLAY` empty/unset | Start server only before GUI initialization |
| Auto, either display variable set | Attempt desktop startup |

Do not use missing `DISPLAY` alone: native Wayland sessions may only set
`WAYLAND_DISPLAY`. Environment variables are hints, not proof that a display
is reachable. If a configured display is stale or inaccessible, report the
GUI failure and suggest `--server`; do not turn an unexpected GUI crash into
a silently running service.

Automatic headless startup reports the chosen mode and URL and binds only to
loopback unless browser exposure was explicitly requested by CLI or a
headless-specific server configuration. It never inherits a broad desktop
listener setting accidentally. Do not open a browser automatically when
headless; setup/authentication requirements still apply.

On macOS, ignore Linux display-variable heuristics. Auto normally opens the
desktop; LaunchDaemon/SSH deployments use explicit `--server`.

#### Desktop server controls and lifecycle

- Settings provides **Browser access / Server** with Start/Stop, listen
  address, authentication/TLS status, URL, and active connections.
- Starting browser access from the desktop requires explicit confirmation
  before a non-loopback bind; changing bind/TLS settings restarts only that
  listener. The current running/error state is visible in the main UI.
- Stopping browser access closes its active event connections and sessions
  and rejects new requests without interrupting desktop jobs or its local
  transport. In-flight mutations finish or checkpoint safely.
- With browser access active, closing the last desktop window offers
  **Keep server running** or **Quit everything**. Keep-running behavior must
  be tested on both desktop platforms; the process and catalog remain alive.
  Explicit Quit and server `SIGINT`/`SIGTERM` initiate graceful shutdown.
- Starting a second process for the same library fails clearly or attaches
  through an explicitly supported existing-instance mechanism; it never
  silently opens another catalog writer.

### 4.3 Server access boundary

Server mode is private by default, not an automatically public photo site.

- Bind to loopback by default. Remote use requires explicit configuration and
  HTTPS, directly or through a documented reverse proxy.
- Serve frontend and backend on one origin.
- Require authenticated principal access for remote use, including media,
  downloads, uploads, events, and every application API invocation.
- Use an established Go authentication/session implementation, Argon2id
  password hashing, and secure, HTTP-only, same-site session cookies.
- Verify origins and CSRF protection for state-changing HTTP calls.
  Enforce WebSocket origin checks, session expiry, and logout revocation.
- Never assume Wails' origin checks or a loopback bind provide authentication.
- Do not allow direct network access to an unprotected backend listener when
  authentication is supplied by a proxy.
- Health endpoints disclose no library details. Logs omit credentials and
  image/face payloads.
- The feasibility spike must prove that authentication and authorization cover
  every API, media, upload, and event route, including connection lifetime
  and both listeners. Native Wails bindings must remain desktop-only.
  Incomplete coverage is a remote-release blocker; do not expose an
  unprotected runtime endpoint as a workaround.

The existing single-owner implementation is a migration starting point, not
proof of multi-user authorization. A browser window ID is not a user identity.
Phase 19 introduces explicit principals and event authorization before
Phase 20 exposes additional remote enrollment mechanisms.

#### Shared-user authorization and concurrency

- Start with one shared library, not separate private libraries: **owner**
  administers access, roots, credentials, sync and recovery; **editor** can
  browse, annotate and submit permitted import/organization jobs; **viewer**
  can browse/search and download authorized media but cannot mutate state.
  Per-photo visibility is not implemented by phases 19-20; do not imply private
  albums or picture restrictions already exist. Planned Phase 27 adds the
  picture policy below and reserves privacy-sensitive administration to the
  trusted local operator. Root read/write grants remain an additional
  capability boundary, not something a role or picture policy bypasses.
- Every API/media/upload/event/download route authorizes the principal and
  current role. Jobs retain initiating actor and required capabilities;
  revocation or role reduction fences queued and running work at safe
  checkpoints. Background sync also requires its still-approved owner policy
  and root grants, not an expired browser session.
- Attribute edits, comments, approvals, jobs and recovery decisions to stable
  principals. Migrate existing owner-authored records without invented authors.
  Keep per-user UI preferences separate from shared library settings.
- Use expected revisions/compare-and-swap for mutable records, transactions
  for multi-record invariants and existing per-file operation exclusion.
  A stale change returns an explicit conflict and preserves user input.
  Duplicate submissions use actor-scoped idempotency keys; separate users'
  approvals or preview tokens cannot be transplanted.
- Serialize short writes through the existing catalog writer gate; do not
  hold it during network transfer or user approval. Bound per-user upload,
  request and job admission so one client cannot starve others. Use ordered,
  revisioned events with reconnect/resync; permission changes close or filter
  existing streams immediately. Never broadcast tokens or pairing challenges.
- Keep the single-process library lock. Multiple authenticated clients do
  not mean multiple processes may write the same SQLite file.

#### Planned picture visibility security (Phase 27)

**Status: design only; not implemented.** This extends the shared library,
not separate user libraries or filesystem permissions. The user confirmed
that implicit administration belongs to the trusted desktop/local operator,
not arbitrary localhost browser requests, and that hiding a picture must also
hide known exact duplicates from the named remote user.

**Identity and trust**

- A trusted desktop session established through the existing private bootstrap
  has a server-established `localAdmin` capability. An explicitly authenticated
  local operator can also administer the library through a local-only control
  path; server-only deployments must offer exclusive-lock operator CLI
  commands when the server is stopped. Never open a second catalog writer.
  Local administration does not depend on a named remote account, and picture
  denies cannot hide photos from it.
- Do not derive `localAdmin` from `localhost`, a loopback peer address, Host,
  Origin, forwarded headers, a client-supplied flag, or the remote `owner` role.
  Browser-access sessions remain remote principals even on the same machine;
  a reverse proxy forwarding remote users to loopback cannot elevate them.
  Desktop bootstrap credentials/native bindings must not become remotely
  usable. The bypass applies only to picture visibility, never to OS file
  availability, root grants, source immutability or write consent.
- Reuse existing immutable principal IDs and named remote accounts. Provide a
  readable display name alongside the unique login name; selectors show both
  when necessary. The local operator can choose “Hide from Alice (alice)”,
  but the stored rule targets Alice's immutable principal ID, not editable
  text, a cookie, token, device, IP address or username supplied by the client.
- Renaming a user preserves all denies. Reject unknown/ambiguous name
  references before changing policy. Keep deleted identities and deny history
  as tombstones; do not recycle their login names or transplant rules to a
  different principal by matching text. All credentials/devices of one
  principal share its current visibility, including API tokens.

**Policy, versions and exact copies**

- Start with an explicit deny list per logical photo and remote principal.
  Authenticated remote users otherwise see the existing shared library,
  subject to their roles, root grants and verification requirements below.
  A deny takes precedence; there is no remote-user override or allow rule in
  this phase. Even a browser `owner` cannot bypass picture denies.
- A deny covers the logical photo, all versions, RAW/JPEG representations,
  physical locations, comments, metadata, faces, sidecars, previews and
  downloads. Resolve aliases and child IDs to that photo before authorizing
  them. Album placement, filenames and subsequent edits never remove a deny.
- Extend effective denial through the transitive closure of confirmed full
  SHA-256/size blob equality between photos: if any representation of a denied
  photo is an exact copy in another photo, that photo and all its versions
  are also denied to that principal. Never use perceptual similarity, names,
  partial hashes or face matches as equality evidence. Preview the resulting
  affected-photo set to the local operator; retain explicit rules separately
  from this rebuildable effective closure.
- New exact-copy evidence must update effective visibility atomically with
  catalog publication, before the new photo/representation is remotely
  readable. For principals with denies, unverified photos/representations
  whose equality cannot yet be classified remain unavailable remotely.
  Incomplete legacy or denied-source fingerprints require an explicit bounded
  local verification/backfill workflow; while comparison evidence is
  incomplete, quarantine uncertain candidates rather than expose possible
  exact copies. Offline/unreadable evidence never becomes an assumed
  non-match. This may conservatively hide additional photos until verified.
  Opening Settings does not start hashing or silently grant source access.
- Grouping unions restrictions from every source photo/alias. Detach/split
  preserves restrictions on every resulting photo; undo restores provenance
  without discarding denies added since grouping. Exact-copy relationships
  remain effective across rename, reimport and metadata edits. Any visibility
  widening requires a local preview and explicit approval, not an incidental
  grouping, undo, user rename or reconstruction of the derived index.
- The local-only photo inspector offers “Visibility / Hide from”, named-user
  selection, explicit/effective reasons and an exact-copy impact preview.
  Support bounded multi-photo changes, expected revisions and explicit
  confirmation. A remote user cannot read or edit the deny list, denied-user
  names or the local operator's hidden-photo counts.

**Enforcement and non-disclosure**

- Evaluate current principal, role, root grants and picture visibility in a
  shared backend authorization/query boundary. Apply filtering before
  pagination, totals, grouping or ranking; filtering an already generated
  page in JavaScript is insufficient. SQL predicates must be parameterized.
  Authorization/closure failures return explicit service errors, never an
  unrestricted response or a success-shaped empty library.
- Cover every read and mutation path, not just Grid: search/autocomplete,
  albums and membership/order, Timeline, Map, People/faces, tags, versions,
  aliases, comments, duplicate candidates and comparisons, metadata/source
  evidence, thumbnails, previews, originals, range/conditional downloads,
  sidecars, exports, jobs/items, reports, statistics and notifications.
  Related-resource IDs must not disclose an inaccessible photo.
  Aggregate counts, byte totals, facets, year buckets and duplicate groups
  describe only the authorized view; do not reuse global cached statistics
  as a remote response. Suppress entities linked only to hidden photos.
- Return the same ordinary not-found response for inaccessible and nonexistent
  photo/child IDs, without filenames, hashes, EXIF, coordinates, person names,
  deny reasons or “N hidden items”. Bulk commands containing an inaccessible
  ID reject the entire batch without confirming which supplied IDs exist.
  A visible album's deliberately written free text is not automatically
  scrubbed; explain that operators must not describe hidden content in
  separately visible annotations.
- Privacy/user provisioning, identity renaming/deletion, role assignment,
  cross-user credential issuance, full catalog backups, unfiltered audit/
  recovery reports, arbitrary-root/path inspection and provider credentials/
  full-library sync administration require local administration. Otherwise a
  restricted remote `owner` could remove its deny, create/impersonate a new
  unrestricted identity or download the catalog through an admin route.
  Keep safe self-service password/logout/device actions. Existing remote-owner
  administrative UX/API changes are intentional and must be documented;
  routes not yet capable of safe projection stay explicitly local-only.
- Bind cursors, response caches, selection/preview tokens and downloads to the
  principal and current visibility revision. Use opaque remote revision
  tokens rather than exposing global hidden-photo activity through counters.
  Shared image bytes may be cached internally, but every delivery reauthorizes;
  another user's URL, ETag, cached response or bearer token cannot bypass
  policy. Remote private responses must not enter a shared/public HTTP cache.
- Committed policy changes invalidate affected sessions' view/cursor/preview
  state immediately. Filter or close affected event streams and reauthorize
  queued/running jobs and export streams at safe checkpoints. Cancel stale
  approvals and prevent subsequent items/chunks from disclosing denied data.
  Clients remove newly denied photos, selections and viewer contents instead
  of retaining them under the non-blanking refresh behavior.
  Bytes already downloaded or captured cannot be recalled; these rules govern
  subsequent Piclib access, not copies outside Piclib or external Drive shares.
- Keep rules, attribution and revisions in the catalog, never in photo EXIF,
  sidecars or synced manifests. Local backups preserve authoritative denies,
  stable principals and grouping provenance; restored remote credentials stay
  disabled under the existing restore policy. Rebuild effective closure and
  verify enforcement before re-enabling remote access. Legacy migrations
  preserve existing visibility until explicit denies are configured, without
  claiming enforcement before every required route is covered.

#### Simple remote authentication and session lifetime

- Preserve existing owner authentication. Add high-entropy owner-issued
  tokens bound to a named principal, role ceiling, expiry and device label.
  Store only verifier hashes; show the token once and allow rotation/revocation.
  Enter it over HTTPS in a POST exchange for an opaque browser session, never
  a URL, query string, log entry or long-lived local-storage credential.
  Explicit API bearer use receives the same authorization and expiry checks.
- In combined mode an unauthenticated browser may request connection. Create
  a short-lived, high-entropy request bound to that browser's nonce and public
  origin. The browser shows three distinct randomized numbers; the trusted
  desktop prompt shows the correct number, requested identity/role and request
  context. The owner must explicitly approve that pending request, and the
  browser must select the matching number before a session is issued.
  The owner binds approval to a named principal and permitted role; browser
  supplied names are unverified labels, never account or role assignments.
  This is human-assisted number matching, not a three-choice password.
- Challenges expire after two minutes, are single-use, allow one answer and
  have bounded pending queues and per-client/global rate limits. Reject,
  wrong answer, expiry, listener stop or owner cancellation consumes the
  request. Never send the correct number to the browser as a hidden field
  or API answer. Explain unsolicited-prompt/phishing risks; no automatic
  approval, automatic role elevation or recovery through number guessing.
- Default remote session absolute lifetime is **30 days** from issuance.
  Owner configuration accepts 1 hour through 90 days; show exact expiry and
  do not silently slide it on activity. Cookies use Secure, HttpOnly,
  SameSite and narrow host/path scope with matching server-side expiry.
  CSRF/origin protection remains mandatory for cookie-authenticated writes.
  A shorter configured maximum caps existing sessions too.
- Persist revocable server-side session records with protected signing
  material so ordinary restarts can preserve unexpired remote sessions.
  This is an intentional change from the current restart-invalidated browser
  credentials; native bootstrap sessions remain separate and short-lived.
  Logout, token/user revocation and listener stop invalidate affected sessions
  immediately. Never revive sessions by restoring a library backup.
- Owner settings lists users, roles, devices, issuance/expiry, last activity
  and explicit revoke actions, without exposing secrets. Server-only mode
  supports owner-issued tokens without a GUI; unavailable desktop approval
  returns a clear alternative instead of weakening authentication.

### 4.4 Backend layout

Suggested implementation boundaries, not a requirement to create every
package immediately:

```text
cmd/piclib/                 Mode selection, process lifecycle, optional Wails host
internal/app/              Commands, queries, DTOs, authorization
internal/server/           Shared HTTP API, assets, sessions, events, listeners
internal/library/          Photo, representation, album, search rules
internal/catalog/          SQLite repositories and migrations
internal/jobs/             Persistent scheduling and cancellation
internal/storage/          Roots, staging, organization, recovery
internal/metadata/         In-process bounded go-exif reader, provenance, future writes
internal/importers/apple/  Aperture/Photos adapters and normalized migration plans
internal/imaging/          In-process context/budget-aware libraw-go preview adapter
internal/similarity/       Exact and perceptual matching
internal/people/           Face regions, suggestions, identity management
frontend/                  Shared web interface
```

Start with one backend process and a durable job queue, not microservices.
Run libraw-go and Go EXIF actions directly in that process with borrowed
read-only descriptors, bounded concurrency, contexts and explicit quotas.
They do not spawn decoder children or require Perl. Optional future native
codecs/inference may use isolated workers when their adapter requires it;
that is not a fallback for the in-process ORF/EXIF implementation.

Reference scans use `github.com/otuschhoff/cwalk` to schedule directory branches
through a descriptor-relative filesystem adapter, never unguarded pathname
walking. Symlink, mount, offline-file, private-directory and collection-boundary
exclusions and complete-inventory change checks apply to every branch.
An owner-only **Settings -> Performance** library setting selects 1-128 scan
workers (default 4), persisted with optimistic concurrency control and shared
by desktop and server modes. Each executing scan snapshots the setting.
Bounded pools also parallelize full-file hashes, image-header/EXIF extraction
and missing-file probes; flat source directories still benefit from concurrent
per-file processing. Traversal feeds per-file processing immediately through an
unbuffered, backpressured handoff; one coordinator owns discovery and extraction
checkpoint writes, and retains at most one waiting discovery in addition to
the bounded active readers. Completed hashes and metadata remain staged and
durable even while crawling continues. Cancellation joins both traversal and
readers; retries stay bounded and unchanged ready checkpoints survive a new
inventory epoch. Late path-comparison collisions invalidate both discoveries
without allowing in-flight extraction to overwrite the failure.
Only a fully successful crawl, collection-boundary checks and directory
validation allow missing-file reconciliation and photo publication; early
reads never make a partial inventory authoritative. Identity reconciliation,
RAW/JPEG pairing and catalog commits remain ordered to preserve graph semantics
and SQLite writer backpressure. Metadata inspection has separate admission from
full pixel rendering, which retains its existing shared RAW memory budget.
Metadata admission permits the full 128-reader setting without expanding
the independently configured pixel-rendering pool or the shared RAW memory budget. Upgrading an
existing catalog expands the settings constraint while preserving its worker
selection and revision.

Thumbnail performance has independent owner-managed, revisioned library
settings: 64 concurrent fetch tasks per browsing window and 16 shared generation
workers by default, both adjustable from 1 to 128. Clients load the saved policy
before requesting thumbnails; authenticated readers may read this non-sensitive
policy but only owners may change it. Desktop and browser listeners share the
same generation gate. New revisions resize it live: raising wakes waiters,
lowering drains already admitted work without aborting it, and older request
snapshots cannot restore an obsolete limit. Cached derivatives bypass generation;
same-key misses coalesce before acquiring a generation worker. An owned, cancellable
background warmer walks eligible catalog observations in keyset pages of 256,
comparing current source/recipe revisions without reading full extraction metadata.
It fills missing grid thumbnails, including existing catalogs and newly imported
files; viewer previews remain demand-only. Use the configured generation ceiling
only after two seconds without interactive requests and while no catalog job runs.
Polling/status reads and SSE streams do not count as foreground activity.
Background renders acquire spare slots without queuing; visible waiters retain
priority and can join an already admitted render. A foreground caller joining a
deferred background flight retries internally. Do not cancel admitted renders on
new demand. Background decoder-slot and pixel-memory acquisitions are nonblocking
as well, preventing an inner RAW/memory queue from defeating foreground priority.
Retry resource-deferred entries within the current page with a bounded delay.
Repeat passes after 30 seconds, retry offline/failing sources, log
failures, and cancel/join the warmer before closing the catalog. Cache publication
does not emit whole-library UI invalidations.
HTTP/1 browser connection limits may reduce actual network transfer concurrency.

The production browser prefetches thumbnails one viewport beyond the fixed
two-row mounted overscan on both sides. Order visible rows before overscan,
then nearest adjacent photos with a 2:1 bias toward the scroll direction
(balanced while stationary). Clamp to catalog bounds and the remaining 240-URL
cache budget; do not mount additional cells. Prefetch indexed catalog pages
across window boundaries under the existing two-request/six-page bounds.
Foreground page requests can cancel speculative page reads, and retained-window
refreshes wait only for required pages, not speculative neighbors. Thumbnail
prefetches wait for foreground image requests to settle, use low browser fetch
priority and at most one quarter of configured
fetch concurrency (minimum one). Visible requests can reclaim speculative slots,
while promotion of an already active prefetch does not abort or duplicate it.
Keep normal source/revision/grant invalidation and object-URL revocation for the
whole shared cache. Retry a failed speculative image once on foreground promotion.

Raster pixels, orientation and scaling use a dimension-weighted, cancellable
1 GiB working-reservation budget in addition to the worker ceiling. The 256 MiB
shared RAW accounting budget remains unchanged. RAW extraction/JPEG decoding
is serialized until extraction releases its buffers, after which embedded
preview orientation/scaling may overlap. Sensor-rendered pixels retain RAW
admission until their owner closes. Buffer reservations are not a process RSS
limit. Source revisions/authority are still checked before and after rendering,
and waiting work is canceled with its request. Cache inserts and access-time
updates have their own four-write admission, preventing a completion burst
from overflowing the normal catalog writer queue. Backend cache size and original
file safety policy do not change.
After the inventory is validated, absent-file reconciliation uses keyset pages
of at most 100 file IDs, including affected view/index refreshes in each page's
transaction. The catalog is released and progress is notified between pages;
source availability, grant revision, current epoch and running-job authority
are rechecked before each page. Completed pages remain valid checkpoints if a
later page is cancelled or the source becomes unavailable. No missing-file
page is permitted before validation, and scan size does not extend the normal
five-second catalog transaction budget.
Strong-identity reconciliation drives indexed volume/inode/birth lookups from
ready entries, not repeated whole-inventory scans for each cataloged file.
Candidate selection and move application remain one atomic transaction so
path swaps and cycles cannot split across commits. Identity uniqueness,
destination occupancy, grant revision and destination signatures remain
mandatory checks.
On supported local macOS filesystems, probe the volume UUID from an open
descriptor and retain it in root bindings and file signatures. At catalog
startup, refresh a temporary device number only when the known UUID, root
directory inode and case policy match. Enroll a legacy root UUID only while
its complete previous device/inode binding matches. Keep strict live mount
checks during operations; remounts during a session require reopening and
rescanning. Different known volumes must never inherit file identity, even
when device/inode numbers coincide.

Legacy file observations without a UUID retain strict device comparisons.
Offer an explicit owner-only, authorization-revision-bound repair scan for
registered sources, independently of recent-history visibility or review
counts. Provide a direct, focused repair view with one explicit source chooser,
keyboard focus and visible confirmation; never expand all source repair forms
in a long intake panel. Separate Add photos, Sources and Activity in primary
navigation, keep advanced configuration behind explicit disclosures, and show
accepted job progress near the initiating workflow. Explain unavailable-source
blockers without hiding recovery controls. Force full hashing and repair only device-only differences
at the same path with equal inode, nonzero birth, size, modification/change
timestamps, mode and full SHA-256. Preserve file/photo IDs, annotations and
album membership through the normal atomic publication path. Never write
originals, adopt a known different volume, resurrect deleted photos or bypass
inventory validation, cancellation, revocation and epoch checks. Persist repair
intent separately from normal scans, retain previous review history, and leave
unproven replacements for explicit review.
The ready count is a staged queue and may decrease as terminal outcomes are
published; it is not a cumulative successful-publication count.

All scan-progress surfaces show observed completed inventory entries per
second with a time-based exponential average (five-second smoothing constant).
Accumulate at least one second between rate samples to avoid event-burst spikes.
Pending discoveries do not advance this measure, and ready-to-cataloged
publication does not count entries twice. Exclusions and failures are completed
inventory outcomes. Baseline the first visible sample, reset on counter
regression, job change or retry, and decay on zero-progress observations.
Suppress live rates for queued, interrupted and terminal runs; this is neither
a lifetime average nor an estimated completion time.

### 4.5 Required platform support

Current execution priority: **only macOS ARM64 builds**. Apple Silicon desktop
and server functionality are the acceptance targets for upcoming phases and
the initial release. Intel macOS and Linux builds, integration, GUI
certification, and packaging are deferred until explicitly resumed.
References elsewhere to broader platform gates describe the eventual target;
their deferred portions do not block current phase completion or release.
Do not claim deferred platforms have been verified for new functionality.

Keep the core, storage formats, and service contracts portable. Previous
passing Intel/Linux bootstrap CI remains historical evidence, not an active
matrix: all current CI jobs run on macOS ARM64 only. Record newly encountered
portability gaps for the deferred workstreams.

| Target | Coverage when delivered |
| --- | --- |
| macOS ARM64 desktop | Active; native package, signing/notarization for distribution in later phases |
| macOS ARM64 server | Active; same executable as desktop, no window or display session required |
| macOS Intel desktop/server | Deferred; native packages and same-executable server |
| Linux desktop | Deferred; x86-64 Ubuntu LTS baseline with X11 and Wayland smoke tests |
| Linux server | Deferred; same x86-64 executable as desktop, native and container, no running display server |

Select and document exact minimum OS versions and Linux WebKitGTK/system
dependencies during milestone 0. Package libraw-go/Go dependency notices and any enabled
inference dependencies for each required target. Do not equate successful
cross-compilation with runtime compatibility. Document GUI shared libraries
required by the unified executable even on headless installs; the container
may include those libraries without running a display server.

For each active target, CI must build and run native integration/smoke tests,
including scanning, ORF/JPEG viewing, comments, version grouping, and file
recovery. Exercise the desktop under an appropriate graphical test session
and test server mode separately without one. Linux ARM64 and other
distributions can be added after this required matrix passes.

## 5. Catalog and persistence

### 5.1 Storage

SQLite with foreign keys, schema migrations, WAL mode, a bounded busy
timeout, and short transactions is the default. Use FTS5 for textual search;
test the chosen Go SQLite driver/build for required extensions.

Serialize catalog writes through a controlled writer path. Store the database
on a local filesystem with reliable locking, not a NAS/SMB-mounted database.
Photos may reside on external drives or network shares. A single backend
owns the library writer lock; multiple UIs connect to that backend.

```text
library-state/
  catalog.sqlite
  config/
  cache/thumbnails/<key-prefix>/<cache-key>.jpg
  cache/previews/<key-prefix>/<cache-key>.jpg
  staging/
  recovery/
  models/
```

Managed photos live in a separately configured root. Keep models and caches
out of scans. The database, configuration, face data, operation history, and
non-exportable user annotations require backup; thumbnails and previews are
rebuildable.

Derivative JPEGs live in the private filesystem cache, not catalog BLOBs.
The catalog indexes their source ownership/revision, kind, size, SHA-256,
provenance and preview access times. Publish a synced private temporary file by
atomic rename before committing its index row. Source invalidation transactionally
removes the index and queues disk deletion; the serialized writer drains that
durable queue after commit, retaining and logging failed unlinks for retry.
Never unlink a replacement still present in the index. On startup, reconcile
missing files and orphaned/partial derivative files within those two cache trees;
do not sweep other application cache directories. Check size and checksum on read,
regenerating missing/corrupt derivatives on demand while preserving source and
authorization fences.

Migration 030 retains legacy BLOBs until each corresponding file is published,
synced and verified, then commits that image's index/checksum and BLOB deletion
together. This bounded-memory process resumes after interruption without opening
originals, including offline sources. Exclude both cache files and their disposable
index from catalog backups. Freed SQLite pages remain reusable; live catalog
compaction is not automatic and requires a separate stopped-app maintenance step.

### 5.2 Principal records

| Record | Important fields and relationships |
| --- | --- |
| `libraries` | UUID, schema version, settings, default timezone policy |
| `roots` | ID, library, kind, path, volume identity, permissions, availability |
| `photos` | Monotonic integer ID exposed as short Base32, description, preferred version, effective date/location, revision |
| `photo_versions` | Independent monotonic ID, photo, version number, title, display order, preferred representation, revision |
| `representations` | Independent monotonic ID, version, role, format, dimensions, derivation links |
| `blobs` | ID, byte size, full SHA-256, hash state |
| `file_instances` | Independent monotonic ID, representation, root, relative path, blob, stat signature, status |
| `photo_id_aliases` | Retained ID, current photo, origin/grouping history; no ID reuse |
| `external_id_mappings` | Source library UUID, entity type, source ID, local ID |
| `import_sources` / `source_objects` | Source kind/identity/schema, snapshot and adapter version, external object IDs, local mappings and source attributes |
| `import_reports` / `source_artifacts` | Coverage/status ledger, preserved proprietary metadata/recipes/companions, availability and integrity |
| `sidecars` | File association, schema, revision, path, synchronization status |
| `metadata_values` | Subject, field, value, source, confidence, extraction/edit revision |
| `albums` / `album_photos` | Name, description, parent folder, source identity, membership, position |
| `tags` / `photo_tags` | Stable tag identity, display/normalized label, revision; unique photo/tag membership and assignment provenance |
| `comments` / `comment_revisions` | UUID, photo, optional version, source, plain-text/Markdown format, author, timestamps, revision/deletion history |
| `photo_group_history` | Retained/source IDs, version and annotation mappings, conflict decisions, undo state |
| `people` / `faces` | Person label, photo/representation, region, review state |
| `face_embeddings` | Face, model/version, protected vector data |
| `match_candidates` | Kind, photo/representation pair, score, algorithm/version, decision |
| `jobs` / `job_items` | Kind, idempotency key, state, progress, retry/cancel data |
| `operations` / `operation_items` | Planned paths, expected hashes, checkpoints, recovery refs |
| `audit_events` | Actor/session, action, affected IDs, outcome, timestamp |
| `principals` / `access_tokens` / `sessions` | Roles, disabled state, hashed token verifiers, opaque session identity, expiry/revocation, device label |
| `photo_access_denies` (planned Phase 27) | Explicit photo/principal deny, stable identities, actor, reason, policy revision and tombstone/history |
| `photo_visibility_denies` (planned Phase 27) | Rebuildable effective photo/principal closure from explicit denies, aliases/grouping and confirmed exact-copy relationships; publication revision and verification state |
| `pairing_requests` | Expiring browser-bound approval/answer state; transient and excluded from backup |
| `sync_selections` / `sync_entries` | Managed subtree, account/folder IDs, portable IDs, remote IDs, common baseline, local/remote revisions, conflict/tombstone state |
| `sync_runs` / `sync_decisions` | Frozen reconciliation plan, actor/policy, durable transfer checkpoints, approvals, itemized results |
| `library_statistics` | Rebuildable revisioned count/byte aggregates and year buckets, never authority for file operations |

Enforce unique root-relative paths according to that root's actual
case-sensitivity and normalization behavior. Reject multiple active instances
at the same location. A completed blob hash is unique by algorithm, digest,
and size; uncomputed hashes do not create false equality.

Store common filter fields in indexed typed columns or projections rather
than requiring full scans of arbitrary metadata. Index capture time and ID,
album membership, person membership, root/status, hash/size, and rating.
Use an SQLite R-tree or indexed bounding-box strategy for map queries.

Enforce unique version numbers per photo and ensure a version-scoped comment
belongs to that photo. Preferred version/representation pointers must resolve
within their owning photo/version. Grouping and detaching update ownership,
memberships, redirects, comments, and search projections in one catalog
transaction, guarded by expected revisions.

Index comment source and normalized readable Markdown text in FTS5, together
with version labels/titles and existing photo text. Update the index on
edit, deletion, grouping, and detach; deleted comments are excluded from
normal search while remaining recoverable in history.

### 5.3 Metadata authority and dates

Preserve extracted values and provenance separately from effective values:

1. Explicit Piclib user override.
2. Accepted sidecar value, with conflict review for competing external edits.
3. Accepted source-library catalog value, preserving Apple/Takeout user corrections
   and reporting disagreements with sidecars/embedded metadata.
4. Embedded EXIF/IPTC/XMP.
5. Inferred value, clearly labeled.
6. Filesystem timestamp as a visible fallback, never silently "capture time."

Filename capture-date inference uses only the basename and records `inferred`
provenance, the matched date text, and a versioned rule/path fingerprint. Support
`YYYY-MM-DD`, `Photo on M-D-YY at hh.mm` (month first),
`Photo on DD.MM.YY at hh.mm` (day first), `YYYYMMDD_hhmmss`, and
WhatsApp `IMG-YYYYMMDD-WA<number>` (day precision). Map years 00-68 to
2000-2068 and 69-99 to 1969-1999. Reject invalid or competing filename dates;
never invent midnight precision or a source timezone. Apply during reference
publication and explicit import using the source filename before managed
renaming. Backfill existing catalog filenames in bounded, restart-safe pages
on open, retaining existing inferences and all explicit dates. This maintenance
does not open originals, require source availability, or rewrite image metadata.

Keep timestamp precision, original text, known offset, and source. Convert
timestamps with known offsets to UTC for default ordering, timeline grouping,
managed directories, and filenames; a conversion can change the calendar day.
Never use the machine's local timezone implicitly.

Many camera dates have no timezone. Preserve their original floating values
and apply a configurable source/camera timezone, defaulting to **assumed UTC**
when none has been supplied. Label that assumption in the inspector and
organization preview; do not pretend the source contained an offset. Users
can correct the timezone or resolve ambiguous daylight-saving transitions
explicitly. Recompute effective UTC values without overwriting original
metadata or silently renaming files. Capture-local browsing is an optional,
explicit alternative to the UTC default.

Day-only/partial dates remain calendar dates with their original precision,
not invented midnight instants. Put undated photos in an **Unknown date**
group and show partial dates as such.

Metadata conflicts must not silently overwrite user edits. Detect external
changes by revision/signature checks and show both values for resolution.

## 6. Imaging, Olympus RAW, and metadata

### 6.1 Format support

First-class formats: JPEG and Olympus ORF. Also support PNG and TIFF where
the selected decoder safely handles them. Detect format from content, not
extension alone. Report unsupported HEIC/AVIF and other formats explicitly;
add them only when their codec packaging and licenses are validated.

Use **[github.com/otuschhoff/libraw-go](https://github.com/otuschhoff/libraw-go)**
as the RAW imaging dependency, behind a narrow Piclib adapter. It replaces the
native LibRaw dependency in the implementation; do not develop a separate ORF
decoder in Piclib or retain a silent native LibRaw fallback.

**RAW scope is Olympus/OM System ORF only.** JPEG/PNG/TIFF handling remains
separate. Upstream currently describes a pure-Go ORF subset with active
development limited to Olympus OM-D E-M5 / S0036 and evidenced capture modes,
not the complete LibRaw camera/codec matrix. ORF identification, metadata,
embedded-preview extraction, sensor decoding and default rendering are separate
capabilities: an `.orf` extension or recognized camera name alone proves none
of them. Preserve unsupported originals and report precise per-file capability
limits. Dependency evolution may enable more ORF variants later; enable them
only after Piclib's own fixture, rendering and safety gates pass. Other RAW
formats are not a current requirement and are not enabled automatically by a
future library upgrade.

### 6.2 ORF pipeline

1. Read file identification and metadata.
2. Ask libraw-go for a supported embedded preview/thumbnail first.
3. If suitable preview data is unavailable or too small, decode with libraw-go
   using a documented default rendering recipe.
4. Generate orientation-corrected, sRGB derivatives at standard sizes.
5. Preserve source bit depth, camera details, dimensions, and rendering
   provenance in the catalog.
6. Label the result **RAW preview**, not a faithful developed master.

Viewer rotation is a representation-scoped, accepted user metadata override of
the absolute EXIF transform (1-8), not an additional transform reapplied after
each file write. Clockwise/counterclockwise edits preserve reflections and use
photo/source revision guards. Physical copies share the catalog setting, while
other versions/RAW-JPEG representations are independent. Derivative identities,
idle discovery and publication fences include the override. Similarity becomes
stale and AI vectors are invalidated without deleting manual face history.
An override on RAW uses calibrated sensor rendering with stored orientation
preserved until Piclib applies the chosen transform once.

The viewer's separate **Save to file** control previews an orientation-only
JPEG/ORF replacement through the existing signed, session-bound, owner-approved
metadata operation engine. Managed-root write approval, source hashes/revisions,
private same-root full-original backups, restart checkpoints and conditional undo
remain mandatory. JPEG compressed scans/ICC/MakerNotes and ORF sensor/preview/
MakerNote bytes remain unchanged; ORF writes patch only a valid inline primary
IFD0 SHORT orientation. Missing/ambiguous/unsafe RAW tags and competing XMP
orientation are refused explicitly. Ordinary JPEG XMP synchronization still
does not rewrite EXIF; this opt-in orientation operation is the sole narrow ORF
write exception. Catalog overrides survive file commit/undo without doubling
rotation, and the committed observation tracks the new hash/signature/EXIF value.

Embedded previews and full sensor data can have different crops, aspect
ratios, color rendering, and dimensions. Show those differences rather than
claiming a preview demonstrates all RAW detail.

Run RAW and go-exif work directly in the main CGO-free Piclib process.
Use independent decoder state, one complete operation per tools instance,
context deadlines, bounded reads/pixels/output and borrowed read-only
descriptors. Context cancellation is cooperative; no decoder child, hard kill,
RSS sampler or crash/OOM sandbox is provided. Quota/cancellation/parser errors
mark the item as failed, never a successful placeholder. Unexpected library
panics/OOM and blocked underlying I/O are no longer isolated from the host.
An available embedded JPEG does not establish full sensor
decode/render support; label the actual preview path and crop/color provenance.

Pin a reviewed libraw-go release or full commit-derived Go pseudo-version in
`go.mod`/`go.sum` when integrating it; do not follow a floating branch at build
or runtime. No separate C++ RAW executable or native LibRaw runtime artifact
is required by the implementation. Retain dependency source/notices and review
libraw-go's stated LGPL-2.1-only distribution/relinkability obligations; a
pure-Go build does not waive them. Upstream native reference tools may be used
for explicitly configured development validation, never as production fallbacks.

**Implemented migration (2026-11-12, updated in-process):** Piclib pins
`v0.2.0`. It calls `Open(ctx, ReaderAt, size, OpenOptions)` directly,
sharing one 256 MiB `Budget` across Open, DecodeRaw and Render. File, Preview,
RawImage and RenderedImage are explicitly closed; output stays charged until
orientation/resizing finishes. Borrowed diagnostic slices are cloned before
their owner closes. There is no JSON/RGB transport copy.
The old C++ worker/build dependency, internal RAW/EXIF modes, subprocess
supervisor and runtime discovery are removed, and
scan/source-revision/cache identities include the new pipeline. Catalog
extraction retains separate RAW capabilities, reasons and calibration origins.
Packaging includes the verified module source, LGPL/referenced GPL texts,
upstream notices, current host/frontend sources and Go rebuild instructions.

The public CC0 E-M5 colour-chart fixture (raw.pixls.us 1084) supports preview,
decode and calibrated rendering at this revision. Earlier C7070WZ/E-P3 fixture
successes below describe only the historical native backend; this revision
rejects those fixtures explicitly (unsupported signature / unsupported numeric
tag shape). Retain them as rejection and source-immutability tests, not
exceptions routed through an alternative decoder. The prototype explicitly
uses the render-certified fixture rather than silently skipping failed inputs.
No evidence certifies every E-M5 mode. Do not access personal ORFs without
fresh permission; Linux/Intel verification remains deferred.

Sensor rendering uses file/profile calibration, as-shot white balance, zero EV,
verified active crop and sRGB, preserving orientation until Piclib applies it
once. Embedded previews use their own orientation, never borrowing main/sensor
EXIF to transform embedded pixels. When preview orientation is unavailable and
the sensor needs a nonidentity transform, prefer calibrated sensor rendering
where supported, recording the fallback and applying the sensor transform once.
Otherwise retain stored preview pixels and explicitly set `orientationKnown: false`.
Version the derivative recipe so existing cached renders are replaced. A missing
calibration or unavailable renderer is an error, not an estimated-white or
JPEG substitute for sensor decoding. Decoder limits are 512 MiB input, 64 MP,
32768 dimension, 16 MiB metadata, 64 MiB preview and 256 MiB per-operation
working storage. The shared Budget bounds aggregate live library reservations,
not Go heap/RSS or caller-owned EXIF/raster/snapshot/scaling buffers. A complete
imaging action has a 45-second context deadline including queue time.
Library Close releases accounting, not necessarily memory retained by Go's GC.
These are bounded feasibility controls, not a sandbox or broad hostile-input
certification.

### 6.3 RAW/JPEG association

Rank candidates using:

- Same source directory and filename stem.
- Compatible camera identity, capture timestamp/subseconds, and burst/image
  sequence information.
- Compatible aspect ratio and visual similarity when needed.

Filename alone is insufficient; cameras reuse names. Automatically stack only
high-confidence compatible pairs. Show ambiguous suggestions for review.
Allow manual pairing, unpairing, and correcting inferred pairings without
changing files.

RAW/JPEG pairs belong to a version; they do not consume separate vN numbers.
Stacked photos count once in normal views. Show **RAW + JPEG** and version
count badges with an expand control. Prefer camera JPEG for initial display
within a version when available, while
retaining RAW as the highest-fidelity source. Export explicitly offers
original RAW, original JPEG, both, or a rendered image. "Best" depends on the
task and is never equated with the largest byte size.

### 6.4 Metadata reading and writing

Use **github.com/dsoprea/go-exif/v3**, pinned to **v3.0.1** in `go.mod` and
`go.sum`, as the EXIF library behind the metadata adapter. Do not depend on
ExifTool or Perl, and do not silently fall back to an external tool.
libraw-go provides the supported ORF imaging capabilities and relevant sensor
metadata, not general metadata editing. This dependency change does not replace
the go-exif adapter or expand its EXIF-only coverage.

The read-only implementation locates a JPEG's actual EXIF APP1 segment and
reads TIFF/ORF IFDs with go-exif. For Olympus ORF's alternate TIFF signatures,
normalize only a private eight-byte header for parsing; keep all IFD offsets
relative to the original source and never modify the file. Metadata and RAW
decoding share the same open read-only descriptor, including across renames.
The main process calls the EXIF adapter directly with a 20-second context
deadline and bounded ReaderAt. Reads check cancellation between at most 32 KiB
chunks, capped at 32 MiB and 65536 reads. Root entries/recognized tags/container
segments are capped at 4096, values at 256 KiB, encoded fields at 1 MiB and
output at 2 MiB. Validate thumbnail lengths (at most 16 MiB) before go-exif
materializes them. Check the descriptor identity/size/mtime again before
returning; fail explicitly on cancellation, quota violations or mutation.
There is no child process or killable/RSS-limited EXIF isolation.

Preserve IFD-qualified tag identities, duplicate occurrences, typed values
and exact rational numerator/denominator pairs. Raw ASCII values may retain
camera padding; normalize only derived catalog projections. Distinguish no
EXIF from malformed EXIF, report assumed orientation explicitly, and reject
invalid or conflicting main-image orientations instead of silently assuming
identity. Thumbnail orientation must not override main-image orientation.

**Coverage is not ExifTool-equivalent.** go-exif does not provide complete
IPTC/XMP, composite-tag, or vendor MakerNote extraction. Opaque MakerNotes
and unsupported undefined fields are not decoded; unknown tags may be
omitted by the library. Results carry explicit coverage/omission warnings
and retain originals unchanged. Never claim these results are a complete
metadata preservation/export inventory.

IPTC and XMP reading, sidecar synchronization, and namespace-preserving XMP
writing require separate, fixture-validated Go adapters in their relevant
later phases. Record unsupported fields in migration/export coverage reports;
do not discard the product's interoperability requirements or claim those
adapters already exist. go-exif's EXIF encoding API is a building block, not
a proven lossless JPEG/container writer. All metadata writes remain disabled
until the operation engine and the preservation/round-trip gates below pass.

Default write policy:

| Information | Default destination |
| --- | --- |
| Extracted camera metadata | Catalog projection; leave source unchanged |
| User captions, dates, ratings, tags, location | Catalog; XMP export/sync when enabled |
| Plain-text/Markdown comments and history | Catalog; explicit JSON/text/Markdown export, no automatic embedding |
| Version grouping, labels, and preferred version | Catalog; portable export manifest |
| Album membership and order | Catalog |
| Face regions and confirmed names | Catalog; optional compatible XMP export |
| Embeddings, similarity scores, jobs | Catalog only |
| RAW source edits | Never rewrite ORF in the first release; use sidecars |
| JPEG embedded metadata | Explicit opt-in synchronization with backup |

Use standard XMP namespaces wherever possible. Face regions may use MWG
Region metadata where supported; interoperability must be tested rather than
assumed. Do not write inferred names or locations without confirmation.

Sidecar policy:

- Reference-only scans never create sidecars as a side effect.
- Optional metadata synchronization writes only to explicitly writable managed
  roots; discovered unmanaged files/sidecars remain read-only.
- Prefer a full-filename association such as `IMG_0123.ORF.xmp` to avoid a RAW
  and JPEG sharing an ambiguous filename. Offer conventional stem-based XMP
  export for tools that require it, with explicit conflict handling.
- Import existing stem-based sidecars conservatively; record whether they
  apply to one representation or an accepted RAW/JPEG group.
- Read-modify-write existing XMP, preserving unknown namespaces and fields.
  Never replace an unrelated sidecar silently.
- Write to a same-directory temporary file, validate, then atomically replace
  where supported. Apply the operation journal and conflict checks.

For opted-in JPEG writes, preserve maker notes, ICC profiles, unknown tags,
orientation semantics, and compressed pixel content. Back up the pre-edit
file, validate the result, compute its new hash, and update the catalog only
through the recoverable operation engine. A metadata edit must not cause an
extra rotation or recompression. Test these invariants using real fixtures.

Users can export metadata and albums in documented JSON/XMP formats so
catalog-only information is not locked into Piclib. Privacy-aware exports can
strip GPS and person names without changing originals.

## 7. Duplicate and related-image detection

### 7.1 Match levels

| Level | Evidence | Allowed behavior |
| --- | --- | --- |
| Exact bytes | Equal size and full SHA-256 | Group file copies; user-approved cleanup |
| Same decoded pixels | Equal canonical pixel digest under a versioned decode policy | Suggest metadata/container variants |
| Likely derivative | Perceptual match plus aspect/geometry and size evidence | Suggest original/resized/recompressed relation |
| Same capture | RAW/JPEG metadata and preview evidence | Stack representations |
| Visually similar | Perceptual hash or optional embedding proximity | Compare only; never treat as safe to delete |

Index sizes and cheap partial fingerprints to prioritize hashing, but hash
all eligible files eventually. Partial hashes never prove equality.
Before destructive exact-copy cleanup, reread and verify the current
retained and removed files; offer byte-for-byte confirmation for that
operation. Do not trust a stale cached hash.

For large libraries, avoid all-pairs comparisons. Use indexed perceptual-hash
candidate retrieval and bounded reranking. Version every descriptor,
decoder recipe, and model so reindexing does not silently reuse incompatible
features.

### 7.2 Similarity and lower-resolution copies

- Normalize EXIF orientation and analysis color space.
- Use a small canonical analysis image, perceptual hashes, and aspect ratio
  to retrieve candidates. Optionally add local feature/geometric verification
  for crops and edited variants.
- Record confidence and the evidence used.
- Retain distinct review states: suggested, accepted relationship, rejected,
  and stale after a source change.
- A relationship is not transitively safe: if A resembles B and B resembles C,
  do not infer that A and C are interchangeable.
- Never mark a camera burst as redundant solely because its frames resemble
  each other.
- Do not treat accepted versions as disposable duplicates. Show version
  membership during cleanup and require a separate explicit file-removal
  decision; retaining v2 does not imply v1 can be discarded.

Recommend a keeper using resolution, RAW availability, corruption state,
metadata completeness, and user preference. Explain the ranking. Preserve
unique metadata and offer an explicit merge before removing any file copy.

## 8. Physical organization and recovery

### 8.1 Default layout

```text
Photos/
  2024/
    2024-07/
      2024-07-21 - 15-30-22 - Beach at sunset (9rg).orf
      2024-07-21 - 15-30-22 - Beach at sunset (9rg).jpg
      2024-07-21 - 15-30-22 - Beach at sunset (9rg).orf.xmp
      2024-07-21 - 15-30-22 - Beach at sunset - v2 (9rg).jpg
  UnknownDate/
    undated - Family portrait (9rh).jpg
```

Default filename grammar, followed by the format extension:

```text
YYYY-MM-DD - hh-mm-ss - <description> (<ID>).<extension>
```

Use UTC by default and always include seconds whenever a time is present.
The format does not depend on other photos or filename collisions. IDs
distinguish photos taken in the same second.

For example:

```text
2024-07-21 - 15-30-22 - Beach at sunset (9rg).jpg
2024-07-21 - 15-30-47 - Walking home (9rh).jpg
```

- The ID is the full unpadded counter encoding; do not abbreviate it further.
  Preserve literal ` - ` separators, spaces in readable descriptions, and
  parentheses around the final ID.
- Always format known times as `hh-mm-ss`. For minute-precision timestamps,
  use `00` as a filename formatting placeholder while retaining the original
  minute precision and labeling it in the inspector/organization preview;
  never write the placeholder back as measured second-precision metadata.
  Do not append subsecond timestamps merely to make names unique.
- Importing more photos does not change existing filename formatting.
- Use `YYYY-MM-DD - <description> (<ID>)` when only the day is known,
  `YYYY-MM`/`YYYY` for partial dates, and `undated` if unknown. Preserve finer
  precision and source offset in the catalog/metadata. Partial dates use the
  best known directory level; never invent missing calendar components.
- The editable description is a short human-readable photo description,
  distinct from comments. Import asks for an optional description and defaults
  to a sanitized original filename stem, then `photo` if no useful text
  remains. Never infer people or locations without approval.
- Retain readable spaces and letter case in the filename description.
  Normalize whitespace and replace filesystem-unsafe characters, including
  path separators, Windows-reserved punctuation, and control characters.
  Reject reserved device names and trailing spaces/dots. Limit the filename
  description to 60 characters and shorten further for the destination path
  budget. Preserve the full original description in the catalog and show any
  normalization or fallback in the preview.
- The full ID/date/version tokens are never truncated to satisfy a path
  limit. Fail with an actionable plan error if no safe filename fits.
- The initial version uses the unqualified description; later versions add
  ` - v2`, ` - v3`, etc. to the description, before ` (<ID>)`. RAW/JPEG formats
  within a version share its basename and differ by extension. Explicitly
  labeling the original ` - v1` is available through reorganization, not
  required when a later version arrives.
- If same-format representations or extra physical copies would collide,
  add a short ` - r<representation-ID>` or ` - copy<file-instance-ID>` qualifier
  to the description before ` (<ID>)`. Reserve room for these structural
  qualifiers when truncating human text. Never overwrite or shorten the ID.
- Grouping later does not rename existing files or invalidate their original
  IDs/aliases; a new organization plan is required to adopt the current
  canonical photo ID and version label in filenames.
- Preserve original names and paths in the catalog and export manifest.
- Sanitize reserved names and characters for the destination filesystem.
- Check case-insensitive collisions, Unicode normalization, path length,
  existing files, and sidecars before approval.
- Never overwrite a destination, even when it appears to be a duplicate.
- Albums remain virtual; changing an album does not relocate files.
- Date/description corrections update the catalog immediately but do not
  silently rename files. Offer a separate reorganization plan; the stable
  photo ID remains unchanged.

Expose a small validated template editor for date, description, version,
and original-name tokens after the default workflow works. For Piclib-managed
filenames, date, full photo ID, and a nonempty description remain mandatory;
templates cannot remove or abbreviate the identity token. Keep standard
export filenames a separate user-selected policy. Avoid an unrestricted scripting language.
Never move a discovered unmanaged original. Import copies or reuses verified
managed content first; organization and cleanup then target managed instances.

### 8.2 Operation protocol

Filesystem operations and SQLite are not one atomic transaction. Use a
durable intent journal with replayable checkpoints:

1. Build a deterministic plan using stable IDs and current file signatures.
2. Validate permissions, free space, source availability, and destination
   constraints; show the user the complete impact.
3. Acquire per-file operation locks and persist intent.
4. Revalidate source identity immediately before mutation.
5. Copy to a unique temporary destination; flush, hash, and verify against
   the source. If the source changes while read, stop and rescan.
6. Publish without replacing an existing target. Use no-replace atomic
   primitives where supported; otherwise fail safely rather than clobber.
7. Commit the new file association and checkpoint in SQLite.
8. For an approved move of an already-managed instance, retire its old path
   only after verification and a durable destination/catalog checkpoint.
   Preserve recovery information. Unmanaged import sources are never retired.
9. Mark completion and expose an itemized result.

Same-filesystem renames can optimize this only if they preserve the same
verification, journaling, no-overwrite, and recovery guarantees. Cross-volume
moves use copy/verify/retire, never an assumed atomic rename. Detect storage
that cannot provide required durability and warn or disallow affected
destructive operations.

An interrupted job resumes from checkpoints after comparing actual files
with expected hashes; it never blindly repeats a delete. Cancellation takes
effect at safe checkpoints and reports partially completed work.

Cleanup defaults to a visible **Piclib recovery area**, using a root-local
area when needed to preserve filesystem semantics. Permanent deletion is a
separate confirmed action. Default retention is 30 days, but expiration only
marks files eligible for purge; no unattended permanent deletion in the first
release. Capacity use and restore availability are visible.

Undo is conditional, not magical: restore only if target paths remain safe.
Conflicting external changes produce a recovery task, not silent overwrites.
Removing a catalog entry, removing one redundant copy, and deleting every
representation of a photo are distinct commands and confirmation screens.

## 9. Albums, timeline, places, and people

### Albums

- Manual albums support drag/drop membership and custom ordering.
- Album folders/hierarchy preserve Aperture projects and Photos folder
  organization. Keep source identity to distinguish equally named albums.
- A photo can appear in many albums without duplicating files.
- Smart albums store filter expressions, such as "Olympus + rating >= 4 +
  captured in 2024."
- Removing a photo from an album does not delete it from disk.
- Folder view reflects physical storage separately from album organization.

### Timeline / time-stream

- Continuous virtualized timeline with year/month/day grouping, jump controls,
  and adjustable thumbnail size.
- Optional density rail provides quick navigation through large collections.
- Group by capture date by default; offer import date and modification date
  as explicitly labeled alternatives.
- Support batch date/offset corrections with before/after previews.
- Never infer precision or timezone that is not known.

### Places

- Map and photo grid remain linked; selecting a cluster filters the grid.
- Search by named place and geographic bounding box.
- Manual coordinate placement works without a geocoding service.
- Treat reverse geocoding as optional enrichment. Cached place names preserve
  provider attribution and provenance.
- Default browsing remains offline-capable without map tiles. Tiles and
  geocoding require an explicitly configured provider or local data.
- Explain that online tile requests reveal viewed areas and geocoding may
  disclose coordinates. Never transmit photos or GPS without informed opt-in.
- Show **No location** rather than inventing coordinates from filenames.

### People and face detection

Manual mode:

- Draw, adjust, or remove a face rectangle and assign/create a person.
- Merge and split person identities; undo mistaken assignments.
- Offer **Not a face**, **Unknown person**, and **Ignore** separately.

Optional AI mode:

1. User explicitly enables local face detection and downloads a licensed,
   versioned model.
2. Run detection on bounded-size, orientation-normalized previews.
3. Compute embeddings using a separate optional recognition model.
4. Cluster unknown faces and suggest matches to user-confirmed people.
5. Require confirmation before assigning a name or exporting identity data.

Use an inference adapter, initially a packaged ONNX Runtime worker if the
packaging spike validates it. Do not depend on an external face-recognition
service for core functionality. CPU inference must work; GPU acceleration is
an optional capability.

Store face coordinates normalized to the upright full-image coordinate
space, with source dimensions and transform/version. Embedded RAW-preview
crops require explicit mapping; otherwise attach the region to that
representation and flag it for review rather than projecting it incorrectly.

Store model version, confidence, and review state for every detection.
Recognition thresholds are model-specific and calibrated against a
consented fixture set. Low-confidence results remain suggestions.
Photos with no detection can still be manually labeled.

Face data is sensitive. Support disabling analysis, deleting embeddings,
deleting all person annotations, and separately removing exported face
metadata. Deleting a person identity must not delete photos. Explain that
ordinary catalog backups may retain deleted biometric data until those
backups expire; keep face data out of logs and crash reports.

## 10. Interface specification

### 10.1 Main layout

```text
+-----------------------------------------------------------------------+
| Piclib [ Global search: photos, comments, versions... ] [Add] [Jobs] [Settings] |
+-----------------------------------------------------------------------+
| Library    | All Photos                    [Sort] [Size] | Info       |
| Albums     | [active filter chips and optional scope]    | preview    |
| Smart      |                  photo grid                 | date/place |
| albums     |                                             | versions   |
| Sources    |                                             | comments   |
| Duplicates |                                             | metadata   |
| Recovery   |                                             | actions    |
+------------+---------------------------------------------+------------+
| [selection actions, only when selected]          [scan/job status]     |
+-----------------------------------------------------------------------+
```

- Top application bar: persistent, prominently labeled **global search**.
  It stays available in every view, including the viewer, with a
  platform-appropriate Cmd/Ctrl+K shortcut that focuses the field.
- There are exactly two browsing modes: the grid and a single-photo viewer.
  Do not display a Grid/Timeline/List/Map/People/Folders/Compare mode bar.
  Time, geography, people, source and album membership are filters over the
  same grid; face management, source management and version comparison remain
  contextual tools rather than alternative photo-browsing modes.
- Sidebar: library scopes, sources, albums, duplicates, and recovery;
  collapsible on small screens.
- Content toolbar: active scope, filter chips, sort, and thumbnail size.
- Main area: photo-first content with sparse badges.
- Inspector: collapsible details, metadata, versions, and comments panels.
  Comments provide format selection, edit/preview, save status, and explicit
  photo-wide versus version-specific scope.
- Job center: progress, warnings, failures, retries, and cancellation.
- Selection bar: explicit batch actions, separate from ordinary navigation.

### 10.2 Unified browsing and combinable filters

| Mode | Purpose |
| --- | --- |
| Grid | Default responsive square or aspect-preserving thumbnails |
| Viewer | Large photo, filmstrip, zoom/pan, metadata, version picker, RAW/JPEG switch, comments |

The grid's Filters panel combines filename text, capture-date range, geographic
center/radius, a source-root dropdown, multiple people, multiple tags/labels and
multiple albums (manual or smart). Different categories combine with AND.
Normal mode requires ALL selected values within each multi-select filter:
selecting Alice and Bob means both must be in the photo, not either one.
Advanced mode exposes independent ALL/AND and ANY/OR choices for people, tags
and albums, alongside format, file availability and tag exclusions. Switching
back to normal retains selections and converts OR groups to ALL.
Present these controls in a responsive drawer, not a floating form over the
photos. On wide screens reserve space beside the grid; on narrow screens show
the drawer with a persistent result count and Show photos action. Categories
collapse and display selection counts. All valid changes apply live, with
debounced typing and stale-response fencing, rather than category-specific
Apply buttons. Invalid drafts retain the last valid filter with an explanation.
People, tags and albums share searchable checkbox controls without nested
scrolling lists. Search covers the entire authorized collection using bounded
server pages. Use task language (All selected, Any selected, Exclude selected),
not Boolean notation or database terminology.

The location filter starts with one automatic search across saved places and
the offline major-place index, followed by a radius control. Keep the world map,
coordinate entry and explicitly consented online lookup secondary. The map uses bundled public-domain Natural Earth
land geometry and a major-place index. It supports point placement, keyboard
positioning, zoom/pan, editable coordinates, place-name lookup and radius in km.
Filter by exact great-circle distance, including date-line and polar cases,
not just the bounding rectangle. World-place search and privacy-scoped saved
photo locations work offline. Optional online search requires owner-configured,
enabled geocoding plus explicit confirmation for the particular search; it
must never send photos, person data or application credentials upstream.
Provider errors are explicit, not successful empty results.

Active chips expose every applied condition and support independent removal.
Clear all filters includes album scope but preserves explicit photo selection.
Albums remain manageable in the sidebar with folder expansion, membership
editing and manual ordering; selecting a sidebar album is a quick single-album
filter, not another rendering mode.
The drawer reflects the same sidebar album choices, including multi-selection.
Selecting an album in the sidebar replaces only the album choices, and selecting
a single manual album from either entry point preserves manual ordering.

The single-photo viewer uses a bounded preview with drag-to-pan on mouse/touch
when zoomed beyond the visible area. Persistent scrollbars show position on
both axes, and a small overview outlines the visible image rectangle and
supports click-to-reposition. Keyboard users can focus the preview and pan with
Shift+arrow keys without interfering with left/right photo navigation or
inspector text editing. Preserve the normalized image center through zoom and
viewport resizing; Fit and source changes reset positioning. Capture the
dragging pointer and release on completion/cancellation; never start native
image dragging or pan from scrollbar interactions. The overview reuses the same
bounded derivative, not an original-image request.

Keep filter and selection semantics consistent between grid and viewer. Selection is by
stable photo ID, not visible row index. When a stack is collapsed, batch
actions explain whether they affect the photo, all representations, or
selected versions, or selected file copies. The version picker shows v1,
v2, and later editions with labels and the preferred-version marker. Version
expansion is separate from RAW/JPEG format expansion.

Opening and closing the viewer preserves the current search, combined filters,
grid scroll anchor and stable-ID selection. Responsive column changes and
rapid thumbnail-size changes retain the same logical photo anchor. Earlier
phase records that mention seven view destinations describe historical
acceptance; this unified model supersedes that navigation.

### 10.3 Drag/drop behavior

| Source and target | Result |
| --- | --- |
| Desktop files/folders -> library | Open import sheet |
| Browser files -> library | Open upload/import sheet |
| Photos -> album | Add membership, never move files |
| Photos within ordered album | Reorder |
| Photos -> person | Open person-assignment confirmation; choose face if ambiguous |
| Photos -> folder | Open physical organization preview, never immediate move |
| Photos -> version panel | Open Group as versions preview; never merge files silently |
| Photos -> external desktop app | Export only if native support is validated; otherwise use Export |

Every drop action has a keyboard/menu alternative. Highlight legal targets
and show the intended action before release. Browser drag/drop does not
promise native filesystem integration.

### 10.4 Familiar, simple interaction

- Double-click opens viewer; Escape closes it; arrow keys navigate.
- Platform-standard modifier selection, Shift range selection, and select all
  operate predictably. Selecting all search results is explicit and shows
  the total, not just loaded thumbnails.
- Space opens preview where supported; provide a visible equivalent.
- Support rating shortcuts and accessible action menus without hijacking
  typing in text fields.
- Display source counts separately from photo counts, e.g.
  "12,430 photos / 18,902 files."
- Hide advanced metadata by default; show useful camera/date/location info
  first, then expandable technical fields.
- Empty states explain the next action. Error states offer retry/details.
- Thumbnail failures use a clear placeholder and status, never a misleading
  successful preview from an unrelated representation.
- Target WCAG 2.2 AA: keyboard access, visible focus, screen-reader labels,
  sufficient contrast, reduced motion, and non-color status indicators.

### 10.5 Search and filtering

The persistent top search is global across the entire library by default,
even when opened from an album or folder. It searches filenames, captions,
tags, person/place names, comment text, and version labels/titles. A clearly
visible optional scope chip limits results to the current album/folder;
never apply a hidden scope. Distinguish matching comment/version snippets and
open their exact target from a result.

Combine free text with structured filters:

- Date range and date source.
- Album, tag, person, place, root, and folder.
- Format, camera/lens, dimensions, rating, and metadata status.
- RAW/JPEG availability, exact duplicates, missing files, unreviewed faces.
- Has comments, comment format, has multiple versions, and version label/title.

Group ordinary search results by logical photo while identifying matching
versions and comments; allow expanding to version-level results. Avoid
counting one photo repeatedly because several comments match.

Use structured backend filter DTOs and parameterized SQL, not frontend SQL.
Persist useful searches as smart albums. Use cursor pagination with stable
sort keys and an ID tie-breaker; define refresh behavior when results change
during a long browse.

### 10.6 Settings and library statistics

Provide a labeled Settings action in the top bar/application menu. Use an
accessible dialog with Overview, Storage, Google Drive, Users & sessions,
Tags, and Server tabs; narrow layouts may use an equivalent full-page sheet.
Hide secrets, not explanatory disabled controls, from unauthorized users.
The dialog must not block ongoing browsing or close on a background refresh.

Overview and its per-year table show both logical-photo counts and physical
file-instance counts, plus cumulative known bytes:

| Category | Definition |
| --- | --- |
| All tracked | Active catalog file instances and distinct owning photos |
| Managed / unmanaged | Disjoint file-instance partition by current root kind; a photo with both kinds appears in both photo counts |
| Drive selected / verified in sync | Selected eligible managed files; verified subset has matching payload and required approved metadata at the last successful reconciliation |
| Pending / conflicted / failed sync | Non-verified selected files, with explicit state and reason |
| Exact duplicates | Fully hashed byte-identical groups with at least two active instances, participating files/photos, total bytes and separately labeled potential redundant bytes |

Use recorded file byte sizes, not decoded pixel sizes, filesystem allocated
blocks or sums of logical photos. Count each file instance once per category
even if referenced by several albums/versions/sync records. Also show unique
content bytes (one per verified blob) separately from physical-instance
bytes. Unknown sizes and offline/missing instances have explicit counts;
label their bytes as last observed, never zero or freshly verified.

Potential redundant bytes are the sum of non-keeper instance sizes in each
exact-duplicate group under a displayed deterministic keeper policy. This is
an estimate, not guaranteed reclaimable disk space or a deletion approval.
Similar/low-resolution candidates are separate counts, never byte-identical
duplicates. Sidecars, portable metadata manifests, caches, staging, recovery
and backups have separate storage totals; do not inflate photo-payload bytes.
No category claims Drive quota consumption or provider revision-storage size.

Year buckets use the same effective capture-date/UTC/precision rules as the
timeline, including Unknown date; each file follows its owning photo's
effective year. Show date assumptions. Category rows overlap, so do not sum
them into a grand total. Apportion duplicate redundant bytes to each
non-keeper file's year, even when the keeper is in another year. All-years
totals equal the sum of year buckets for each additive metric.

Provide drill-down filters to the exact contributing records, bytes with
explicit units, last-updated catalog/sync revision, refresh/rebuild controls,
and loading/error/stale states. Reads use one coherent snapshot; asynchronous
rebuilds publish atomically and never display partial totals as complete.
Do not hash originals, traverse disconnected roots or call Google merely
to open Settings. Initial target: p95 <=300 ms for cached overview/year
queries on the section-13 reference catalog; rebuilds run as bounded jobs.

### 10.7 Photo-first GUI usability redesign

Status: **P25.1-P25.6 delivered; P25.7 automation verified, human study blocked**.
P25.1 used user-authorized direct production changes. Recorded 2026-11-14 after the Phase 24
delivery. The user subsequently waived an exhaustive before-state inventory and
separate prototype/approval pause, asking to change the actual GUI instead.
Phase 25 below records that amended scope and measured implementation evidence;
Phase 26 retains final release hardening. This does not establish completion of
all release gates or human-usability acceptance.

#### Objective

Make Piclib understandable as a personal photo application rather than a
catalog administration console. A user should be able to browse, find, annotate
and organize photos without learning catalog revisions, root authority,
checkpoint terminology or storage-accounting internals.

The redesign must:

- Make photographs the dominant content and ordinary actions easy to find.
- Separate view modes, library scopes, photo inspection and administration.
- Replace scattered forms with guided, task-oriented workflows.
- Establish consistent visual hierarchy, spacing, controls and language.
- Keep safety decisions understandable at the point of action, preserving all
  existing authorization, provenance, revision, recovery and consent boundaries.
- Use the same frontend in native desktop and authenticated server browsers.
  This is a frontend usability redesign, not a framework replacement or a new
  backend implementation.

#### Findings and evidence limits

The original assessment inspected components and styling, not a rendered
screenshot or a usability study. The following findings describe that recorded
before state, not the subsequently changed interface. The user waived an
exhaustive before-state inventory; P25.1 instead captures and tests the actual
production result with generated/authorized fixtures. It does not invent before
screens or claim a human usability study.

| Finding | As-recorded evidence | Required design response |
| --- | --- | --- |
| Administrative workflows compete with photos | [LibraryBrowser.svelte](frontend/src/LibraryBrowser.svelte) places discovery, organization, operations, migrations, preservation, duplicate review and grouping disclosures before the grid | Remove the permanent workflow stack from browsing; use dedicated destinations and contextual sheets |
| Navigation mixes concepts | Details and Albums appear alongside Grid, Timeline, Map and other view modes | Use only grid/viewer browsing; make time, location, people and albums combinable filters and keep Details an inspector |
| Technical terminology dominates | Reference-only library, catalog source state, stable IDs, revisions and precision states appear in ordinary browsing | Use task/status language; retain precise technical information in Advanced details |
| Development copy is stale | [App.svelte](frontend/src/App.svelte) still describes imports/uploads as unimplemented | Audit visible capability claims against actual functionality; remove obsolete bootstrap messaging |
| Viewer is a long administrative page | Technical paragraphs precede the image; several forms follow it vertically | Use an image-first canvas, filmstrip and collapsible inspector |
| Controls lack hierarchy | [style.css](frontend/src/style.css) primarily styles global HTML elements; most buttons look equally important | Introduce shared visual tokens and a small set of purposeful control variants |
| Safety information becomes background noise | Repeated explanations of authority, unchanged originals and verification surround routine browsing | Keep short contextual assurances and put full disclosure in the applicable review/approval step |
| Overview starts with accounting internals | [StatisticsOverview.svelte](frontend/src/StatisticsOverview.svelte) exposes long explanations and an eleven-column table | Present readable summaries first, retaining exact accounting in Storage details |
| Page and content scrolling compete | The grid has a fixed/clamped viewport height while preceding forms grow the surrounding page | Let browsing fill the remaining window; preserve virtualized grid scrolling and explicit panel scroll areas |

#### Target information architecture

```text
+-----------------------------------------------------------------------+
| Piclib   [Search your photos........................] Add photos Settings|
+----------------+------------------------------------------------------+
| LIBRARY        | All photos                       Filters  Newest first|
| All photos     | [Travel x] [2024 x]                                  |
| Recently added |                                                      |
|                |                     PHOTO GRID                       |
| ALBUMS         |                                                      |
| Summer trip    |                                                      |
| Family         |                                                      |
|                |                                                      |
| Tags           |                                                      |
| Sources        +------------------------------------------------------+
| Duplicates     | 12 selected    Album   Tags   Compare   More...         |
| Needs attention|                           [background activity status]|
+----------------+------------------------------------------------------+
```

- Keep persistent global search and the unified grid/viewer model from
  section 10.1. Comparison is a contextual tool with its selection requirement
  explained, not another browsing mode.
- Sidebar items select scopes or task destinations, not alternative rendering
  modes. Albums live here; Details becomes an inspector. Distinguish a source
  management destination from the source dropdown used to filter photos.
- Use a compact content toolbar with scope/title, Filters, sort and thumbnail
  size. Date taken, Date added and Filename replace implementation-oriented
  sort labels. Preserve UTC bucketing, partial precision and Unknown semantics;
  show the applicable timezone once and assumptions where relevant.
- Put advanced format, availability and structured conditions inside Filters.
  Active filters remain visible as removable chips. Preserve explicit global
  versus album/folder search scope and compatible filters across view changes.
- Show the batch action bar only for a nonempty explicit selection. Preserve
  stable IDs, actual selected counts, bounded requests and partial outcomes;
  no hidden whole-query selection or implicit retry.
- Surface Activity through a compact progress/attention indicator and a
  dedicated panel with errors, retry and cancellation. Do not hide failures.
- On narrow screens, use a collapsible sidebar and an inspector sheet.
  The view bar may scroll horizontally; search and labels remain accessible.

#### Guided workflows and safety

**Add photos** is the common entry point, with clearly differentiated choices:

1. **Scan a folder:** "Find photos and add them to your library. Files stay
   where they are." Explicit read authorization and scan approval still occur;
   selecting/dropping a path alone does neither.
2. **Copy into managed storage:** "Copy selected photos into Piclib's organized
   folders. Originals stay unchanged." Require an eligible destination,
   separate write consent and review of the exact copy/reuse plan.

Desktop selection and browser upload remain different capabilities. A browser
path is never server filesystem authority. Restricted users get the permitted
existing-source/upload workflow or an explanation, not new root permissions.
Include Takeout/collection detection and coverage review inside this flow;
unsupported Apple adapters must remain explicitly unsupported.

Sources uses readable folder cards with location, scan state, last scan and
photo/file counts. Role changes, forgetting references and write permissions
are explicit advanced actions, never side effects of the Add photos wizard.
Duplicates uses visual comparison, evidence level and understandable outcomes;
do not add permanent photo deletion or promise reclaimable bytes.
Migration infrastructure, recovery journals and low-level preservation tools
remain reachable through Advanced tools rather than the browsing canvas.

Ordinary tag, album and comment edits should not require filesystem-style
warning checkboxes. The user action still submits revisioned catalog commands.
Risk-bearing writes, merges/deletions, role changes and recovery retain their
applicable review/confirmation and server-side fences. A simpler flow must not
auto-approve a destination, bypass a stale plan, overwrite newer work or discard
drafts. Closing a sheet does not erase already committed batch/job outcomes.

#### Viewer and inspector

- Use a full-window image canvas, compact previous/next/zoom controls and a
  bottom filmstrip. The inspector is optional and beside the image on desktop,
  not a stack of forms underneath it.
- Inspector sections: Photo; Tags & albums; Comments; Versions; File
  information; Advanced. Show useful caption/date/location/rating first.
  Put IDs, hashes, revisions, raw extraction and detailed provenance last.
- Remove internal IDs from thumbnail captions. Prefer caption or filename;
  use sparse, accessible badges for RAW, versions and attention states.
- Keep RAW rendering provenance and bounded-preview zoom limits accurate.
  Do not label a scaled preview as original-pixel 100% inspection.
- Retain global search access, representation-specific face geometry, version
  selection, exact source errors, unsaved-draft guards, keyboard navigation,
  filmstrip selection and restored browse position when leaving the viewer.

#### Visual system and interface language

Use the existing Svelte stack and extract only genuinely shared UI patterns.
Do not introduce a large component framework or rewrite working models solely
for appearance.

- Shared tokens for neutral surfaces, text, borders, focus, one accent,
  selection, success, warning and error. Use a charcoal image canvas.
- Spacing scale: 4, 8, 12, 16 and 24 px; consistent control heights and corner
  radii. Default UI text around 14 px with readable secondary text; no essential
  information available only as tiny captions.
- Primary, secondary, quiet and destructive action variants. Use quiet sidebar
  rows and compact toolbar controls rather than full-width bordered buttons.
  Red is for actual destructive actions/errors, not ordinary operations.
- Icons supplement labels; they do not replace required navigation labels.
  Preserve WCAG 2.2 AA contrast, visible focus, keyboard access, non-color
  status indicators and reduced motion. Verify both light and dark themes.
- Prefer "Scan a folder", "File availability", "Loading photos" and
  "Statistics are up to date". Retain precise details through disclosure rather
  than turning unknown/offline/error states into misleading success text.
- Differentiate an empty new library, no search matches, missing authorization
  and failed loading. Each state gets its correct next action.

Settings starts with summaries of library photos, known storage, Drive state
and duplicates needing review, followed by per-year information. Preserve
separate photo/file counts, explicit unknown/last-observed sizes and exact units.
The complete tables, raw bytes, snapshot revisions, rebuild control and exact
contributors remain in Storage details. Do not chart overlapping categories
as a partition, label estimates as guaranteed savings or initiate a scan,
rebuild/provider call merely by opening the sheet. Settings remains modeless
and stable across background updates; restricted tabs use a concise owner-only
explanation rather than repeated disabled action clusters.

#### Acceptance policy

These are proposed gates, not measurements already obtained:

- At 1440x900 and 1024x768 desktop viewports, default browsing has no permanent
  administrative form stack before the photos and no outer page scroll needed
  to reach the grid. The grid occupies at least 70% of the vertical space
  remaining below the application/view bars, including any visible selection
  bar in that denominator. Record actual bounding boxes.
- At a 390x844 browser viewport, no horizontal page overflow; search, view
  navigation, filters, selection actions and inspector remain operable.
  Deliberately scrollable view bars/tables are not page overflow.
- With the inspector closed, the viewer has no administration forms above
  the image or underneath the canvas/filmstrip. Opening the inspector must not
  hide the image or lose selection/drafts.
- Test owner, editor, viewer and revoked/anonymous states; preserve lazily
  mounted private controls, server denial and late-response fences.
- Actual native WebKit and isolated Chrome must exercise the redesigned
  workflows with generated/licensed authorized fixtures and unchanged original
  inventories, hashes and mtimes. Capture before/after screens without secrets
  or personal library data. Chrome alone does not certify native rendering.
- Retain section-13 performance budgets, bounded rendering/queries and coherent
  exact statistics. Record the existing bundle-size advisory as a baseline;
  do not raise warning limits or claim a performance improvement without data.
- With at least three people unfamiliar with Piclib, test finding a known
  photo, scanning without moving files, applying a tag, creating/using an album
  and reviewing a duplicate. Each should complete at least four of five tasks
  without procedural coaching and correctly explain scan versus managed copy.
  Record failures and iterate. If participants are unavailable, human usability
  acceptance is blocked; an LLM walkthrough is not equivalent evidence.

## 11. Commands, media access, and background work

### 11.1 Application surface

Representative typed commands and queries:

```text
Library.GetCapabilities() -> host features and supported formats
Library.AddRoot(request) -> root
Library.StartScan(rootID) -> jobID
Library.ListPhotos(filter, cursor, limit) -> page + revision
Library.GetPhoto(photoID) -> detail + versions + representations + file availability
Visibility.PreviewDenies(photoIDs, principalIDs, action) -> exact-copy impact + policy revision (planned; local admin only)
Visibility.ApplyDenies(previewID, expectedRevision, confirmed) -> audited result/conflict (planned; local admin only)
Comments.List(photoID, versionID?, cursor) -> page + revision
Comments.Create(target, format, source) -> comment
Comments.Update(commentID, format, source, expectedRevision) -> comment/conflict
Comments.Delete(commentID, expectedRevision) -> recoverable deletion
Comments.Restore(commentID, expectedRevision) -> comment/conflict
Versions.Add(photoID, importSessionID, options, expectedRevision) -> version/jobID
Versions.PreviewGrouping(selection, options) -> planID + conflicts + annotation mappings
Versions.ApplyGrouping(planID, expectedRevisions) -> photo + versions
Versions.Update(versionID, title, displayOrder, expectedRevision) -> version
Versions.SetPreferred(photoID, versionID, expectedRevision) -> result
Versions.Detach(versionID, expectedRevision) -> independent photo
Versions.UndoGrouping(groupingID, expectedRevisions) -> result/conflict
Import.CreateSession(request) -> upload/import session
Import.CommitSession(sessionID, options) -> jobID
Import.InspectAppleLibrary(source) -> type/schema + availability + coverage
Import.PreviewAppleLibrary(sourceSnapshotID, options) -> planID + preservation report
Import.ApplyAppleLibrary(planID, expectedSourceRevision) -> jobID
Import.GetMigrationReport(jobID) -> counts + item/field outcomes
Albums.AddPhotos(albumID, selection) -> result
Metadata.Update(selection, edits, expectedRevision) -> result/jobID
Organization.Preview(selection, policy) -> planID + itemized effects
Organization.Apply(planID, expectedRevision) -> jobID
Duplicates.List(kind, cursor) -> candidate page
People.ConfirmFace(faceID, personID, expectedRevision) -> result
Jobs.Get(jobID) -> state + progress + item errors
Jobs.Cancel(jobID) -> cancellation requested
Recovery.Restore(operationItemID) -> jobID
```

Bulk selections use explicit IDs or a server-issued snapshot of a filter,
with an approved count. Destructive work must not silently include new
matches that arrived after approval. Revalidate plans when paths, source
signatures, permissions, or relevant catalog revisions change.

Media endpoints use opaque file/derivative IDs, not user-supplied paths.
Support conditional requests, private caching, bounded concurrent decoding,
and HTTP range requests for large originals where appropriate.
An original is a specific authorized representation/file instance, not a
fallback to any nearby path.

Uploads use bounded chunks or resumable sessions, quotas, checksums, and
expiration cleanup. Stream to staging, never buffer an entire ORF in memory.
Validate decoded dimensions and actual format before commit. Treat uploaded
folder names as untrusted display/path hints; normalize and prevent traversal.
Apple-library archival imports may preserve recognized but undecodable
resources with an explicit unsupported-decoder status instead of requiring a
successful image decode. Archive/folder uploads need bounded extraction,
path/symlink validation, and a complete manifest before library inspection.

Export runs as an explicit job with a manifest. Include originals, sidecars,
or rendered versions as selected; report missing files. Do not silently
substitute previews for originals. Versioned-photo export explicitly offers
the preferred version, selected versions, or all versions; include stable
IDs, labels, relationships, and optionally comments in the manifest. Default
exports omit comments unless requested, so private notes are not accidentally
shared.

### 11.2 Durable jobs

Job states: `queued`, `running`, `cancel_requested`, `cancelled`,
`completed`, `completed_with_errors`, `failed`, and `interrupted`.

- Persist work items and checkpoints before execution.
- Jobs are idempotent under retry and crash recovery.
- Separate I/O, RAW decoding, metadata extraction, and inference pools.
- Default RAW decode concurrency is one until a memory budget is established;
  inference is low priority and pauses while interactive work needs resources.
- Deduplicate work by file revision and pipeline/model version.
- Prioritize visible thumbnails over background analysis.
- Retry transient I/O/tool failures with bounded backoff; require intervention
  for permission errors, unsupported files, and conflicting mutations.
- Emit bounded-rate progress and invalidation events. Reconnect retrieves
  authoritative job state; missed events do not lose work.
- Graceful shutdown stops intake, checkpoints work, terminates workers safely,
  and closes the catalog.

Per-item errors are visible even when the rest of a scan succeeds. Report
"cataloged, preview failed" and "copy verified, metadata sync failed" as
distinct partial outcomes.

## 12. Safety, privacy, and operational requirements

- Filesystem access is scoped to configured roots. Reject traversal and
  symlink escapes, revalidate at open/mutation time, and use race-resistant
  descriptor-relative APIs where the platform supports them.
- Discovery roots are unmanaged and read-only for file operations, regardless
  of catalog edit permissions. Gate organization, file metadata writes,
  duplicate retirement and Drive sync on managed root kind as well as current
  grants; recheck legacy approvals/jobs rather than grandfather unsafe writes.
- Do not permit a backend RPC to execute arbitrary paths, shell commands, or
  metadata-worker arguments from the browser.
- Run server/container deployments as a non-root user. Mount referenced
  collections read-only unless writes were explicitly enabled.
- Bound file size, decompressed pixel count, dimensions, metadata output,
  subprocess time, upload volume, and derivative-cache size.
- Treat decoder input as untrusted; keep native dependencies patched.
  Avoid privileged worker processes.
- Cache keys include file revision, derivative recipe, orientation policy,
  and relevant decoder version. Never expose stale previews across replaced
  file identities.
- Provide configurable cache eviction; catalog data is never a cache.
- Credentials and signing keys live outside version control and logs.
  Recommend OS keychain integration on desktop and protected secret storage
  on servers.
- Core behavior makes no third-party calls. Map services, model downloads,
  Google Drive synchronization or future remote AI are separately disclosed
  and configurable. Drive connection and metadata disclosure require owner
  consent; credentials are excluded from portable exports and backups.
- Use SQLite's supported live-backup mechanism or a quiesced checkpointed
  snapshot, not an arbitrary copy of only the main file during WAL writes.
- Back up metadata/user state and photo originals separately. A database
  backup does not imply the originals are protected.
- Include a restore verifier that checks schema compatibility, roots,
  operation checkpoints, and a sample of file hashes.
- Log structured operation IDs and actionable failures with configurable path
  redaction. Avoid collecting usage telemetry by default.
- Ship dependency notices and an SBOM. Review libraw-go's LGPL-2.1-only licensing
  and distribution/relinkability requirements,
  go-exif's MIT license and transitive dependencies, model/weight licenses, ONNX Runtime dependencies,
  and any codec restrictions before distribution.

### 12.1 Google Drive synchronization protocol

- Use the official Drive API through a narrow adapter, with an explicit
  feasibility packet for OAuth desktop/server flows, folder selection,
  minimum usable scopes, API limits and credential packaging. Prefer
  `drive.file` where it supports the selected-folder workflow; broader scopes
  need documented justification and renewed owner consent. No implicit
  public sharing, Google Photos access, mounted-drive helper or shell tool.
- Bind a selection to account identity, local root/subtree and remote folder
  ID, not names. Reject overlapping local/remote selections, symlink escapes,
  cross-account confusion and adoption of unrelated existing remote content.
  Drive allows duplicate names: remote file IDs and stored mappings are
  authoritative; path/name equality is not identity. Reject shortcuts and
  native Google document types as photo payloads.
- Store provider credentials in OS keychain or protected server secret storage,
  never in synced manifests, browser DTOs, logs or catalog backups. Reconnect
  after restore requires fresh account/folder confirmation; restored sync
  selections are disabled and their baselines are evidence, not current proof.
- Reuse durable jobs and verified local filesystem operations. Snapshot the
  approved source signatures/revisions, hash bytes while streaming, stage
  remote downloads and revalidate both sides before publication. Transfer a
  bounded number of files/bytes concurrently; expose per-selection quotas,
  cancellation, timeouts, exponential backoff and actionable auth/quota errors.
- Resume interrupted provider sessions only after verifying their identity,
  source revision and committed remote result. Persist intent before network
  publication and reconcile ambiguous upload responses using stable operation
  identifiers before retrying; never create unbounded duplicate remote files.
  Use provider revision/precondition support only after its exact semantics
  are verified; otherwise stage a new revision/object and require conflict
  review rather than silently overwriting.
- Treat provider checksums according to their documented algorithm, not as
  SHA-256. A file is verified only with a documented matching-content proof;
  download/read back when necessary. Recheck remote metadata revision after
  transfer. Publish a manifest generation only after its payload inventory
  is verified; record partial runs honestly and retain prior baselines.
- Keep portable manifests schema-versioned and bounded, with library/export
  namespace, entity IDs, relative paths, hashes, field provenance and common
  baselines. Do not sync live SQLite/WAL, credentials/sessions, AI keys/vectors,
  caches, recovery areas or arbitrary external paths. Apply untrusted metadata
  only through validated native import/conflict paths, never direct SQL.
- Support paginated full reconciliation before incremental change cursors.
  Expired cursors trigger a full comparison, not deletions. Missing permission,
  partial pages, quota errors or disconnected local roots cannot advance a
  complete baseline. Detect remote edits by other apps and Piclib instances;
  no distributed lock or whole-tree atomicity is claimed.

## 13. Performance and quality targets

These are proposed acceptance targets, not claims about existing code.

Reference benchmark: 8-core CPU, 16 GB RAM, local NVMe storage, a 20,000-photo
catalog with 30,000 file instances, and a documented mixture of JPEG and
Olympus ORF fixtures. Also run a 100,000-photo/150,000-file stretch test to
identify scaling limits without making that the primary product workload.
Remote tests use a LAN with 20 ms or lower round-trip latency. Record OS,
codec/model versions, cache state, sample sizes, and percentiles with each run.

| Measurement | Acceptance target |
| --- | --- |
| Open existing catalog to usable navigation | <= 3 s, excluding first scan/migration |
| Indexed filter first page of 200 photo DTOs | p95 <= 300 ms backend time |
| Warm visible grid of 100 cached thumbnails | p95 <= 1 s desktop; <= 2 s reference LAN |
| Timeline scrolling with analysis running | p95 frame time <= 33 ms on reference client |
| Idle backend RSS, excluding external workers | <= 250 MiB on reference catalog |
| Default aggregate libraw-go live-buffer reservations | <= 256 MiB per tools instance; caller/GC memory is outside this quota |
| Cancellation acknowledgement | <= 1 s at cooperative checkpoints; blocked I/O/codecs cannot be hard-killed in-process |
| Organization correctness | Zero overwrites or unverified source retirements |
| Recovery | No committed file associations lost in injected checkpoint crashes |

Do not promise a universal photos-per-second scan rate: RAW sizes, network
storage, camera models, and AI configuration dominate. Benchmark inventory,
hashing, metadata extraction, preview generation, and face analysis separately
in files/s and bytes/s, with cold/warm runs. Keep browsing interactive while
background work runs.

Bound request page size, event rate, queue depth, and in-memory image count.
Use persistent indexed candidate retrieval for large similarity/face datasets;
do not load the complete library's pixels or embeddings into the UI.

## 14. Validation and acceptance scenarios

### Automated testing

- Unit tests: pairing rules, date precedence, path templates, filter queries,
  selection snapshots, match classification, face transforms, and job states.
- Identity tests: integer/Base32 round trips, automatic growth across
  `z`/`10`, `zz`/`100`, and `zzz`/`1000` boundaries with unchanged existing
  IDs/filenames, canonical encoding/overflow rejection, transactional concurrent
  allocation, no reuse of published IDs, alias resolution, backup counter
  recovery, cross-library remapping, restart persistence, and consistent IDs
  across rename/move/metadata edit. Test ambiguous hash matches, reused
  filesystem IDs, and replacements at an existing path without annotation
  leakage.
- Managed naming tests: mandatory full ID/date/description, partial/unknown
  dates, empty/non-ASCII descriptions, readable spaces/case and path limits,
  Windows-reserved names, case-insensitive collisions, version/format/copy
  qualifiers, UTC day rollover, assumed/source timezones, daylight-saving
  ambiguity, unconditional seconds and minute-precision formatting, and unchanged IDs
  when descriptions or dates are corrected.
- Comment tests: literal plain text, safe Markdown preview, no remote image
  requests, unsafe links/HTML rejection, revision conflicts, deletion/restore,
  search index updates, and source-preserving export/import.
- Version tests: later grouping, multi-version group collisions, preserved
  RAW/JPEG pairs, annotations and memberships, preferred-version ownership,
  stable numbering, detach/undo conflicts, and zero file mutations.
- SQLite integration tests: migrations, constraints, interrupted writes,
  library locking, backup/restore, and cursor pagination under updates.
- Filesystem tests: read-only sources, full disks, disconnects, case
  collisions, Unicode paths, long paths, symlink escapes, concurrent external
  edits, and cross-volume copy/move behavior.
- Native fixture tests: consented/licensed Olympus ORF samples from several
  camera generations; portrait orientation; embedded-preview crops; camera
  JPEG pairs; corrupt files; metadata-only variations.
- Apple migration fixtures: versioned Aperture and Photos packages with known
  source counts/metadata, originals plus edits, project/album hierarchies,
  captions/keywords/ratings, people/face transforms, RAW/JPEG pairs,
  referenced paths, iCloud-only originals, preview-only edits, Live Photo
  companions, trash, unsupported formats, and unknown schema detection.
  Test closed/live-WAL snapshot handling, interrupted/repeated imports,
  overlapping libraries, user-edit conflicts, and source package hashes
  unchanged. Run offline copied-library import on both Linux and macOS.
- Metadata tests: round-trip XMP and opted-in JPEG edits, unknown namespace
  preservation, maker-note/ICC retention, unchanged compressed pixels,
  external-edit conflicts, and changed content hashes.
- Fault injection after every file-operation checkpoint, including the
  destination-published/catalog-not-yet-committed boundary.
- Frontend tests: selection, stack expansion, keyboard alternatives,
  drag/drop intent, accessibility, browser upload limitations, visible view
  navigation, persistent global search, and state preservation across views.
- Native build and runtime tests on the required Linux/macOS platform matrix;
  run the exact same executable artifact in desktop, server-only, and combined
  modes, with no display server for headless tests on both operating systems.
- Mode tests: explicit CLI precedence, contradictory flags, absent/empty
  display variables, Wayland-only sessions, stale displays, bind errors,
  no eager GUI initialization in server mode, runtime listener start/stop,
  keep-server-running after window closure, and graceful process shutdown.
- Server access tests: unauthenticated API/media/event/upload rejection,
  CSRF/origin enforcement, expired sessions, path traversal, upload limits,
  denial of direct unprotected listener access, and isolation of desktop
  bootstrap credentials/native capabilities from browser sessions.
- Performance regression runs against the reference catalog.
- Multi-user tests: simultaneous authorized clients in server-only and combined
  modes, viewer/editor/owner route coverage, lost-update conflicts, actor
  attribution, event isolation, actor-bound approvals, revocation during jobs
  and bounded fair admission. Preserve the single-backend lock.
- Planned picture-visibility tests (Phase 27): local-admin versus named-browser
  trust, direct/aliased/child/media access, pre-pagination filtering and exact
  authorized counts, known/new exact copies, unverified evidence quarantine,
  grouping/detach/undo, username changes and all devices/tokens. Recheck policy
  during in-flight reads/downloads, cached responses, events and jobs; exercise
  restore and remote-owner escalation routes. A localhost/reverse-proxy browser
  remains a restricted remote principal.
- Remote enrollment tests: token exchange/rotation, wrong/replayed/expired
  number matching, unsolicited requests, rate limits, absent GUI, secure cookie
  attributes, exact configurable expiry using a controllable clock, restart
  persistence, logout/revocation and backup-restore session invalidation.
- Takeout tests: supported real consented/license-compatible variants plus
  synthetic malformed/oversized JSON, multipart/archive traversal, Unicode and
  ambiguous naming, repeated exports, valid zero GPS, capture/upload distinction,
  idempotence, local-edit conflicts and source-byte immutability.
- Type-aware discovery tests: one parent containing ordinary photos, Apple
  libraries and Takeout collections, including multi-product Takeout wrappers,
  misleading names and ambiguous boundary evidence. Verify independent sibling
  classification, inherited type throughout each collection, no nested
  cross-format probes/dispatch or duplicate traversal, unsupported-adapter
  isolation, persisted scope across resume/reimport and unchanged safety limits.
- Drive tests: deterministic adapter faults plus an explicitly authorized
  disposable real Drive folder; two-way create/update, metadata-only changes,
  duplicate names, concurrent remote edits, interrupted/resumed transfers,
  ambiguous responses, account revocation, expired cursors, quotas, unavailable
  roots and reviewed deletion/recovery. No personal folder used as a fixture.
- Statistics tests: exact counts/bytes/year reconciliation on known fixtures,
  overlapping photo categories, unique versus instance bytes, duplicate keeper
  allocation, unknown/offline sizes, metadata-only divergence, date corrections,
  moves, grouping/undo, sync transitions and incremental-versus-rebuild parity.
- Discovery/import tests: multiple unmanaged roots with no managed destination,
  nesting/overlap rejection, rescan/rename reconciliation, album changes without
  source writes, and duplicate evidence before import. Import selected files
  with verified duplicate reuse, metadata conflict review, restart/idempotency
  and original hash/path/mtime preservation. Exercise direct mutation APIs and
  legacy queued approvals to ensure unmanaged source writes remain fenced.
- Tag tests: Unicode normalization/collisions, zero/many assignments, repeated
  apply/remove, mixed-selection batch semantics, rename/merge/delete/restore,
  concurrent edits and role checks. Verify exact assignments after restart,
  filtering, grouping/undo and portable/approved Drive round trips, without
  rewriting unmanaged files or losing scope-specific keyword provenance.

### End-to-end release gates

1. **Non-destructive scan:** scan a mixed source tree; hashes and paths of all
   originals remain unchanged.
2. **Exact copies:** three byte-identical files appear as one content group
   with all locations; cleanup retains the approved keeper and is restorable.
3. **Lower-resolution copies:** resized and recompressed JPEGs appear as
   candidates, not automatically deleted or merged with similar burst shots.
4. **ORF + JPEG:** confirmed pairs display as one photo, expand to both
   representations, and export the selected originals without conversion.
5. **Organization:** dry-run and applied results agree; sidecars follow;
   collisions never overwrite; changed sources invalidate the plan.
6. **Interruption:** terminate during copy, publication, catalog commit, and
   source retirement; restart produces either verified completion or an
   actionable recovery state, without unverified data loss.
7. **Metadata enrichment:** corrected dates/location work in timeline/map;
   ORF bytes stay unchanged; sidecar errors remain visible; JPEG writes occur
   only after opt-in and retain a backup.
8. **People:** manual labeling works without models/network; AI suggestions
   require confirmation; biometric deletion and its backup limitations are
   accurately represented.
9. **Deployment parity:** the same catalog workflows work in desktop and
   authenticated server mode; browser uploads never assume client paths are
   server paths.
10. **Unavailable originals:** unplug a source drive; albums and cached
    browsing survive, exports clearly report unavailable files, and no
    missing-file cleanup is triggered by the disconnected root.
11. **Comments:** create plain-text and Markdown comments on a photo and v2;
    restart and search for their text globally. Edit/conflict/delete/restore
    and export preserve source and scope; Markdown executes no content or
    automatic remote fetches, and image hashes remain unchanged.
12. **Later version grouping:** import pictures independently, group as
    v1/v2/v3, choose a preferred edition, compare, and detach/undo. Preserve
    files, RAW/JPEG associations, comments, albums, and stable IDs; label
    collisions and metadata conflicts require explicit resolution.
13. **Navigation and search:** labeled view destinations remain visible on
    desktop and accessible on narrow screens. Global search is available at
    the top in every view, includes comments and versions, and remains
    library-wide unless the user explicitly selects a scope.
14. **Linux/macOS:** install and run the required native packages; complete
    scan, ORF viewing, comments, version grouping, and recovery in desktop and
    headless server mode using the same executable on each operating system.
15. **Runtime modes:** the same artifact supports `--server`, explicit desktop,
    and combined use. On Linux with both display variables absent, auto
    selects loopback-only server before native GUI initialization; a
    Wayland-only session still selects desktop.
16. **Desktop-activated server:** start authenticated browser access from the
    UI, change a photo from either client, and observe consistent updates.
    Stop browser access without losing desktop work; close the window and
    deliberately keep serving; explicit Quit checkpoints and stops all work.
17. **Durable picture identity:** discover/reference and import pictures,
    rename/move them inside and outside Piclib, restart, and rescan.
    Unambiguous reconnections retain IDs, comments, albums, and versions;
    ambiguous cases request relinking rather than silently reassigning IDs.
    A content-changing edit with preserved trusted linkage retains the ID.
18. **Managed names:** organize an ORF/JPEG pair and another edition using
    `YYYY-MM-DD - hh-mm-ss - <description> (<ID>)` in UTC with short counter
    IDs. Seconds are always present when time is known, independent of other
    photos. Correct the description/date and approve a
    rename; stable identities and sidecar associations remain intact.
19. **Apple library preservation:** migrate fixture-backed Aperture and Photos
    libraries on Linux/macOS, reconciling source totals and field coverage.
    Preserve supported albums, corrected metadata, versions, people, and
    original bytes; identify unsupported/missing resources and recipes.
    Reimport and fill a formerly missing original without changing Piclib
    IDs or duplicating annotations. Source packages remain untouched.
20. **Shared library:** owner, editor and viewer connect simultaneously in
    headless and combined modes. Concurrent metadata edits cannot silently
    overwrite each other; viewer mutations and cross-user approval reuse fail.
    Revoking a user fences their sessions, events and active jobs.
21. **Remote access:** exchange a scoped token or complete explicitly approved
    desktop number matching. Verify default 30-day and configured expiry,
    wrong/replayed challenges, headless fallback, restart behavior and immediate
    revocation. No unauthenticated route reveals library data.
22. **Takeout preservation:** import supported Takeout fixtures, review
    ambiguous JSON associations, reconcile source/media/metadata totals and
    reimport without duplicated annotations or overwritten user corrections.
23. **Two-way Drive sync:** synchronize an owned managed subtree and approved
    metadata with a disposable Drive folder. Exercise changes from each side,
    simultaneous conflicts, staged downloads, interrupted retry and separately
    reviewed deletions; verify hashes and recovery. No unmanaged file,
    credential or excluded annotation is transferred.
24. **Settings totals:** reconcile known photo/file counts and exact byte
    sizes across managed/unmanaged, sync and duplicate categories and all
    year buckets. Drill-down matches aggregates; offline/stale/unknown values
    are explicit and opening Settings performs no provider or source scan.
25. **Discover before import:** add two unmanaged folders with duplicates
    before configuring managed storage. Scan, browse and change album/tag
    membership without changing original bytes, paths, sidecars or mtimes.
    Import a selection into managed storage, reuse only verified exact copies,
    retain IDs/annotations and prove interrupted retry is idempotent.
    Duplicate cleanup can affect approved managed instances only.
26. **Many-to-many tags:** apply many tags to one photo and one tag to many
    managed/unmanaged photos. Exercise mixed-selection add/remove, rename,
    merge, delete/restore, any/all/exclude filtering, global search, restart
    and portable round trips. Unrelated assignments and files stay unchanged.

## 15. Delivery sequence

The milestones below define product outcomes. The LLM execution plan later
in this section breaks them into dependency-ordered implementation packets.
Implement one packet at a time; a milestone is not a single agent prompt.
Apply the macOS ARM64-only execution policy in section 4.5 to all milestones
and phase exit gates below. Keep Intel/Linux requirements as deferred
acceptance work rather than expanding the current implementation scope.

### Milestone 0: feasibility and native packaging

#### Early Svelte photo-grid decision gate

Build a small Svelte 5/TypeScript/Vite prototype first, integrated into both
the Wails webview and browser HTTP host. Use paged data representing the
20,000-photo reference catalog, with real thumbnails covering portrait,
landscape, and panoramic aspect ratios. Synthetic catalog records are
acceptable for layout scaling, but do not use placeholder rectangles alone
as evidence of image-loading performance. Run the 100,000-photo stretch
dataset separately and report its limits.

The prototype must demonstrate:

- Virtualized square and aspect-preserving grids with bounded mounted items.
  At a fixed viewport, mounted photo cells remain limited to the visible
  rows plus a documented fixed overscan, independent of total catalog size.
- Thumbnail-size changes and responsive resizing without losing the visible
  anchor, stable-ID selection, or producing persistent overlaps/gaps.
- Modifier/range selection across unloaded pages, keyboard navigation, and
  correct focus restoration after opening and closing a viewer.
- Photo/version stack badges, expansion, and mixed thumbnail aspect ratios.
- Internal drag/drop to an album, external file drops, and menu/keyboard
  alternatives, respecting desktop versus browser capabilities.
- Persistent global search and visible view navigation with preserved query,
  scope, selection, and scroll state.
- Loading/error placeholders and cancellable bounded image requests during
  rapid scrolling; full-size originals are not loaded for grid thumbnails.
- The section-13 warm-grid latency targets and p95 scrolling frame time
  <= 33 ms on the reference client, including while background progress and
  catalog invalidation events arrive. Measure the grid in Linux/macOS Wails
  webviews and supported browser configurations, not just a Vite dev server.

Record measurements, component compatibility/maintenance concerns, and
accessibility findings in the milestone result. Proceed with Svelte if the
gate passes. For failures, isolate layout, decoding, transport, or backend
bottlenecks before blaming the framework; changing frameworks does not fix
those automatically.

If a blocking Svelte-specific grid/component issue remains after a focused
fix attempt, evaluate a small React grid against the same dataset,
interactions, and measurements. Switch the frontend only if that comparison
resolves the blocker and passes the gate; otherwise report the unresolved
constraint rather than assuming React succeeds. Settle this decision before
building the remaining production screens and remove the unused prototype
implementation after the decision.

#### Runtime and native integration gate

Prove one executable per OS/architecture running as Wails desktop, headless
HTTP server, and both together, using the same frontend and HTTP API.
Validate deferred GUI initialization, display autodetection, runtime listener
controls, authenticated API/events/media, filesystem drop versus browser
upload, streaming an ORF upload, isolated libraw-go ORF previews on each
target, EXIF/container and separate XMP-adapter round trips before enabling
metadata writes, and SQLite extensions/backups.
Probe representative user-consented Aperture and Photos package snapshots,
identify schemas/resources, and establish an adapter compatibility matrix
and field-coverage baseline before promising metadata-complete migration.
Exercise the required Linux/macOS architecture and display/headless matrix
and document minimum OS versions and native dependency packaging.

Exit gate: documented pinned versions, redistribution approach, sample
fixtures, reproducible builds, proven same-artifact mode switching on
Linux/macOS, an evidence-based Svelte-or-React frontend decision with the
photo-grid gate passing, and no unresolved remote-access boundary.
Do not build the rest of the product on an unproven transport or RAW pipeline.

### Milestone 1: safe library foundation

Catalog, reference-only scans, explicit copy imports, thumbnail generation,
durable compact photo/version/representation/file-instance IDs and rename
reconciliation,
ORF/JPEG viewing, manual pairing, grid/list/viewer, visible view navigation,
persistent global search, plain-text/Markdown comments, explicit version
creation and later grouping, persistent jobs, missing-root handling, and
protected server access on Linux and macOS, including CLI mode selection,
Linux auto-headless behavior, and desktop Start/Stop server controls.
Include read-only Aperture/Photos package inspection, source identity
mappings, original/preview availability, and a migration preservation report.
Expose later views in navigation
with a clearly labeled unavailable state until their milestones ship.

### Milestone 2: organization and redundancy

Full hashes, exact-copy review, suggested resized/related images,
organization dry runs with date/ID/description filenames, journaled copy/move
operations, recovery area, and
fault-injection validation.

### Milestone 3: enrichment and alternate views

Albums/smart albums, timeline, manual locations/map integration, metadata
provenance and sidecars, optional JPEG synchronization, manual people
labeling, compare view, and portable exports.
Deliver metadata-rich Aperture/Photos adapters with versions, hierarchy,
source corrections, supported face metadata, repeat-import reconciliation,
and explicit preservation of unsupported recipes/resources. This is a
first-release requirement, not merely an optional future importer.
Extend global search across all enrichment data and validate version-aware
comparison and comment/version exports.

### Milestone 4: optional intelligence and preservation

Local face detection/recognition, calibrated suggestion queues, improved
similarity matching, portable export, safe metadata synchronization,
backup/restore UX, and operational documentation.

### Milestone 5: discovery-first organization, shared access, and enrichment

Clear managed/unmanaged separation, any number of discover-in-place roots,
catalog-only album organization and explicit deduplicated managed imports.
Named concurrent users, owner/editor/viewer authorization, token and optional
desktop-approved number matching, configurable 30-day-default sessions,
Google Photos Takeout import, and two-way managed-subtree Drive sync with
explicit conflict/deletion review. Deliver Settings totals and per-year
count/size breakdowns with exact category semantics, plus complete many-to-many
tag management, bulk assignment and filtering. Drive is opt-in; its absence
never blocks local discovery, album or tag workflows.

### Milestone 6: photo-first usability and final release hardening

Implement the section-10.7 usability redesign as Phase 25 before final release
hardening. Reorganize existing capabilities, validate actual native/browser
screens and ordinary tasks, and preserve the feature/safety acceptance already
earned. A CSS-only reskin does not satisfy this milestone.

After required feature acceptance, run full accessibility, security-boundary,
performance, upgrade/restore and clean-install gates; produce signed/notarized
native packages and documented server/container artifacts on verified targets.
Remote AI, general-purpose cloud replication and image editing remain separate
future designs, not hidden additions to this roadmap.

### LLM execution plan

#### Execution rules

1. Treat this specification as the requirements baseline. Read the relevant
   sections and existing implementation before each packet; do not reconstruct
   requirements from memory or silently revise them to fit a library.
2. Execute one numbered packet at a time, keeping the application buildable.
   The phases are dependency boundaries, not instructions to implement an
   entire subsystem in one session. Split a packet further if it cannot be
   implemented and validated within one focused session.
3. Give each packet a concrete input, bounded change, explicit exclusions,
   targeted tests, and an observable exit condition. Complete the backend,
   transport, UI, and documentation surfaces directly involved in that
   packet; do not leave a button connected to a placeholder implementation.
4. Add failing regression/acceptance tests before changing established
   behavior where practical. Run the smallest relevant tests plus affected
   builds/type checks. Run broader checks at phase boundaries.
5. Introduce schema tables, abstractions, dependencies, and UI screens only
   when their packet needs them. Use migrations from the beginning, but do
   not scaffold every future package or build a plugin framework.
6. Never use a user's only copy of a photo/library as a write-test fixture.
   Use temporary destinations and licensed/consented copies. Hash source
   fixtures before/after any read-only or migration acceptance run.
7. Mocks can test contracts but cannot establish Wails headless compatibility,
   libraw-go camera/mode support, Apple schema compatibility, or filesystem durability.
   Require real runtime/fixture evidence for those gates.
8. No non-loopback listener until its authentication/origin/authorization
   tests pass. No source mutation until the verified operation engine's
   fault-injection tests pass. Do not bypass these gates for a demo.
9. Report unavailable OS runners, camera samples, or Apple package fixtures
   as blocked checks. Cross-compilation, empty fixtures, skipped tests, or
   successful JPEG decoding are not substitutes. During ARM64-only work,
   distinguish deferred Intel/Linux checks from blockers on macOS ARM64.
10. Finish each packet with an evidence-based handoff. Mark incomplete
    work explicitly. Do not automatically start another phase or commit
    changes unless the execution request authorizes it.

The ordering favors read-only vertical slices first, then reversible catalog
editing, then file mutation, then legacy migration and optional intelligence.
The framework and native runtime feasibility decisions happen before broad
UI investment.

**2026-11-13 roadmap amendment (revised for discovery and tags):** phases
00-17 retain their IDs and historical implementation evidence. New Phase 18
delivers discovery-first managed/unmanaged workflows, auditing/reusing existing
scan/import primitives rather than assuming this complete UX already exists.
The previously planned phases 18-22 move one step to 19-23 respectively.
A dedicated tags phase is Phase 24. At that amendment, final release hardening,
originally Phase 18 and then Phase 23, moved to Phase 25.
Phase 18's native discovery/import, Phase 19's concurrent shared-user and
Phase 20's enrollment/session implementations were delivered at amendment time;
phases 21-24 were then planned. Their subsequent delivery evidence is recorded
below.
Historical Phase 06 single-owner and restart-invalidated-session descriptions
remain evidence of that delivery; Phase 19 supersedes the single-owner boundary,
and Phase 20 explicitly supersedes browser restart invalidation. The blocked real
Phase 15 Apple adapters remain blocked; the new Takeout path reuses its native
infrastructure without claiming Apple compatibility.

**2026-11-14 GUI usability amendment:** phases 00-24 retain their IDs and
historical evidence. New **Phase 25** implements the section-10.7 photo-first
redesign. Final hardening moves to **Phase 26**; its original three release
packets, most recently P25.1/P25.2/P25.3, become P26.1/P26.2/P26.3.
P25.1-P25.6 are delivered under the user's direct-production amendment.
P25.7 automated usability/regression and large-library gates are verified on
the recorded macOS ARM64 host. Its remaining prerequisite is the five-task
study with at least three unfamiliar people, explicitly blocked with user
approval. Automated checks cannot substitute for participants; Phase 26 is
not made eligible by this automated delivery.

**2026-11-15 picture-visibility amendment:** add **Phase 27** for named remote
user picture denies and trusted local implicit administration. Preserve all
existing phase/packet IDs: Phase 27 is a feature prerequisite for the existing
Phase 26 release-hardening packets, despite its higher number. Execute by
dependencies, not numeric order. Phase 27 can proceed from its own delivered
prerequisites while Phase 25's human gate remains blocked; it neither completes
that study nor waives Apple/provider/platform acceptance.

Dependencies, not phase numbers,
determine readiness: Takeout, baseline statistics and tags can proceed
independently after their listed prerequisites; P23.3 needs Drive acceptance.
The discovery phase can use existing tags without depending on the later
complete tag-management phase. Final Phase 26 cannot bypass any required
feature, real-fixture or target-platform gate.
Within each new phase, packets execute in listed order and depend on the
preceding packet's verified outcome in addition to the phase prerequisites.

#### Phase 00: Reproducible project and test harness

Prerequisites: none.

- **P00.1:** Establish the Go module, pinned Wails v3 integration, Svelte
  5/TypeScript/Vite frontend, embedded assets, dependency lockfiles, and
  standard build/test/type-check commands.
  Use the experimental Wails `purego` backend with `CGO_ENABLED=0` and the
  `purego,production` build tags on Linux/macOS. Verify the built artifact
  and real GUI runtime; retain native GTK/WebKit runtime dependencies and
  keep future LibRaw worker requirements separate from the CGO-free host.
- **P00.2:** Add temporary-library/fixture helpers and Linux/macOS CI jobs.
  Separate unit, native integration, GUI smoke, and performance tests so
  missing prerequisites cannot appear as successful coverage.

Exit: a clean checkout can build the minimal application and run an actual
test on each required runner. No photo catalog, importer, or speculative
domain framework is needed yet.

Implementation handoff (2026-11-11): the Phase 00 scaffold, fixture/test
harness, and pinned Linux/macOS CI jobs are implemented. The host defaults
to CGO-free `purego,production` builds. Local Apple Silicon and translated
Intel macOS build/unit/native/GUI/benchmark checks pass; clean Ubuntu x86-64
container build/unit/native/benchmark checks pass. Linux container GUI
execution is blocked by WebKit namespace restrictions, not marked successful.
Native [CI run 43103354756](https://github.com/otuschhoff/piclib/actions/runs/43103354756)
passes all six jobs on Ubuntu 24.04, macOS 15 Apple Silicon, and macOS 15 Intel,
including real rendered-frontend GUI tests on each platform. Ubuntu CI grants
user namespaces only to the exact test executable through AppArmor, retaining
WebKit's sandbox and system-wide restrictions. The Phase 00 exit gate is met.
See the validation record in [README.md](README.md).
That Phase 00 handoff did not claim runtime-server capability; Phase 01 below
adds it.

#### Phase 01: Prove one executable and safe runtime hosting

Prerequisites: phase 00.

- **P01.1:** Implement configuration parsing and pure mode resolution tests
  for CLI precedence, contradictory flags, Linux X11/Wayland environment
  combinations, and macOS explicit server behavior.
- **P01.2:** Start a minimal Go HTTP host with embedded assets; initialize
  Wails only for desktop operation. Use the same built artifact for desktop,
  server-only, and combined smoke tests.
- **P01.3:** Prove a protected desktop bootstrap/session exchange, event
  connection authentication, isolated native capabilities, dynamic browser
  listener Start/Stop, and keep-running/quit lifecycle. Use fixture data only;
  keep browser access loopback-only until phase 06.

Exit: native Linux/macOS tests prove no display is initialized in server
mode, a Wayland-only session still selects desktop, and both clients can use
the same minimal service. Record required shared libraries and pinned Wails
behavior. If eager initialization prevents headless startup, stop and resolve
that architecture decision; do not quietly produce separate mode binaries.
For the current macOS-first execution, prove desktop, server-only, and
combined behavior on macOS; defer Linux display autodetection and native
Linux runtime validation until the Linux workstream resumes.

Implementation notes (2026-11-11): the CGO-free executable selects its mode
before Wails initialization and serves the embedded UI, typed HTTP API, and
authenticated SSE events from shared Go services. Desktop uses an ephemeral
loopback listener and a single-use 60-second fragment bootstrap exchanged
for an independent desktop session; the fragment is removed immediately.
Browser access uses a separate loopback listener with one-time owner codes
in a private, atomically rotated state file. Host/Origin checks, strict JSON,
session-bound CSRF, session expiry, and listener-specific capability checks
apply before commands. Browser clients never receive native window APIs.

CLI values override an explicitly selected JSON config and defaults.
Only literal loopback binds are accepted until phase 06. A private library
state directory and OS-held process lock establish single ownership without
introducing a speculative photo catalog. The desktop provides listener
Start/Stop, visible bind errors, and native Close/Keep-running/Quit controls.
Tests exercise the same compiled artifact in all three modes, shared state
after hiding the native window, authenticated events, listener/session
revocation and restart, and graceful signal shutdown. The in-memory runtime
probe is explicitly not photo data. See [README.md](README.md) for commands,
operational boundaries, and the validation record.

Phase 01 exit evidence:
[native CI run 43107185750](https://github.com/otuschhoff/piclib/actions/runs/43107185750)
at commit `0f4a52576a974351cf0b123a084509308df7601f` passes all six jobs,
including native macOS 15 Apple Silicon and Intel desktop/combined GUI
lifecycle tests and same-artifact server-only tests. Local repeated
race/lifecycle tests and real-browser pairing/reload checks also pass.
The macOS-first gate is complete; passing retained Ubuntu regression jobs
does not expand the deferred Linux delivery scope. The subsequent ARM64-only
direction supersedes that historical platform matrix.

#### Phase 02: Prove native imaging and metadata tooling

Prerequisites: phase 00.

Historical implementation milestone: its native LibRaw worker and acceptance
results remain evidence for that backend only. The 2026-11-12 libraw-go
migration in section 6 supersedes that RAW dependency and packaging; the
old C7070WZ/E-P3 acceptance is not evidence for the replacement backend.

- **P02.1:** Implement the narrow supervised LibRaw worker protocol, native
  build/package wiring, bounded resource use, and actionable per-file errors.
- **P02.2:** Exercise real Olympus ORF embedded-preview and decode paths,
  orientation/crop handling, JPEG input, corrupt samples, and cancellation.
- **P02.3:** Implement read-only structured go-exif extraction and verify
  required SQLite capabilities, including FTS5 and live backup support.
  Keep file metadata writes disabled.

Exit: real fixtures produce identified, correctly oriented previews and
metadata on required platforms. Worker timeout/crash does not kill the host.
JPEG-only or mocked success does not satisfy the ORF gate.

Status (2026-11-11): complete on the active macOS 15+ ARM64 target.
Intel macOS and Linux builds/tests are deferred, not claimed as Phase 02
coverage. All current CI jobs are ARM64-only and assert runner architecture.

Implementation/handoff:

- The Go/Wails host remains `CGO_ENABLED=0` with `purego,production`.
  A separately compiled C++ worker statically links pinned LibRaw 0.22.0's
  reentrant library. Metadata now uses go-exif v3.0.1 in an internal child
  mode of the CGO-free Piclib binary, with fixed arguments and inherited
  read-only input. No ExifTool/Perl is packaged or required. Checksummed
  setup is explicit; runtime performs no downloads.
- Worker protocol v1 accepts only identify/thumbnail/sensor-decode operations
  on an inherited read-only descriptor and returns bounded JSON plus an
  exact-length JPEG/RGB payload. The supervisor serializes native work,
  limits output/time, samples RSS, kills failed workers, and reports errors.
  Sampling is not a hard OS memory cap; isolation is not an OS sandbox.
- Real CC0 Olympus C7070WZ and E-P3 fixtures exercise both embedded and
  full-resolution sensor paths. Tests verify camera metadata, actual output
  pixels, orientation exactly once, too-small-preview fallback, truncation,
  in-flight cancellation within one second, and successful subsequent work.
  JPEG orientations 1-8 are checked independently.
- Derivative provenance preserves sensor/active-area dimensions, orientation
  basis, recipe, warnings, fallback, and aspect discrepancy. Embedded sensor
  crop mapping is explicitly unknown; decoded output uses LibRaw's active
  area, not additional camera default crops or Apple edit recipes. This is
  a preview recipe, not color-managed master development.
- The standalone `--inspect`/`--preview-out`/`--raw-decode` path exercises
  the actual packaged host without GUI, HTTP, or library initialization.
  Derivatives are exclusive new files; originals are never overwritten.
  The complete native bundle includes source, licenses, and relink inputs.
- Pure-Go modernc SQLite proves foreign keys, busy timeout, WAL, FTS5, and
  actual online backup of committed uncheckpointed WAL pages while a
  separate writer transaction is active. The snapshot excludes uncommitted
  data; that writer subsequently commits successfully. Backup cancellation
  removes partial output and existing destinations are rejected.

Re-evaluation corrected inherited-descriptor offset reuse, an embedded
`bytes.Buffer.ReadFrom` bypass of the output limit, active overflow
termination, and the recovery test's unrealistically short timeout under
race instrumentation. Local ARM64 package/check/native/GUI/imaging/benchmark
gates and three repeated focused race runs pass. Go modules, production npm
audit, actionlint, actual ARM64 artifacts, and system-only worker links were
verified. Subsequent native ARM64 [push CI](https://github.com/otuschhoff/piclib/actions/runs/43116303470)
and [PR CI](https://github.com/otuschhoff/piclib/actions/runs/43116347766)
at `fb4a5c2d9dfb539181ecc0789c9252e7f91ab874` each pass all three jobs,
including real ORF/metadata/SQLite and rendered desktop checks.
See [README.md](README.md) for commands, numerical limits, and evidence.

Metadata adapter revision (2026-11-12): go-exif replaces the original
ExifTool implementation and packaging. The linked Phase 02 remote runs
above validate the earlier ExifTool baseline, not this subsequent revision.
The revision adds explicit EXIF-only coverage, TIFF/ORF header adaptation,
main/duplicate orientation validation, typed dates/rationals, and same-binary
worker isolation. See section 6.4 for limitations and later IPTC/XMP gates.
Local ARM64 package/check/native/GUI/real-imaging and repeated focused race
gates pass for the revision; no new remote CI results are recorded for it.

Phase 03 now supplies an explicitly opt-in fixture grid; there is still no
production photo catalog, scanning/import, metadata writing, or Apple migration.

#### Phase 03: Decide Svelte using the photo-grid prototype

Prerequisites: phases 01 and 02.

- **P03.1:** Feed the shared host with cursor-paged fixture records and real
  thumbnails. Implement persistent top search, the visible view bar, and a
  virtualized photo grid; label nonimplemented destinations honestly.
- **P03.2:** Add resizing, aspect-ratio modes, stable-ID selection across
  pages, keyboard access, viewer return/focus, stack expansion, and internal
  and external drag/drop intent. Prototype actions can use isolated fixture
  state, not pretend to persist into a nonexistent catalog.
- **P03.3:** Measure the existing milestone-0 grid gates with 20,000 records
  and the 100,000-record stretch dataset in native webviews and browsers.
  Verify mounted-item and image-request bounds, not only average frame rate.

Exit: record Svelte pass/fail with measurements. Diagnose non-framework
bottlenecks first. Compare React only for a remaining Svelte-specific blocker
against the same tests; choose one frontend and retire the other prototype.
Do not implement the broader production UI before this gate passes.

**Implementation handoff (2026-11-12): retain Svelte 5.** The same compiled
CGO-free ARM64 executable serves an authenticated, memory-only 20k/100k
prototype in desktop WebKit and browser modes. Two licensed ORFs produce six
real landscape/portrait/panorama crop derivatives; repeated records and version
images are synthetic feasibility data, not a production photo library.
The paged API, fixed two-row overscan, stable selection across unloaded pages,
keyboard/viewer focus, scope/view state, resize/aspect modes, version stacks,
DOM drop intents and native chooser/drop adapters are implemented. Unsupported
views remain disabled. No additional UI framework/component dependencies
were necessary.

Local M1 Max/64-GiB/macOS 26.6.2 results: native 20k warm-100 p95 35 ms,
100k 34 ms / scrolling p95 18 ms for both; Chromium 150 browser 20k
20.4/9.3 ms, 100k 30.3/9.1 ms. Native mounted cells max 42 <= bound 48; browser 64 <=72,
independent of dataset size. Both retain <=6 active images, <=2 active DTO
pages, <=240 image URLs and <=6 cached pages. Five warm mounts include real
decode and two animation frames; 200 scrolling frames overlap 13-14 received
progress updates and 14 catalog invalidations. Three consecutive final native
runs per dataset pass (warm 33-35 ms, frame 18 ms). Cursor-expiry races and unbound
browser fetch invocation were found and fixed; HTTP 503 retry behavior was
validated in the actual browser. `make test-grid` persists native acceptance
and is wired into ARM64 CI; the complete existing regression/package gates
also pass locally.

See README's prototype section for commands, geometry, exact environment,
measurements, accessibility and maintenance notes. These results establish
the local Svelte feasibility decision, not certification on the weaker
reference hardware, real LAN, all browser engines, OS Finder drag delivery,
physical chooser interaction or a screen reader. Native OS adapters are
wired; DOM synthetic drops do not prove OS delivery. Those manual/release
matrix checks remain explicitly unclaimed. Preferences persist through
in-app navigation, not reloads; album/selection state is intentionally
memory-only. No Phase 03 remote run has yet been recorded.

#### Phase 04: Establish Apple migration fixtures and compatibility

Prerequisites: phase 00.

- **P04.1:** Inventory representative, consented Aperture/Photos library
  snapshots. Establish expected source counts and known metadata, package
  signatures, database schemas, resources, and referenced/cloud-only cases.
- **P04.2:** Implement read-only detection and safe snapshot inspection.
  Produce a compatibility/field-coverage result for tested schemas and
  explicit unsupported-schema results for others.

Exit: source hashes remain unchanged and a tested compatibility matrix
exists. Unsupported schemas stay unsupported; do not invent SQL column
names or infer successful metadata migration from readable image folders.
This phase investigates and inspects; it does not yet import into Piclib.

**Phase 04 safety-inspector handoff (2026-11-12).** A standalone
`--inspect-apple=<package> --apple-closed-copy` command now inventories a
user-selected package without opening its source catalog through SQLite.
It confines read-only filesystem access, rejects symlinks/special files and
macOS dataless entries, hashes regular file bytes and entry metadata twice,
stages verified catalog/WAL bytes privately, validates WAL checksums, and
opens only staged copies read-only with untrusted-schema execution disabled.
Source SHM is never reused. Hot rollback journals and damaged/stale-tail WALs
require an actionable clean-copy retry, not automatic repair.
Nonempty WALs must pair with WAL-mode main databases. Report outputs that
alias source entries, including external hardlinks, are rejected; shell/pipe
redirection itself must remain outside the selected package.

The result reports actual SQLite structural signatures/schema fingerprints,
resource file counts and plist header-format hints. It does not interpret
Apple rows, plist values, aliases or external/cloud references. Unknown
schemas remain unsupported; identity, application version, logical asset
count and required import bytes stay null with explicit field-coverage
reasons. A verified unsupported/incomplete report exits 2; safety/I/O failures
exit 1 without a partial success report. No native UI, server, catalog lock
or persistent runtime state is initialized for this command.

**User-approved scope adjustment:** the only authorized personal Photos
package contained Masters/resources but no SQLite catalog. Its initial
complete inspection verified 14,851 regular files / 63,810,598,320 bytes
unchanged across both full hashing passes.
Two full inspections also produced identical aggregate inventory fingerprints.
The user explicitly chose safe inspection and incomplete/unsupported
reporting rather than supplying another complete package. Consequently the
safe-inspection packet is implemented, but P04.1's representative real
Aperture/Photos schema and metadata baseline remains unverified. Do not mark
an Apple schema supported or treat the original real-schema migration
prerequisite as passed. No personal package, row content or path is committed.

README contains the compatibility/field-coverage matrix, safety limits and
reproducible commands. Disposable synthetic cases cover unknown schemas under
multiple package names, known-content-but-uninterpreted records, committed
and uncommitted WAL data, 64-KiB pages, both checksum byte orders, corruption,
source mutation, symlinks, offline flags, cancellation, budgets and cleanup.
`make test-apple` exercises the compiled artifact and is wired to ARM64 CI.
Local full ARM64 build/package/unit/native/Apple/GUI/imaging/grid/performance
gates and repeated focused race checks pass; no Phase 04 remote CI pass is
claimed. This adds no real metadata migration or Phase 05 catalog work.

Phases 02 and 04 can proceed independently after phase 00. Phase 03 still
requires the native host and real thumbnail pipeline. Do not parallelize
edits to shared manifests, host wiring, or fixtures without explicit ownership.

#### Phase 05: Durable catalog, IDs, and domain invariants

Prerequisites: phases 01-04 feasibility gates.

- **P05.1:** Add SQLite migrations, local catalog lifecycle, foreign keys,
  bounded writer access, library locking, and basic repositories.
- **P05.2:** Implement photo/version/representation/file-instance ownership
  and independent monotonic integer counters with canonical Base32 encoding.
  Test `z` -> `10`, `zz` -> `100`, and `zzz` -> `1000`, no published-ID reuse,
  concurrent allocation, rollback, and counter restoration.
- **P05.3:** Add metadata provenance and date precision/timezone policies,
  including explicit assumed UTC and original timestamp preservation.

Exit: migration/restart tests preserve identity and relationships; invalid
ownership, duplicate paths, and corrupt encodings fail explicitly. Establish
repository contracts before adding more catalog features.

**Phase 05 implementation handoff:** `internal/catalog` supplies two embedded,
checksummed transactional migrations; stable library UUID/timezone revision;
local/private catalog lifecycle under the shared library process lock; bounded
single-writer repositories; SQLite foreign keys/WAL/FULL sync/fullfsync;
independent AUTOINCREMENT photo/version/representation/file namespaces;
canonical opaque Base32 IDs; tombstones, optimistic entity revisions,
owner-scoped preference/metadata foreign keys; immutable metadata provenance;
and explicit precision/UTC/timezone/DST projection policies. Both desktop and
server initialize and close this catalog. Standalone inspections do not.
The approved Phase 04 safety-inspector scope remains the prerequisite used
here: **real Apple schema compatibility is still unverified**, and no Apple
metadata migration is introduced or implied by this generic catalog.

Root policies are explicit repository inputs (case sensitivity and none/NFC
normalization), not authorization or assumed filesystem detection. Original
paths remain unchanged; pinned full-fold comparison keys prevent duplicate
active present/missing/offline locations within a registered root. A local
filesystem test exposed and fixed the insufficient simple-fold comparison
for `ß`/`ss`; regression cases exercise actual Unicode normalization and
case-expansion collisions. Phase 07 must probe/validate actual root/volume
policies, aliases and overlaps before source access. Unsupported filesystem
profiles require explicit rejection or a separately tested comparison policy;
changing the Unicode/comparison policy requires transactional re-keying, not
silently reusing old keys.

`make test-catalog` covers actual allocations across all three width
boundaries in all four namespaces, concurrent allocations, rollback without
published results, ID exhaustion, counter reconciliation, deletion, migration
failure/upgrade/history mismatch, restart/online backup, ownership and path
constraints, source/edit authority, and temporal edge cases. A killed
subprocess verifies committed WAL recovery while excluding an in-flight
transaction. The native suite additionally drives the actual executable
through server/catalog restarts and verifies exclusive ownership. A race
harness may use CGO for the detector; shipped artifacts remain CGO-free.
No physical power-loss guarantee is inferred from a killed-process test.

Local ARM64 package/check/native/Apple/imaging/performance suites and native
desktop/combined GUI tests pass. Catalog/storage/runtime race tests pass three
repetitions; the ID fuzz gate executes 68,269 cases. Both 20k and 100k actual
WebKit grid gates pass twice at 33-34 ms warm p95 / 18 ms frame p95 with
42 cells mounted (limit 48). An initial 20k animation-frame visibility failure
is excluded, not hidden: after user-confirmed visibility, the repeats pass
without benchmark/code/OS-setting changes. Remote CI and Intel/Linux builds
remain unclaimed.

Backup preserves UUIDs, relationships, histories and SQLite sequences, even
when a sequence has no remaining rows. Opening reconciles stored counters
against restored rows; `ReconcileCounters` also accepts higher recovered
published-ID watermarks. An older backup cannot reveal later published IDs
whose history was lost: reconcile available manifests/history before new
writes. The user-facing restore workflow is delivered in Phase 17; final
clean-install/upgrade restore acceptance belongs to Phase 26.

Effective metadata uses latest accepted values per source and explicit
authority; competing highest-priority values report conflicts. Valid
unresolved local dates are preserved, with DST ambiguity/nonexistence
surfaced on effective queries. Original precision/text, including camera NUL/space padding, never changes when
timezone policy changes, and effective dates expose source/policy provenance,
including filesystem fallbacks. Year/month/day/unknown dates have no
fabricated instant. History/current-source queries have explicit bounds and
fail rather than silently truncate.

The bootstrap HTTP service and opt-in grid remain intentionally separate:
this phase exposes no production photo mutation API, source scanner, file
move operation, grouping/alias command, comment UI, or Apple adapter.
The next phases supply production transport/access controls, jobs/authorized
filesystem primitives, ingestion, and indexed timeline/search projections.

#### Phase 06: Production API and access controls

Prerequisites: phases 01 and 05.

- **P06.1:** Define the versioned command/query/error contract and generated
  TypeScript client, revision conflicts, capability queries, and bounded
  cursor pagination. Replace prototype transport/data where applicable.
- **P06.2:** Implement owner setup, password/session management, protected
  API/media/event routing, origin/CSRF checks, logout/session expiry, and
  desktop-versus-browser capability isolation.
- **P06.3:** Integrate server settings and listener lifecycle with real
  access-control state; document TLS/reverse-proxy deployment requirements.

Exit: automated route-coverage tests reject unauthenticated/expired access,
including active event connections. Wrong Host/Origin and direct unprotected
listener access fail. Non-loopback use remains blocked until this passes.

**Phase 06 implementation handoff:** schema migration 003 adds a revisioned
owner credential and a catalog change clock with checksummed SQL triggers.
`internal/runtimehost` now serves real library/photo-summary queries and a CAS
timezone command with string revisions, HMAC-signed ten-minute seek cursors,
structured errors/request IDs, and generated TypeScript validators/client.
Photo creation, scanning, import, and media content remain later-phase work;
capabilities explicitly report them unavailable and the grid stays a separate
memory-only feasibility prototype.

Owner hashes use alexedwards/argon2id (64 MiB, three iterations, two lanes).
Gorilla signed/encrypted cookies carry only opaque identifiers into independent
bounded desktop/browser registries. Sessions have eight-hour absolute expiry;
logout, password replacement, and listener stop revoke active event streams.
First setup requires private local pairing or the trusted native desktop;
browsers must provide the old password for changes, whereas the OS-authenticated
desktop can recover/reset it. Password replacement revokes all browser sessions.
Credentials persist in private SQLite; cookie/cursor keys do not survive restart.
Authentication work/session/event counts and request bodies are bounded.

The user selected both direct TLS and loopback-only reverse-proxy deployments.
Direct non-loopback exposure requires a configured owner, an exact canonical
public HTTPS origin, a valid matching certificate/key, TLS 1.3, and fresh CLI
or native confirmation. Reverse-proxy backends must bind literal loopback,
preserve the public Host/Origin, and still enforce application authentication;
forwarded headers never authorize requests. Pairing is disabled for either
public-origin profile. HTTPS settings can change only with the browser listener
stopped, without reopening the catalog or native host. Settings changes are
process-local unless explicitly supplied in a startup config. README documents
first-owner setup, recovery, TLS files/certificate reload, Caddy proxy deployment,
and precise API/error/pagination behavior.

Verification includes the v2-to-v3 migration, credential persistence through
actual executable restart, all-method anonymous/expired route coverage,
native-cookie transplantation rejection, signed/stale/expired/cross-library
cursor checks, exact active-event expiry/revocation, and real loopback TLS and
HTTPS reverse-proxy authentication. Native shutdown releases the command lock
before waiting for native HTTP handlers; repeated and race-instrumented tests
exercise a configuration request completing during Quit. Event termination
refreshes the bounded final-write deadline even after an idle period, avoiding
truncated chunked responses. Cancellation remains an explicit non-success,
not an internal-error log during expected shutdown.

The ARM64 release gates include frontend diagnostics/tests, Go tests/vet/races,
CGO-free packaged binary/native imaging/Apple inspection regressions, rendered
native desktop/combined lifecycle, and visible 20k/100k WebKit grid checks.
Certificate trust and proxy authentication were verified locally with disposable
test certificates; public DNS/ACME, Linux/Intel builds, multi-user access, and
the unverified real Apple catalog adapter are not certified by these gates.

#### Phase 07: Persistent jobs and safe filesystem primitives

Prerequisites: phases 05 and 06.

- **P07.1:** Implement durable jobs/items, progress, cancellation, bounded
  pools, checkpoint/retry semantics, and client reconnection/requery.
- **P07.2:** Add authorized roots, canonical path handling, source
  availability, symlink/traversal protection, per-file operation locks, and
  read-only file verification helpers.
- **P07.3:** Test restart, unavailable drives, transient versus permanent
  failures, and explicit partial outcomes. Provide the job-center UI.

Exit: interrupt/restart resumes or reports work accurately; failed items
cannot look completed. This phase permits reading and staging, not source
deletion, reorganization, or embedded metadata writes.

**Phase 07 implementation handoff:** migration 004 adds durable root grants,
jobs, and bounded item sets, with constrained states, unique request keys and
item paths, worker leases, attempts, byte checkpoints, and verified output.
The production job is `verify-sha256-v1`: an explicit list of 1-200 relative
files, not directory discovery or catalog ingestion. The source boundary uses
read-only descriptor-relative no-follow walks, root device/inode pins, physical
file locks, and before/after/reopened-path signatures. Traversal, symlinks,
hardlinks, special files, mount crossings, Apple packages, private-state
overlaps (including physical aliases), and detected offline placeholders fail
explicitly. Physical aliases within one request are rejected.

Root grants require a native authenticated desktop command or explicit startup
`--authorize-root`; browser owners may submit work only inside existing grants.
Native revoke or repeatable `--revoke-root=<ID>` invalidates the grant revision
and requests cancellation. Startup revocations run before worker recovery.
Omitting a previous grant flag does not revoke it. Local APFS/HFS+ are the
current supported source profiles; network/unknown profiles are rejected.
Case sensitivity is queried without writing probe files, and an incompatible
existing root comparison policy fails rather than being silently re-keyed.
NFC/full-fold keys remain the conservative Phase 05 logical catalog policy,
not an exact emulation of filesystem Unicode collation. Source paths are never
Unicode-rewritten. Linux/Intel and additional filesystem profiles need their own
implementation/fixture qualification.

Production verification uses two I/O workers, 128 KiB read buffers, an 8 GiB
per-file limit, and a two-minute context. At most 64 jobs are active, including
manual retries, and 128 source configurations are retained. Static internal
handlers exercise independent RAW=1, metadata=2, inference=1 pools; these are
scheduler primitives, not shipped RAW/metadata/AI processing jobs. Inference
pause is a recoverable interruption, even if interactive work finishes before
the cancelled handler returns. UI-driven thumbnail priority is Phase 08.
Cancellation is cooperative between reads; uninterruptible kernel calls do not
have a fabricated hard wall-clock guarantee.

Intent and items commit before execution. Claims receive fresh leases; stale
workers cannot overwrite recovered work. Graceful interruption or killed-process
recovery retains completed items, resets partial byte/hash work, and rereads the
current file from its beginning. Prior failed attempts remain accounted for,
but interruption itself consumes no failure attempt. Transient errors receive
two/four-second backoff, at most three attempts; permissions, source changes,
and invalid worker output fail explicitly. Cancel/retry is revision-checked;
persisted cancellation wins over late success. Failed/cancelled items have no
success digest, and partial outcomes are never labeled fully completed.
Fatal checkpoint persistence errors stop the scheduler and surface through the
runtime error path.

Manual retry retains the original signatures and grant revision, and does not
adopt replacements. A changed root requires revoke/reauthorize plus a new job;
a file missing at submission or changed afterward likewise needs a new intent.
Idempotency keys deduplicate repeated submissions/lost responses and recovery
reuses completed item checkpoints. Distinct explicit integrity-verification
requests deliberately reread bytes instead of trusting an old hash. File-revision
and pipeline/model-version cache reuse in section 11.2 applies when those actual
pipelines arrive; no fake extraction or inference cache is claimed here.

The generated validated API and shared job center expose grant availability,
paged job/item outcomes, byte progress, digests, cancellation, retry, and honest
partial/error states. Absolute source paths are not returned. Summary and item
pages share a read transaction; polling/event reconnection always requeries
durable state, and stale selection/pagination responses cannot replace newer
views. One-second polling backs up at-most-4-Hz invalidations.

Tests cover checksummed Phase 06 upgrade retaining owner/catalog data, killed
worker recovery, completed checkpoints, stale leases/revisions, bounded and
independent pools, inference pause/resume, isolated cancellation, live root
revocation, unavailable-root restoration, transient attempt limits, permanent
and partial failures, invalid worker output, path/type/identity protection,
and the actual executable's authorized job API across restart. All source
fixtures are synthetic; this phase does not access personal photo libraries.
No source staging, scanning, mutation, or real Apple-schema adapter is added.

Local macOS ARM64 validation passes formatting, generated-contract checks,
Svelte/TypeScript, Go/frontend tests, vet, CGO-free build/package and executable
integration, synthetic Apple inspection, real licensed ORF imaging, asset
benchmark, and native desktop/combined GUI gates. Source/jobs/catalog/runtime/
bootstrap race suites pass three repetitions, with another three source/job
repetitions after final capacity/registration regressions. Real browser checks
verify mixed outcomes and an independently matching digest, 101-item pagination,
retained history after process restart, retry retaining successful items, and
logout removing private job state. Exact 64-active-job and 8-GiB boundaries
are tested rather than inferred from smaller examples.

Visible native WebKit grids pass at 20k/100k: warm p95 38/33 ms, frame p95
18 ms, 42 mounted cells against the limit of 48. An initial run stalled with
the screen locked; it is not counted as a pass. After user-confirmed unlocking,
the unchanged gates pass, including the final full-suite run. This does not
certify Linux/Intel, physical power loss, every external filesystem, or the
unverified real Apple adapter.

#### Phase 08: Reference-only scanning and rename reconciliation

Prerequisites: phases 02 and 07.

- **P08.1:** Implement inventory, stable-ID allocation, metadata extraction,
  full hashing, incremental rescan, and Apple-package detection.
- **P08.2:** Reconcile reliable same-volume identity and unambiguous missing
  file/hash matches. Add missing-root states, manual relinking, and explicit
  handling of replaced paths and ambiguous copies.
- **P08.3:** Connect real scan progress and library queries to the frontend.
  Prioritize visible thumbnail requests and cache by source/recipe revision.

Exit: scan a real mixed tree without changing any source bytes or names.
Rename/move and rescan preserve IDs/annotations when evidence is sufficient;
disconnecting a drive never triggers missing-file cleanup.

Phase 08 implementation handoff (macOS ARM64 only):

- Migration 005 adds atomic scan-controller creation, durable inventory entries,
  bounded attempts, verified observations, staged absence, association-decision
  history, and the original private SQLite thumbnail cache. Migration 030 moves
  its JPEG payloads to private sharded disk files with catalog-only indexing.
  Generated grid thumbnails for
  managed and reference-only files are durable across browsing/restarts, one
  current source/recipe derivative per file, with a 2 MiB JPEG limit and no
  global thumbnail count eviction. Viewer previews retain a separate 64-entry
  LRU. Indexed source associations invalidate both derivative kinds atomically when
  files become confirmed missing/retired, observations change, or photos are
  deleted, with durable post-commit disk deletion. Request-time confirmed absence
  also purges that revision; unavailable
  roots retain offline thumbnails. Shared in-flight results include failures,
  while every caller retains its cancellation and authorization/source fences.
  Existing Phase 07 jobs remain
  compatible with signatures that predate birth-time recording.
- Inventory is descriptor-relative/no-follow, checks opened directory identity
  and traversal mutation, excludes unsafe aliases/private trees/Apple packages,
  and finishes before absence reconciliation. Only a complete, available,
  unchanged-grant inventory may mark records missing; it never deletes originals.
  Directory failures stop cleanup and retain explicit failed/incomplete outcomes.
- JPEG/PNG/TIFF/ORF dimensions and full hashes come from verified descriptors.
  EXIF extraction is isolated through go-exif, including PNG eXIf. Valid images
  with unreadable EXIF retain their graph/hash and an explicit extraction warning;
  strict preview rendering never guesses orientation after a metadata failure.
  Sidecars are hashed/preserved, not interpreted. Unsupported formats are explicit.
- Incremental reuse requires exact source signature plus pipeline revision;
  force-rehash bypasses reuse. Initial files allocate the complete independent-ID
  photo/version/representation/file graph atomically with the observation.
  Partial metadata failures are retried rather than permanently cached.
  Embedded metadata history includes file/hash/pipeline provenance; removed tags
  stop being current without discarding history or user annotations. Capture
  dates preserve valid EXIF offsets/subseconds and the existing explicit zone policy.
- Same-volume device/inode/nonzero-birth associations preserve IDs, including
  atomic rename swaps/cycles. Unique missing-hash reconnection additionally
  requires the old authorized root/path to be available/absent. Replacements,
  ambiguous missing copies and tombstone matches require revision-guarded manual
  relinking or explicit new IDs. Copies never automatically inherit annotations.
- The protected generated API and shared frontend expose actual scan progress,
  inventory paging, review, source status/hash/extraction and on-demand thumbnails.
  Prototype/smoke modes remain fixture-only. The main production grid/viewer,
  original-media access, RAW/JPEG pairing and drag/drop are still Phase 09.
- Visible thumbnail work precedes waiting background native inspection, without
  preempting an active native call. Identical concurrent misses coalesce; cache
  identity includes file, source signature/hash and recipe revision. Cache hits
  are reauthorized and source-checked; unavailable roots can use previous cached
  bytes but revoked/deleted sources cannot. Cache payload is bounded to 64 JPEGs
  of at most 2 MiB each, stored only in private app state.
- Bounds are explicit: depth 128, one million entries/pass, one active inventory
  pass, 24-hour controller context, two minutes/file, three persisted attempts
  with transient 100/200 ms backoff, 16 admitted/45-second thumbnail requests,
  latest 50 scan summaries, 100-entry inventory pages and 3 MiB extraction
  snapshots. Kernel filesystem calls retain the Phase 07 interruption caveat.

Phase 08 exit evidence: the actual packaged executable scans a mixed synthetic
JPEG/PNG/TIFF and licensed CC0 Olympus ORF tree, extracts actual camera metadata,
renders decodable JPEG thumbnails, and leaves source bytes/names/mtimes unchanged.
After process restart and an external rename, all graph IDs and an annotation
survive; disconnected-root status and persisted cached previews are verified.
Repository/API tests cover rename cycles, unique/ambiguous missing hashes,
replacement/manual decisions, tombstones, checkpoint recovery, bounded retries,
revocation, strict queries/authentication and Phase 07 migration preservation.
An isolated real Chrome session verifies 105-photo scan progress, 100/5 inventory
paging, a decoded protected visible thumbnail, incremental unchanged=105 and
logout. No personal libraries are used.

All macOS ARM64 check/package/native/Apple/imaging/performance/GUI/grid gates
pass. Repeated race runs cover scan/catalog/source/jobs/API, followed by ten
scan concurrency/recovery repeats and final targeted follow-ups. Final unchanged
20k/100k native WebKit grid gates report warm p95 34/34 ms, frame p95 18 ms,
and 42 mounted cells against the 48 limit. These remain prototype-grid
regressions, not Phase 09 production-grid certification. No Linux/Intel,
physical power-loss or real Apple metadata-adapter certification is claimed.

#### Phase 09: First usable read-only library

Prerequisites: phases 03, 06, and 08.

- **P09.1:** Replace prototype grid data with real queries, thumbnails,
  selection, global search, sorting, filters, and details/list navigation.
- **P09.2:** Add protected viewer/original access, zoom, filmstrip,
  source availability, explicit RAW-preview labeling, and manual/automatic
  high-confidence RAW/JPEG pairing.
- **P09.3:** Verify desktop drop opens an import intent and browser drop
  explains upload, without enabling unfinished mutations.

Exit: users can browse their reference-only library on desktop and browser,
expand RAW/JPEG pairs, search, and inspect metadata. Real errors and missing
originals are visible. Recheck grid performance under actual scan progress.

Phase 09 implementation:

- Normal production startup mounts the actual catalog-backed virtualized
  browser, not the opt-in fixture prototype. Its global search, source-root/
  format/catalog-state filters, stable added/name/local-date sorting, selection,
  list/details and timeline presentation use revision-bound SQL windows.
  Search is literal SQLite LIKE (ASCII case-insensitive, not Unicode folding);
  comments/version search follows Phase 11. Timeline retains original local
  precision/unknown offsets; UTC correction is Phase 10. Folders currently means
  source-root scope rather than nested directory navigation.
- One snapshot binds page count, source projection and catalog revision.
  Unknown/repeated query parameters fail; stale windows return 409. Preferred
  source selection avoids whole-library window ranking/N+1 observation reads.
  Bounds: 200 records/window, offset <=1,000,000, 256-byte search, two active/six
  cached windows, six active/240 cached thumbnail URLs, 1,000 selected records,
  200 loaded shift-range records and 24 filmstrip entries. Scan invalidations
  refresh at most once per 1.5 seconds; grants refresh and clear local privileged
  picture URLs/selection/viewer when authorization changes.
- Protected oriented 1280-pixel viewer derivatives share the bounded private
  derivative cache with recipe-separated 320-pixel thumbnails. Zoom/pan,
  filmstrip, availability errors, source metadata and explicit embedded/decoded
  RAW-preview labeling are real. Original attachments retain exact source bytes,
  support ranges, and never substitute a preview. Four concurrent/two-minute
  transfers use pinned safe descriptors, pre/post signatures and per-128-KiB
  session/grant/source/tombstone checks. A concurrent external write can abort
  a transfer; this is not an atomic source snapshot.
- Migration 006 stores independent RAW/JPEG associations with transactional
  member-revision checks, unique membership, invalidation triggers, catalog
  clocks and durable explicit-unpair suppression. Pairing never merges graph
  identities or transfers annotations. Manual pair/expand/open/unpair is
  available in the viewer; version regrouping remains Phase 11. After scan
  reconciliation, automatic pairing uses <=100-candidate pages, indexed unique
  parent/stem siblings in one active root, equal camera/original-time evidence
  including subsecond and/or UTC offset, positive compatible dimensions, <=0.5%
  aspect mismatch and <=1% JPEG side overshoot. Filename alone never pairs.
- Desktop chooser/native callback/DOM drop creates only a transient <=200-
  basename import intent, with no reads, source grants, scans or execution.
  Browser file drop explains future consented upload and transfers nothing.
  The import intent uses a modal, focus-trapped Escape-dismissable dialog.
  No filesystem mutation, upload, comments, metadata editing, face/map or
  version-merge stubs have been enabled.
- Final native reevaluation exposed persistent random-name localhost cookie
  buildup (HTTP 431 before frontend startup). Stable library/role names and
  session-only desktop cookies remove the growth. A Host/Origin-checked,
  64-KiB bounded parsing envelope allows selective old-Piclib-cookie recovery
  while ordinary requests keep a 16-KiB application header budget. Current and
  unrelated cookies are retained; legacy same-host sessions may require pairing
  again. Tests cover oversized recovery, normal rejection, role/library
  isolation and cookie lifetime. Native staging now replaces the signed Mach-O
  atomically instead of overwriting its inode, avoiding the observed macOS
  cached-signature SIGKILL on an otherwise valid executable.

Phase 09 exit evidence:

- Packaged executable tests scan real generated JPEG/PNG/TIFF plus licensed
  CC0 Olympus ORF; camera search, decodable viewer derivatives, byte-exact
  original downloads, pairing persistence through restart/rescan and stale/
  successful unpair are tested with unchanged source fingerprints.
- `make test-browsing` persists a real native WebKit end-to-end gate over a
  separately scanned JPEG/ORF library: native DOM file-drop intent, selection/
  list, pair/expand/open/unpair, zoom, protected RAW original, global search,
  view navigation and state preservation across invalidations. Native host
  callback/chooser isolation is also tested; Finder OS drag is not simulated.
- An isolated actual Chrome production session browses 100,000 independent
  graphs backed by 100,000 generated JPEG files, with seeded matching
  observations, not 100,000 newly native-extracted photographs. During a real
  source inventory, discovered counts advance 0 -> 722. Selection, list/grid,
  zoom/filmstrip, global search, decoded protected thumbnails, drop explanation
  and logout pass. Production warm visible-thumbnail p95 is 33.9 ms, frame
  p95 16.7 ms over 583 frames, with at most 14 mounted cells at that viewport
  (48 bound); unchanged 1000-ms/33-ms thresholds apply. This is Chrome evidence,
  not native WebKit production 100k certification.
- A separate 100k fully observed graph/metadata SQL benchmark measures default
  200-record windows at first/middle/end offsets: 351/528/724 ms in the final
  one-iteration run. Native prototype 20k/100k
  regressions remain independently enforced; their evidence is not substituted
  for actual production scan-progress measurements.

All macOS ARM64 check/package/native/Apple/imaging/performance/GUI/grid/browsing
gates pass after reevaluation, including automatic-pair scan integration,
derivative session revocation, exact originals/ranges, missing/revoked/changed
sources and cookie recovery. Three repeated race passes cover catalog, scans,
source safety, jobs and runtime transport. Final unchanged native 20k/100k
prototype warm p95 is 33/34 ms, frame p95 18 ms, 42 mounted cells against 48,
six images/two pages in flight and 240 image/six page cache bounds.
No personal library, Linux/Intel build, real Apple metadata adapter or physical
power-loss certification is claimed.

#### Phase 10: Metadata editing and UTC filename planning

Prerequisites: phases 05 and 09.

- **P10.1:** Add catalog-only description/date/tag/rating/location overrides,
  provenance display, source precision, revision checks, and conflict UI.
- **P10.2:** Implement pure organization/naming plans using
  `YYYY-MM-DD - hh-mm-ss - <description> (<ID>)`, UTC conversion, readable safe
  descriptions, partial/unknown-date fallbacks, and format/version qualifiers.
- **P10.3:** Preview space requirements, collisions, source signatures,
  planned sidecars, and destination constraints. Invalidate stale plans.

Exit: deterministic plan tests cover UTC day rollover, unknown offsets,
minute-precision placeholders, path limits, collisions, and automatically
growing IDs. Planning changes no files; do not wire Apply to an unsafe stub.

**Implementation (macOS ARM64):** Catalog metadata editing and read-only naming
previews are implemented in both production host modes. Edits use one
transaction and photo/timezone-policy revision checks. Source metadata and
Piclib override history remain distinct; resets remove only the app override.
The viewer/Details editor retains a conflicting draft and compares current
values before explicit reapplication. It exposes source precision, original
text, UTC assumptions, conflicts and bounded history. Date browsing applies
the same precedence and does not pick an arbitrary conflicting source.

The pure planner includes all versions/representations/non-retired instances
for up to 100 selected photos / 500 picture files. It implements the default
UTC/readable filename grammar, partial/unknown directory levels, growing full
IDs, minute placeholders, v1 option and version/representation/copy qualifiers.
Only human text is shortened for the 60-character / 255-byte component /
1,023-byte absolute-path budgets; structural tokens never are.

Previews pin authorized sources and destination directory identities without
following symlinks, crossing volumes or hydrating dataless entries. They report
observed signatures/SHA-256, full-copy byte requirements, read-only/write-access
constraints, case-folded/NFC existing-name collisions and safe-path limits.
Existing full-filename XMP is planned unchanged as `<image>.xmp`, with its
signature and bytes included. Stem-only, competing, unsupported AAE/THM or
unsafe sidecars are blocking review issues, not guessed associations. Catalog
overrides are not synchronized into XMP (later controlled-write/export work).

Destination authority remains an existing read-only source grant plus a safe
relative prefix, **not an authorization to write**. Inspection is bounded to
10,000 sibling names for sidecar discovery, 32 matching sidecar candidates,
10,000 destination names per directory / 50,000 total, and 128 relative path
components. Two previews can run concurrently with 20-second deadlines.
The catalog snapshot, policy, grants, source/sidecar signatures and relevant
destination directory state bind a session-scoped, ten-minute signed token.
Recheck reconstructs the snapshot and returns 409 on changes; restart invalidates
tokens. Free-space fluctuations alone do not stale a plan, but changed
sufficiency does. Inputs/selection changes stale the UI; catalog changes are
authoritatively detected on recheck. This is intentionally conservative about
unrelated catalog/directory changes. No Apply endpoint/button, approval,
filesystem mutation or durable execution journal is supplied.

Schema 007 adds current/history metadata indexes while preserving earlier
migration checksums. Tests cover UTC rollover, missing offsets, partial dates,
minute/subsecond precision, Unicode/reserved text, maximum/growing IDs,
sidecar/path budgets, collisions, atomic rollback, competing provenance, bounded
history, restart persistence, concurrent CAS, timezone conflicts, expired/
tampered/cross-session tokens, grant revocation and no-write guarantees.
The packaged native browsing gate additionally edits metadata, resolves a
retained draft conflict, checks exact UTC minute names, rechecks/stales a preview,
and verifies original source inventory, hashes and modification times.
No personal-library, Linux/Intel, write/export, or power-loss certification is
claimed.

Final ARM64 acceptance passes formatting, generated contracts, Svelte/TypeScript,
all Go/frontend tests and vet, native packaging, server/native/Apple/imaging/
performance/GUI/grid/browsing gates. Three repeated race runs pass for catalog,
source safety, runtime transport, reference scans and jobs. The final native
20k/100k prototype warm p95 is 33/34 ms with frame p95 18/17 ms and 42 mounted
cells against a limit of 48. A separate one-iteration production 100k-file
browse measurement is 387/508/687 ms at first/middle/end windows; this is not a
p95 or a substitute for the native grid gate. No new scoped findings remain
after iterative reevaluation.

#### Phase 11: Comments, versions, and album organization

Prerequisites: phases 09 and 10.

- **P11.1:** Add photo/version-scoped plain-text and sanitized Markdown
  comments, draft/error handling, edit/delete/restore history, and FTS search.
- **P11.2:** Add explicit version creation from already cataloged resources,
  preferred versions, compare, grouping previews, transactional grouping,
  aliases, detach/undo, and annotation/membership preservation.
- **P11.3:** Add manual albums/folders, ordering, smart filters, and safe
  drag/drop membership. Maintain consistent selection across view switches.

Exit: all catalog edits survive restart; concurrent conflicts are visible;
group/detach loses no IDs, comments, memberships, or RAW/JPEG structure.
Markdown performs no automatic remote fetches. No operation changes files.

**Phase 11 implementation**

Migration 008 adds scoped comments and append-only revisions, indexed literal
search projections, ordered manual/smart/folder albums, flattened photo aliases,
transaction snapshots and persistent group/detach history. Existing descriptions,
edition titles, presentation positions and next-version high-water counters are
backfilled. FTS maintenance uses stable rowids for direct updates, rather than
scanning unindexed entity columns for each edit.

Both authenticated transports expose the same generated, validated client for
`annotations`, `editions` and `albums`. All mutations require CSRF verification
and explicit entity or catalog revisions. Input/invariant failures are distinct
from unexpected internal failures; errors are visible and drafts are retained.
Comment and album payload envelopes are bounded independently of ordinary small
runtime commands.

Goldmark v1.7.17 renders Markdown without raw HTML. Image nodes become escaped
blocked-image text, never remote requests; links allow only explicitly activated
HTTP/HTTPS/mailto destinations. Plain text stays literal. Comments can be scoped
to a photo or an unchanged version ID and retain their original photo identity.
Edit/delete/restore and grouping ownership changes append revision history.
Deleted comments remain recoverable and leave the normal search projection.
Portable JSON export includes current literal sources/scopes and deletion state;
complete revision history remains available through the paged API and backups.
Unsaved comment drafts warn on ordinary navigation and browser unload; drafts are
not silently persisted to disk.

Grouping uses already cataloged resources, never implicit duplicate or RAW/JPEG
pair collapse. The preview requires an explicit retained photo, metadata source,
preferred edition, ordering and annotation/conflict acknowledgment. The apply
transaction preserves every version/representation/file ID, unions memberships,
retains nonchosen photo-level metadata as inactive provenance and preserves
version-scoped provenance references. Retired IDs resolve directly to the live
photo. Existing retained `vN` labels survive; imported editions receive fresh
numbers. Presentation order is independent, and high-water numbers never decrease.

Detach revives a recoverable single-edition original photo when its grouping
history and alias still permit it; otherwise it allocates a new identity.
Version comments follow their edition, original photo comments can return to a
revived origin, and memberships are copied. Transactional undo restores ownership,
aliases, numbers, descriptions, metadata acceptance, scopes and memberships, but
not old entity revisions or high-water counters. Undo deliberately requires an
unchanged whole-catalog clock, including after restart; unrelated edits can make
it unavailable. The UI shows the last 20 operations, explicit detach confirmation,
preferred/title/order controls and up to two protected comparison previews.

Albums support nested folders, manual multi-membership/order, and saved smart
search/format/source-local-year/minimum explicit catalog-override-rating filters.
Saved and global search share one predicate, including filenames, IDs, dates,
descriptions, camera, comments and edition labels/titles. Only manual albums allow
custom order. Internal drag/drop accepts bounded catalog IDs, never OS paths or
file objects. Album removal and membership edits never delete photos.

Initial action/display bounds are explicit: 500 comments per photo including
deletions, 64 KiB per comment, 200 editions, 2–20 selected photos per group,
500 visible albums, 64 folder levels, 1,000 memberships per edit/order and
10,000 rows each for metadata/membership/alias snapshots. Comment history pages
contain at most 100 revisions. These are bounded first-release surfaces, not
unlimited collection-management promises.

Validation on macOS ARM64 passes the full formatting/contracts/typecheck/build/
vet, Go/frontend tests, native/server, imaging, GUI, production browsing, grid,
Apple-package and performance gates. Two repeated race runs pass for catalog,
annotations, runtime transport, scans and jobs. Migration/backfill, restart,
concurrent edits, injected transactional failure, multi-group aliases, restorative
detach/undo, high-water preservation, safe rendering and saved/global search
equivalence have regression coverage. The actual native production gate exercises
comment save/conflict/reapply, internal album drop, grouping/compare/undo and
edition title/preference/order/detach/undo while verifying the original inventory,
hashes and modification times are unchanged. CI runs that gate alongside the
rendered frontend smoke check.

The final native 20k/100k prototype warm p95 is 33/35 ms, frame p95 18/18 ms,
and 42 mounted cells against a limit of 48. This remains prototype evidence,
not a 100k-photo production annotation benchmark. Only public licensed/synthetic
fixtures were accessed; Intel macOS and Linux remain deferred. Original-file
writes, copy/import execution, embedded comment serialization and AI remain
outside Phase 11.

#### Phase 12: Verified import, organization, and recovery

Prerequisites: phases 07, 08, 10, and 11.

- **P12.1:** Implement the journaled copy/verify/no-overwrite publication
  engine, durable catalog checkpoints, recovery area, restore, and conditional
  undo. Fault-inject every filesystem/catalog boundary.
- **P12.2:** Connect approved organization plans, then explicit copy imports,
  resumable browser staging, duplicate-import choices, and add-as-version.
  Verify original bytes before publication and retain actionable item errors.
- **P12.3:** Enable source-retiring moves only after recovery tests pass;
  test cross-volume behavior, concurrent edits, full disks, interrupted
  publication, path conflicts, and cancellation at safe checkpoints.

Exit: real copies/imports/organization work end to end; no overwrite or
unverified source retirement is possible in the tested failure matrix.
Permanent deletion remains separately confirmed, never automatic.

**Implementation and exit evidence (macOS ARM64):** Migration 009 journals
operations/items, current-grant write consent, durable normalized path locks,
import reservations/previews and checksummed resumable staging. The existing
bounded job scheduler executes verified sibling-temp copies, F_FULLFSYNC,
read-back hashes, exclusive no-replace publication, atomic catalog association
and root-local source retirement. Scans and mutation plans exclude one another.
Both authenticated host modes expose approved organization, explicit source/
upload imports, skip/separate/exact-reuse/add-as-version decisions, progress,
actionable failures, safe cancellation/retry and downloadable recovery manifests.
Conditional undo restores moved sources and saves publications/owned partials in
destination recovery; later catalog changes, changed bytes/inodes, stale grants
and occupied paths refuse automatic undo rather than overwriting data.

Boundary-return and abrupt process-death tests verify replay around ownership,
verification, publication, catalog association and source retirement. Synthetic
APFS disk-image tests exercise actual cross-device move/restore and ENOSPC;
the original remains available and a partial copy is never published. Actual
native WebKit additionally exercises incremental browser hashing, streamed
staging, separate write approval, approved import, undo and explicit staging
cleanup. The complete ARM64 native/server/imaging/GUI/browsing/grid/Apple/
performance suite and repeated affected-package races pass. Originals in the
read-only fixture root retain their inventory, hashes and modification times.

Recovery counters report journal-tracked bytes and 30-day eligibility, never
automatic purge. Staging is bounded to 8 GiB/file, 16 sessions/16 GiB total,
8 MiB/chunk and 24-hour expiry with explicit disposal; actual formats/dimensions
and full-file checksums are verified. Unowned crash leftovers require manual
review and are not adopted by equal content. Abandoned import preparations keep
hidden identity tombstones. Filesystem namespace races cannot be made atomic
against arbitrary external programs; failed identity/hash checks preserve data
for review. Linux/Intel, embedded metadata rewriting and permanent-photo-delete/
recovery-purge workflows remain outside this phase. No personal photos accessed.

#### Phase 13: Duplicate and derivative review

Prerequisites: phases 08, 11, and 12.

- **P13.1:** Build indexed exact-content groups with all file locations and
  explicit RAW/JPEG/version distinctions.
- **P13.2:** Add explainable keeper suggestions, metadata comparison/merge,
  user-approved recovery-area cleanup, and current-byte revalidation.
- **P13.3:** Add versioned perceptual descriptors, indexed candidate retrieval,
  resized/recompressed suggestions, and accept/reject review persistence.

Exit: exact copies, lower-resolution editions, and similar burst photos have
distinct outcomes. No visual score authorizes deletion, and accepted versions
are not silently disposable. Avoid all-pairs scans of the whole library.

**Implementation (macOS ARM64):** Exact groups use the persisted SHA-256 index,
equal observed sizes, revision-bound group/location pagination and explicit
photo/version/representation/source-state distinctions. Keeper suggestions
explain observed availability, extraction warnings, user preferences, RAW
availability and metadata-field coverage; equal bytes have equal resolution.
Metadata comparison and selected-value merging preserve both histories and
record the original value ID in catalog override provenance.

Exact cleanup extends the Phase 12 journal/worker rather than creating a second
filesystem mutation protocol. It locks both selected paths, requires explicit
write consent only on the removed root and separate file/version approval,
fully rehashes both files, optionally compares every byte, and exclusively
retires the removed inode into source-local recovery. Cheap keeper identity
checks bracket the source hash/rename and post-rename hashing detects late
changes. Retry, per-item diagnostics, manifests, conservative catalog guards and
conditional restore share the existing recovery UI. It never writes the keeper,
unlinks a photo, purges recovery or infers removability from a version.

Migration 010 stores versioned descriptors, indexed bands and persistent
revision-checked accept/reject decisions. The pinned analysis recipe is
`rgb24-area-dhash64-v2` plus the oriented thumbnail/extraction recipe identities.
Analysis uses real normalized rendered pixels, fractional-area 24x24 RGB
sampling, dHash64 and orientation-independent dimensions. Eight indexed
8-bit-band seeks perform approximate retrieval; both unique IDs examined and
descriptors reranked are page-bounded, without whole-library pair scans.
Near-identical thresholds are hash distance <=4, normalized RGB <=0.018 and
relative aspect distance <=0.015; broader similarity thresholds are <=18,
<=0.16 and <=0.08. All results remain suggestions, not identity proof.

Different dimensions can suggest a resized/recompressed edition, but RAW/JPEG,
exact SHA and non-overlapping embedded capture-time intervals suppress that
classification. Same-size recompression/quiet bursts remain explicitly
ambiguous. Timestamp comparison preserves offset/precision uncertainty.
Actual quiet-burst fixtures with hash=0, RGB=0.0025372185911401598 and aspect=0
remain merely similar. Acceptance/rejection survives reopening, is pairwise
and never groups versions; changed observations invalidate evidence, and
different recipes cannot inherit prior approval. Offline cached images never
count as successful current analysis. Explicit HTTP pages permit at most eight
sequential files, 20 seconds/page and 10 seconds/file, one page per host, with
per-file failures and resumable partial-error progress.

**Exit evidence:** Indexed group/location pagination, malformed-input handling,
explicit metadata selection/rollback/provenance, preserved version distinctions,
transformed/oriented JPEG analysis, resized/recompressed evidence, quiet bursts,
bounded query plans/candidate work, changed-source/recipe staleness and reopened
accepted/rejected decisions pass. Abrupt process-death tests cover exact cleanup
before retirement, after rename and after catalog retirement; restore tests
cover queued/partial/completed cleanup, interrupted undo, stale catalog edits,
late keeper changes and write consent only on the removed root. Hard-linked
sources are refused by source verification; shared-identity keeper/removal plans
are refused before queueing because they are not independent copies.
Actual WebKit exercises exact location/metadata review, separately
approved cleanup/restore, bounded descriptor analysis, real lazy-loaded comparison
images and persisted acceptance/rejection. The licensed ORF fixture's unknown
orientation is explicitly reported rather than indexed with a guessed rotation.
Read-only fixture inventory, hashes and modification times remain unchanged.
Native/server/imaging/GUI/grid/Apple/performance/volume gates, 29 frontend tests
and repeated affected-package race tests pass. Linux/Intel and permanent
deletion/purge remain deferred; no personal photos accessed.

#### Phase 14: Timeline, places, and manual people

Prerequisites: phases 09-11.

- **P14.1:** Add UTC timeline grouping/navigation and precision-aware unknown
  dates, preserving filters/search/selection and cached scroll state.
- **P14.2:** Add coordinates, spatial queries, linked map/grid, and optional
  explicitly configured geocoding/tiles with offline/privacy behavior.
- **P14.3:** Add people, manual face regions, orientation/crop transforms,
  unknown/ignored states, and reversible identity merge/split.

Exit: all three views operate on real catalog records and remain useful
without network access or AI. Verify geometry against rotated/cropped
fixtures and preserve ambiguous source coordinates rather than guessing.

**Implementation (macOS ARM64):** Migration 011 adds transactional effective
date/location projections and indexed timeline/spatial lookups, representation-
scoped manual regions/people, reversible identity history and private optional
provider settings/caches. Shared metadata precedence/scope selection is reused;
dirty triggers cover extraction, overrides, preferred editions, grouping,
file retirement and timezone changes. Initial migration and policy-wide rebuilds
have a cancellable two-minute budget; normal writes keep their five-second budget.
A 100,000-photo rebuild measured approximately 23 seconds. Policy/projection
changes commit together, never as a mixed-generation index.

Timeline uses real bounded catalog windows, UTC year/month/day navigation,
precision-aware partial/unknown/review groups and correctly ordered fractional
seconds. Captions retain known precision. Search, album/source/state/format,
date/location/person filters and selection remain shared; each view caches its
sort/direction and scroll position. Place/person names extend global search.

Places supplies an offline Mercator atlas, selectable indexed 10-degree cells,
date-line-crossing geographic bounds, manually editable coordinates/place names
and a linked grid. Cells include boundary/polar points exactly once. Invalid,
missing and competing source coordinates remain preserved and visibly distinct
from a valid (0,0). Display-only polar clamping never rewrites coordinates.

At the user's explicit scope choice, optional configured XYZ PNG/JPEG tiles and
JSON `display_name` reverse geocoding are included, disabled by default.
Configuration requires attribution and separate disclosure consent; saving it
does not make a provider request. Tiles load explicitly; reverse lookup confirms
the selected coordinates again, and applying a label rechecks current coordinates
and retains provider attribution/history. HTTPS is required except for explicit
loopback HTTP. No redirects, ambient proxies, photos, face data, application
credentials or cookies accompany provider requests. Network timeouts, admission/
concurrency, response/pixel sizes and persistent cache counts are bounded. Cached
hits work offline; misses/errors are explicit. Reconfiguration disables old
request revisions and clears caches. This is a bounded overview atlas and linked
geographic photo query, not an unrestricted third-party street-map client.

Manual people supports drawing/numeric adjustment/removal, unknown/ignored/
not-a-face states, confirmed identity assignment, rename/delete, merge, selected
face split and durable conservative undo. Identities/regions never delete photos.
Regions remain on their representation through photo grouping/detach/undo, with
source token and complete render provenance. Actual oriented previews supply
their basis. Unknown orientation/crop mappings stay representation-local and
flagged for review; stale source/recipe overlays are hidden until explicit redraw.
Saving new geometry requires current source authorization and a live original;
cached offline previews remain useful for browsing. IDs/revisions use the shared
typed authenticated API, with CSRF on mutations. History/backups retain earlier
annotations; deletion is not advertised as biometric-data erasure.

**Exit evidence (macOS ARM64):**

- `make check` passes formatting, generated-contract checks, 32 frontend tests,
  all Go unit tests, production compilation and vet.
- Catalog/API tests cover UTC rollover, fractional seconds, partial-date group
  counts versus linked grids, DST uncertainty, policy refresh, date-line bounds,
  exact cell edges/poles, search/smart albums and schema-10 backfill. A synthetic
  100,000-photo projection rebuild measured 23.264 seconds.
- Geometry is verified against actual rendered synthetic JPEG pixels for all
  eight EXIF orientations, explicit crop mappings, unknown-crop refusal and
  normalized-boundary round trips. Manual identity/region CRUD, source/recipe
  staleness, grouping ownership, merge/split and conservative undo are exercised.
- Owned loopback providers verify explicit consent, no configuration-time
  requests or application credentials, four simultaneous overview tiles with
  only two active fetches, corrupt-tile refusal, offline caches, reconfiguration
  and absent/null coordinate rejection. No real external provider was contacted.
- The packaged native browsing workflow exercises UTC timeline/month navigation,
  offline linked places, manual identity assignment/geometry, person filtering
  and durable assignment undo while preserving search. Native server, GUI,
  Olympus imaging, synthetic Apple inspection and verified-operation/APFS
  cross-device/full-disk regression gates also pass.
- Native WebKit grid gates pass at 20,000 and 100,000 records: warm-image p95
  34/33 ms, frame p95 18/17 ms and 42 mounted cells within a 48-cell limit.
- Catalog, geometry, runtime APIs, scanning, operations, jobs and source packages
  pass two repeated race-detector runs; final map/search/timeline/geometry edge
  cases pass additional repeated race runs. Originals remain unchanged, and
  only owned synthetic or previously licensed fixtures were used.

#### Phase 15: Metadata-rich Aperture and Photos migration

Prerequisites: phases 04, 10-12, and 14.

Implementation handoff (user-approved infrastructure-only scope):

- P15.1 and the shared engine/review portion of P15.4 are implemented through
  the bounded `piclib-normalized-v1` developer/adapter contract. This is not
  an Apple schema reader, catalog compatibility claim or folder-only fallback.
- Durable source-scoped asset/version/resource/album mappings, native metadata
  provenance, opaque source snapshots and immutable reconciled batch reports
  survive backup/reopen. Missing/cloud/unresolved/unsupported resources stay
  explicit; declared hashes remain binding on later completion.
- Preview reserves stable hidden graphs; separate authenticated approval and
  current read/write authority are required. Verified publication, durable
  artifacts/companions, source/reused-target/final-destination rechecks,
  abrupt-death retry, no-copy reimport and missing-original completion reuse
  the operation engine. New files/graphs are exposed atomically at finalization.
- Explicit whole-asset single-version/single-media reuse may share an existing
  logical photo/representation without discarding independent source annotations.
  Changed local metadata is reviewed; source resolution is explicitly photo-wide.
  Existing version/album titles and hierarchy stay local, album membership is
  additive, and source removals never delete native objects. Generic file undo
  is disabled; migration-aware rollback/approved-plan abandonment remain absent.
- Unknown fields, people geometry, proprietary recipes and source relationships
  are preserved rather than misrepresented as native mappings. Reports count
  the supplied normalized batch and freeze initial conflicts; they do not
  independently verify Apple source catalog totals or mutate after decisions.
- Strict input/plan limits and the developer UI/API are documented in README.
  Owned synthetic fixtures exercise real protected API, native WebKit
  preview/copy/report/reimport, changed/revoked inputs, local review, hidden
  reimport additions, backup/reopen and four abrupt process-death boundaries.
  Platform acceptance remains macOS ARM64 only.
- **P15.2, P15.3, Apple-fixture count reconciliation and the full Phase 15 exit
  are blocked:** no complete, consented Aperture/Photos schema fixture has
  been verified. Do not mark the original phase/release gate complete or claim
  Apple migration/Linux support from normalized synthetic acceptance.

- **P15.1:** Implement normalized source objects, provenance, stable source
  mappings, import plans, original/reference availability, and the saved
  preservation report. Reuse the verified operation engine for copying.
- **P15.2:** Implement Aperture adapters one tested schema at a time:
  masters/versions, projects/albums, corrections, keywords/ratings, people,
  previews, and preserved proprietary artifacts.
- **P15.3:** Implement Photos adapters one tested schema at a time:
  originals/edits, albums/folders, captions/favorites/locations/people,
  cloud-only placeholders, Live Photo companions, and unsupported media.
- **P15.4:** Add idempotent retry/reimport, missing-original completion,
  cross-library byte reuse without annotation loss, and local-edit conflict
  review. Verify source and destination counts against known fixtures.

Exit: supported fixture schemas migrate on Linux/macOS without source
mutation. Reports reconcile source assets, availability, mapped fields,
unsupported artifacts, and explicit skips. Unknown schemas do not silently
fall back to file-only success. This phase is required for the first release.

#### Phase 16: Optional local AI

Prerequisites: phases 13 and 14. This phase is optional; do not make manual
people workflows or basic release readiness depend on it.

Implementation handoff (macOS ARM64 acceptance only):

- Optional pinned YuNet 2023mar (MIT), SFace 2021dec (Apache-2.0) and ONNX
  Runtime 1.24.4 CPU (MIT plus retained third-party notices) are downloaded
  only after explicit owner permission. Detection and recognition/biometric
  consent are separate, disabled by default; neither startup nor packaging
  fetches models/photos. The pure-Go ONNX binding and its MIT notice are pinned.
- Explicit selections of 1-200 authorized file instances create durable
  root-specific `face-analysis-v1` jobs in the existing single inference lane.
  Interactive pause, cancellation, retry and restart use the shared scheduler.
  The same executable runs short-lived workers with one inference thread,
  lower priority, 60-second wall/45-second CPU bounds, 8 MiB/1350-square JPEG
  input, 32 faces, bounded IPC, and a sampled 1 GiB resident-memory watchdog.
  This is not a general OS sandbox or a zero-overshoot memory guarantee.
- Real YuNet detections and five-landmark SFace embeddings use upright
  scanner previews, explicit representation-preview bases for unknown RAW
  crops, exact source/model/transform provenance and pre/post source/grant/
  configuration fencing. No-face analyses are durable successes. Deterministic
  source/model/geometry detection IDs avoid duplicate faces across settings
  epochs; retries and upgrades never reset manual decisions.
- Migration 013 stores settings, analyses and AES-256-GCM encrypted vectors.
  Authentication binds each vector to its face, source revision and model.
  The private per-library key is outside SQLite. APIs, histories, reports and
  logs do not expose plaintext vectors. Changed geometry/source, ignored/
  not-face/deleted annotations, and person deletion/unassignment invalidate
  gallery data; undo cannot resurrect erased ciphertext.
- Suggestions use fresh, user-confirmed same-model references only, cosine
  >=0.5 and competing-identity margin >=0.08. Complete-link unknown clusters
  require every pair >=0.58 and never combine two faces from the same source
  image. Review pages/gallery are bounded to 200 faces and limited galleries
  are labeled. No automatic naming, identity merging or photo deletion occurs.
  Native state-only confirmation preserves region/provenance and supports
  revision conflicts and ordinary people history.
- People exposes licensed downloads, separate enable/consent controls,
  selected-file queueing, source/box inspection, suggested identity confirmation,
  unknown groups, disable, model removal and explicit erasure. Manual people
  remains usable without models. Disabling retains data; embedding erasure
  disables/fences jobs and removes vectors/key; annotation erasure additionally
  deletes all native people/faces/history, including manual work, never photos.
  Retained backups, copied keys, WAL/SSD storage prevent forensic-erasure claims.
- With user-approved public-fixture research, Face Research Lab London Set v5
  (DeBruine/Jones, CC BY 4.0, participant research consent) supplies paired
  frontal neutral/smiling images only. No demographics/ratings or personal
  libraries are accessed. All 204 faces were detected. Identity-disjoint
  51/51 training/holdout groups gave 51/51 held-out matches and 0/2550 tested
  impostor matches at the pinned policy. Aggregate evidence is retained in
  `native/face-calibration.json`; no photographs/vectors are shipped.
  This controlled adult research evidence is not a population-wide guarantee.
- `make setup-ai-fixtures` is an explicit licensed research download;
  `make test-ai` is offline reproducible calibration plus actual production
  preview -> same-binary CPU worker -> encrypted native annotation testing.
  Unit/API/race tests cover consent, CSRF/authentication, budgets, source/config
  cancellation fences, stable-ID epoch/model isolation, state-only confirmation,
  erasure and original preservation. Native WebKit additionally exercises
  disabled defaults and synthetic review-envelope inspection/overlay/staleness;
  it does not pretend synthetic UI data is model-accuracy evidence.
- The full existing macOS ARM64 unit/build/native/imaging/GUI/browsing/grid/
  Apple-inspector/performance/operation gates pass. Linux/Intel AI validation,
  signed/notarized distribution and real Apple catalog adapters remain outside
  this handoff. The original Phase 15 schema-adapter blocker is unchanged.

- **P16.1:** Validate model/runtime redistribution and packaging; implement
  explicit model download/enable controls and a bounded inference worker.
- **P16.2:** Add face detection, embeddings, unknown clustering, and suggested
  identity matching with source/model provenance and user confirmation.
- **P16.3:** Calibrate thresholds on consented fixtures and test cancellation,
  resource budgets, model upgrades, disabling analysis, and biometric removal.

Exit: CPU-only operation works, uncertain matches remain suggestions, and
removing a person never removes photos. No cloud requests or exported face
annotations occur without explicit consent.

#### Phase 17: Portable export, safe metadata synchronization, and backup

Prerequisites: phases 10-12, 14, and 15; phase 16 only if AI is enabled.

**Approved scope:** the user explicitly approved native-catalog Phase 17
without treating the blocked Phase 15 real Apple schema-adapter round trip
as passed. This work does not enable Aperture/Photos database adapters.
macOS ARM64 is the only current implementation/acceptance target;
Linux/Intel and release distribution remain deferred.

- **P17.1:** Export selected originals/versions, manifests, optional comments,
  albums, source relationships, and privacy-filtered metadata. Exercise
  import/restore so preservation is tested, not merely serialized.
- **P17.2:** Implement conflict-aware XMP synchronization with unknown-field
  preservation and optional backed-up JPEG metadata writes through the
  verified operation engine. XMP synchronization leaves ORFs immutable; the
  separately approved orientation-only viewer operation is the narrow exception.
- **P17.3:** Add consistent SQLite backup, user-state/source-artifact backup,
  counter preservation, restore verification, and clear separate-original
  backup guidance.

Exit: round trips preserve IDs, relationships, comments, and metadata scope.
JPEG writes preserve compressed pixels, ICC/maker notes, and recovery
backups. Restore does not recycle IDs or assume missing originals exist.

**Delivered native-catalog scope and validation handoff:**

- `piclib-portable-v1` gzip/tar bundles preserve native graph identities,
  versions/labels/aliases, supported metadata scope and all catalog allocation
  counters. Preferred/selected/all version policies control physical payloads,
  not whether excluded version descriptors survive. Optional comments/history,
  albums, RAW/JPEG pairs, structured location and manual face/name records have
  separate disclosure flags. No vectors, scores, credentials, permissions or
  job records are portable. Inactive/stale relationships require fresh source
  evidence after import, not an automatic identity/geometry claim.
- File-specific durable I/O jobs copy unchanged originals and explicitly selected
  unambiguous full-filename sidecars. Missing resources remain explicit missing
  descriptors; no preview fallback. Frozen private intents survive restart;
  explicit resume repairs incomplete queue publication and retries unfinished
  copies only under current matching grants and fresh disclosure consent.
  Staged files are hash-verified on reuse. A completed archive and settled copy
  jobs are separately checked in workflow tests.
- Privacy filtering applies to supported structured manifest records, **not**
  arbitrary user text, original bytes or unchanged sidecars. All physical
  exports require acknowledgment of embedded-private-metadata disclosure.
  Opaque metadata/source snapshots, migration preservation envelopes and
  unsupported histories are omitted with warnings, never claimed lossless.
  Portable selection is bounded to 200 photos/20,000 graph nodes; archive
  inventories to 6,000 members/64 GiB and manifests to 16 MiB. Writers publish
  exclusively after checked fsync; readers reject links, traversal, duplicates,
  malformed inventory, overflow, bad hashes/footer and trailing gzip streams.
- Sidecar/JPEG synchronization previews current/proposed supported XMP,
  selected readable legacy EXIF and prior baselines without creating files.
  User-selected populated fields win only after exact-target/conflict approval;
  JPEG has separate consent. Read authorization never grants writes.
  Worker permits fence the approved clock/photo/file/root revisions before
  publication, not just at catalog commit. Unset fields are not deletions.
  Caption is photo-wide; remaining fields use the selected physical file's
  version/representation scope. External XMP is not silently imported into
  catalog edits; leave fields unchecked or resolve values in the editor.
- Namespace-preserving XMP supports caption, rating, tags, precision-conscious
  capture date, latitude/longitude and optional Piclib IDs. Unknown namespaces,
  properties and comments survive. JPEG replacement preserves every non-XMP
  byte (compressed scans, EXIF/MakerNotes, ICC and other markers), without
  rotation/recompression. ORF is immutable in XMP synchronization; only the
  separately approved orientation-only viewer operation may patch its IFD0
  orientation. IPTC rewriting, MWG face export,
  conventional stem-name output and general tool interoperability remain
  unsupported and are not represented as delivered.
- Descriptor-relative replacement persists full forward/inverse inode and
  filesystem-metadata ownership at every backup/temp/verified/publication
  boundary. Original backups are private; conditional undo refuses external
  changes. Ordinary modes/bounded xattrs survive; ACLs, flags, special modes,
  unsupported filesystems and ambiguous partials fail closed for visible review.
  Twenty-four abrupt process-death cases exercise existing sidecar/JPEG
  forward and inverse checkpoint replay; absent-sidecar apply/undo and external
  edit refusal have separate end-to-end coverage.
- `piclib-backup-v1` uses SQLite online backup under the catalog writer gate,
  staged-upload lock and biometric key/erasure barrier. Active work/receiving
  uploads must settle; failed review journals remain preserved. Includes
  catalog/user/source-artifact state, recovery journals and complete uploads,
  not originals, root-local external recovery files, sessions/access tokens,
  TLS state, caches or optional AI component files. Separate-original/recovery
  backups remain mandatory. Retained encrypted vectors plus key require
  separate consent and authenticate every retained ciphertext; default
  exclusion uses secure deletion and VACUUM, with freelist-byte tests.
- Private archives also contain credential hashes and opaque source artifacts:
  they are not sharing exports, and gzip is not encryption. Retain them only
  on separately protected/encrypted storage. Saved exports/backups are
  discoverable after restart and have explicit application-owned deletion;
  active exports cannot be removed. Each artifact class is capped at 16.
- The same stopped executable restores into nonexistent destinations with
  `--restore-backup`, or imports into separate new catalog/original directories
  with `--restore-portable` plus `--restore-originals`. Inventory/schema/UUID,
  integrity/FKs, upload hashes/fresh signatures, biometric authentication and
  counters are verified before adoption. Grants/writes/AI are disabled;
  external originals start offline, absent portable payloads missing and
  imported manual face geometry stale. Archived root paths are never probed.
  Newer same-library `--restore-watermark` manifests prevent reuse of IDs
  allocated since an older backup; an old archive cannot infer future IDs.
- Portable publication is two-directory, not a fictional atomic transaction:
  verified originals publish before the catalog. An interrupted/failed second
  publication retains copies. Keep the archive/copies, retry into fresh
  destinations and verify before manually retiring redundancy. Never overwrite
  existing destinations or automatically delete published originals.
- Isolated backup verification restores only privately staged archive members,
  reports disabled grants/journal counts and does not claim external roots/
  checkpoint files were inspected. Separately approved source verification
  checks up to three full hashes per current root (up to 16 roots), fences
  revocation/revisions and never marks unavailable originals as present.
- Full formatting/contract/frontend/Go unit/build/vet checks pass, as do
  optional CPU AI calibration/inference, packaged native/server/imaging/basic
  GUI, read-only synthetic Apple inspection, owned APFS cross-device/full-disk
  recovery, bootstrap performance and same-executable offline backup/portable
  restore gates. Changed catalog/preservation/XMP/source/operations/HTTP/AI
  layers pass the race detector. No personal photographs were used.
- Real WebKit production acceptance exercises exact rendered photo identity,
  nonmutating XMP preview, explicit field/conflict consent, journaled sidecar
  apply/undo, settled portable file jobs/download, separate private-backup
  approval, isolated restore verification and explicit artifact deletion.
  Original read-only fixture inventory, hashes and modification times remain
  unchanged. The unchanged virtualized grid passes 20k/100k decisions with
  warm p95 34/33 ms, frame p95 18/18 ms and 42 cells (48 limit).
  Long native gates require an unlocked, visible GUI session; initial occluded
  runs stalled, and were rerun successfully after the session was made visible,
  without relaxing thresholds or substituting a mocked browser.
- Reevaluation corrected per-item export result shadowing (an archive alone
  did not prove settled jobs), before-publication catalog guards, chosen-file
  metadata scope, gzip/footer/trailing-stream validation, excluded ciphertext
  freelist remnants, key/upload snapshot barriers and native-test stale-grid
  selection/consent timing. Source packaging must be refreshed from the final
  tree; the real Apple-adapter and Linux/Intel release blockers remain intact.

#### Phase 18: Discovery-first unmanaged roots and explicit managed import

Prerequisites: phases 05, 07-09 and 11-13; Phase 17 native preservation.
No new cloud account, Apple adapter or multi-user implementation is required.

- **P18.1:** Audit existing roots/scanning/import/organization/write-grant
  paths against section 3.2. Define explicit managed versus unmanaged root
  behavior, default managed destination and safe legacy-root reconciliation.
  Add root-kind API/contracts/UI fields and Sources/Folders separation.
  Test discovery without a managed destination, repeated registrations,
  overlapping roots, root reclassification and persisted configurations.
- **P18.2:** Wire **Discover in place** add/pause/rescan/reconnect/remove
  through desktop and authorized server UI, using existing durable scan jobs,
  read-only descriptors, ID reconciliation and previews. Include counts,
  bytes, progress, unsupported/error/missing states and offline retention.
  Fence all file mutation/cleanup/sync routes against unmanaged targets;
  test actual source paths, bytes, sidecars and mtimes remain unchanged.
- **P18.3:** Complete catalog-only album creation/membership/reordering,
  metadata/tag annotations and duplicate review for unmanaged discoveries.
  Reuse existing album/tag primitives; do not make catalog organization depend
  on copying or the later full tag-management phase. Show all discovered
  instances and exact-versus-similar evidence without enabling source cleanup.
- **P18.4:** Wire single/batch **Import into managed library** preview,
  verified copy/reuse, metadata-conflict review and explicit per-item outcomes.
  Preserve unmanaged originals, stable IDs, annotations and provenance.
  Revalidate managed duplicate keepers before reuse; test changed/missing
  keepers, RAW/JPEG/version selection, cancellation/retry/restart and byte-
  identical copies with different annotations. Cleanup remains a separately
  approved operation on managed instances only.

Exit: a real desktop/browser workflow discovers two unmanaged roots without
a managed destination, browses/organizes albums and identifies duplicates,
then imports selected items into a chosen managed directory. Original paths,
bytes and mtimes remain identical; retry creates no duplicate photos/copies.
Attempted unmanaged moves, file metadata writes, cleanup and Drive selection
are rejected, including direct API and stale/pre-existing approval paths.

**Phase 18 implementation handoff (macOS ARM64):** P18.1-P18.4 are delivered
using schema 015, shared generated HTTP contracts and the desktop/browser
Sources panel. Managed/default configuration is explicit; unmanaged sources
need no managed destination. Root registration has no fixed 128-root cap,
rejects nested/case/NFC-equivalent roots and retains offline observations.
Role changes require idle roots, invalidate grant revisions and clear write
consent. Historical reference-root write approvals are fenced on upgrade;
current database policy, not a stored plan's root kind, controls every write.
Unresolved partial-operation locks and stale authority snapshots are never
automatically bypassed/rebound; their saved outcomes/recovery bytes require
operator-assisted reconciliation.

Discovery reuses durable scanning, per-entry progress/error/review and
catalog-only album/comment/metadata/tag/version/duplicate workflows. Hash-only
missing-file reconciliation now stays within a root: another independently
discovered directory cannot inherit identity/annotations from missing identical
bytes elsewhere. Strong file-identity reconciliation and tombstone review
remain intact. Remove/reconnect/forget operate on authority/catalog references,
not source bytes; forgetting retains annotations and history.

Root-filtered grids and timeline/place groups select an instance inside the
requested root, including managed copies of otherwise preferred unmanaged
originals. Normal browsing prefers authorized present instances within the
preferred representation when a discovery is disconnected.

Selected-file import signs and revalidates photo/physical-file selections,
source signatures, sidecars, catalog policy and the managed destination.
It copies into the existing representation or fully verifies an existing
same-representation managed keeper, preserving all native IDs and annotations.
Mixed copy/reuse batches do not merge unrelated byte-identical photos.
Missing/changed keepers and divergent XMP block reuse; workers recheck current
authority and bytes. Reuse checkpoints are durable and conditional undo never
retires a reused keeper. Typed per-file outcomes complement existing recovery
manifests, cancellation, retry and restart handling.

Evidence includes discovery without managed storage across two unmanaged
roots; catalog organization and duplicate evidence; root lifecycle/default/
upgrade/Unicode-policy tests; selected/foreign-file validation; mixed independent
annotations; source/XMP byte and mtime preservation; changed/missing keeper and
XMP conflicts; copy/reuse/cancellation checkpoints resumed after catalog reopen;
and real WebKit managed-role selection, discovery, explicit import and repeated
verified reuse. Verification passed `make check` (all Go packages, 50 frontend
tests, generated contracts, formatting, type checks, production build and vet),
changed-layer race tests for catalog/operations/runtime/jobs/scanning, and
`make test-browsing test-native test-preservation test-operations`. The real
WebKit gate includes the existing RAW/JPEG/version workflows; offline restore
uses the same packaged executable, and operation acceptance includes owned
APFS cross-device recovery and actual ENOSPC. No Drive
selection/transfer route exists yet; Phase 22 must apply the managed-root fence.
This does not certify Linux/Intel, real Apple adapters, multi-user access,
Takeout, Google Drive, full tag management or final release hardening.

#### Phase 19: Concurrent shared-library users and authorization

Prerequisites: phases 05-07, 09-12, 17 native infrastructure and Phase 18.
No Apple schema adapter or cloud account is required.

- **P19.1:** Inventory every command/query/media/event/job entry point; add
  principal/role schema and owner migration, typed authorization helpers,
  actor attribution and a tested route/capability matrix. Existing users keep
  their library and owner access; no route becomes anonymous.
- **P19.2:** Wire owner user/role/disable administration through protected
  API, generated client, browser/desktop Settings and headless owner CLI.
  Bind tokens/previews/jobs/events to principals; enforce revocation and role
  changes on active work and subscriptions. Do not add private-album ACLs.
- **P19.3:** Audit mutable workflows for expected-revision conflicts,
  transaction boundaries, actor-scoped idempotency and per-file exclusion.
  Wire current/proposed conflict UX and bounded per-user admission; test two
  simultaneous editors plus a viewer during scan/copy/metadata operations.

Exit: section-14 shared-library gate passes in server-only and combined mode;
no lost updates, role bypass, event secret leakage or second catalog writer.
Run changed-layer race tests and preserve existing single-owner workflows.

**Implemented:** migration 016 retains the existing owner credential and adds
immutable named principals, owner/editor/viewer capabilities, transaction-time
principal revision checks, committed action attribution and principal-bound
job/resource records. A shared default-deny role matrix covers authenticated
HTTP queries, commands, media and events. Owner Settings and standalone,
exclusive-lock CLI support named-user creation, revisioned role/disable/password
changes and recent activity; generated DTOs never include credential hashes.
Comments retain honest historical authors and attribute new revisions to their
editor; job lists expose initiating actors without inventing legacy authors.

Browser sessions, saved import previews, uploads, operation requests and
idempotent jobs retain their principal boundaries. Role/password/disable changes
invalidate named-user sessions, terminate streams/requests, cancel queued work
and recheck running work at transactional/physical checkpoints. Revoked job
authority cannot be resurrected by retrying as another user. Editors may copy
into already approved managed storage, never move originals or administer
root/write grants, cleanup/recovery, preservation, AI or global map policy.
Owner recovery remains separately privileged. Private snapshot restore disables
named users while retaining audit identities; portable archives exclude access
credentials and the access roster.

Bounds are twelve concurrent ordinary requests, one mutating request, one expensive
preview/comparison, two active original/preview requests (with bounded per-user queuing),
and 256 separately admitted thumbnail requests per principal across listeners,
one worker per pool with least-recent-actor scheduling within each kind, two streams, four
sessions per listener, eight active jobs and four upload reservations/8 GiB per
principal, additionally constrained by existing global admission. Existing
single-writer and root/file mutation exclusions remain in force. Independent
scans can run during copy; a scan of a mutation-locked root explicitly returns
busy. Browser-local view preferences do not mutate global library policy.

The shared-library tests exercise two editors and a viewer against the same
catalog in combined and server-only modes, including concurrent stale-revision
edits, metadata changes during a paused copy, independent scans, downloads,
cross-user approval/resource rejection, stream termination, and role reduction
before publication. Catalog/CLI tests cover owner migration, durable principals,
credential-free listing, stale administration, bounded admission and exclusion
of a second writer. Frontend tests cover mounted role reads, owner-only controls,
current/proposed drafts and actor-owned job controls. Phase 20 retains ownership
of token enrollment, persistent devices/sessions and configurable remote expiry.

Verification passed on macOS ARM64: `make check` (69 frontend tests), changed-layer
Go race suites, and native browsing/runtime/preservation/operation gates,
including cross-device APFS recovery and actual ENOSPC. The production WebKit
workflow completed in 13.53 seconds. Its discovery checkpoint now waits for
the refreshed grid, with a regression test covering selection clearing before
grid readiness; no acceptance deadline was relaxed.

#### Phase 20: Token enrollment, desktop number matching, and remote sessions

Prerequisites: P19.1-P19.3 and existing Phase 06 HTTPS/CSRF/origin boundaries.

- **P20.1:** Implement scoped high-entropy token issue/show-once/exchange/
  rotation/revocation with hashed verifiers and bounded attempts. Wire owner
  API/UI/CLI and headless enrollment; test credentials never enter URLs,
  browser persistent storage, exports, logs or unauthorized DTOs.
- **P20.2:** Add configurable 30-day-default absolute remote sessions,
  protected restart-persistent signing state, device/session listing and
  revoke/logout. Migrate current session behavior explicitly; cap existing
  lifetimes on policy reduction and exclude sessions/keys from backup/restore.
  Test 1-hour, 30-day and 90-day boundaries with a controlled clock.
- **P20.3:** Implement browser-bound expiring connection requests, trusted
  native owner prompt, three-number choice and explicit approval state machine.
  Test wrong/replayed answers, approval/answer ordering, rejection, expiry,
  queue/rate bounds, stop/restart, untrusted origins and unavailable GUI.
  Approval and answer must both belong to the same unconsumed request.

Exit: both remote enrollment paths produce only authorized revocable sessions;
number matching alone never grants access. Real native/browser acceptance
and server-only token acceptance pass without weakening existing protections.

**Implemented:** migration 017 adds hashed enrollment/API token verifiers,
revisioned remote-session policy, bounded durable device/session records and
protected cookie signing/encryption keys. Owner API, generated client, Settings
and standalone exclusive-lock CLI issue show-once, principal-bound tokens with
explicit role ceilings, scope, label and expiry. Enrollment tokens exchange
only for opaque-ID browser cookies; API tokens use explicit bearer authorization
with the same current-principal, ceiling and expiry fences. Rotation uses CAS
and invalidates the old verifier and dependent devices; revocation never
reissues a secret. Listings, audit entries, URLs and logs omit credential material.

Browser password/private-code sign-in now uses the same durable device records.
Default absolute expiry is 30 days, configurable from 1 hour through 90 days;
token expiry additionally bounds token-origin sessions. Activity does not slide
expiry. Policy reduction permanently caps existing devices, including those
not loaded into the process cache; later increases cannot revive them. Exact
expiry is exposed to the signed-in browser and owner device settings. Ordinary
restart at the same origin preserves the cookie and session-bound CSRF value.
Explicit listener stop, logout and token/principal revocation invalidate affected
devices and active streams/requests. Admitted HTTP work is additionally fenced
by session expiry. Native bootstrap/cookies remain separate, eight-hour,
session-only and restart-ephemeral; enrollment never grants native transport.

Both catalog backup paths sanitize only their copies, remove remote keys,
verifiers and sessions, vacuum freed pages and truncate copied WAL state.
Restore clears remote access records again; portable archives never carry them.
Disabled/stale-principal and expired/revoked-token sessions are pruned before
quota admission, so invalid records cannot exhaust the four-device-per-principal
or 32-global limits. Authentication work and active API credentials are also
bounded. Owner session/token/policy management never appears for editors/viewers.

Connection requests bind a random HttpOnly browser nonce and exact public origin
to three distinct random numbers for two minutes. Only authenticated trusted
native requests receive the correct number. New requests bring the native window
forward; the prompt labels browser context as unverified, warns about unsolicited
requests, and requires explicit principal/ceiling selection and approval.
One correct browser answer and that exact request's approval are both required,
in either order. Wrong/replayed answers, rejection, cancellation (including after
approval), expiry, listener stop and restart cannot grant a session. Pending
state is memory-only, capped at eight retained requests, with per-client-IP and
global admission/rate bounds. No GUI or an expired native owner session returns
an explicit token/password alternative.

Controlled-clock and adversarial HTTP/catalog tests cover 1-hour/30-day/90-day
boundaries, non-sliding expiry, policy conflict/reduction, scope/ceiling checks,
rotation, revoked streams and derivative reads, cookie binding, approval ordering,
wrong/replayed/expired/cancelled requests, unavailable GUI, queue limits, durable
restart, safe listing, self-logout versus cross-principal revocation, capacity
recovery and raw backup-file credential exclusion. The packaged headless test
issues a token via CLI, exchanges it in the server-only executable, retains its
browser cookie across process restart and verifies owner revocation. Real
WebKit acceptance renders the native number prompt, explicitly chooses the
viewer ceiling and approves; a Go-only browser test client emulates the human
number choice and completes the ordinary HTTP exchange. No test-only HTTP
credential bridge, credential log output or relaxed deadline is involved.
The same native run exercises show-once token issue/rotation/revocation Settings
and preserves the existing production photo/migration/preservation workflows.

Verification passed on macOS ARM64: `make check`, all 108 frontend tests,
complete changed-layer catalog/runtime/bootstrap/CLI race suites, packaged
server-only enrollment/restart/revocation, private backup/portable restore,
operation recovery and actual APFS cross-device/ENOSPC gates. Desktop/combined
GUI lifecycle checks passed. The final native production gate passed three
consecutive runs (17.81 s, 16.94 s and 16.99 s), including actual approval,
browser exchange and token Settings. Earlier runs suspended while macOS reported
the console locked; they are not counted as passes. Unlocking the console
resolved that environment blocker without application workarounds, credential
logging or relaxed acceptance deadlines. Linux/Intel native certification and
real Apple schema adapters remain deferred, not implied by these results.

#### Phase 21: Type-aware recursive discovery and Google Photos Takeout import

Prerequisites: phases 08, 10-12, normalized P15.1/P15.4 infrastructure and
Phase 17 native graph preservation. Real Apple adapters are not prerequisites.
Phase 18 root safety and P19.1 authorization are required before exposing new
shared-user routes.

- **P21.1:** Implement collection-boundary classification for mixed authorized
  roots, reusing existing Apple detection and obtaining consented/license-
  compatible evidence for Google Photos Takeout signatures. Separate logical
  collection scopes from filesystem root grants. Persist detected type,
  boundary/evidence/version and source namespace; pass inherited type to the
  owning inspector/adapter. Classify only ordinary/unclaimed branches: once
  Aperture, Photos/iPhoto or Google Photos Takeout owns a subtree, do not probe
  descendants for other collection types or switch adapters there. Distinguish
  Google Photos from a multi-product Takeout wrapper. Wire collection/status/
  review previews through API/client and desktop/browser discovery without
  source writes. Unsupported Apple adapters remain explicit boundaries and
  do not block supported siblings. Test inherited scope, misleading internal
  markers, ambiguous evidence, sibling isolation, resume and safety budgets.
- **P21.2:** Obtain explicitly consented/license-compatible Takeout fixtures,
  document evidenced layouts/fields, then implement a bounded read-only Go
  parser and normalized source adapter consuming P21.1's inherited collection
  context. Initially accept extracted directories;
  preserve raw JSON and report unsupported variants. Test zero GPS, malformed
  values, date precision and capture-versus-upload timestamps.
- **P21.3:** Implement conservative media/JSON association and album mapping,
  stable source namespaces, duplicate-byte reuse with annotation preservation,
  and manual ambiguous-association review. Wire preview, field provenance and
  saved coverage report through API/client/UI; no copy or file writes yet.
- **P21.4:** Wire approved reference/managed-copy commit using existing
  operations, retries, source fences, repeat import and local-edit conflicts.
  Add privately staged bounded multipart archive ingestion with traversal,
  link, duplicate-name and expansion-budget rejection; incomplete parts stay
  visibly incomplete, never produce a complete-import report. Apply the same
  boundary classification and inherited scope to extracted staged content.

Exit: a real desktop/browser preview of one mixed authorized parent identifies
ordinary photos, Apple library boundaries and supported Takeout collections.
Each collection keeps one inherited type throughout its descendants; misleading
internal markers do not trigger cross-format probes or nested importers.
Independent siblings remain discoverable even when an Apple adapter is
unavailable. Persisted classifications survive cancellation/resume/reimport;
changed or ambiguous evidence requires fresh review. Supported fixture counts
and fields reconcile, source bytes remain
unchanged, reimport is idempotent and ambiguous metadata never silently lands
on the wrong picture. Archive ingestion has real extraction/budget tests.
Absent real fixture evidence blocks the corresponding format-support claim.

Delivered on macOS ARM64: migrations 018/019 persist collection evidence,
namespaces, review/coverage and principal-bound archive journals. Collection-only
archive jobs never catalog temporary media; ordinary/scoped reference scans and
reference imports reject private stages. Fixture-backed bounded legacy and
supplemental JSON normalization preserves exact raw metadata and reports gaps.
The owner desktop/browser workflow separately approves classification,
associations, reference/managed mode, destination writes and commit. Managed
promotion retains discovered graph identity/local edits; verified reimport
reuses mapped bytes. Independent ZIP parts require a complete declared set,
bounded private extraction and a separate managed import. Unsupported Apple
schemas, ZIP64/encrypted/split ZIPs and unevidenced Takeout variants remain
explicitly unsupported. Selected batches disable title-only inference and
never claim full-collection coverage. Native acceptance uses generated owned
media plus licensed RAW fixtures; metadata parser evidence includes pinned MIT
upstream JSON. See README for exact bounds and operator steps. Linux/Intel
native certification and Google Drive synchronization are not claimed here.

Verification: `make check` passed with 115 frontend tests, all Go packages,
generated contracts, vet and the CGO-free build. Complete catalog/runtime/
scanning/source/Takeout/archive/operation race suites passed, with additional
targeted races covering final signature budgets and JSON changes after prepare.
The packaged native production workflow passed three consecutive runs
(18.89 s, 18.32 s, 21.59 s), including real multipart File/FormData uploads,
incomplete-set gates, verified extraction/classification/discard, inherited
mixed-parent review, reference commit, identity-preserving managed promotion
and verified repeat reuse. Full recursive source inventories/hashes/mtimes
remained unchanged. Packaged headless enrollment/restart, portable/backup
restore, desktop/combined lifecycle and real APFS cross-device/ENOSPC gates
also passed.

#### Phase 22: Two-way Google Drive synchronization of managed subdirectories

Prerequisites: phases 12 and 17 plus phases 18-20. Use normalized Takeout
import only if the user separately imports Takeout; Phase 21 is not required
for ordinary Drive synchronization.

- **P22.1:** Prove Drive OAuth/account connection and selected-folder access
  for desktop and headless deployment against an authorized disposable folder.
  Record scopes, consent/verification requirements, folder ownership/shared
  drive support, checksum and conditional-write semantics, quotas and retry
  rules. Exclude unsupported account/folder types explicitly. Implement owner
  connect/disconnect and protected secret storage; no photo transfers yet.
- **P22.2:** Define/version bounded portable folder metadata and sync schema.
  Wire selection/privacy preview, account/folder/root binding, exclusions and
  persistent mappings. Implement paginated read-only reconciliation and
  three-way classification, including first-sync/no-baseline behavior,
  duplicate names, remote rename, partial listing and expired change cursors.
  Acceptance produces a deterministic plan without mutating either side.
- **P22.3:** Implement durable bounded/resumable uploads with hash evidence,
  ambiguous-response reconciliation, source/grant/policy rechecks and manifest
  generation publication after verified payloads. Wire progress/pause/retry/
  errors and restart recovery; do not enable downloads/deletions in this packet.
- **P22.4:** Implement staged remote downloads/additions and validated portable
  metadata import through the native operation engine. Revalidate remote and
  local revisions at apply; wire keep-local/remote/both conflict decisions.
  Test simultaneous photo/sidecar/manifest edits, malicious input and no
  overwrite of unmanaged or externally changed files.
- **P22.5:** Add separately approved local/remote deletion/rename reconciliation,
  local recovery and remote trash, with tombstones and auditable decisions.
  Test absence-versus-deletion, disconnected roots, permission loss, remote
  collaborators and cancellation/crashes at transfer/publication boundaries.
  Complete owner Settings controls and itemized status/filter surfaces.

Exit: the real two-way section-14 Drive gate passes using disposable content,
including metadata-only changes, interruption, conflicts and reviewed recovery.
Deterministic fault tests cover budgets, quota/auth failure and duplicate retry.
No whole-tree atomicity, automatic deletion or backup-equivalence claim.

Delivered on macOS ARM64: migration 020 persists managed-subtree selections,
privacy choices, three-way plans, immutable baselines, mappings, transfer intents
and reviewed mutation history. Owner desktop/browser Settings provides connection,
folder creation, selection/exclusions, itemized previews, conflicts, separate
rename/deletion approval, progress, pause/retry and filtered history. Unmanaged
sources are neither uploaded nor used as download destinations. Original embedded
metadata requires disclosure consent; portable comments, manual albums, edition/
representation identities and ordering, and optional people/face regions have
separate choices. Credentials, absolute local paths and AI embeddings are not
portable folder metadata.

OAuth uses `drive.file`, the system browser and the exact registered callback.
Cross-site callbacks retain Strict session cookies: they only stage a private
receipt; the original active owner session must explicitly finish through the
same-origin/CSRF-protected API before token exchange. Trusted startup-only OAuth
configuration and secret-directory overrides are not browser settings. Grants
and resumable session secrets stay in protected external storage, outside catalog
backups and portable exports. Current/future managed/reference roots and portable
root bindings cannot capture it, including symlink aliases and missing future
leaves. Disconnect, actor/root revocation, account epochs, shutdown and restore
fence work; restore disables selections until explicit reconnection/reconfirmation.

The supported provider is ordinary My Drive with app-created/explicitly accessible
folders, not arbitrary inaccessible folders, shared drives, shortcuts or Google
native documents. Eligible exact-byte payloads are JPEG, ORF, PNG, TIFF and XMP;
limits are 100 files, 128 MiB per payload and 1 GiB per run. Complete bounded
paginated inventories do not depend on change-cursor continuity. Transfers use
1 MiB resumable chunks, stable intents, distinct MD5/SHA-256 proof, immutable
revision downloads and native-verified managed import. Native-v2 conditional
mutation endpoints were proved with current validators and genuine stale-validator
412 responses; v2 validators are not assumed to protect v3 writes. Larger
in-place updates above 2 MiB use staged new IDs while preserving originals.
Hash-linked immutable manifest generations, fork detection, manifest-last
publication and atomic catalog settlement prevent unverified payloads from
becoming a baseline. Reviewed recovery uses verified local recovery or Drive
trash, never permanent remote deletion. Authority is rechecked before chunks
and publication; already in-flight bytes cannot be recalled.

Verification includes a real generated-only Service/native/jobs Drive acceptance
run (1228.083 s): uploads, metadata-only changes both ways, remote native imports,
concurrent keep-local/remote/both, post-manifest interruption and full restart
without duplicate IDs, reviewed bidirectional rename, conditional trash and
exact-byte local recovery. Its private cached-grant fixture is not fresh OAuth
proof: actual Google OAuth/provider acceptance and the real HTTP callback/receipt/
session/Host/CSRF/replay/logout tests provide separate evidence. Generated 40 MiB
provider transfer and 32 MiB native ORF import checks also passed. No personal
originals were used in live tests; the disposable grant was removed afterward.

`make check` passed with all Go packages, frontend tests, generated contracts,
formatting/type checks, vet and the CGO-free production build. The final frontend
suite passed 127 tests, including prevention of reapplying a non-preview plan.
Packaged native WebKit acceptance passed four consecutive runs (20.14 s,
18.34 s, 18.35 s, 19.17 s), including actual owner unconfigured Settings and authenticated
refresh without initiating OAuth, plus the retained photo/preservation/discovery
workflows and unchanged source inventories/hashes/mtimes. Reevaluation fixed
initial refresh readiness and a deletion-versus-thumbnail race: a removed file's
derivatives report explicit source failures, not internal errors or stale cached
bytes; renderer failures and existing offline-root cache policy are preserved.
Full catalog
suites, protected-path/derivative/service/HTTP race checks, packaged headless/
enrollment/lifecycle, backup/portable restore and real APFS recovery gates passed.
Linux/Intel native certification, universal account support, whole-tree atomicity
and backup equivalence remain unclaimed. Phase 23 storage/year accounting is
delivered below; complete tag workflows are the next implementation phase.

#### Phase 23: Settings overview, storage accounting, and year breakdowns

Prerequisites: phases 09, 13-14, 18 and P19.1 for authorized shared statistics.
P23.3 additionally requires completed Phase 22 sync state semantics.

- **P23.1:** Define typed count/byte/year queries and a known-fixture oracle
  using section 10.6 definitions. Implement coherent-snapshot aggregation
  for tracked/managed/unmanaged and exact duplicates, unique/instance bytes,
  unknown/offline values and separate auxiliary storage. Wire protected
  API/generated contracts; verify exact totals, not approximate UI labels.
- **P23.2:** Implement accessible Settings dialog/sheet, Overview/Storage
  year table and category drill-down filters. Add revision/staleness/error
  display and bounded rebuild; verify incremental results equal a full rebuild
  after edits, scan, grouping, moves, date correction and undo. Measure the
  <=300 ms cached-query target on the reference catalog.
- **P23.3:** Add selected/verified/pending/conflicted Drive counts and bytes
  with required metadata divergence and last-verification semantics. Wire
  refresh from durable sync events, show unconfigured/offline states honestly,
  and reconcile per-year totals during failed/partial/resumed sync.

Exit: exact fixture/year/category reconciliation and real native/browser
Settings acceptance pass; opening the dialog performs no filesystem scan,
hashing or provider call. Owners see administration; other roles cannot
use Settings to access secrets or elevate permissions.

**Delivered implementation and evidence:**

- Durable catalog/sync-revision-fenced accounting snapshots distinguish logical
  photos, active instances, managed/unmanaged ownership, verified unique bytes,
  unknown sizes, missing/offline observations, exact duplicate groups and
  deterministic non-keeper redundant-byte estimates. UTC effective-year buckets
  and exact file contributors reconcile for every additive category metric.
  Keepers are the lowest numeric active instance IDs, including qualifying
  missing/offline evidence; group counts follow keeper years and redundant bytes
  follow nonkeeper years. Similar/low-resolution indexed-evidence participants
  are separate categories, never exact duplicates or savings estimates.
  Low-resolution counts include only smaller resized/recompressed endpoints.
  Current rejected pairs are excluded. Unanalyzed/stale evidence is not treated
  as dissimilarity. Candidate rebuilds have a one-million-comparison bound and a
  two-minute deadline; oversized graphs fail without publishing partial totals.
- Protected overview/record queries and generated typed contracts expose only
  public accounting. Owner-only, confirmed HTTP 202 rebuilds have durable IDs,
  bounded execution, atomic publication and explicit error/stale/revision state.
  Initial publication and auxiliary filesystem re-observation are explicit;
  existing snapshots converge through bounded SQL-only maintenance after domain
  or sync edits. Reads never hash originals, traverse roots or call a provider.
- Auxiliary observations are separate payload-excluded subtotals, with explicit
  observed/incomplete/unavailable/not-observed states and observation timestamps.
  Automatic SQL maintenance retains those observations. Drive states preserve
  metadata divergence and last verification; no quota or reclaimable-space
  claims are derived from catalog file sizes.
- The production desktop/browser top bar opens an accessible modeless Settings
  sheet with labeled Overview, Storage, Drive, Users & sessions, Tags and Server
  tabs. Keyboard navigation, focus restoration, background refresh, retained
  year/category filters and bounded 100-record contributor pages are tested.
  Private administration mounts only when an owner opens its tab. At Phase 23's
  exit, Tags remained a placeholder; Phase 24's delivery below completes it.
- Real packaged native WebKit reconciles an independently measured initial
  **3-photo / 3-file / 14,780,744-byte** oracle, exercises year/contributor
  controls and retains the full native photo/import/preservation workflow.
  Real isolated Chrome owner/viewer contexts reconcile **3 / 3 / 1,987 bytes**,
  test keyboard tabs and browsing with the sheet open, deny viewer rebuild/private
  controls, verify exact source viewing and delay a contributor response to prove
  it cannot overwrite a newer direct viewer choice. Fixture inventories,
  original hashes and mtimes remain unchanged.
- `make check`, `make typecheck`, packaged headless enrollment/restart/artifact
  tests, and same-executable offline backup/portable restore pass. Validation is
  on macOS ARM64 with the actual native WebKit and installed isolated Chrome;
  Linux/Intel or universal browser/provider-account certification is unclaimed.
- The actual authenticated HTTP overview/year gate includes authorization,
  transport and JSON, 10 warmups and 200 samples per hierarchical generated
  catalog, including cross-year exact copies and persisted similarity evidence.
  Warm-cache p95 is **2.050 ms at 20,000 photos / 30,000 files** and **1.607 ms
  at 100,000 / 150,000**, both below **300 ms**, on darwin ARM64, Go 1.27.4,
  10 CPUs. Focused catalog/service/router races and migration/portable/backup
  restoration tests pass. This proves the specified cached-read threshold, not
  an optimization speedup or exhaustive similarity retrieval.

#### Phase 24: Complete photo tags and bulk label workflows

Prerequisites: phases 10-11, 17-18 and P19.1 authorization. Reuse existing
tag/keyword metadata; Phase 22 is required only for Drive-specific acceptance.

- **P24.1:** Audit current tags, keyword scopes, search and export projections.
  Implement stable tag identities, documented label normalization/validation,
  unique many-to-many photo assignments and revisioned provenance/history.
  Migrate existing tags without dropping scoped keywords; test normalization
  collisions, multiple tags per photo, duplicate assignment and persistence.
- **P24.2:** Wire protected list/create/apply/remove/rename/merge/delete and
  history/restore through API, generated client, inspector chips and Settings
  tag management. Add paginated suggestions, mixed-state multi-selection and
  stable-ID bounded bulk add/remove with explicit progress/conflicts. Preserve
  unrelated assignments, support keyboard use and enforce viewer restrictions.
- **P24.3:** Complete any/all/exclude tag filters, global-search integration,
  import keyword reconciliation, grouping/detach/undo, portable round trips
  and separately approved managed XMP/JPEG writes. Test approved Drive
  metadata round trips when Phase 22 is available; local tags remain usable
  offline and on unmanaged discoveries without any source writes.

Exit: one photo retains many tags and one tag labels many photos across
managed/unmanaged roots. Batch changes, rename/merge/delete/restore, search,
restart and portable round trips preserve exact assignments and provenance.
No fixed small tag-count cap, unintended source writes, file moves or deletes.
Final release also requires the Drive integration acceptance when shipping sync.

Delivered implementation and acceptance:

- Migration 024 extends the existing tag/assignment store with stable identities,
  aliases, scoped reconciliation and revisioned actor/history, not a parallel
  tag database. Labels use trimmed NFC display spelling and NFC full Unicode
  casefold identity, with 1-256 UTF-8 bytes for both. Public normalized collisions
  return HTTP 409; explicit identity reuse/merge is required. Deleted identities
  stay suppressed through extraction/rescan while source provenance remains.
  Full legacy replacement, explicit empty overrides and reset retain scoped
  authority rather than flattening representation/version keywords.
- Protected generated APIs support paginated dictionaries, exact tag reads,
  selected-ID membership, create/add/remove/rename/merge/delete and conditional
  history recovery. Pages and assignment commands are bounded to 100. Commands
  freeze explicit photo IDs/revisions, preserve unrelated assignments, return
  exact per-photo outcomes and do not implicitly retarget/retry conflicts.
  Global management covers all members, not only the displayed page. Recovery
  checks current tag and affected-photo/involved-tag fences; ascending history
  IDs identify the exact action to restore.
- Production desktop/browser Settings management, inspector chips, mixed bulk
  controls, keyboard-accessible pickers and any/all/exclude filters share those
  APIs and the global-search projection. Drafts and reviewed consent survive
  appropriate failures; choice/selection/role/disposal fences reject obsolete
  replies. Viewers remain read-only. Lost read permission hides retained labels
  and stops new membership/management reads.
- Grouping/detach/undo and imports preserve logical edges and scoped keywords.
  Approved portable export retains selected stable IDs/aliases and separately
  approved history. Cross-selection events are omitted with disclosure and
  historical global counts are zeroed. Omitted/false API tag consent excludes
  that projection without rewriting original payloads; tag-free schema-23
  archives remain compatible. Private backup/restoration retains tag recovery.
- Separately approved managed XMP/JPEG writes and conditional exact undo use
  the effective tag projection. Actual isolated Drive Service tests verify
  roundtrip, restart, removal, history recovery and original preservation.
  Drive tag consent defaults off; legacy/omitted incoming fields preserve local
  assignments and approved empty arrays explicitly clear them. No catalog tag
  operation needs source writes, file movement or a provider connection.
- Full `make check`, type checks/generated consistency, native packaging and
  focused races pass. The final frontend suite has **163 tests / 34 files**.
  Backend evidence includes **1,107** assignments across pagination/restart,
  **1,101** legacy API chips, **1,100** portable tags, 100-photo assignment
  batches and untruncated **299-member** merge/delete/recovery.
- Final actual native WebKit acceptance passes the retained production workflow
  and real tag creation/bulk assignment/catalog-only cleanup. Final isolated
  Chrome passes normalized collision/draft preservation, mixed add/remove,
  any/all/exclude/global search, stable rename, reviewed merge/exact-action
  restoration, deletion and actual viewer HTTP 403. Both retain independently
  measured Settings oracles and unchanged original inventories/hashes/mtimes.
  The final same packaged executable passes headless enrollment/revocation,
  durable restart, embedded assets and backup/portable restore.
- Acceptance is the tested **macOS ARM64** environment and isolated
  provider/Service boundary. No new live-Google-account certification or
  Linux/Intel release claim is made. Phase 26 now owns the complete release
  matrix, real Apple-schema fixtures and explicitly authorized target runners.

#### Phase 25: Photo-first GUI usability redesign

Status: **P25.1-P25.6 delivered under the direct-production amendment below;
P25.7 automated delivery verified, human acceptance blocked**.
Large-library and final regression evidence is recorded below. Phase 25
remains unaccepted until the required human study passes.
Prerequisites: delivered ordinary browsing/viewer, catalog editing and phases
18-24; optional AI UI is included only if that feature is enabled. Reuse existing
API/model authority and the tested macOS ARM64 execution scope. Real Apple
adapters, new OS runners, live Drive certification, permanent deletion, image
editing and a frontend-framework replacement are out of scope.

Each packet specifies an observable result, not just a styling activity.
Execute in order; a packet depends on the verified outcome of its predecessor.
Split further when necessary rather than claiming an unfinished packet complete.
Consult sections 10.1-10.7 and the relevant current components before editing.

- **P25.1: Establish and implement the visual direction (delivered, amended).**
  - User amendment: "I've never used the existing GUI (just briefly looked at
    it), so you dont need a complete visual inventory of the as-is state. Just
    go for it and change it." This explicitly replaces the exhaustive before
    inventory, isolated prototype and separate approval pause with direct
    production implementation. It does not waive permission, recovery,
    source-preservation, actual-rendering or later usability/performance gates.
  - Delivered: shared light/dark surface/control/focus tokens; a window-filling
    production photo shell; persistent search and its Cmd/Ctrl+K shortcut;
    seven view destinations; album/sidebar scopes; compact sorting/filters and
    removable chips; nonempty-selection actions; Add photos and reachable
    modeless tools; compact account/activity access with independently visible,
    dismissible failures. No new backend authority or fake controls.
  - Delivered viewer direction: fitted image canvas, bounded-preview zoom,
    filmstrip, persistent search and collapsible inspector, preserving the
    existing photo/file identities, mutations, drafts and explicit approvals.
    Resize/inspector toggles refit the image without cropping at Fit. Escape and
    close restore focus; tools retain a visible close/navigation header.
  - Capability reachability:

    | Existing capability | Actual production entry point |
    | --- | --- |
    | Grid/list/timeline/map/people/folders/version comparison | Seven-destination view bar; existing models and filters |
    | Manual/smart albums, folders, membership/drop/order/edit | Albums sidebar; per-album Actions; create/edit disclosure |
    | Global/structured search, sort, thumbnail size/fit | Top search and compact toolbar; Filters and removable chips |
    | Source authorization/scans and pending jobs | Sources & imports / Add photos; Manage sources and scans / Account & activity |
    | Discovery, selected-file import/reuse, Takeout/collection/archive review | Existing Sources disclosure inside Add photos & sources |
    | Desktop named-file intent and browser-upload explanation | Add photos & sources, with existing host/role distinction |
    | Bulk tags | Selection bar Tags; tag names/merge/history remain in Settings |
    | Organization preview and version grouping/undo | Selection bar Organize; existing reviewed workflows |
    | Exact/perceptual duplicates | Duplicates destination in Library tools |
    | Staging, approved copy/move and recovery | Advanced tools, Verified imports/write approvals/recovery |
    | Normalized migration, portable export and backup/restore | Owner-only Advanced tools |
    | Preview/download, tags, comments, editions, metadata/provenance, RAW/JPEG pairs | Photo viewer Info inspector; original components and role checks |
    | Metadata-sync preview/approval/undo | Owner-only inspector and selected-photo Advanced tools |
    | Storage/statistics, Drive, users/sessions, server controls | Top-bar Settings; unchanged protected tabs/APIs |
    | Runtime connection/authentication, jobs, refresh/failure handling | Account & activity; failures also visible when collapsed |

  - Validation/evidence: frontend type checks have zero errors/warnings and all
    163 tests pass. The actual packaged macOS ARM64 Wails/WebKit production gate
    exercises the retained native workflow, JPEG/ORF identities, drafts/
    conflicts, tags, albums/versions, scans/import/recovery, migration,
    preservation and source hashes/mtimes. Isolated Chrome 157 tests both owner
    and viewer, actual pointer/keyboard actions, Settings exact accounting and
    tag mutation denial, including light/dark desktop/narrow screenshots.
    Desktop grid height is 82.3% of the post-view-bar height at 1440x900 and
    78.7% at 1024x768, above the 70% gate; with contextual selection actions it
    remains 75.3% and 70.3%, respectively. The 390x844 light/dark layouts have
    no horizontal page overflow or outer-page scrolling. Native 1100x850
    independently checks the same grid-height/overflow requirement.
  - Reproduction: `make test-browsing` and `make test-statistics-browser`.
    Optionally set `PICLIB_GUI_EVIDENCE=/absolute/generated-fixture-output`
    for generated-fixture PNGs, viewport/engine measurements and a bounded
    60-frame, three-photo baseline. Capture refuses populated password forms;
    it does not capture the personal desktop. The same packaged executable
    also passes native headless/restart/assets and offline backup/portable
    restoration gates.
  - Limits: the three-photo browser/frame baseline and native fixture flow are
    not section-13 20k/100k production performance certification. No before/after
    speedup, human study, new Apple adapter, live-Google certification or
    Linux/Intel release claim. The production bundle still exceeds Vite's
    existing 500-kB advisory; the warning threshold was not raised. The tools
    retain existing technical workflow interiors for P25.4-P25.6 to simplify.

- **P25.2: Implement the browsing shell, navigation and filters (delivered).**
  - Scope: primarily App, LibraryBrowser, sidebar/Albums/TagFilters and shared
    styles. Replace the permanent pre-grid workflow stack with the approved
    photo-first shell. Preserve reachable existing workflow entry points while
    later packets refine their contents; do not strand a feature behind a
    placeholder. Implement contextual selection actions and compact Activity
    access using the existing jobs model.
  - Acceptance: seven visible view destinations, persistent global search,
    album scopes, Details-as-inspector, filter chips and conditional selection
    bar. Preserve query/scope/compatible filters, stable selections and scroll
    position. Meet the section-10.7 grid-height/overflow gates.
  - Validation: targeted browse/navigation/filter/role tests, frontend checks,
    real native/Chrome browse acceptance and measured layout screenshots.
  - Delivered 2026-11-15: completed the P25.1 shell rather than replacing it.
    All seven view destinations preserve compatible query/source/album/tag/
    date/location/people conditions and stable selected IDs. In-memory view
    snapshots are bounded to seven entries and keyed by canonical filter/scope
    context: returning to a view restores its sort and logical leading-photo
    anchor, including after column/thumbnail geometry changes; an unrelated
    query or scope cannot inherit an old offset. Epoch and transition guards
    prevent superseded rapid switches from saving intermediate positions.
  - Album scopes show their names, identify where search applies, and offer
    Leave album. Sidebar metadata refreshes on catalog revisions without
    discarding edit drafts. Folder controls expand/collapse their children for
    owner, editor and viewer instead of opening an unavailable edit form.
    Date, location, people and other filter chips can be removed independently,
    with named people and accessible value labels. Filters support focus,
    Escape and outside-pointer dismissal. No-match recovery clears filters
    without discarding the album or selected IDs; an empty album offers all
    photos rather than an inappropriate intake prompt. Compare explicitly
    compares one photo's versions, not unrelated selected photos.
  - Compact Account & activity reuses JobCenter's existing poller and
    authoritative job states, distinguishing running, queued and attention
    states. Counts explicitly describe the bounded latest page, including
    while the expanded list pages through history; they are not global totals.
    Failed observation shows unavailable/retry rather than a false empty
    state. Polling does not erase an action failure. Changing client discards
    old summary state, and viewers receive neither JobCenter nor stale job
    counts. Existing actor/role/root permissions and mutation approvals remain.
  - Verified outcome: zero frontend type/Svelte errors or warnings; **174 tests
    in 36 files** pass. Actual Chrome 157 runs independent Settings/layout and
    navigation scenarios within the existing per-scenario deadlines. The
    navigation scenario scans a separately authorized 240-file generated root
    for 243 total files and checks owner/editor/viewer browsing, actual
    second-page records beyond the 200-record window, all seven views,
    logical-anchor resize, rapid switching, stable selections, named album
    scopes, folder folding, independent chips, empty-state recovery and actual
    failed-job/transport-failure/recovery Activity states. Both Chrome scenarios
    passed twice consecutively against the final executable. Chrome logs use
    an owned private file so helper-inherited log descriptors cannot hang
    process-exit observation or failure cleanup. The 240 files reuse
    synthetic JPEG bytes; this is a multi-page behavior fixture, not 240
    distinct natural photographs or large-library performance evidence.
  - Actual macOS ARM64 Wails/WebKit additionally passes the retained
    JPEG/ORF, comments/versions/albums, independent date/location/person chips,
    imports, preservation and recovery workflows. Both browser fixture roots
    and native sources retain their inventories, SHA-256 hashes and mtimes.
    The same final packaged executable passes server/headless/assets, durable
    restart, enrollment/revocation and offline backup/portable restore gates.
  - Final measured screenshots retain desktop grid ratios **82.3% at 1440x900**
    and **78.7% at 1024x768**; selected-state ratios are **75.3% / 70.3%**,
    all above the 70% desktop requirement. The 390x844 light/dark layouts have
    no horizontal page overflow or outer-page scrolling. Reproduce with
    `make test-browsing`, `make test-statistics-browser`, and the same-artifact
    native/preservation gates; `PICLIB_GUI_EVIDENCE` retains generated-fixture
    screenshots/layout reports. Final review checked the actual screenshots
    as well as numerical thresholds and addressed accessible chip labels,
    read-only Advanced tools guidance and narrow-screen Activity overlap.
    The browser gate now checks the footer against the grid and selection
    controls, not only page dimensions.
  - At P25.2 delivery, P25.3-P25.7 remained pending; later packet records below
    supersede that phase status. Human usability, 20k/100k production
    performance, Apple adapters and additional target-platform gates remain
    incomplete. No new live-Google certification or production Go/API authority
    changes. Vite's existing 500-kB bundle advisory remains visible.

- **P25.3: Implement the image-first viewer and inspector (delivered).**
  - Scope: viewer composition and SourceDetails, Comments, Versions, MetadataEditor,
    PhotoTags, PairPanel and enabled face controls. Reuse their models and
    mutations; reorganize common information versus Advanced details.
  - Acceptance: canvas, filmstrip and collapsible inspector; no administrative
    page stack. Preserve exact representation/source selection, accurate RAW
    preview/zoom explanations, comment drafts, conditional edits/recovery,
    global search access and browse restoration.
  - Validation: targeted viewer/annotation/version/role tests plus actual
    native/Chrome open/navigate/inspect/edit/conflict/close flows. Verify that
    source errors never substitute an unrelated image and originals stay intact.
  - Delivered 2026-11-15: retained the fitted image canvas, bounded-preview
    zoom, filmstrip, persistent search and collapsible Info inspector. The
    ordinary inspector shows file/capture/camera/source information, available
    rating/place, unchanged-original download, tags and comments. Versions,
    catalog corrections/provenance, exact source selection, RAW/JPEG links and
    owner-only synchronization live under More details & editing. Source IDs,
    hashes/extraction, comment origin/revision/history and other technical
    evidence remain available without leading ordinary browsing.
  - Common photo information uses the existing metadata read/save model, not
    another poller. Successful saves and explicit conflict reads update the
    displayed information while preserving local drafts. Clearing a description
    immediately restores the displayed filename; blank camera data is labeled
    unknown rather than rendered as an empty row. Capture precision, assumed
    UTC, original source dimensions and RAW-versus-preview explanations remain
    explicit. Fit displays the entire oriented bounded preview, not sensor
    pixels; zoom is limited to 25%-800% of Fit, and unavailable/boundary actions
    are disabled visibly as well as semantically.
  - Filmstrip navigation uses a bounded opening set of at most 24 selected/
    nearby photos, extended by explicitly opened linked pictures; it does not
    pretend to cover the full catalog. Its order no longer changes when
    background browse windows temporarily clear or refresh. Previous/Next
    boundaries, left/right, +/minus, 0 (Fit) and I (Info) work from viewer
    controls without intercepting text/edit fields. Search continues to change
    the library behind the viewer. Closing restores browse query, selection,
    scroll and the opening photo/fallback focus.
  - Choosing a source keeps its exact file ID/source revision in the canvas,
    active filmstrip tile and original download. Background browse refreshes
    update photo-level data without silently restoring the preferred file.
    Same-photo source changes preserve comment/metadata/version-title drafts;
    source-specific write previews reset instead of approving another file.
    Source/pair lists clear only for an actual photo/client change, not every
    same-photo reactive update, and obsolete responses cannot repopulate them.
  - Loading, unavailable-preview and requested-source-lookup failures are
    explicit inside the viewer. A failed lookup identifies that the current
    photo has not changed. Failed preview pixels are hidden rather than
    presenting an old image as the new source. Retry rereads that exact file
    observation and uses a fresh attempt identity. Image completion/error
    handlers are fenced by photo/file/source-revision/attempt, including
    detached old image events. Removing a completed retry control restores
    usable viewer focus. Source-thumbnail errors persist independently of
    successful metadata polling and have an explicit retry.
  - Leaving a photo or unloading checks comment, catalog-metadata and
    version-title drafts. Info collapse and same-photo source inspection do not
    discard them. Existing explicit save, safe Markdown, optimistic conflict,
    refresh/reapply, deleted-comment history, version comparison/title/order/
    preference/detach/undo, pairing and XMP preview/approval/recovery models are
    retained. Version title drafts can be explicitly discarded; successful
    saves adopt authoritative titles, and failed/obsolete refreshes do not
    erase them. Enabled manual/AI face workflows remain in People, with their
    existing role and representation-scoped consent, rather than a new editor.
  - Verified outcome: **179 frontend tests in 37 files**, zero Svelte/type
    errors or warnings. Three independent actual Chrome 157 scenarios
    (Settings/responsive layout, 243-file navigation and viewer) pass twice
    consecutively against the final packaged executable, retaining existing
    per-scenario deadlines. Owner/editor/viewer viewer acceptance covers
    keyboard boundaries and 25%/800% limits, safe Markdown, cancelled discard,
    comment/metadata conflicts and explicit reapplication, saved version
    titles, actual two-version comparison, exact alternate-source SHA-256
    downloads, source-specific write-control binding, a real catalog refresh,
    stable filmstrip order, blocked source lookup/preview, explicit retry,
    detached-image races, readonly controls/HTTP 403 and metadata-read recovery.
  - The same macOS ARM64 Wails/WebKit executable passes retained JPEG/ORF,
    metadata/comment conflicts, versions/grouping/undo, RAW/JPEG pairing,
    imports, representation-scoped face workflows and preservation/recovery.
    Native checks now explicitly open the moved advanced disclosures. The
    final executable also passes headless/assets/auth/restart and offline
    backup/portable restore. Original source inventories, SHA-256 and mtimes
    remain unchanged. Actual light/dark desktop/narrow screenshots were
    reviewed; fit/no-overflow/focus gates remain, as do the P25.2 desktop grid
    ratios and narrow Activity clearance.
  - Reproduce with `make test-browsing`, `make test-statistics-browser`, optional
    `PICLIB_GUI_EVIDENCE`, and the same-executable native/preservation gates.
    No dependencies, backend API authority or source-writing defaults changed.
    At P25.3 delivery, P25.4-P25.7 remained separate; this packet did not certify
    guided intake, remaining task/Settings copy, large-library performance or
    human usability. Later packet records below supersede phase status.
    Existing Apple-adapter, live-Google and Linux/Intel release limits and the
    Vite 500-kB bundle advisory remain unchanged.

- **P25.4: Consolidate Add photos and source management (delivered).**
  - Scope: Discovery, collection/archive intake, import intent/upload,
    organization preview and source/scan controls. Implement the two-choice
    Scan a folder / Copy into managed storage flow with explicit step state.
    Preserve supported Takeout review and unsupported Apple coverage.
  - Acceptance: a new library has a clear Add photos action; no-result search
    has filter/search recovery instead. Selection/drop is not authorization.
    Scan-in-place changes no originals. Copy requires separate destination
    consent and an exact fresh plan. Browser/editor/viewer restrictions,
    bounded selections, cancellation, partial results and resumable jobs remain
    explicit. No automatic root-role conversion or managed writes.
  - Validation: existing source/import/upload/Takeout/role and conflict tests,
    actual native/browser guided flows with and without managed storage, and
    full original-inventory/hash/mtime comparisons.
  - Delivered Add photos and Sources & imports as one two-choice entry:
    Scan a folder / Copy into managed storage. Opening it chooses neither
    operation and starts no work. The empty-library action reaches this entry;
    no-result search still offers recovery, not import. Native chooser/drop and
    browser drop explain intent-only authority and can continue into copy setup.
  - Scan steps select an authorized source, explicitly start discovery and
    retain progress across panel close/reopen. Native owners may explicitly
    authorize read-only discovery; browser paths never become server authority.
    Scanning works without managed storage and changes no originals. Detailed
    inventory, force rehash and identity review now live with source management,
    not under technical runtime settings. Safe cancellation retains completed
    observations; continuing a cancelled scan uses a new explicit rescan.
  - Copy steps select exact physical discoveries and a managed destination,
    inspect the current plan, separately approve it and follow checkpoints.
    All versions/representations remain selectable within 100-photo/200-file
    batches; oversized selections are explicit, not silently truncated.
    Source labels lead with filenames/formats/folder names; IDs and SHA-256
    remain in expandable evidence. Photo identities/annotations survive copies
    and repeated verified reuse. No source-role conversion or write consent
    follows merely from selecting copy, choosing files or dropping them.
  - Missing storage guidance explains explicit owner role configuration in a
    separate non-overlapping authorized folder, then separate write consent.
    Read failures show unknown/unavailable and retry, not false empty storage.
    Source/destination authorization changes invalidate preview and approval;
    changed inputs and HTTP 409 require fresh inspection. Ambiguous transport
    failures retain exact retry identities rather than inventing another copy.
  - Individual-file intake reuses FileOperations for explicit private staging,
    resumable upload IDs, inspect-only duplicate review, explicit separate/
    reuse/version decisions and exact copy consent. Choosing/staging bytes
    never imports automatically. Current jobs expose real state/counters,
    actor-scoped cancellation/retry and persisted partial checkpoints.
    Editor progress uses authorized job reads, not owner-only operation lists.
    Closing a panel does not cancel jobs or discard staging. Owner manifests,
    per-file outcomes and conditional recovery remain reachable in the same
    intake instance; Advanced tools routes there rather than duplicating it.
  - Takeout evidence/coverage review, selected partial batches, association
    choices and reference/managed modes remain intact. Private multipart ZIP
    declaration/upload/extraction/classification and discard retain separate
    approvals. Archives require managed copies, never permanent stage
    references. Unsupported Apple boundaries and inherited adapter scopes
    remain explicit; no new Apple adapter is claimed.
  - Re-evaluation fixed false empty-storage rendering during initial loading/
    failure, stale grants retaining a preview, inherited-disabled-fieldset test
    clicks, stale editor operation summaries and narrow Activity overlap.
    The guided sheet reserves footer clearance on narrow screens. Actual
    desktop and 390-pixel light/dark fixture screenshots were reviewed.
  - Verified outcome: **185 frontend tests in 38 files**, zero Svelte/type
    diagnostics, targeted runtimehost discovery/scan/import/upload/organization/
    Takeout/archive/conflict tests, and the actual macOS ARM64 Wails/WebKit
    reference-library gate. Native coverage explicitly scans in place before
    any managed storage is configured, then retains managed copies/reuse,
    JPEG/ORF, annotations, pairing, versions, Takeout, archives and recovery.
    The final executable passes server/assets/auth/restart and private backup/
    portable restore. Complete source inventories, SHA-256 and mtimes match.
  - All **four actual Chrome scenarios pass twice**: Settings/tags/responsive
    layout, 243-file browsing/navigation, image-first viewer, and new-library
    guided intake for owner/editor/viewer. Intake exercises no managed storage,
    explicit source scanning, destination role/write consent, consent revocation,
    changed-plan invalidation, identity-preserving copies, actual private
    staging/inspection/copy, retained resume IDs and actor job progress,
    failed-read retry, direct viewer denials and narrow footer clearance.
    `make test-browsing`, `make test-statistics-browser` and optional
    `PICLIB_GUI_EVIDENCE` reproduce the native/Chrome evidence.
  - No dependencies or production Go/API authority changed. P25.5-P25.7 remain
    separate. This does not certify large-library performance, human usability,
    live Google accounts, Apple schemas or new Linux/Intel release runners.
    Vite's existing 500-kB bundle advisory remains visible.

- **P25.5: Refine Duplicates, Activity and Advanced tools (delivered).**
  - Scope: DuplicateReview/SimilarityReview, grouping, JobCenter/FileOperations,
    migrations, preservation and recovery entry points. Move these out of
    ordinary browsing into purposeful task panels/screens without losing
    existing approved-operation or restore functionality.
  - Acceptance: visual comparison distinguishes exact duplicates, similar
    candidates and versions. No automatic deletion/merge or invented savings.
    Activity shows current progress and actionable failures, cancellation and
    retry; partial completion survives closing/reopening. Advanced tools remain
    discoverable with their real capabilities/limitations and authorization.
  - Validation: targeted duplicate/grouping/job/recovery/preservation tests;
    native/browser reachability and operation/conflict/recovery acceptance.
    Catalog-only review does not grant filesystem writes.

  **P25.5 delivery and reevaluation record (2026-11-15):**

  - Library tools now present only the selected task, rather than stacking
    unrelated forms. Models stay mounted across task switches and closing:
    exact/similarity choices, grouping drafts/consent, migration checkpoints,
    upload state, preservation results and recovery entry points are retained.
    No second importer or global job poller was introduced.
  - Duplicates has separate Exact copies, Similar photos and Versions choices.
    Exact cards use current file-specific preview revisions, path, source,
    format, dimensions and availability; identities and keeper strategy are
    expandable. Keeper state survives bounded physical-location pages.
    Failed previews remain visibly unavailable, never substitute another file.
    Cleanup still needs managed-file authority, current hashes, separate write
    consent and both explicit approvals, and retains source-local recovery.
    Conflict/authorization failures invalidate obsolete review consent while
    ambiguous transport failures preserve the exact idempotent retry intent.
  - Similarity keeps explicit local eight-file analysis pages and six-candidate
    indexed pages. Source/candidate images compare side by side, stacking on
    narrow screens. The displayed anchor stays bound to its actual request,
    not a subsequently changed grid selection. Acceptance waits for both
    previews; failure/retry has keyed attempt fencing and focus recovery.
    Analysis/recipe/identity detail is disclosed rather than dominating a
    loaded comparison. Pairwise evidence is not identity/capture proof,
    automatic grouping/removal permission or a savings estimate.
  - Versions leads to explicit catalog grouping with visual edition cards,
    recognizable selected filenames, retained identity/metadata/preference,
    conflict preview and confirmation. In-flight preview results are fenced
    against changed intent. Conflict responses invalidate preview/consent.
    Reevaluation found selection refresh overwrote a successful grouping
    receipt; the receipt and selection notice now have separate state.
    Existing graph/annotation preservation and conditional owner undo remain.
  - Sidebar Activity opens the existing poller's summary-first job view;
    Account & connection and advanced read-only verification/source controls
    are distinct. Rows expose actual state/counters, attribution, bounded-page
    scope and selected item outcomes. Errors retain last observations with
    explicit unavailable/retry state, not zero totals. Zero-item inventory
    uses indeterminate progress rather than a fabricated completion estimate.
    Cancellation/retry remains actor-scoped; successful checkpoints survive
    closing. Escape closes only the focused Activity surface, restores focus
    and preserves a task panel behind it. The collapse summary stays reachable
    when outcomes are scrolled on narrow screens.
  - Advanced explains normalized-manifest/unsupported Apple-schema boundaries,
    owner-only migration/preservation and privacy consent, and conditional
    recovery. Both Advanced and exact review route to the same mounted import/
    recovery panel with manifests, outcomes and undo; catalog review never
    changes source roles or grants writes. Native acceptance was updated to
    navigate the real task tabs and await enabled tag commands rather than
    interacting with hidden or loading controls.
  - Validation: 187 frontend tests in 38 files; zero Svelte/TypeScript errors
    or warnings. Targeted runtimehost duplicate/similarity/job/import/
    organization/migration APIs and jobs/catalog grouping, exact-copy,
    similarity and cancellation/retry/checkpoint tests pass. Actual macOS
    ARM64 Wails/WebKit retains exact cleanup/conditional restore, perceptual
    accept/reject, grouping, migrations, preservation and intake workflows.
    All five actual Chrome scenarios pass twice, including a new three-role
    task scenario over 243 generated sources / 241 identical file locations:
    visual comparisons, bounded keeper retention, blocked preview/retry,
    stale grouping approval rejection and fresh consent, real grouping/owner
    undo, advanced/recovery access, failed-job retry and close/reopen, focused
    Escape, narrow light/dark and direct viewer denials. Explicit original
    inventories, SHA-256 and modification-time oracles remain unchanged.
    The packaged executable also passes server/assets/auth/restart and
    isolated offline backup/portable restore gates.
  - Visual reevaluation moved technical explanation behind disclosures and
    retained the photo/source comparison as the loaded task's primary content.
    Captures use generated fixtures only. Existing 500-kB bundle advisory,
    macOS ARM64 scope, unsupported real Apple schemas, absent live provider
    certification, 20k/100k performance gates and the three-person human
    usability study remain explicit limits, not waived or claimed complete.

- **P25.6: Simplify Settings and finish shared styling/copy (delivered).**
  - Scope: LibrarySettings/StatisticsOverview, Drive/users/server/tag settings
    presentation, authentication screens and shared control variants. Do not
    alter accounting definitions, credential handling or provider consent.
  - Acceptance: summary-first Overview, useful per-year information and
    complete exact Storage details/contributors. Preserve coherent unknown/
    stale/error states, owner rebuild confirmation, modeless focus behavior,
    drafts and lazy private tabs. Remove obsolete development copy; apply the
    approved tokens and language consistently across ordinary and advanced
    screens. Restricted tabs give concise explanations without exposing secrets.
  - Validation: frontend/component/role tests, exact native/Chrome statistics
    oracles, delayed-response fences and light/dark/narrow visual checks.
    Opening Settings starts no scan, rebuild, hashing or provider call.

  **P25.6 delivery and reevaluation record (2026-11-15):**

  - Overview now leads with exact photo/file/known-byte cards, capture-year
    selection, managed/unmanaged summaries, useful all-year rows and recorded
    Drive counts. Full eleven-category accounting, every per-year metric,
    auxiliary observation/limitation, catalog/sync revision and bounded exact
    contributor remains in Storage. Unknown sizes and unobserved storage are
    not asserted to be zero; stale/error/prior-snapshot states remain explicit.
    Raw decimal counters and byte units retain the existing BigInt contracts,
    accounting definitions and current-authority exact-source viewer route.
  - Overview and Storage share one mounted statistics model. Year/category/
    contributor state survives private sections and close/reopen; changed
    published generations reread their exact contributors rather than keeping
    obsolete rows. Show files moves focus to the contributing section, with
    changed-request/year/visibility fences. Horizontal table regions have
    keyboard access and focus indication without widening the outer page.
    Maintenance remains explicitly owner-confirmed and available even when no
    complete snapshot has been published; an unread/failed read is not
    mislabeled as that known unpublished state.
  - Private sections initialize only after explicit navigation. Visited
    account/tag forms retain nonsecret drafts; client/role changes dispose the
    Settings models. Passwords clear on leaving Users or closing Settings;
    show-once tokens and OAuth URLs/receipts clear on leaving their section,
    collapse or closing as applicable. Separate epochs discard delayed
    authorization results. Hidden Drive drops queued revision refreshes;
    already explicitly requested operations retain their outcomes. Provider/
    write approvals and statistics rebuild confirmation reset on section
    departure/close, without adding consent or changing backend authority.
  - The modeless sheet keeps its header/tabs/Close outside the scrolling
    content area, supports tab keyboard navigation and restores the actual
    opener. Reevaluation reproduced an asynchronously queued native close
    event closing an already reopened sheet; close handling now checks the
    current dialog state. Restricted Drive/user/server tabs provide short
    explanations without mounting private controls. Drive shows recorded/
    unavailable state, with transfer limits disclosed separately. Account,
    tag and connection copy leads with purpose rather than implementation
    rules; tag matching and connection diagnostics remain discoverable.
  - Authentication no longer advertises disabled future photo navigation or
    search. Real sign-in controls lead, with other-method/privacy detail below.
    Shared fieldset, radio, disabled, primary, selected-tab, surface and focus
    variants use the light/dark tokens. Screenshot reevaluation moved long
    preambles/observations below totals and sign-in fields; the narrow healthy
    state now shows the three summary metrics or complete password sign-in
    form without the former explanatory wall.
  - Validation: **191 frontend tests in 39 files**, zero Svelte/TypeScript
    errors or warnings and a rebuilt production native package. Targeted
    runtimehost statistics, Drive/OAuth, user/enrollment/token/session and
    owner-authority regressions pass. Real macOS ARM64 Wails/WebKit passes
    in **19.26s**, including the external **3 photos / 3 files / 14,780,744 B**
    initial oracle, exact contributors and retained workflows. Native tag
    acceptance now waits for the intended retained tag identity and effective
    enabled state; similarity acceptance waits for its decoded-preview-gated
    command, not merely nonzero image dimensions.
  - All **five real Chrome scenarios pass twice** in **145.888s**. Settings now
    covers owner/editor/viewer, exact **3 photos / 3 files / 1,987 B** totals
    and Unknown-year contributors, no eager private reads/mutations, failed
    first read/retry, retained totals after read failure, explicit owner
    rebuild, retained account/tag/year/contributor state, password clearing,
    actual show-once token issue/clearing/revocation, stale close events,
    focus restoration and independently scrolling keyboard tables. Light/
    dark 1440x900 and 390x844 Settings/sign-in captures use generated fixtures.
    Configured Drive consent clearing uses an owned response presentation
    stub; no OAuth connection or live provider call is made.
  - The same final executable passes headless authentication/revocation,
    embedded assets, durable restart and isolated offline backup/portable
    restore. Original inventories, SHA-256 hashes and modification times
    remain unchanged. No new dependencies, backend/accounting definitions,
    credential storage or provider permissions were introduced. The 500-kB
    bundle advisory remains visible. macOS ARM64 is the verified platform;
    Linux/Intel, real Apple adapters, live Google certification, 20k/100k
    performance and the three-person human study remain unclaimed. P25.7
    must record those unavailable gates rather than treating automation as
    equivalent evidence.

- **P25.7: Verify usability and regression completeness.**
  - Scope: execute all section-10.7 proposed gates, capture final screens and
    conduct the five-task human study. Fix measured deficiencies within their
    responsible surfaces and rerun affected tests; do not substitute an LLM
    evaluation for participants or screenshots for behavioral checks.
  - Acceptance: approved visual direction implemented; all features mapped in
    P25.1 reachable; role/accessibility/viewport/source-preservation gates pass;
    at least three unfamiliar participants satisfy the stated task criteria.
    Record unresolved or unavailable evidence explicitly.
  - Validation: `make check`, `make typecheck`, `make package-native`, actual
    `make test-browsing`, `make test-statistics-browser`, `make test-native` and
    `make test-preservation`, plus the relevant section-13 performance gates
    and focused races if models or concurrent behavior changed. Use existing
    native/Chrome harnesses; add bounded layout/capture checks where needed.
  - Automated delivery:
    - The sixth isolated Chrome scenario covers owner/editor/viewer device
      revocation with an authorized statistics response held in flight.
      Actual server revocation ends the live interface; releasing the stale
      response cannot recreate it. Anonymous API reads, album mutation and a
      previously readable HTTP media URL return 401. The controller uses an
      ephemeral owner API credential only in a private generated fixture,
      never in screenshots, output or third-party requests.
    - CDP checks exposed accessible names, computed rendered-text contrast,
      trusted keyboard focus and reduced-motion behavior in sign-in and the
      four shell viewport/theme cases. Existing keyboard navigation, tabs,
      deliberate table scrolling and inspector/selection checks remain.
      These are executable coverage, not a claim of exhaustive assistive-
      technology certification on every browser.
    - A persistent `make test-usability-performance` gate now distinguishes
      authenticated SQL/HTTP reference catalogs, the real production
      binary/UI with physical sources, and the older native grid prototype.
      Production fixtures contain exactly 20k/30k or 100k/150k independent
      photo graphs/file instances and physically written, single-link files.
      Each includes 16 physical copies of one checksum-pinned CC0 E-M5 ORF;
      the remaining files are
      copies of a generated 64x48 JPEG. Observations use actual source
      identities, signatures, sizes and SHA-256 hashes. Graphs and synthetic
      capture dates are seeded, not obtained by timing a full ingestion.
      Sources use bounded-fanout directories, respecting the existing
      fail-closed collection-classification evidence budget.
    - A fresh measurement found all-photo JPEG/date first-page p95 of
      189.05 ms at 20k and **1,382.34 ms at 100k**, above the unchanged
      300-ms target. Profiling/query plans showed repeated whole-catalog
      file ranking. Browsing now counts and paginates one materialized
      identity projection, hydrates at most the requested 200 records, and
      uses an indexed preferred/present/authorized-file path with the
      exhaustive ranking as fallback. Observation/metadata-only work is
      deferred to selected rows. Root scoping, null/unbacked files,
      preferred/fallback versions, revocation and missing/retired evidence
      are checked against an independent exhaustive-selection oracle;
      out-of-range empty pages retain their exact total. No revision cache,
      altered accounting definitions or relaxed budgets hide stale results.
    - Serial performance run: macOS 26.6.2 ARM64, Apple M1 Max (10 cores,
      64 GiB), Go 1.27.4, Chrome 157. Production imaging recipe remains
      go-exif v3.0.1/libraw-go v0.2.0 in-process. This is measured workload
      evidence on the available machine, not certification of the proposed
      8-core/16-GB reference hardware, an actual 20-ms LAN, full-resolution
      mixed-codec throughput, Linux/Intel or live provider/Apple adapters.

      | Measurement | 20k photos / 30k files | 100k photos / 150k files |
      | --- | --- | --- |
      | Authenticated 200-photo HTTP p50 / p95 / p99 | 43.25 / 44.42 / 46.47 ms | 208.03 / 211.26 / 271.37 ms |
      | Exact overview/all-years HTTP p95 | 1.79 ms | 1.74 ms |
      | Existing-catalog startup, single warm launch | 1.38 s | 1.84 s |
      | Usable navigation after password submission | 144 ms | 131 ms |
      | 100 warm visible thumbnails p50 / p95 / p99 | 21.80 / 34.30 / 36.10 ms | 21.90 / 34.50 / 35.00 ms |
      | Timeline frame p50 / p95 / p99 | 16.70 / 16.70 / 16.80 ms | 16.70 / 16.70 / 16.80 ms |
      | Maximum mounted photo cells | 187 | 187 |
      | Background inventory progress during frames | 24 to 177 files | 17 to 68 files |
      | Cooperative cancellation acknowledgement | 359.00 ms | 694.30 ms |
      | Idle backend RSS, owned process only | 172.9 MiB | 175.1 MiB |

      Browse uses 10 warmups and 80 samples, including authentication,
      transport and JSON decoding; statistics uses 10 warmups/200 samples.
      SQL-only reference observations are not decoded source evidence.
      Production thumbnails use 20 warm samples, 2560x1600 at size 120 to
      expose at least 100 fully visible images; timeline uses 120 frames
      while a real authorized source inventory advances. Cancellation
      retains revision guards and explicitly retries only 409 conflicts
      within the original one-second budget; a terminal analysis job is
      never presented as a successfully cancelled running job. Every
      physical source inventory, original hash and mtime is checked after
      clean shutdown. No cloud calls or personal-library captures occur.
    - Preserved workflow coverage remains split by actual execution surface:

      | Surface | Executable coverage |
      | --- | --- |
      | Global search, seven views, filters, selection, responsive layout | Native production browsing; Chrome navigation and layout |
      | Image-first viewer, metadata, comments, versions, albums, manual people/places | Native production workflows; Chrome viewer/navigation/tags |
      | Scan without moving, explicit managed-copy intake, resume/source policy | Native production workflows; Chrome guided intake |
      | Duplicate evidence, grouping, keeper/recovery, Activity and advanced tools | Native production workflows; Chrome task review |
      | Exact Settings, contributors, tags, users, credentials and consent lifecycle | Chrome Settings; frontend models and authenticated backend tests |
      | Anonymous/revoked access and late response disposal | Chrome revocation; native/headless authenticated API tests |

    - Final validation: `make check` passed the full Go suite, 191 frontend
      tests in 39 files, production build and vet; `make typecheck` passed
      generated bindings, Svelte and TypeScript with no errors/warnings.
      Native production browsing passed in 21.42 seconds and passed again
      after the final prototype fix. All six Chrome scenarios passed once
      with 103 generated-fixture screenshots (78.17 seconds), then twice
      consecutively against the final frontend artifact (143.43 seconds).
      Representative desktop/light, narrow/dark Settings and narrow/light
      viewer captures were inspected; black synthetic fixture images are
      test inputs, not missing-preview substitutions.
      Same-executable native/headless enrollment, revocation, embedded assets,
      restart and server tests passed (4.38 seconds); offline backup and
      portable restore passed (1.91 seconds). Focused Browse/Cancel/Concurrent/
      Revok race tests passed for catalog, runtimehost, scanning and jobs.
      The serial performance command passed both HTTP and physical-source
      production scale gates with the measurements above.
    - Reevaluation also exposed a native prototype-only race: fire-and-forget
      smoke checkpoint POSTs overlapped album/tick commands, correctly
      triggering the server's one-write-per-principal limit. Prototype POSTs
      now serialize, preserving explicit failures and the server limit.
      The actual native 20k/100k prototype gate passed twice afterwards;
      the frontend suite passed again. Production and prototype evidence
      remain separate. Initial native runs interrupted by screen locking
      were rerun with the user's unlocked console; no deadlines were raised
      and no failed result was treated as a pass.
      Source inventories, hashes and mtimes remained unchanged. The existing
      Vite 500-kB bundle advisory is not suppressed.

  - Human-study status: **BLOCKED**, with explicit user approval to complete
    automated work now and record participant unavailability. No people have
    been tested or scores inferred from an LLM/browser walkthrough. The
    remaining acceptance prerequisite is not waived.
  - Study execution protocol:
    - Recruit at least three people unfamiliar with Piclib. Use anonymous
      participant IDs and only the generated/licensed isolated library;
      never request a participant's personal library or credentials.
    - Give outcome-only tasks: find a named known photo; make an existing
      folder browsable without moving its originals; apply a specified tag;
      create an album and include specified photos; inspect an exact duplicate
      and explain the proposed keeper and any confirmation/recovery boundary.
      Do not provide click sequences or procedural coaching.
    - For each participant/task, record independent completion, elapsed time,
      wrong turns, observed labels/controls causing difficulty, and any help.
      A helped task is not an independent success. Ask the participant to
      explain scan versus managed copy in their own words.
    - Acceptance requires every participant to succeed independently on at
      least four of five tasks and correctly distinguish those two operations.
      Record failures, fix the responsible surface, and retest affected tasks
      without treating familiarity gained from coaching as a fresh trial.
    - Keep Phase 25's human gate blocked until those actual observations are
      recorded. Do not start Phase 26 on the strength of automation alone.

Exit: a verified photo-first interface, not a CSS-only reskin. Every preserved
workflow remains reachable and safe, proposed visual/usability gates have
recorded results, and directly related operator documentation is updated.
Blocked human/native/platform checks must remain blocked. Phase 25 neither
certifies Linux/Intel nor waives the real Apple/provider gates in Phase 26.

#### Phase 27: Picture visibility security for named remote users

Status: **PLANNED; no implementation or security acceptance claimed**.
Objective: let the local application/operator hide selected pictures from
named remote users, with automatic protection of versions/representations and
known exact copies. The trusted local operator always retains complete catalog
visibility; browser users, including remote owners on localhost, do not.
Prerequisites: delivered phases 05-09, 11-14, 17 and 19-20; reuse phases 18,
21-25 surfaces when present. Follow the section-4.3 visibility contract above.
No filesystem deletion, encrypted per-user libraries, public sharing links,
perceptual-match denial or new cloud provider is included.

- **P27.1: Establish identities, local trust and authoritative policy.**
  - Scope: server-established local-admin capability, immutable named-principal
    targeting, tombstones/non-reused login names, transactional explicit denies,
    effective exact-copy closure, verification quarantine, revisioned local-only
    preview/apply/read commands and backup/migration records.
    Produce a complete read/mutation/export/admin route coverage checklist in
    the acceptance record before enabling the feature.
  - Acceptance: local trust cannot be forged through HTTP/forwarded headers;
    renamed users retain denies; all devices/tokens resolve to the same policy;
    deny/group/alias/exact-copy invariants are deterministic and durable.
    Unknown equality evidence fails closed for affected principals.
  - Validation: catalog/session/migration tests, closure versus an independent
    exhaustive oracle, transactional rollback and reopen tests, local CLI
    exclusive-lock tests. Until P27.2/P27.3 pass, do not expose a partially
    protected library remotely or advertise the feature as enforced.
- **P27.2: Enforce the authorized view across queries and delivery.**
  - Scope: shared access context/predicates for every route in the checklist,
    filtered search/views/relations/counts/statistics, direct media/sidecar/
    download handling, opaque principal/policy-bound cursors and cache keys.
    Mark unsafe whole-library/admin routes local-only instead of leaking them.
  - Acceptance: mixed visible/denied fixtures yield exactly the same observable
    records, counts and related-resource structure as a library containing only
    authorized records. Hidden and nonexistent IDs have equivalent responses;
    no cross-user cache/ETag/range/token bypass, hidden-only entity or global
    statistics disclosure. Local-admin catalog results remain unchanged.
  - Validation: backend table-driven route tests for owner/editor/viewer,
    anonymous, local-admin, another principal's token and stale visibility
    revisions; independently computed authorized totals and pagination;
    mixed JPEG/ORF/version/album/person/tag/duplicate fixtures.
- **P27.3: Fence live operations and preserve policy through changes.**
  - Scope: policy/duplicate publication, SSE/client invalidation, viewer and
    cached-image clearing on deny, streaming/export/job checkpoints, stale
    preview rejection, grouping/detach/undo, incremental scan/reimport,
    identity-management escalation prevention and restore fencing.
  - Acceptance: hiding while a remote user views/downloads/edits cannot authorize
    subsequent protected work; denied bulk edits are atomic failures. New
    verified exact copies become denied before delivery; uncertain candidates
    remain unavailable. Rename, split, undo, restart and restore cannot silently
    widen visibility. Local admin still sees and can manage every photo.
  - Validation: controlled-clock/held-response and concurrency/race tests,
    actual source-preserving scan/copy/group/restore tests, and direct remote
    attempts to remove policy, provision an unrestricted identity, impersonate
    another principal or retrieve an unfiltered backup/report.
- **P27.4: Deliver named-user controls and verify end to end.**
  - Scope: local-only inspector/bulk “Hide from” controls, explicit/effective
    reason and exact-copy impact preview, user-management display names,
    access-safe remote empty states and local-only administration messaging.
    Update operator help and enrollment/restore instructions.
  - Acceptance: the local operator selects Alice by name, hides a picture,
    confirms the known exact-copy impact, and independently verifies that Alice
    cannot discover/download it while Bob and the local operator still can.
    Rename Alice, reconnect another device and repeat direct-ID requests:
    restrictions persist. Restore visibility only by an approved local policy
    change. Deny updates discard remote retained views without flicker-based
    success assumptions or a mere hidden CSS control.
  - Validation: actual native local-admin plus independent Chrome owner/editor/
    viewer sessions against the same generated/licensed library, direct HTTP
    reads/mutations, delayed responses and reconnect. Run `make check`,
    `make typecheck`, affected native/browser/preservation gates and focused
    races. Exercise sparse/dense denies and large exact-copy components at
    20k/100k; retain section-13 budgets and bounded DOM/pagination. Record all
    target-machine limitations and source inventory/hash/mtime oracles.

Exit: every checklist route and escalation path has recorded enforcement
evidence; local administration and remote visibility are distinct in all
runtime modes. Missing coverage blocks remote privacy claims and Phase 26
release acceptance. No existing user data or credential is used as a fixture.

#### Phase 26: Final release hardening and packaging

Original release-hardening Phase 18, subsequently Phase 23, now moved after
the new features and GUI redesign; not already complete.
Prerequisites: all required phases 00-15 and 17-25, plus Phase 27; include phase 16 acceptance
if shipping AI. Preserve the real Phase 15 Apple-fixture blocker and the
macOS ARM64 execution policy; unsupported targets cannot be advertised.

- **P26.1:** Run the full section-14 acceptance matrix, crash/recovery tests,
  authorization/access-boundary tests, accessibility checks, and the
  reference/stress benchmarks, including multi-user load, remote-session
  lifecycle, discovery/import source preservation, tags, Takeout, two-way
  Drive, exact Settings accounting and named-user picture visibility across
  every query/media/export/admin surface. Address measured regressions, not
  speculative optimizations.
- **P26.2:** Produce Linux desktop/server/container artifacts and macOS
  Apple Silicon/Intel packages, including native dependencies, notices,
  signing/notarization, configuration examples, and operational instructions.
  Deferred targets require explicit scope expansion and actual runners before
  execution; a macOS ARM64 package alone does not satisfy those gates.
- **P26.3:** Install on clean target systems; test the same artifact in all
  runtime modes, Apple migration, backup/restore, upgrades/migrations, and
  rollback constraints, plus restored-user ownership and disabled credentials/
  sync/session state. Publish the exact supported OS/schema/codec/provider
  matrix and remaining limitations.

Exit: every required release gate has recorded evidence. Missing platform
or Apple-fixture verification blocks the corresponding support claim;
do not describe a locally successful build as a cross-platform release.

#### Standard prompt for an execution packet

Use the following template to start a bounded LLM implementation task:

```text
Implement Piclib packet Pxx.y only.

Requirements:
- Read the relevant sections of DESIGN.md and the current implementation.
- Prerequisite packets: [IDs plus their verified outcomes].
- Objective: [one observable capability].
- In scope: [specific behavior and affected surfaces].
- Out of scope: [later packets and prohibited mutations/exposure].
- Acceptance: [concrete scenarios, invariants, thresholds, output shapes].
- Validation: [existing targeted tests/builds and required native fixtures].

Implement end to end using existing patterns. Add regression tests, preserve
unrelated work, and do not weaken requirements to satisfy a dependency.
If a prerequisite, platform, or fixture is missing, identify the blocker
instead of substituting a mock or marking the gate passed.
Stop after this packet. Do not commit unless explicitly requested.

Return:
1. Changes and affected interfaces/migrations/dependencies.
2. Commands run and actual results, including skipped/blocked checks.
3. Evidence that acceptance criteria are met.
4. Remaining risks and the next eligible packet(s).
```

#### Completion and handoff discipline

Each packet is complete only when its implementation is persistent, affected
behavior is wired, and its acceptance evidence is recorded. Keep a compact
execution ledger in the chosen issue/task tracker, or a separately requested
tracking document, keyed by packet ID with status, prerequisites, evidence,
and blockers. This design document defines the plan; it is not evidence that
any implementation packet has been executed.

If requirements or API contracts change, update this document and the
directly affected tests/client/schema together. A subsequent LLM should be
able to select a ready packet from explicit prerequisites without rereading
the entire conversation or treating unfinished work as complete.

## 16. Main risks and decisions to validate

| Risk | Design response / decision gate |
| --- | --- |
| Svelte grid/component suitability | Prototype early against explicit interaction/performance gates; compare React only for unresolved Svelte-specific blockers |
| Wails v3 API evolution / eager native initialization | Pin a tested version; prove one artifact in all runtime modes and authentication first |
| Native packaging complexity | Narrow worker protocol; per-platform artifacts and smoke tests |
| Undocumented Apple schemas and absent originals | Versioned fixture-tested adapters, read-only snapshots, explicit coverage/loss ledger, no silent salvage fallback |
| Imperfect RAW previews | Embedded preview first; explicit rendering provenance; no editor claims |
| False duplicate or face matches | Separate evidence levels; reversible review; no automatic deletion/naming |
| Filesystem/database inconsistency | Durable journal, verification, no-overwrite publication, crash tests |
| Sidecar interoperability | Preserve unknown fields; explicit association; fixture-tested export profiles |
| External tools changing originals | Revalidation, revision tracking, conflict states, no silent overwrites |
| Large libraries starving UI | Bounded pools, priority queues, virtualized views, measurable budgets |
| Biometric/location privacy | Offline defaults, consent, deletion controls, protected backups |
| Network shares and removable media | Local catalog; root availability checks; conservative missing-file rules |
| Concurrent users and stale approvals | Principal-bound authorization, CAS conflicts, audited actors, revocation fences and fair admission |
| Picture privacy bypass or implicit localhost trust | Planned Phase 27 stable-principal denies, exact-copy closure/quarantine, local-only privacy administration, complete query/media/aggregate enforcement and live revocation tests |
| Remote enrollment abuse | High-entropy scoped tokens; explicit owner approval plus single-use number matching; HTTPS, expiry and rate limits |
| Takeout naming/schema ambiguity | Fixture-evidenced adapters, raw JSON preservation, conservative matching and review instead of filename guesses |
| Drive conflicts, quotas and privacy | Managed-only selection, explicit disclosure, common baselines, verified staging, resumable jobs and reviewed deletions |
| Misleading storage statistics | Explicit instance/blob/category semantics, coherent snapshots, unknown/stale labels and exact year reconciliation |
| Confusing discovery with import | Explicit root kinds, no unmanaged writes, separate copy/reuse approval and original-preservation acceptance |
| Tag/keyword scope divergence | Reuse existing records and metadata precedence, explicit photo assignments, collision review and round-trip tests |
| Administrative UI overwhelms photo tasks | Phase 25 photo-first shell, guided workflows, contextual safety disclosures, actual native/browser layout gates and human usability evidence before release |

## 17. Source notes

External capability references checked for this design on 2026-11-11.
These establish capabilities and constraints, not a locked dependency matrix:

- [Wails v3: Server Build](https://v3.wails.io/guides/server-build/) documents
  the `server` build tag, shared bindings, WebSocket events, unavailable native
  features, and origin/security considerations. This is a compile-time
  facility, not evidence of runtime switching. Piclib's proposed single-binary
  design instead uses an independent Go HTTP host with optional Wails GUI
  initialization, subject to milestone-0 runtime verification.
- [Wails v3.1.0 release](https://wails.io/blog/wails-v3-1-released/) documents
  experimental CGO-free macOS/Linux desktop backends using
  `CGO_ENABLED=0` and `purego,production` tags. Native runtime libraries and
  actual platform testing remain necessary even without a C compiler.
- [libraw-go](https://github.com/otuschhoff/libraw-go) is the selected pure-Go
  ORF imaging dependency. Its README documents the active E-M5/S0036 scope,
  separate imaging capabilities, historical compatibility evidence and
  LGPL-2.1-only licensing; broader LibRaw compatibility must not be inferred.
- [LibRaw API overview](https://www.libraw.org/docs/API-overview.html)
  documents per-processor image handling, concurrent processor instances,
  memory considerations, and RAW processing scope for the legacy native backend.
- [LibRaw project and licensing](https://github.com/LibRaw/LibRaw)
  describes RAW support and the LGPL/CDDL licensing options.
- [go-exif](https://github.com/dsoprea/go-exif) documents the selected
  EXIF parsing/encoding library and its MIT license; it is not an IPTC/XMP
  or general image-container adapter.
- [OSXPhotos documentation](https://rhettbull.github.io/osxphotos/) and
  [project overview](https://github.com/RhetTbull/osxphotos) provide prior art
  for Photos catalog metadata, export, edited assets, and missing originals.
  They are compatibility research references, not a mandatory Python
  dependency or proof that every Apple schema is supported.
- [Aperture Help: What is the library?](https://aperture.skydocu.com/en/aperture-basics/basic-components-of-aperture/what-is-the-library/)
  describes originals/versions, project/album/folder organization, and managed
  versus referenced media. This is a legacy help mirror, not a stable database
  format specification; actual parsing must be validated against fixtures.

Camera-specific compatibility, model quality, packaging, and file-write
preservation remain test obligations; documentation alone is not proof.
