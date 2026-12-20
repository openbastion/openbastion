# Windows VM lifecycle in GitHub Actions

Status: implementation plan, based on the current `main` workflow audit.

## Goal

Factor the lifecycle of the legacy `dockur/windows` test VM into a reusable composite action under `.github/actions/windows-vm/`, without changing the existing RDP test contract or conflating Windows installation media with a runnable container image.

The first consumer is `.github/workflows/windows-rdp.yml`. The Kerberos and RDSH jobs in that same workflow are migrated only after the primary matrix job is proven. The runtime-image shadow and pilot workflows are a different execution model (preinstalled Windows runtime service containers) and are explicitly out of scope for the first migration.

## Existing contracts to preserve

| Existing asset | Responsibility | Lifecycle boundary |
| --- | --- | --- |
| `test/integration/testdata/rdp/windows/prepare.sh` | Creates per-run CA/certificate, random credentials, OEM payload, shared/storage/dump directories, `compose.env` and `test.env`. | Preparation; secrets must remain run-local. |
| `test/integration/testdata/rdp/windows/image.sh` | Pulls an immutable GHCR files-only package by digest and unpacks the disk archive into dockur storage. | Optional clone input; it is not a VM runtime image. |
| `test/integration/testdata/rdp/windows/iso.sh` | Restores/saves only ISO media matching the pinned SHA-256 and size. | Existing `.github/actions/windows-iso` remains the owner of ISO caching. |
| `test/integration/testdata/rdp/windows/docker-compose.yml` | Starts the actual `ghcr.io/dockur/windows:6.06` KVM runtime container and mounts prepared directories. | Runtime container lifecycle. |
| `docker-compose.kerberos.yml` | Adds the KDC port and restart policy for the domain-controller scenario. | Optional Compose overlay. |
| `guest-state.sh` | Best-effort guest, QEMU, container and host diagnostics. | Failure-time diagnostics; read-only. |
| `oem/run-setup.ps1`, `oem/rdp-setup.ps1`, `oem/kerberos-ready.ps1`, `oem/rdsh-ready.ps1` | Guest-side configuration and readiness publication after required restarts. | Guest configuration; not replaceable by a host-side TCP probe. |

## Important image distinction

The references in `base-image.ref` and `runtime-image.ref` point to OCI packages containing Windows disk assets. They are pulled by `image.sh unpack` and extracted into the dockur storage directory. They must never be configured as the `services.*.image` runtime container. The runnable VM remains `ghcr.io/dockur/windows:6.06`, pinned in `docker-compose.yml`.

## Current workflow duplication

The primary matrix job, `kerberos`, and `rdsh` each own parts of:
- KVM and runner disk preflight;
- `prepare.sh` invocation and run-specific secrets;
- optional ISO restore/save;
- Compose startup (with an overlay for Kerberos);
- VM/container and guest diagnostics;
- artifact collection and Compose teardown.

The primary matrix also supports a digest-pinned preinstalled disk clone. It starts the unpack/Compose path in the background while Go/UI builds run, then waits for the background startup result and the guest readiness marker. This overlap is a performance contract and must not be lost during refactoring.

## Composite action contract

Keep the action explicit and lifecycle-oriented. Composite actions do not provide a reliable general-purpose post-action hook for cleanup after arbitrary downstream test steps, so expose separate operations and require consumers to call teardown from an `if: always()` step.

Implementation files:
- `.github/actions/windows-vm/action.yml` — composite action contract and inputs/outputs.
- `.github/actions/windows-vm/lifecycle.sh` — explicit operation dispatcher.
- `.github/actions/windows-vm/test.sh` — offline contract and preparation-mode tests.

Inputs cover only lifecycle parameters: operation, working directory, Windows version, depth, session, keyboard, domain, optional immutable base-image reference, optional Compose overlay, and bounded readiness timeout. The GHCR credential must come from the caller's job-scoped `GITHUB_TOKEN` with `packages: read`; never accept or log a PAT as an action input.

### Operation semantics

- `prepare`: validate KVM and the immutable OpenBastion GHCR reference, perform runner disk preflight, and call the existing `prepare.sh`. It runs before `windows-iso` restore so the storage directory exists.
- `start`: require prepared files; for a clone, authenticate with the job-scoped token and call `image.sh unpack`; start Compose. Background startup is an explicit input and remains enabled only for the primary matrix clone.
- `wait-start`: bound the background unpack/Compose result independently from Windows guest boot.
- `wait-ready`: verify runtime liveness; for a clone, wait for the guest-published `rdp-ready.txt` marker, then preserve the three-minute Winlogon settle and verify the share's run-secret directory is empty. Fresh-install readiness remains verified by the Go tests, which check the pinned RDP certificate and post-restart marker. Kerberos/RDSH role readiness remains in their Go journeys.
- `healthcheck`: perform a bounded runtime/TCP smoke check after the Go readiness test. It is not a substitute for certificate, CredSSP or RDP protocol assertions.
- `collect-logs`: best-effort capture of container output, QEMU command line, guest-state diagnostics and shared event export. It excludes `shared/run` and retains the existing bounded event-export wait.
- `stop`: bring down the same Compose file/overlay used by `start` with `down -v`, then remove run credentials and generated environment files after artifacts have been staged.

## Migration sequence

1. Add and test the action contract and scripts (completed in the first implementation increment).
2. Migrate only the primary `windows` matrix job in `windows-rdp.yml` (completed in the second increment); preserve its matrix, build/start overlap, clone readiness, tests, and artifacts.
3. Validate the pilot on the real GitHub-hosted KVM runner. The workflow migration is not considered proven until this run is green.
4. Migrate `kerberos` and `rdsh` using their Compose overlay/domain inputs, after the primary matrix is green.
5. Remove duplicated lifecycle shell from the remaining jobs only after all three consumers are green.

## Safety and compatibility invariants

- No secrets in committed files, image layers, logs, artifacts, or shared volumes after readiness.
- Never print passwords, private keys, tokens, or bearer credentials.
- Preserve immutable digest validation and `packages: read`.
- Preserve ISO SHA-256/size validation and existing cache ownership.
- Preserve diagnostics under `if: always()`, including after VM startup or test failure.
- Preserve `docker compose down -v` semantics and ensure the project/container identity is unique to the job.
- Do not change RDP protocol tests, test ordering, timeouts, or matrix dimensions in the lifecycle refactor.
- Do not migrate the runtime-service shadow/pilot workflows in this first increment.

## Audit decisions and remaining migration constraints

1. The action deliberately preserves the existing fixed container name (`openbastion-rdp-windows`); each GitHub-hosted matrix job has its own runner, so the name remains isolated as before.
2. The primary clone path has separate `start`, `wait-start` and `wait-ready` operations, preserving background `image.sh unpack`/Compose startup while builds run.
3. Kerberos and RDSH still install from scratch. Their readiness must continue to be established by the Go journeys and guest markers published after AD DS/RDSH promotion and restart; a running container or open port is never sufficient.
4. `windows-iso` remains the owner of cache restore/save and is intentionally not embedded in `windows-vm`.
5. The runtime shadow/pilot use a different service-container contract, named-volume share synchronization and preinstalled runtime image. They remain outside this migration.

## First implementation increment

The first implementation adds `.github/actions/windows-vm/action.yml` and a single operation dispatcher, `lifecycle.sh`. The action exposes seven explicit operations (`prepare`, `start`, `wait-start`, `wait-ready`, `healthcheck`, `collect-logs`, `stop`) so the workflow remains responsible for calling diagnostics and teardown from `if: always()` steps. Preparation and startup are separate because the ISO cache must be restored after `prepare.sh` creates the storage directory but before Compose starts Windows.

The `prepare` operation performs the KVM/disk preflight and calls the existing `prepare.sh`; `start` keeps `image.sh` as the owner of digest-pinned disk unpacking. Clone startup can be backgrounded explicitly; `wait-start` bounds the background unpack/Compose result, and `wait-ready` separately waits for the guest's `rdp-ready.txt` marker, then preserves the existing three-minute Winlogon settle. Fresh installations are not declared guest-ready by container or TCP state: the existing Go readiness tests remain authoritative for the pinned certificate and post-restart marker. The `healthcheck` operation is only a post-readiness runtime/TCP smoke check, not an RDP protocol substitute.

`collect-logs` captures container output, guest state and shared diagnostics best-effort, retaining the existing bounded wait (45 seconds by default) for the next event export while excluding the transient `shared/run` secret directory. `stop` uses the same Compose files and removes the run credentials and generated environment files after collection. ISO cache restore/save remains a separate workflow action.

Offline contract tests are in `.github/actions/windows-vm/test.sh`; they stub Docker and privileged host commands and verify healthcheck, the separate clone startup/readiness gates, diagnostics collection, secret-directory exclusion and teardown. The primary Windows RDP matrix is the first workflow consumer; Kerberos and RDSH remain unchanged until that pilot is green.
