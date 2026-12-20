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

## Proposed composite action contract

Keep the action explicit and lifecycle-oriented. Composite actions do not provide a reliable general-purpose post-action hook for cleanup after arbitrary downstream test steps, so expose separate operations and require consumers to call teardown from an `if: always()` step.

Proposed files:
- `.github/actions/windows-vm/action.yml`
- `.github/actions/windows-vm/start.sh`
- `.github/actions/windows-vm/wait-ready.sh`
- `.github/actions/windows-vm/healthcheck.sh`
- `.github/actions/windows-vm/collect-logs.sh`
- `.github/actions/windows-vm/stop.sh`

Proposed inputs should cover only lifecycle parameters: operation, working directory, Windows version, depth, session, keyboard, domain, optional immutable base-image reference, optional Compose overlay, and bounded readiness timeout. The GHCR credential must come from the caller's job-scoped `GITHUB_TOKEN` with `packages: read`; never accept or log a PAT as an action input.

### Operation semantics

- `start`: validate KVM and immutable image reference; call the existing `prepare.sh`; optionally restore ISO via the existing `windows-iso` action at the workflow level; if cloning, authenticate to GHCR and call `image.sh unpack`; start Compose; expose the generated env-file paths as action outputs. Preserve the existing background clone-start optimization as an explicit opt-in in the first consumer, not an implicit behavior for all callers.
- `wait-ready`: wait for container liveness, guest-published readiness, and the pinned RDP certificate/port. A TCP-open check alone is not sufficient. For Kerberos/RDSH, require their guest readiness marker after the role-promotion restart.
- `healthcheck`: perform bounded post-readiness checks and fail with actionable diagnostics. Keep protocol-level RDP assertions in the existing Go tests; do not duplicate them in shell.
- `collect-logs`: best-effort capture of container logs, guest-state diagnostics and the shared event export. It must not fail early and prevent the remaining diagnostics from being collected.
- `stop`: bring down the same Compose project and overlay used by `start`, remove run-scoped containers/volumes, and clean sensitive files from the runner after artifacts have been staged.

## Migration sequence

1. Add and test the action contract and scripts without changing any workflow.
2. Migrate only the primary `windows` matrix job in `windows-rdp.yml`; preserve its matrix, build/start overlap, clone readiness, tests, and artifacts.
3. Validate the pilot on the real GitHub-hosted KVM runner. Keep the existing workflow as the source of truth until all checks pass.
4. Migrate `kerberos` and `rdsh` using their Compose overlay/domain inputs.
5. Remove duplicated lifecycle shell from the workflow only after all three consumers are green.

## Safety and compatibility invariants

- No secrets in committed files, image layers, logs, artifacts, or shared volumes after readiness.
- Never print passwords, private keys, tokens, or bearer credentials.
- Preserve immutable digest validation and `packages: read`.
- Preserve ISO SHA-256/size validation and existing cache ownership.
- Preserve diagnostics under `if: always()`, including after VM startup or test failure.
- Preserve `docker compose down -v` semantics and ensure the project/container identity is unique to the job.
- Do not change RDP protocol tests, test ordering, timeouts, or matrix dimensions in the lifecycle refactor.
- Do not migrate the runtime-service shadow/pilot workflows in this first increment.

## Audit findings to resolve before implementation

1. The current workflow uses a shared fixed container name (`openbastion-rdp-windows`); a reusable action must either preserve that in isolated GitHub-hosted jobs or define a stable per-job Compose project/container name and pass it to `test.env` and `guest-state.sh`.
2. The primary clone path backgrounds `image.sh unpack` and Compose startup to overlap VM boot with builds; the action needs an explicit start/wait split to retain this optimization.
3. The current Kerberos and RDSH jobs install from scratch and do not use the GHCR base disk. Their readiness is published only after AD DS/RDSH promotion and a restart; the action must not treat a running container or open port as guest readiness.
4. `windows-iso` owns cache restore/save and is already reusable. Keep it separate rather than embedding cache policy into `windows-vm`.
5. The runtime shadow/pilot use a different service-container contract, named-volume share synchronization and preinstalled runtime image. They must remain separate from the legacy Compose-based VM action.

## First implementation increment

The first implementation adds `.github/actions/windows-vm/action.yml` and a single operation dispatcher, `lifecycle.sh`. The action exposes five explicit operations (`start`, `wait-ready`, `healthcheck`, `collect-logs`, `stop`) so the workflow remains responsible for calling diagnostics and teardown from `if: always()` steps.

The `start` operation keeps `prepare.sh` and `image.sh` as the owners of guest payload generation and disk unpacking. Clone startup can be backgrounded explicitly; `wait-ready` separately bounds the background startup and waits for the guest's `rdp-ready.txt` marker, then preserves the existing three-minute Winlogon settle. Fresh installations are not declared guest-ready by container or TCP state: the existing Go readiness tests remain authoritative for the pinned certificate and post-restart marker. The `healthcheck` operation is only a post-readiness runtime/TCP smoke check, not an RDP protocol substitute.

`collect-logs` captures container output, guest state and shared diagnostics best-effort, retaining the existing bounded wait (45 seconds by default) for the next event export while excluding the transient `shared/run` secret directory. `stop` uses the same Compose files and removes the run credentials and generated environment files after collection. ISO cache restore/save remains a separate workflow action.

Offline contract tests are in `.github/actions/windows-vm/test.sh`; they stub Docker and privileged host commands and verify healthcheck, diagnostics collection, secret-directory exclusion and teardown. This increment intentionally does not migrate any workflow yet.
