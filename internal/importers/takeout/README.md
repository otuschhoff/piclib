# Bounded Google Photos Takeout metadata adapter

## Contract

`Preview(Request) (Report, error)` is read-only and has no filesystem or network
access. It does **not** discover Takeout directories, open archives, authorize
roots, inspect nested source formats, download photos, or classify media.
The caller supplies an already authorized, inherited inventory:

- `Request{Namespace, Root, Boundary, Partial, Files, Choices}`: `Namespace` is a persisted,
  canonical collection UUID. `Root` is the authorized root identifier; `Boundary`
  is a clean root-relative directory, or empty for that root. Every supplied path
  must be strictly inside the boundary, not a sibling with a matching prefix.
- Set `Partial:true` for an explicitly selected batch rather than a complete
  collection inventory. Automatic title fallback is disabled in this mode;
  exact legacy/supplemental filenames and explicit manual choices still work.
  Selection never requires moving source directories or changing root-relative
  paths. The caller must set this flag whenever the media universe is incomplete.
- `File{Path, SHA256, Format, Metadata}`: paths stay **root-relative** in both
  request and manifest. Hashes are lowercase SHA-256. `Format` is the caller's
  classification, never guessed from extensions. JSON requires nonempty exact
  UTF-8 bytes in `Metadata`, and their hash is checked. Non-JSON must not carry
  `Metadata`; media hashes are trusted inventory evidence, not re-read here.
- `Choice{Sidecar, Media}`: explicit root-relative paths within that inventory,
  assigning one supported photo sidecar to one non-JSON file. Cross-folder manual
  assignments are allowed, but escaping the collection or reusing either side
  is rejected. Choices cannot turn an unknown/invalid JSON schema into photo
  metadata.

`Report` exports `Manifest migration.Manifest`, `Snapshot`, `Associations`,
`Findings`, per-file `Coverage`, exact `Raw []MetadataRecord`, `Counts`, `Ready`,
and `Complete`. An error always means `Ready=false`, `Complete=false`, and an
empty/unusable `Manifest`. Diagnostic counts/evidence accumulated before the
error may remain. No batch is silently truncated.

`Report.Partial` mirrors the request. Successful partial previews always include
a `partial_batch` finding and have `Complete=false`, even when every supplied file
normalizes successfully; `Ready` can still be true. Every coverage entry has
`Scope:"selected_batch"` (otherwise `"supplied_inventory"`).
`Manifest.Preserved` records `partial` and `countsScope` with the same scope value.
Counts are only for supplied entries, never inferred whole-collection totals.
The partial flag is included in the deterministic snapshot.

`Ready=true` means the manifest passed the existing normalized validator and
768 KiB wire limit, **not** that all source semantics were understood.
`Complete=true` additionally requires no findings. Callers must present findings
and coverage even when the manifest is ready. `Counts.Sidecars` counts every
caller-classified JSON file, including album/unknown/malformed JSON, rather than
only successfully associated photo metadata. Coverage includes every file on
successful previews. Unknown and malformed JSON remains raw evidence in the
manifest, never an invented normalized photo.

## Association and normalization

Association uses case-sensitive, same-folder, full filename matches:
`media.ext.json` or `media.ext.supplemental-metadata.json`. Otherwise, a plain
`title` basename may match exactly one same-folder inventory file. All candidate
claims are checked in both directions: competing sidecars remain ambiguous,
including an exact-name claimant competing with a title-fallback claimant.
Explicit choices reserve their target; unresolved competitors remain visible.
No truncation heuristics, suffix-number repair, fuzzy matching, extension repair,
cross-folder title lookup, or basename guessing is implemented.
Title fallback is never attempted with `Partial:true`, even when the supplied
subset would appear to have a unique candidate.

The normalized asset title uses nonempty `description`, then `title`, then the
inventory basename. Original filename and annotations are retained raw.
`photoTakenTime.timestamp` maps to `capture_date`; `creationTime.timestamp`
maps separately to the source-specific **preserved** `takeout_upload_date`
field, never to capture time. Both use the catalog `DateInput` JSON contract:
`original` integer-seconds string, UTC `local` wall clock, `precision:"second"`,
and `offsetMinutes:0`. The adapter does not import catalog.
Only integral string timestamps in years 0001–9999 are normalized. Formatted
display dates are not interpreted as fallback capture dates.

Valid `geoData` or `geoDataExif` maps to `location`, including zero latitude,
longitude, and altitude. Invalid/missing coordinates and out-of-range altitude
are findings, not "missing" zeroes. If both valid coordinate objects disagree,
neither is promoted; raw values and an explicit conflict finding survive.
People, unknown top-level keys, and unrecognized structures remain raw and cause
incomplete coverage. Known ancillary data (views, URLs, upload origin, formatted
dates, coordinate spans) is preserved without inventing normalized semantics.
JSON duplicate keys at **any** depth, trailing values, malformed syntax, and
nesting beyond 32 levels are rejected for interpretation, but retained raw.

Each source path has a stable asset/version/resource ID under the manifest's
collection namespace. IDs do not change with metadata edits. The snapshot hashes
the versioned namespace/root/boundary, sorted inventory including exact raw bytes,
and sorted explicit choices. Whitespace-only source edits change the snapshot.
Caller input ordering does not.

Immediate containing folders below the collection boundary become manual albums;
their complete root-relative folder path is preserved. These are path-based
memberships, not a claim that folder JSON, sharing state, or album ordering has
been interpreted. Album hierarchy is not reconstructed. Identical byte hashes at
different paths deliberately remain **separate assets**, with duplicate-content
and differing-annotation findings, so album copies cannot overwrite each other's
metadata. No automatic reuse/deduplication occurs. Resources leave `ReuseFile`
empty; a caller may set it later under the existing normalized reuse contract.

Only caller-classified `jpeg`, `png`, `tiff`, and `orf` are normalized media.
Everything else is an explicit unsupported artifact with a finding. JSON evidence
is stored byte-for-byte as strings in `Manifest.Preserved` (including whitespace
and malformed JSON), avoiding `json.RawMessage` re-encoding compaction. JSON
sidecars do not consume additional resource slots.

## Bounds and validation

At most 400 input files/400 choices, 64 KiB per JSON file, and 512 KiB total JSON
bytes are accepted. Existing normalized limits are also checked: 1–100 assets,
at most 100 albums, 200 resources/versions, 512 fields, 64 KiB per field, and
768 KiB encoded manifest. This adapter emits one version and resource per
non-JSON path, so its effective resource ceiling is 100. JSON-only inventories
cannot yield a ready normalized manifest. Escaped raw evidence can exceed the
wire limit even below the input byte limit; that returns an explicit error.
The caller must create explicit bounded batches/scopes; the adapter never silently
chooses a subset. Findings, raw evidence, unsupported artifacts, and diagnostics
must remain visible through any subsequent import workflow.

## Fixture evidence and licenses

No personal library was inspected, no public photo bytes were downloaded, and
test media inventories/hashes are synthetic. Two JSON files are copied verbatim
from pinned, publicly available upstream repositories, with their full licenses.
They provide real, independently inspectable **upstream fixture evidence**, not
a claim that every fixture is an unmodified production export or that all
Takeout schemas have been verified.

1. **Old-style upstream Takeout metadata fixture**
   - Repository: <https://github.com/KRaffael/google-photo-takeout-exif>
   - Commit: `a0566cb43a2c29a3b571865de4a9b2bbfc752fa1`
   - Source: `test/resources/takeout/IMG_1078-no-exif.JPG.json`
   - Pinned URL:
     <https://github.com/KRaffael/google-photo-takeout-exif/blob/a0566cb43a2c29a3b571865de4a9b2bbfc752fa1/test/resources/takeout/IMG_1078-no-exif.JPG.json>
   - Local: `testdata/IMG_1078-no-exif.JPG.json`
   - SHA-256: `31bd17e57150a171a6dcf219fe2b463189f08d57a1ae3f3acf97d15392d27004`
   - MIT, Copyright (c) 2023 Raffael; full pinned upstream license retained
     in `testdata/LICENSE.KRaffael`.
   - Evidence: title `IMG_1078.JPG`, capture seconds `1388758853`
     (2014-01-03T14:20:53 UTC), upload seconds `1515521977`,
     latitude `41.365038899999995`, longitude `2.1538917000000004`,
     altitude `90.70571428571428`. Both coordinate objects agree.

2. **Supplemental-name upstream metadata test fixture**
   - Repository: <https://github.com/paultuckey/ptsync>
   - Commit: `f3c13d6c313fa116d6fdd02e754d1e0a2c0b986e`
   - Source: `test/test1.jpeg.supplemental-metadata.json`
   - Pinned URL:
     <https://github.com/paultuckey/ptsync/blob/f3c13d6c313fa116d6fdd02e754d1e0a2c0b986e/test/test1.jpeg.supplemental-metadata.json>
   - Local: `testdata/test1.jpeg.supplemental-metadata.json`
   - SHA-256: `21f8fd3ed010fc92d02ca697120766d22a6c5dd2ef97f023c631543e3500cee3`
   - MIT, Copyright (c) 2025 Paul Tuckey; full pinned upstream license retained
     in `testdata/LICENSE.ptsync`.
   - Evidence: supplemental filename convention, distinct capture/upload dates,
     differing `geoData`/`geoDataExif`, and a raw-only `people` field. The title
     differs from the fixture basename and the URL contains `abc123`; this is
     presented as upstream **test data**, not independently authenticated
     unmodified Google account output.

Tests pin both JSON hashes, fixture counts, exact field values, and raw retention.
Additional cases are explicitly synthetic and cover ambiguity/manual choices,
invalid JSON, duplicate keys, epoch/zero GPS, stable previews, inherited context,
unsupported classifications, duplicate album copies, and bounds.
