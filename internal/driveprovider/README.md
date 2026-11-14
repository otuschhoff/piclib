# Narrow Google Drive REST adapter (Phase 22)

Standard library only. Fixed production endpoints: `accounts.google.com` OAuth,
`oauth2.googleapis.com` token/revocation, and `www.googleapis.com/drive/v3` plus
`/upload/drive/v3`. Explicit `NewNativeV2` additionally selects official
`/drive/v2/files/{id}` conditional metadata PATCH and `/upload/drive/v2/files/{id}`
single-request multipart PUT for documents up to 2 MiB. Cross-version ETag
compatibility is **not** assumed and was disproven by the generated-data live test.
The constructor accepts a dependency HTTP transport for
deterministic tests, **not** replacement base URLs. Injected transports are
trusted code. Redirects and cookie jars are disabled. OAuth/metadata/chunk requests
have 30-second context deadlines; bounded binary downloads allow five minutes
so ordinary RAW transfers are not cut off by a metadata-sized timeout. A complete
upload has a ten-minute operation deadline. Caller deadlines always win.
JSON responses are limited to
2 MiB. HTTP errors expose only a classified enum, status and a Retry-After hint
capped at two minutes. No automatic mutation retries or raw provider errors.
Native-v2 reads may retry cross-view metadata settlement four times with bounded
100/200/300 ms waits; caller snapshot fences still apply.

## Exact API

```go
Load(path string) (*Config, error)
NewOAuth(config *Config, dependency *http.Client) (*OAuth, error)
NewOAuthWithRedirect(config *Config, dependency *http.Client, redirect string) (*OAuth, error)
(*OAuth).RedirectURI() string
(*OAuth).Begin() (*Flow, string, error) // flow, browser-safe URL, error
(*Flow).Complete(ctx context.Context, callback url.Values) (*Session, error)
(*OAuth).Restore(secret []byte) (*Session, error)
(*Session).MarshalSecret() ([]byte, error)
(*Session).Revoke(ctx context.Context) error
(*Session).Close()
New(session *Session, dependency *http.Client) (*Client, error)
NewNativeV2(session *Session, dependency *http.Client) (*Client, error)
(*Client).Identity(ctx context.Context) (Identity, error)
(*Client).GenerateID(ctx context.Context) (string, error)
(*Client).CreateFolder(ctx context.Context, id, name, parentID, intent string) (File, error)
(*Client).Get(ctx context.Context, id string) (File, error)
(*Client).List(ctx context.Context, parentID, pageToken string) (Page, error)
(*Client).ListAll(ctx context.Context, parentID string) ([]File, error)
(*Client).Upload(ctx context.Context, request UploadRequest) (File, error)
(*Client).Download(ctx context.Context, id, etag string, maxBytes int64) ([]byte, File, error)
(*Client).Rename(ctx context.Context, id, etag, name, intent string) (File, error)
(*Client).Trash(ctx context.Context, id, etag, intent string) (File, error)
(*Client).VerifyConditionalMutations(ctx context.Context, id string) error
(*Client).DownloadRevision(ctx context.Context, expected File, maxBytes int64) ([]byte, File, error)
(*Client).StageReplacement(ctx context.Context, original File, request UploadRequest) (File, error)
(*Client).GetETagV2(ctx context.Context, expected File) (string, error)
(*Client).VerifyV2ConditionalMutations(ctx context.Context, generatedID string) error
(*Client).VerifyConditionalUpload(ctx context.Context, generatedID string) error
(*Client).ConditionalUploadsVerified() bool
(*Client).VerifyNativeV2ConditionalMutations(ctx context.Context, generatedID string) error
(*Client).VerifyNativeV2DocumentCAS(ctx context.Context, generatedID string) error
(*Client).NativeV2MetadataVerified() bool
(*Client).NativeV2DocumentCASVerified() bool
```

`Identity`: `PermissionID`, `Email`, `DisplayName` (control characters rejected).
Use `PermissionID` as the provider identity, not email or display name.

`File`: `ID`, `Name`, `MIMEType`, `Size` (int64), `MD5Checksum`, `SHA256Checksum`,
`Version` (int64), `HeadRevisionID`, `Parents`, `Trashed`, `OwnedByMe`, `DriveID`, `ETag`, `ETagSource`,
`AppProperties`, `Capabilities` (`CanDownload`, `CanEdit`, `CanTrash`).
ETag is taken from the HTTP response header or cross-checked official v2 metadata
when the corresponding route is enabled. It is never synthesized from `version`.
`ETagSource` distinguishes `"v3"`, `"v2"` (cross-version experiment), and
`"v2-native"` (actual v2 conditional route).

`Page`: `Files`, `NextPageToken`.

`UploadRequest`: `ID`, `ParentID`, `Name`, `MIMEType`, `Intent`, `ETag`,
`Content []byte`, `Update bool`, `ChunkBytes int`, `SessionURL string`, and
`PersistSession func(string) error`, and `BeforeChunk func() error`.

`BeforeChunk` rechecks current caller authority after transfer admission and before
resumable initiation, status probes, **every** payload chunk (including resumed
suffixes), and native-v2 multipart content PUT. A non-nil result prevents that
request and returns sanitized `Conflict` / `Operation:"upload-authority"`; raw
callback errors are never exposed. The hook is excluded from JSON and formatting.
It must be a short local authority/epoch check, not another provider transfer or a
manifest traversal: transfer admission is already held. A request already in
flight cannot be retracted; revocation blocks the next request, not bytes already
accepted by HTTP. Callers must also cancel the upload context on revocation.

`Error`: `Kind ErrorKind`, `Status int`, `RetryAfter time.Duration`, `Operation string`
(safe fixed operation/field diagnostic, never a URL or provider response).
Every integrity-failure return has a static operation label. Upload readback
distinguishes ownership/intent, size, missing/mismatched hashes, name, MIME type,
trash and parent mismatches without exposing actual remote values. These labels
diagnose the unchanged strict fences; they do not authorize MIME inference or
snapshot replacement.
Kinds: `Auth`, `Quota`, `Conflict`, `NotFound`, `Incomplete`, `Unsupported`,
`Invalid`, `Transport`, `Integrity`. Use `errors.As`; messages contain no
response bodies, underlying errors, callback URLs, session URLs or tokens.

## Credentials and OAuth boundaries

`Load` accepts Google downloaded `installed` or `web` JSON, never both. Only
official exact authorization/token endpoints are accepted. `NewOAuth` uses
`http://localhost:8080/auth/callback`. Web clients must register that exact URI.
For a remote deployment use `NewOAuthWithRedirect` with an **explicitly
registered HTTPS URI** from the trusted web configuration; no request-derived
Host/forwarded headers. Installed clients cannot select remote callbacks.

Only `https://www.googleapis.com/auth/drive.file` is requested. Each consent flow
has 256-bit random state, S256 PKCE, a ten-minute lifetime, single-use completion,
and offline consent. The client secret appears only in server-to-Google POST
bodies. State is obtained from the browser URL and must additionally be bound by
the application to the initiating authenticated principal/browser session. The
application owns its authenticated route, CSRF, trusted Host/origin checks and
callback routing. Do not log request query strings on callback routes.

`Session` refreshes automatically under a mutex. Config/OAuth/Flow/Session
formatting and ordinary JSON are redacted; access and refresh tokens have no
public getters. `Close` clears references, but Go cannot guarantee memory erasure.

**`MarshalSecret` is an explicit exception solely for a protected credential
store**, not a DTO or backup format. Its bytes contain real credentials. The
caller must use an external owner-only store, outside the library and database,
excluded from backups, with strict permissions, atomic writes and appropriate
platform encryption. Never log or return these bytes to a browser. `Restore`
binds the protected record to client ID and scope. No file persistence, loggers,
database integration or backup logic is implemented by this package. The live
harness calls `MarshalSecret` only when explicitly given `--token-cache`.

`Revoke` revokes the Google application grant and clears local credentials even
on network failure. This may invalidate other sessions for the same Google
application/account; `Close` alone does not revoke a remote grant.

## Supported subset and fail-safe behavior

- My Drive folders and ordinary binary files only. Shared drives, shortcuts,
  Docs/Sheets/Slides and all other native Workspace MIME types are rejected.
  No shortcut resolution, shared-drive flags, export/conversion or existing
  account-wide discovery. `drive.file` sees only app-visible files.
- Generate and durably record an ID **before** folder/upload creation. Store an
  operation intent in `appProperties.piclibOperation`; never put secrets there.
  Create verifies owned metadata and matching intent by readback. A nonempty
  parent must be an owned, untrashed, editable folder.
- `ListAll` aggregates pagination and fails without partial results on
  `incompleteSearch`, duplicate IDs, token cycles, unsupported objects or more
  than 100 pages/10,000 files. An inventory is not an atomic snapshot. List
  results have no per-file ETag; call `Get` before conditional operations.
- Upload uses resumable initiation plus bounded transfer, capped at **128 MiB**
  per payload, sufficient for ordinary 20–40 MiB Olympus ORFs.
  New uploads set official `keepRevisionForever=true` so their immutable binary
  revisions can be downloaded. No existing revision is silently pinned/changed.
  Creates reuse the generated ID. The native-v2 contract performs existing
  document updates in one conditional multipart PUT, never a resumable-init race;
  larger updates must be staged. Experimental v3 updates send `If-Match` on
  initiation and transfer but require separate live completion proof.
  `PersistSession`, if provided, must
  commit the returned session capability **before** payload transmission.
  On restart supply `SessionURL`: a status probe parses acknowledged bytes and
  uploads only the remaining suffix. Completed sessions reconcile by ID and
  intent/size/hash. Session URLs are sensitive capabilities: keep them in the
  same external protected store, never library DB/DTO/log/backup. Unknown
  locations/redirects fail closed. There is no unbounded retry loop.
  Optional `ChunkBytes` sends one chunk, a multiple of 256 KiB, and returns
  `Incomplete` on HTTP 308. Zero (default) streams successive **1 MiB** slices of
  the caller's payload without payload copies, continuing only on exact contiguous
  308 range acknowledgements. Ambiguous/malformed acknowledgements fail closed;
  no automatic create replay occurs.
- A transport failure can mean **unknown remote outcome**. It is not proof of
  failure. Reconcile `Get(stableID)` and intent/hash before resuming/retrying.
  A conflict on stable-ID creation does not authorize choosing a fresh ID.
  Expired upload sessions require reconciliation before a fresh session with
  the **same ID**. The caller must durably bind capabilities to the same
  operation ID, intent and content hash.
- Download prefers an immutable `headRevisionId` whenever available, even with
  an ETag. `Download(ctx,id,"",max)` accepts no validator only through this path.
  `DownloadRevision` binds the caller's exact snapshot: ID, revision, version,
  name, MIME type, size, hashes, parents, ownership, trash state, capabilities and
  app properties must match before and after transfer. Bytes come only from
  `/files/{id}/revisions/{headRevisionId}?alt=media`, are bounded, and must match
  size and every supplied MD5/SHA-256 hash. No bytes escape a failed proof.
  Official Drive requires downloadable blob revisions to be marked Keep Forever;
  an unpinned/expired/forbidden revision fails closed, without an unbound
  `files.get?alt=media` fallback or unsafe pinning. For legacy providers with a
  real strong ETag but no revision ID, the original If-Match/size/hash/post-read
  path remains available. MD5 is an integrity checksum, not authenticity.
- Rename/trash/update require ownership, capabilities and an exact current
  strong ETag. They send `If-Match`; 412/409 are conflicts, not retry signals.
  Missing/weak ETags return explicit `Conflict`: never fall back to `version` checks alone or
  unconditional mutation. No permanent delete operation is exposed.
- HTTP/fault tests prove header transmission and 412 handling, **not Google's
  live precondition semantics**. The default feasibility scenario intentionally
  does not run rename/trash/update. Before enabling production mutations, the
  integrator must select the documented, live-proven `NewNativeV2` contract or
  independently prove the selected route on generated disposable data;
  otherwise those operations remain unsupported by deployment policy.
  `VerifyConditionalMutations` sends a same-name PATCH with an intentionally
  stale ETag to a caller-selected fresh disposable file; only an actual HTTP
  412 is accepted as evidence, never a local preflight or generic 409 conflict.

## Live blocker and precise safe fallback

### Realistic RAW limits and explicit memory contract

The provider hard cap is **128 MiB/payload**, not the earlier 16 MiB fixture cap.
The sync core coordinates **100 files / 1 GiB per run**, sequential processing;
the run budget is not permission to preload 1 GiB of payloads. These limits must
be disclosed by the server to the UI.

The public API remains deliberately bounded-memory `[]byte`, not an unbounded
streaming API. Upload streams 1 MiB `bytes.Reader` slices over the caller-owned
buffer, with no second full upload copy. A client admits one transfer at a time,
with context-cancellable admission. Downloads allocate exactly the declared
size plus one overflow-detection byte, read into that allocation, and hash it
before returning; geometric `io.ReadAll` growth is avoided. If a caller retains
one maximum upload while verifying one maximum download, binary payload storage
is at most **256 MiB + one byte**, plus small metadata, TLS/HTTP buffers and Go
runtime/GC overhead. This is not a claim about entire-process RSS, native decoder
allocations, buffers retained by callers, or multiple independent client instances.
The core must serialize payload runs and release previous payload buffers.

A deterministic test transfers a **40 MiB** generated ORF-sized byte stream
through forty acknowledged 1 MiB resumable chunks and a pinned immutable-revision
download, proving full MD5/SHA-256 and exact byte equality. It proves realistic
transfer size, not actual ORF decoding or a live upload. Native RAW preservation
and actual library acceptance remain separate parent-coordinated tests.

The parent's first actual live run authenticated and proved stable-ID resumable
create/hash readback/complete inventory, but **v3 omitted ETag**. User-authorized
cached-grant follow-ups subsequently proved the narrow native-v2 alternative and
immutable downloads described below; deterministic tests remain separate evidence.

`StageReplacement` is explicitly **create-only** with a distinct caller-recorded
stable ID, a same-parent snapshot check before/after, and ordinary intent/hash
readback. It never silently changes IDs, overwrites the original, publishes a
manifest, renames/trashes, or turns a staged object into an applied sync result.
The sync core must implement durable new-ID mappings and either a proven manifest
CAS or immutable manifest generations with predecessor/fork detection.
**Staged payloads alone do not solve the single mutable manifest problem.**

`GetETagV2` reads only the official v2 metadata endpoint and checks ID/version/
revision/name/MIME/hash/size/parent/trash/ownership against the v3 snapshot.
It explicitly requests `updateViewedDate=false`; immutable reads never invoke
metadata mutation or revision pinning. This is a defensive read-only parameter,
not proof that observed post-upload version settlement was caused by viewed dates.
Reading a valid-looking ETag alone never enables writes.
`VerifyV2ConditionalMutations` is an explicit experiment on fresh generated data:
actual v3 PATCH must reject real recorded known-old v2 ETags with HTTP 412, accept the
current v2 ETag, and restore the generated name. Only then does this client
instance supplement missing v3 ETags with cross-checked v2 reads.

**Actual live result: cross-version v2 ETag → v3 PATCH is unsafe.** It accepted
a real old validator with HTTP 200. Malformed invented opaque validators produced
HTTP 500 and are not a meaningful stale-validator proof. Do not select this route.

### Proven native-v2 conditional alternative

`NewNativeV2` explicitly opts into the actual official v2 conditional contract:

- Metadata `PATCH /drive/v2/files/{id}` with `If-Match`, v2 `title` and
  `labels.trashed`; operation intent uses PRIVATE v2 properties.
- Existing content up to **2 MiB** uses a **single multipart PUT**
  `/upload/drive/v2/files/{id}?uploadType=multipart&pinned=true&newRevision=true`.
  This is the documented files.update method, not multipart PATCH (which returned
  404), nor conditional resumable initiation. Prefix/body/suffix stream without a
  second payload copy.
- Reads cross-check official v2 ETags against full v3 metadata. Revision media,
  stable-ID new creates and complete inventory remain v3.
- Existing larger payload updates return explicit `Conflict`; use reviewed,
  durable create-only new-ID mappings and immutable manifest generations.

Live tests on newly generated disposable objects proved current-validator
acceptance and **real recorded old-validator HTTP 412 rejection** independently
on both native-v2 routes. The full scenario completed exit 0: immutable full-hash
readback, same-ID conditional content update, rename/stale conflict, partial
HTTP 308 checkpoint/status/suffix resume, and conditional trash followed by empty
untrashed inventory. The retained successful test subfolder is
`1sev8xckX_wTjEWKUpLrvQO_eevA8gz1M`.

The earlier unspecific harness conflict was reproduced precisely as
`revision-after-version`: provider metadata version advanced between immutable
before/after reads following our own write. Harness/probe code may refresh its
**own newly generated** snapshot and retry the entire proof at most four times,
with bounded delays and safe step/kind/status/operation diagnostics. Production
`DownloadRevision` still fails an exact caller-snapshot mismatch; reviewed runtime
snapshots are never silently refreshed.

The constructor selects this explicitly proven route without running destructive
probes against user payloads. Runtime integration must opt in deliberately; the
default `New` does not silently acquire native-v2 write capability. Small-document
CAS is optional for a core already using immutable hash-linked manifest generations.

**Metadata-PATCH proof does not authorize resumable overwrites.**
`VerifyConditionalUpload` separately starts a pending upload, makes a real
intervening generated-file rename, requires the pending stale completion to
return HTTP 412, then requires a fresh completion and immutable hash readback.
Only success enables v2-validated content overwrites for this client instance.
Failure can leave generated names/sessions/revisions, never a falsely enabled
capability. No proof/capability is restored merely by restoring a token cache.

## Explicit live feasibility harness

With the application stopped (the callback port must be free):

```sh
go run ./internal/drivelive \
  --oauth-config /absolute/path/to/private-google-client.json \
  --live --confirm-create-disposable-folder
```

The harness starts a loopback-only listener, prints a consent URL (client ID is
not secret), and waits at most ten minutes. Complete browser consent yourself.
No token or callback code is printed; credentials persist only with the explicit
protected-cache option below. It reads identity without
printing personal information, creates a new uniquely named **Piclib disposable
feasibility** folder, and creates a 256 KiB random generated binary using a
pre-generated ID. It verifies metadata/hash, complete child listing and immutable
revision (or proven strong-ETag) download and byte equality. It never
inspects or mutates existing data, never permanently deletes data, and retains
the generated folder for inspection. Missing both a usable revision and validator
fails closed, not a false successful download claim.

For the second, full provider scenario, explicitly add `--scenario full`:

```sh
go run ./internal/drivelive \
  --oauth-config /absolute/path/to/private-google-client.json \
  --live --confirm-create-disposable-folder --scenario full
```

With a proven mutation validator, after default feasibility succeeds this proves
actual stale-ETag PATCH rejection with HTTP 412, updates the generated binary using
the same stable ID, downloads
and verifies the updated bytes, renames it and rejects a stale metadata edit.
It then creates a second 512 KiB generated binary, deliberately stops after a
256 KiB chunk/HTTP 308 checkpoint, status-probes the in-memory session capability,
resumes only the remaining suffix, and verifies the stable ID and downloaded
bytes. Finally it conditionally trashes only those two freshly generated files,
verifies trash metadata, and verifies the folder's untrashed inventory is empty.
The new disposable folder is retained. No upload capabilities or tokens are
printed. Without a proven validator the full scenario instead checks explicit
rename/trash conflicts, stages a **new stable-ID** content/metadata replacement,
proves that the original remains unchanged, and tests partial-chunk interruption/
suffix resume with immutable downloads. It inventories all three distinct
generated objects and reports **STAGED-ONLY**, explicitly not manifest publication
or completed mutable sync. No overwrite/rename/trash fallback is attempted.

To investigate v2/v3 conditional compatibility explicitly, add
`--probe-v2-etag`. The harness tests cross-version compatibility first, then the
actual native-v2 metadata PATCH and single multipart PUT document-CAS alternatives.
Only if a resumable-write route is selected is its separate completion proof used.
All experiments touch only the freshly generated binary. Failed experiments
report **NOT PROVEN** and use staging rather than enabling unsafe operations.
An experiment may temporarily change only that generated object's name/content
revision; it never probes existing user objects.

### Protected ephemeral grant reuse

The original harness discarded its in-memory tokens on exit; that lost grant
cannot be recovered from the printed authorization URL. One fresh browser consent
is needed unless the new cache was previously created.

Explicitly provision a canonical directory owned by the current user, mode
`0700`, **outside the library and excluded from backups/source control**. Then:

```sh
go run ./internal/drivelive \
  --oauth-config /absolute/path/to/private-google-client.json \
  --token-cache /absolute/private0700-directory/live-grant.json \
  --generated-folder GENERATED_DISPOSABLE_FOLDER_ID \
  --require-cached-grant \
  --live --confirm-create-disposable-folder --scenario full --probe-v2-etag
```

Use `--require-cached-grant` for follow-up runs: missing/invalid cache fails
without beginning browser authorization. Omit it only for explicitly authorized
initial interactive consent.

`--generated-folder` is optional; when supplied it must be an owned, untrashed
Piclib-generated disposable root with the expected name and operation marker.
Otherwise a new disposable root is created. The cache is bound to this generated
root, the OAuth client and `drive.file`. Each cached/reused run creates a fresh
child test folder and touches only new generated files there. A cache cannot be
redirected to another folder via flags.

The cache is an explicit **secret-store record**, never output/DTO/database/
backup data. Unix owner checks, canonical no-symlink private directory,
regular-file `0600` permissions, bounded reads, exclusive random pending files,
file fsync/atomic rename/directory fsync, and a two-hour expiry protect it. The
expiry and rotated tokens are refreshed on subsequent runs. Insecure, symlinked,
expired or wrong-client records fail closed. Delete this owner-only cache when
the generated-data experiment is finished. No automatic backup exclusion or
encryption is claimed; the invoking owner must provision the exclusion/location.
Restoring credentials does not restore conditional-capability proof.

This is a provider-contract scenario, **not** evidence that runtime sync plans,
native imports, or protected credential persistence are integrated. The runtime
must obtain and protect its own session. The standalone protected cache is only
for this generated-folder experiment, not a runtime credential export.

Initial browser OAuth was performed by the parent/user, never by the implementation
agent. Subsequent implementation-agent live tests used only the explicitly approved
protected existing grant and newly generated children of the approved disposable
root. No original/user payload was read or mutated, and credentials were never printed.

```sh
go test -race -cover ./internal/driveprovider ./internal/drivelive
```

Reference contracts: [Google upload guide](https://developers.google.com/workspace/drive/api/guides/manage-uploads),
[OAuth native flow](https://developers.google.com/identity/protocols/oauth2/native-app),
[Drive file resource](https://developers.google.com/workspace/drive/api/reference/rest/v3/files),
[v2 file ETag](https://developers.google.com/workspace/drive/api/reference/rest/v2/files),
[v2 conditional update/multipart PUT](https://developers.google.com/workspace/drive/api/reference/rest/v2/files/update),
[immutable revision get](https://developers.google.com/workspace/drive/api/reference/rest/v3/revisions/get),
[revision Keep Forever requirement](https://developers.google.com/workspace/drive/api/guides/manage-revisions).
