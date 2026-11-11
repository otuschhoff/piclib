# Piclib

Local-first personal photo management in Go and Wails, with a Svelte frontend.
The [design specification](DESIGN.md) defines the product and implementation
phases.

## Current scope

Phases 00-01 supply a reproducible CGO-free Wails application, embedded Svelte
UI, one shared Go HTTP service, runtime desktop/server/combined selection,
protected browser sessions, and a test harness. The disabled search/view
controls show the intended layout, not implemented photo-management features.

There is **no scanning, import, photo catalog, photo mutation, or face
recognition yet**. The explicitly labeled runtime-only counter is a small
in-memory service probe, not a catalog. The desktop and browser use the same
HTTP API and authenticated event stream; no Wails API is exposed to browsers.

## Development priority

**macOS first; Linux later.** Upcoming features and initial release acceptance
target macOS Apple Silicon and Intel. Linux remains an intended platform, but
further Linux-specific integration, GUI certification, and packaging are
deferred. Keep core services and storage portable.

Existing Linux bootstrap CI remains enabled as regression coverage; its
success does not certify future photo-management features on Linux. See the
execution policy in [the design](DESIGN.md#45-required-platform-support).

## Prerequisites

- Go **1.27.3**. Builds and tests use `CGO_ENABLED=0` with the experimental
  Wails `purego` backend and `production` tag; a C compiler is not required.
- Node.js **26.13.0**, recorded in `.node-version`, and npm **11.x**.
- GNU/POSIX-compatible Make.
- macOS: native AppKit/WebKit system frameworks. The validated bootstrap
  target baseline is macOS 15; CI covers Apple Silicon/Intel. This is a
  runtime support baseline, not a claim about a CGO linker deployment flag.
  Packaging/signing prerequisites are separate and belong to later phases.
- Linux: the supported bootstrap baseline is Ubuntu 24.04 with GTK4 and
  WebKitGTK 6.0 runtime libraries, dynamically loaded by purego:

  ```sh
  sudo apt-get update
  sudo apt-get install -y --no-install-recommends \
    libgtk-4-1 libwebkitgtk-6.0-4
  ```

Linux GUI tests also need a real graphical session or Xvfb:

```sh
sudo apt-get install -y --no-install-recommends xvfb xauth dbus-x11
```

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
Future LibRaw or inference workers may still have native build dependencies;
this choice concerns the Wails host, not a claim that all future photo
processing will be pure Go.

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
and malformed/non-loopback addresses fail explicitly. `--server` overrides
a saved mode but conflicts with an explicit non-server `--mode`. No config
file is loaded implicitly and UI changes are not persisted to it.
Relative library paths resolve against the process working directory.

The default library state directory is the OS user configuration directory
plus `piclib/library` (on macOS, `~/Library/Application Support/piclib/library`).
`--library` names **application state, not a folder of photos**. It is created
with mode 0700; an existing group/world-accessible state directory is rejected.
An OS-held advisory lock prevents a second Piclib process from opening the
same library. There is no photo database yet. Help/version do not create state.

### Browser access and authentication

Browser access defaults to `127.0.0.1:8080`. Only literal loopback IPs are
accepted until phase 06. Port `0` explicitly requests an OS-assigned port;
ordinary bind failures never silently select another address/port. A
server-only bind failure exits nonzero. A combined-mode failure is reported
in the UI while the desktop remains usable.

Start/Stop browser access from the desktop's **Browser access / Server**
section. It shows the URL, listener state/error, authenticated event-connection
count, and authentication/TLS status. Stop access before editing the address,
then restart it; desktop transport and shared service state remain intact.
Closing the native window with browser access active offers **Keep server
running**, **Quit everything**, or **Cancel**. Keep hides the window but
retains the process; reopen it from the Dock. Without browser access, closing
the window quits. Explicit Quit or SIGINT/SIGTERM gracefully closes listeners,
event streams, sessions, and the library lock.

Open the reported browser URL and enter the one-time `code` from
`browser-access.json` in the private library state directory. This mode-0600
file also records the URL. Each successful pairing consumes its code and
atomically publishes a fresh one for another browser. Codes are never printed
in application logs or included in browser URLs. Stop/shutdown removes the
file and revokes sessions; the next library owner removes stale codes left
by an ungraceful exit. Session cookies expire after eight hours. Browser
sessions can pair again using the current private file; an expired desktop
session explicitly requests quitting/reopening Piclib, not browser pairing.
Pairing is rate-limited and sessions bounded.

The desktop instead receives a single-use 60-second bootstrap code in a URL
fragment, removes the fragment immediately, and exchanges it for its own
HttpOnly/SameSite=Strict cookie. Desktop and browser listeners have independent
session stores. Mutations require the exact Origin, JSON content type, and
a session-bound CSRF token. Host checks block DNS rebinding; events require
authentication. Browser listeners do not expose desktop bootstrap, native
window commands, or `/wails` bindings.

Both listeners use **HTTP on loopback only**, not TLS. This is not a remote
access deployment: do not expose it through a reverse proxy or port forward.
Remote authentication/TLS and production hardening remain phase 06 work.

`make generate` regenerates TypeScript response contracts from the Go DTOs.
Builds fail if those contracts are stale; the frontend client also validates
received session/state shapes at runtime.

## Validation suites

| Command | What it establishes | Required environment |
| --- | --- | --- |
| `make check` | Go formatting, Svelte diagnostics, TypeScript, unit tests, vet, CGO-free executable build | Locked dependencies; no C compiler or display |
| `make test` | Go unit tests and actual Svelte component rendering tests | Locked dependencies; no display |
| `make test-native` | Actual CGO-free artifact, shared HTTP assets, same-executable server-only API/events, process lock and signal shutdown | Locked dependencies; no display |
| `make test-gui` | Actual desktop/combined Svelte rendering, shared browser state after hiding the native window, listener restart, explicit quit, and bind-error survival | Working graphical session |
| `make test-performance` | Named allocation/throughput benchmark for reading the embedded index | No display |

The native, GUI, and performance suites use separate Go build tags
(`integration`, `gui`, `performance`) in addition to `purego,production`, and
explicit Make targets. Unit-test
success does not certify these suites. Requested GUI checks **fail**, rather
than skip, if the binary/display is missing or the frontend fails to
acknowledge readiness. A process merely starting or exiting zero is not a
successful GUI test.

On headless Linux with a normal non-root user:

```sh
dbus-run-session -- xvfb-run -a make test-gui
```

`--smoke-test` is harness-only and requires an explicit disposable `--library`.
It drives the rendered native client through browser Start, shared-service
probe, native Close/Keep, listener Stop/Start, and explicit Quit. The parent
test independently pairs a browser and probes the same service while the
native window is hidden. Native completion has a 35-second deadline; a
zero-exit process without all acknowledgements is not a pass. `--help` and
`--version` do not open a window or create library state.

The bootstrap benchmark is **not** a photo-grid performance claim. The
20,000-photo grid, actual ORF decoding, Apple schema compatibility,
and release performance budgets are later
phase gates.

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
hashes during a test. No personal photographs, proprietary Apple packages, or
ORF samples are bundled. Those require licensed/consented copies and explicit
native fixture gates in subsequent phases.

## Continuous integration

`.github/workflows/ci.yml` defines separate build/unit/native/benchmark and
GUI-smoke jobs for Ubuntu 24.04 and macOS 15 Apple Silicon/Intel. Actions are
pinned to immutable commit hashes, toolchains are explicit, dependencies
are restored from lockfiles, jobs have timeouts, and permissions are
read-only. CGO is disabled and only GTK/WebKit runtime packages are installed
on Linux. GUI execution uses D-Bus plus Xvfb. Missing native/display
prerequisites fail the relevant job instead of silently reducing coverage.

Ubuntu 24.04 restricts unprivileged user namespaces with AppArmor. The Linux
GUI CI job loads a profile attached only to the test executable's exact path,
granting `userns` so WebKit can create its bubblewrap sandbox. It does not
disable WebKit's sandbox or change system-wide namespace policy. For local
Ubuntu installs affected by the same restriction, an administrator must
provide an equivalent profile for the installed executable; see
[Ubuntu's user namespace guidance](https://discourse.ubuntu.com/t/ubuntu-24-04-lts-noble-numbat-release-notes/39890).
This bootstrap profile is not a full application-confinement policy.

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

## Dependency advisory

At bootstrap, `npm audit` reports a low-severity `deepmerge` prototype-poisoning
advisory (GHSA-gcqx-w48m-w2h4) through the development-only Svelte Vite plugin,
with no fixed version available in its supported dependency graph. Build
configuration is repository-controlled; production does not run Vite or
process user-supplied configuration. Do not expose the dev server publicly.
Revisit the advisory when upgrading the plugin instead of forcing an
unsupported override or treating a failed audit as clean.
