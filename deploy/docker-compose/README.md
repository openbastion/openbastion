# OpenBastion with docker-compose (ADR-0033)

One host, internal services on Unix sockets under mutual TLS (ADR-0235), one PostgreSQL database per service, an ephemeral
TLS-only Redis attach registry, and two ports published on `127.0.0.1`: the public API of the
Gateway and the SSH port of the proxy. The
Video Recorder and SeaweedFS are added by the optional `recording` profile.
For development and small on-premise installations; not a high-availability setup
(`docs/deployment/high-availability.md`).

## Start

```sh
deploy/docker-compose/init.sh          # once: draws the secrets into deploy/docker-compose/.env (0600)
SOURCE_REVISION=$(git rev-parse HEAD) docker compose -f deploy/docker-compose/docker-compose.yml up -d --build --wait
```

Compose builds the shared Go runtime image once (on `authentication`), the tools image once (on `pki`) and a hardened PostgreSQL 16 image. Set `SOURCE_REVISION` to the full Git commit SHA as shown above: the Admin UI then links to the exact source tree and licence file embedded in that build. For a GitHub fork, also set `SOURCE_REPOSITORY=https://github.com/<owner>/<repo>`. If building from a source archive without Git metadata, provide the original full commit SHA explicitly; otherwise the UI marks the revision as unidentified. The PostgreSQL image starts from a pinned upstream multi-architecture digest and applies available Debian security updates during the build; the `postgres` service runs it and ensures the API Gateway and Video Recorder roles/databases through its local socket (ADR-0188 and ADR-0203), with no separate production job.

`init.sh` refuses to overwrite an existing `.env`: its keys protect the audit chain, vault,
recordings and the encrypted Redis attach state. Existing installations created before ADR-0203 must first add the Gateway database secret, without rotating older keys: `deploy/docker-compose/init-api-gateway.sh`.

Existing installations created before ADR-0215 can then add only the new Redis secrets with `deploy/docker-compose/init-redis.sh`.

**Keep a copy of `.env` outside the host, encrypted, never in git.**

Several clients on one host: one installation each, drawn with `init.sh --name <client>` and compared with
`check-installations.sh` ([how](../../docs/deployment/several-clients.md), ADR-0239). Never copy an `.env` for another client.

## The first users

No user exists, and there is no demo password. The CLI creates them, under the `admin-cli`
identity, with the password on standard input:

```sh
C="docker compose -f deploy/docker-compose/docker-compose.yml"
read -rs PW; echo "$PW" | $C run --rm -T cli user create \
  -authn unix:///run/openbastion/authentication/internal.sock -username alice -roles platform-admin,vault-admin
$C run --rm -T cli audit verify-chain -audit unix:///run/openbastion/audit-service/internal.sock
```

The Authorization Service gives the role `platform-admin` (`BOOTSTRAP_ADMIN_ROLE`) the right
to create policies on its first start. Everything else — policies, accounts, sessions,
recordings — goes through the public API at `http://127.0.0.1:8080` (`docs/api/`).

## Demonstration target

`--profile demo` adds `demo-ssh-target:2022`, a pretend SSH shell (nothing typed is
executed) whose password is `DEMO_TARGET_PASSWORD` in `.env`: onboard it in the Vault, open a
session, connect to `127.0.0.1:2222` with the ticket as password.

Onboarding needs the target's host key (ADR-0039): the proxy sends the password only to the
server that presents it. The demonstration target prints its key when it starts, and keeps
it across restarts:

```sh
$C logs demo-ssh-target | grep 'host key'
# demo-ssh-target host key: ssh-ed25519 AAAA…   -> "hostKey" when onboarding the account
```

For a real target, read the key on the target itself (`/etc/ssh/ssh_host_ed25519_key.pub`),
not over the network the pin protects.

## Graphical VNC and RDP sessions (ADR-0071, ADR-0088)

The Go-native proxy is optional: without the `rdp-vnc` profile, neither VNC nor RDP is served. With it, **both are open**: RDP has been on by default since 13 November 2026, and `RDP_ENABLED=false` in `.env` shuts it at the Session Broker and at the proxy. RDP coverage is still partial: read the [known limitations](../../docs/security/known-limitations.md) first. The proxy uses a separate, explicit PEM bundle for target TLS trust. Do not point it at the internal service CA unless that CA is intentionally the trust anchor for these targets.

1. Set `SCREEN_TARGET_CA_FILE` to a host path containing the PEM CA certificates that the VNC and RDP targets' certificates chain to.
2. Configure the Video Recorder profile as described above, then enable both profiles:

   ```sh
   docker compose --env-file deploy/docker-compose/.env \
     --env-file deploy/docker-compose/.env.recording \
     -f deploy/docker-compose/docker-compose.yml \
     --profile recording --profile rdp-vnc up -d --build --wait
   ```

The Session Broker routes a session based on its stored protocol. The Gateway returns an HttpOnly, SameSite=Strict one-use attach cookie for VNC and RDP and relays the binary screen WebSocket; the proxy ticket is never returned to browser JavaScript. The Admin UI opens the screen from an active VNC or RDP session.

`--env-file deploy/docker-compose/.env.recording` is for installations upgraded with `init-recording.sh`: on a new installation that file does not exist and the credentials are in `.env`, so drop the option. The bundle named by `SCREEN_TARGET_CA_FILE` is mounted with the mode of the file and read by an unprivileged user: make it world-readable (`0644`), it holds only public certificates.

`up --wait` vouches for the recording: `video-recorder` is healthy only when its `/readyz` answers (PostgreSQL, the object store and the key wrapper ready), and `rdp-vnc-proxy` starts after it and is healthy when its `/healthz` answers. The images have no shell: each binary probes itself under its own identity (`video-recorder probe --path /readyz`). A recorder that refuses its Transit configuration now makes `up --wait` fail; `logs video-recorder` says why.

Every internal service is probed the same way (ADR-0190): `command-recorder` is healthy when its `/readyz` answers (it could record a session now), and `ssh-proxy`, which requires recording, starts after it; `api-gateway` starts once `session-broker` answers. No port is opened without mutual TLS for a probe; on Kubernetes, use the same command as an `exec` probe.

## Database sessions (ADR-0237)

The `database` profile starts the Database Proxy, which opens databases in the console's workbench. Without it, no database session is served.

1. Set `DATABASE_TARGET_CA_FILE` to a host path containing the PEM CA certificates of the database servers, world-readable (`0644`): it holds only public certificates.
2. Start with the profile:

   ```sh
   docker compose --env-file deploy/docker-compose/.env \
     -f deploy/docker-compose/docker-compose.yml --profile database up -d --build --wait
   ```

3. It serves PostgreSQL. For MySQL and MariaDB, add `mysql` to `DATABASE_ENGINES`; for Redis and Valkey, add `redis`; for MongoDB, add `mongodb`; for SQL Server, add `sqlserver`: `DATABASE_ENGINES=postgresql,mysql,redis,mongodb,sqlserver`.
4. Onboard a `postgresql` or `mysql` account and pin its certificate: see [privileged accounts](../../docs/administration/privileged-accounts.md). An installation from before this profile needs its certificate: the `pki` job issues it at this `up`.

The proxy opens no port on the host, and a target without TLS is refused.

### One account for each session (ADR-0240)

Off by default. With it, the Vault can create an account on a PostgreSQL 16 server or later for each connection of a session, and remove it at the end: the database tells the sessions apart, and the creating account is never given to anybody.

```sh
docker compose --env-file deploy/docker-compose/.env \
  -f deploy/docker-compose/docker-compose.yml \
  -f deploy/docker-compose/docker-compose.database-accounts.yml --profile database up -d --build --wait
```

The Vault then connects to the database servers itself, with the authorities of `DATABASE_TARGET_CA_FILE`. An account set this way never becomes shared again. Do not take the file away while session accounts remain: the Vault says how many when it starts, and nothing else removes them.

### Native clients (ADR-0139)

Off by default. With them, a person opens a PostgreSQL, MySQL, MariaDB, Redis, Valkey, MongoDB or SQL Server session with `psql`, `mysql`, `redis-cli`, `mongosh`, `sqlcmd`, DBeaver or a driver: the session page gives an address and a ticket, valid five minutes and once, to be used as the password. The proxy then publishes one port for PostgreSQL, one for MySQL and MariaDB, one for Redis and Valkey, one for MongoDB, and one for SQL Server.

1. Get a certificate for the name people will connect to, from an authority their computers know. It is not the internal PKI's. The container runs as user `65532`, which must be able to read the key: `chown 65532 key.pem && chmod 0400 key.pem`.
2. In `.env`: `DATABASE_NATIVE_HOST` (that name), `DATABASE_NATIVE_CERT_FILE` and `DATABASE_NATIVE_KEY_FILE`; `DATABASE_NATIVE_PORT` if `15432` does not suit, `DATABASE_NATIVE_MYSQL_PORT` if `13306` does not, `DATABASE_NATIVE_REDIS_PORT` if `16379` does not, `DATABASE_NATIVE_MONGODB_PORT` if `37017` does not, `DATABASE_NATIVE_SQLSERVER_PORT` if `11433` does not; `OB_BIND` if people connect from other machines, which publishes the Gateway and SSH ports there too.
3. Add the second file:

   ```sh
   docker compose --env-file deploy/docker-compose/.env \
     -f deploy/docker-compose/docker-compose.yml \
     -f deploy/docker-compose/docker-compose.native-database.yml --profile database up -d --build --wait
   ```

A renewed certificate is read when `database-proxy` restarts, which closes the connections that are open.

## Kubernetes sessions (ADR-0238)

The `kubernetes` profile starts the Kubernetes Proxy, which opens a recorded shell in a pod from the web terminal of both consoles. It opens nothing until `KUBERNETES_ENABLED=true`, and it does not relay the Kubernetes API: `kubectl` does not go through it.

1. In `.env`: `KUBERNETES_ENABLED=true` and `WEB_SSH_TERMINAL_ENABLED=true`. The second one keeps its name from the SSH terminal, but it is the Gateway's switch for every web terminal: without it, no pod terminal opens. An installation from before the Redis secrets runs `init-redis.sh` first.
2. If the API server has a private address, name its network in `TARGET_ALLOWED_CIDRS` when the [address policy](../../docs/deployment/configuration.md) refuses it.
3. Start with the profile:

   ```sh
   docker compose --env-file deploy/docker-compose/.env \
     -f deploy/docker-compose/docker-compose.yml --profile kubernetes up -d --build --wait
   ```

4. Onboard a `kubernetes` account, with the authority of its cluster: see [privileged accounts](../../docs/administration/privileged-accounts.md). An installation from before this profile needs its certificate: the `pki` job issues it at this `up`.

The proxy opens no port on the host.

## Remote sites (ADR-0250)

Targets in networks this machine does not reach: an agent installed there comes here, and no port is opened on its side. One more service, `agent-control`, one more database, and **one port that the sites reach**.

1. Draw the password of its database, if this installation is older than the remote sites. It changes nothing else, and may run twice:

   ```sh
   deploy/docker-compose/init-remote-sites.sh
   ```
2. Say in `.env` where the sites reach this machine, and on which address to listen:

   ```sh
   AGENT_PUBLIC_ENDPOINT=agents.example.com:8443   # given to each agent: changed, each is enrolled again
   OB_AGENTS_BIND=0.0.0.0                          # 127.0.0.1 by default: no site reaches it
   ```
3. Start it, with the file and the profiles you already use:

   ```sh
   docker compose -f deploy/docker-compose/docker-compose.yml -f deploy/docker-compose/docker-compose.remote-sites.yml up -d --build --wait
   ```

Keep the second `-f` in every later command, `down` included: without it the proxies and the Vault refuse the accounts of a site. Open that port to the public addresses of your sites only, and let nothing terminate its TLS. Then give the right, declare the site and install its agent: [`docs/administration/remote-sites.md`](../../docs/administration/remote-sites.md).

## Monitored hosts (ADR-0251)

To know who enters your servers without OpenBastion: a Security Agent installed on each says it here. One more service, `host-telemetry`, one more database, and **one port that these hosts reach**.

1. Draw the password of its database, if this installation is older than it. It changes nothing else, and may run twice:

   ```sh
   deploy/docker-compose/init-monitored-hosts.sh
   ```
2. Say in `.env` where the hosts reach this machine, on which address to listen, and where OpenBastion comes from:

   ```sh
   HOST_AGENT_PUBLIC_ENDPOINT=hosts.example.com:8444   # given to each agent: changed, each is enrolled again
   OB_HOSTS_BIND=0.0.0.0                               # 127.0.0.1 by default: no host reaches it
   HOST_TELEMETRY_BASTION_ADDRESSES=10.0.0.2           # this machine, as your servers see it: without it, sessions with a password alert wrongly
   ```
3. Start it, with the file and the profiles you already use:

   ```sh
   docker compose -f deploy/docker-compose/docker-compose.yml -f deploy/docker-compose/docker-compose.monitored-hosts.yml up -d --build --wait
   ```

Keep the second `-f` in every later command, `down` included. Open that port to your hosts only, and let nothing terminate its TLS. Then give the rights, declare each host and install its agent: [`docs/administration/host-monitoring.md`](../../docs/administration/host-monitoring.md).

## Identity providers

To let people sign in with your company's OIDC, LDAP/AD or SAML provider, and to hear of departures over SCIM. The fields are in [`docs/administration/identity-providers.md`](../../docs/administration/identity-providers.md); a first trial with Entra ID or Okta, step by step, in [`identity-provider-trial.md`](../../docs/administration/identity-provider-trial.md).

1. In one directory of this host, outside the repository, put `providers.json` and every file it names: certificates, role maps, secrets. In `providers.json`, write their paths as the container sees them: `/etc/openbastion/identity/<name>`.
2. Only their owner may write them (`chmod 644`). A secret must also be readable by the container's user alone: `chown 65532 <file> && chmod 400 <file>`.
3. Say where the directory is in `.env`, as an absolute path, and start with the file:

   ```sh
   IDENTITY_PROVIDERS_DIR=/etc/openbastion/identity
   ```

   ```sh
   docker compose -f deploy/docker-compose/docker-compose.yml -f deploy/docker-compose/docker-compose.identity-providers.yml up -d --build --wait
   ```

Keep the second `-f` in every later command: **without it, the providers are gone at the next `up`**. After a change in the directory, `restart authentication`; an entry it refuses stops it, and its log names the entry.

## Internal addresses

The internal services open no port. Each listens on `/run/openbastion/<service>/internal.sock` (the Video Recorder's gRPC on `grpc.sock`), under the same mutual TLS as before, and a container sees only the sockets of the services whose `callers.go` admits it.

What still listens on a port: the Gateway (8080) and the SSH proxy (2222), published on `127.0.0.1`; Agent Control (8443), with the remote sites; and, on the internal network only and under TLS, PostgreSQL, Redis and, with `--profile recording`, SeaweedFS. PostgreSQL and Redis speak no TLS on a Unix socket.

To put a service back on a port, set `PORT` on it **and** `https://<service>:<port>` on each of its callers, in an override file. One without the other leaves it unreachable.

## What lives where

| Volume | Holds | Mounted in |
|---|---|---|
| `postgres` | the eight core service databases (plus those of the Video Recorder and of Agent Control, when they are on) | `postgres` |
| `pki-ca` | the internal authority **and its key** | the `pki` job only |
| `pki` | each service's certificate and key, one directory each | each service: **its own directory only**, read-only |
| `sockets` | the Unix socket of each internal service, one directory each (ADR-0235) | each service: its own directory; its callers: that directory, read-only |
| `anchors` | the anchors of the audit chain (ADR-0028) | `audit-service` |
| `archives` | the audit archives (ADR-0032), when retention is on | `audit-service` |
| `seaweedfs-data` | encrypted Video Recorder objects (with `--profile recording`) | `seaweedfs` |
| `seaweedfs-config` | generated S3 identities (with `--profile recording`) | `seaweedfs-config`, `seaweedfs` |
| `redis-acl` | the restricted `openbastion` Redis ACL identity (password only, no attach data) | `redis` (read-only) |

The `pki` job runs at every `up`: it keeps the authority and renews the services'
certificates (`OB_CERT_TTL`, 720 h by default) — run `up` again before they expire. PostgreSQL
picks up its renewed certificate without a restart (ADR-0189). Redis reads its server certificate
at process startup; after its certificate is renewed, recreate `redis`. The Gateway reloads its
client certificate on the next TLS handshake. Redis is ephemeral, so that restart closes browser
terminal relays and requires a fresh attach.

## Video recordings

The default stack does not enable video storage. The separate profile requires an external
Transit endpoint and an operator-provided token/CA; it uses the pinned SeaweedFS over HTTPS with
client-certificate verification and stores object data in the persistent `seaweedfs-data`
volume. Video segments are encrypted by the Recorder before they reach S3.

1. Put these values in `deploy/docker-compose/.env`: `VIDEO_RECORDER_TRANSIT_ADDR` (HTTPS),
   `VIDEO_RECORDER_TRANSIT_KEY`, `VIDEO_RECORDER_TRANSIT_TOKEN_FILE` (host path) and
   `VIDEO_RECORDER_TRANSIT_CA_FILE` (host path). The token file must be owned by UID 65532 and
   mode `0400`; the CA file must be readable by the service.
2. On installations created before video recording was added, generate a separate, mode-0600
   credentials file without changing the existing `.env`:

   ```sh
   deploy/docker-compose/init-recording.sh
   ```

   Fresh installations already have these credentials in `.env` from `init.sh`; do not create a
   second credentials file for them. For an older installation, pass both files to Compose.
   PostgreSQL itself creates or updates the API Gateway and Video Recorder roles/databases on an
   existing volume, at its start, through its local socket (`postgres-start.sh`), without changing
   other service databases; it reports healthy only once that is done. No other container receives
   `PG_SUPERUSER_PASSWORD` (ADR-0188).
3. Ensure the Transit policy allows encrypt/decrypt with that key, then start. For an older
   installation, include both env files:

   ```sh
   docker compose --env-file deploy/docker-compose/.env \
     --env-file deploy/docker-compose/.env.recording \
     -f deploy/docker-compose/docker-compose.yml --profile recording up -d --build --wait
   ```

   For a fresh installation, use the standard command with no `--env-file` options.

`init.sh` creates separate S3 credentials for the Video Recorder and the one-shot
`recording-provisioner`. On older installations, rerun `init-recording.sh`: it adds only missing
credentials to `.env.recording`, preserves existing values and leaves `.env` untouched. The
The Video Recorder can read/write objects and inspect retention metadata, but cannot change bucket
retention, delete buckets or bypass Governance. Its object-write grant can issue S3 delete requests,
but COMPLIANCE retention makes version-specific deletion fail until expiry; a key-only DELETE may
create a delete marker, while the protected versions remain retrievable. The provisioner can inspect
and set only the bucket's Object Lock configuration; it has no object read/write, delete,
bucket-delete or bypass permission.

SeaweedFS creates a new bucket with Object Lock enabled from its first creation. Its startup script
checks the Filer path before creating a bucket because repeating `s3.bucket.create` on an existing
SeaweedFS bucket can replace its metadata and remove versioning/Object Lock. Existing buckets are
never silently upgraded: the SeaweedFS startup guard and Recorder readiness fail closed if Object
Lock or versioning is absent; the provisioner refuses an absent Object Lock configuration or a
default-retention mismatch with `VIDEO_RECORDING_RETENTION_DAYS` (365 days by default).
Such installations require an explicit migration plan; do not delete the old bucket or assume its
historical objects have WORM protection. The Recorder refuses to start until the provisioner has
verified Object Lock, versioning and the exact COMPLIANCE default retention. The production Compose
profile does not fall back to a local KEK. Back up `seaweedfs-data` together with the Video Recorder
PostgreSQL metadata and retain the Transit key independently.

**Capacity.** SeaweedFS is started with `-volume.max=1000`: 1000 volumes of 30 GiB each, so at most
30,000 GiB. An empty volume takes almost nothing, so this works on a small disk too. Do not set it back
to `0`: SeaweedFS then counts one volume per 30 GB of free space, and under some 90 GB its own journal
takes them all within about a minute. No recording can be written after that, and no screen session
opens. Do not set it below the number of volumes already there either: they stay readable and writable,
but no new one is made.

The real limit is the disk. SeaweedFS stops writing when about 1 % of it is free, but only checks that from
time to time: a burst of writes can fill it. Recordings cannot be deleted before their retention ends. Watch the free space of the disk that holds `seaweedfs-data`; by
default PostgreSQL is on the same one.

The opt-in integration test exercises the real S3 permissions and Object Lock behavior against a
pre-provisioned disposable bucket:

```sh
S3_WORM_TEST_ENDPOINT=http://127.0.0.1:8333 \
S3_WORM_TEST_BUCKET=openbastion-recordings \
S3_WORM_TEST_PROVISIONER_ACCESS_KEY=... \
S3_WORM_TEST_PROVISIONER_SECRET_KEY=... \
S3_WORM_TEST_RECORDER_ACCESS_KEY=... \
S3_WORM_TEST_RECORDER_SECRET_KEY=... \
S3_WORM_TEST_RETENTION_DAYS=365 \
go test ./services/recording-audit/video-recorder/internal/infrastructure \
  -run '^TestSeaweedFSWORMComplianceIntegration$' -count=1
```

It checks that the provisioner cannot access objects, the Recorder cannot change retention or
delete buckets, COMPLIANCE retention is applied to new versions, version-specific deletion and
bypass are rejected, overwrites preserve earlier versions, and a key-only delete marker does not
destroy the retained versions.

For a fully disposable local run, use `deploy/docker-compose/test-video-recorder-worm.sh` from the
repository root. It starts the SeaweedFS image `docker-compose.yml` pins with separate temporary provisioner and
Recorder identities, creates a versioned Object-Lock bucket, runs both the S3 permission test and
the SIGKILL/recovery test, then removes the container and its temporary data. Set
`TEST_DATABASE_URL` to an isolated PostgreSQL 16 test database; the Video Recorder test setup
applies its migrations automatically. `VIDEO_RECORDING_RETENTION_DAYS` defaults to 365. The script does not use or modify the production
Compose volumes or credentials.

A read-only inventory of every recording object version can be generated with the Video Recorder
binary (run it with the same database, S3 and mTLS environment as the service):

```sh
docker compose --profile recording exec -T video-recorder \
  video-recorder inventory-orphans --grace-period 24h --max-versions 100000
```

The command checks the exact `(object_key, s3_version_id)` pair in PostgreSQL, reports old and
recent unreferenced object versions separately, lists delete markers in their own section, and
separates legacy rows that have no persisted `VersionId` (their exact object version cannot be
proven). Those legacy keys are never classified as orphan candidates. The command refuses to emit a report
if S3 pagination, PostgreSQL lookup, WORM readiness, or the configured inventory limit fails. It is
strictly read-only: it does not delete versions, markers, or change retention. The grace period is
a review threshold, not authorization to delete; `review_after_grace` is not a deletion decision.
COMPLIANCE-locked versions remain undeletable until their retention expires.

The crash-window integration test sends SIGKILL to a child process immediately after a real S3 PUT
and before the PostgreSQL segment append, then verifies that the exact retained version is discoverable
by the inventory. It is opt-in and requires PostgreSQL 16 plus the disposable SeaweedFS WORM
bucket and both identities: set `TEST_DATABASE_URL` and the `S3_WORM_TEST_*` variables shown
above, then run:

```sh
go test ./services/recording-audit/video-recorder/internal/application \
  -run '^TestCrashAfterS3PutBeforePostgresAppendLeavesDiscoverableVersion$' -count=1
```

This proves orphan detection after a real process exit, not automatic recovery. The command does not
reattach or delete the object.

## Browser SSH terminal, Shadow observation and takeover (ADR-0201 / ADR-0215 / ADR-0205 / ADR-0206)

The Compose stack includes a dedicated Redis service for shared Gateway attachment state.
It is reachable only on the internal network, accepts TLS 1.3 with a client certificate, and
uses separate generated ACL identities and key namespaces for the SSH terminal, Shadow observation and
the takeover. Each has its own AES-256-GCM key, ACL password, username and namespace.
The Shadow store keeps only token digests and AES-GCM-sealed Proxy capabilities; Lua scripts make
one-shot consumption and active-observer exclusion atomic across Gateway replicas.
The ACL file is generated by a one-shot job, owned by `root:redis` and read-only to the Redis
process. The Redis process has a bounded memory budget, `noeviction`, no published port, and no RDB/AOF
persistence. Redis restart or loss clears pending tickets, slots and leases; users must request a new connection
and one-use attach ticket (the opaque cookie alone is not authorization). Do not reuse this instance
for cache, application data or unrelated workloads.

Fresh installations receive independent `SSH_TERMINAL_REDIS_*`, `SHADOW_ATTACH_REDIS_*`,
`TAKEOVER_ATTACH_REDIS_*` and `SCREEN_ATTACH_REDIS_*` secrets from `init.sh`. Existing installations must add only missing secrets without rotating
existing keys:

```sh
deploy/docker-compose/init-redis.sh
```

The browser SSH terminal, SFTP explorer and Shadow observation remain disabled by default.
Enable Shadow explicitly with `WEB_SHADOW_ATTACH_STORE=redis`; this activates only the Gateway's
shared one-shot ticket store, not the per-account Vault policy. RDP/VNC observation still requires
an enabled account policy, authorization, step-up MFA and requester consent. The in-memory Shadow
store is test/development only. The SSH terminal and SFTP explorer are independent opt-ins; SFTP
cannot be enabled without the terminal. Set these in
`deploy/docker-compose/.env` and recreate the stack:

```sh
WEB_SSH_TERMINAL_ENABLED=true
WEB_SSH_SFTP_ENABLED=true
SSH_WEB_SFTP_ENABLED=true
VITE_OPENBASTION_WEB_TERMINAL=true
VITE_OPENBASTION_WEB_SFTP=true
```

```sh
SOURCE_REVISION=$(git rev-parse HEAD) docker compose \
  -f deploy/docker-compose/docker-compose.yml up -d --build --wait
```

The takeover, an administrator typing in someone else's RDP or VNC session, is off as well. Two
settings turn it on, plus the second factor it requires: see
[`docs/administration/session-takeover.md`](../../docs/administration/session-takeover.md). An
installation without `TAKEOVER_ATTACH_REDIS_*` secrets keeps starting as long as it stays off.

The Gateway uses its own `api-gateway` client certificate; Redis presents the separate `redis`
server identity. `redis-acl.sh` creates the dedicated ACL file at startup. The API Gateway fails
closed if Redis, TLS verification, the ACL/script preflight or the shared store is unavailable;
there is no production fallback to an in-memory registry. The single Redis instance in this
single-host Compose profile is not HA; production multi-node deployments must use a highly
available Redis endpoint with the same TLS, ACL, namespace and no-fallback guarantees.

## Settings

| Variable | Default | |
|---|---|---|
| `INSTALLATION_NAME` | unset | the client this installation serves; written in each database, which then refuses the services of another ([several clients](../../docs/deployment/several-clients.md)) |
| `OB_TRUST_DOMAIN` | `openbastion.local` | trust domain of the internal certificates; one per installation |
| `OB_BIND` | `127.0.0.1` | address the two ports are published on |
| `OB_GATEWAY_PORT` | `8080` | public API |
| `OB_SSH_PORT` | `2222` | SSH proxy |
| `TRUSTED_PROXY_CIDRS` | unset | The reverse proxies in front of the Gateway, as it sees them, or `none` if there is none ([client address](../../docs/deployment/configuration.md)). Unset, no policy limited to a network opens anything (ADR-0236). Before writing `none`, check that Docker does not rewrite the source address of the published port: every client would then have the address of the bridge |
| `AGENT_PUBLIC_ENDPOINT`, `OB_AGENTS_BIND`, `OB_AGENTS_PORT` | required, `127.0.0.1`, `8443` | [remote sites](#remote-sites-adr-0250): what the agents call, and where it listens |
| `HOST_AGENT_PUBLIC_ENDPOINT`, `OB_HOSTS_BIND`, `OB_HOSTS_PORT` | required, `127.0.0.1`, `8444` | [monitored hosts](#monitored-hosts-adr-0251): what their agents call, and where it listens |
| `HOST_TELEMETRY_BASTION_ADDRESSES`, `HOST_TELEMETRY_RETENTION_DAYS` | unset, `30` | with them: [the addresses OpenBastion comes from, and the days kept](../../docs/deployment/configuration.md) |
| `IDENTITY_PROVIDERS_DIR` | required | with `docker-compose.identity-providers.yml`: [the directory of `providers.json`](#identity-providers) |
| `OB_CERT_TTL` | `720h` | lifetime of the services' certificates |
| `AUDIT_ARCHIVE_DIR`, `AUDIT_RETENTION_MONTHS` | off | audit retention (ADR-0032): `/var/lib/openbastion/archives` and a number of months |
| `WEB_SSH_TERMINAL_ENABLED` | `false` | enable the browser terminals, SSH and Kubernetes, after Redis secrets are initialized |
| `KUBERNETES_ENABLED` | `false` | let the Kubernetes Proxy (profile `kubernetes`) open sessions; anything but `true` or `false` stops it at startup |
| `KUBERNETES_MAX_SESSIONS` | `100` | shells open at once on this proxy, 1 to 1000 |
| `WEB_SSH_SFTP_ENABLED` | `false` | enable the browser SFTP route in Gateway; requires `WEB_SSH_TERMINAL_ENABLED=true` |
| `SSH_WEB_SFTP_ENABLED` | `false` | enable the private SFTP subsystem in SSH Proxy; per-account direction grants remain required |
| `SSH_WEB_SFTP_MAX_BYTES_PER_SECOND` | `1048576` | maximum transfer throughput per SFTP direction, bounded by the proxy |
| `VITE_OPENBASTION_WEB_TERMINAL` | `false` | expose the browser SSH terminal in the User Portal build |
| `VITE_OPENBASTION_WEB_SFTP` | `false` | expose the browser SFTP explorer in the User Portal build |
| `SSH_TERMINAL_REDIS_NAMESPACE` | `openbastion:gateway:ssh-terminal` | SSH terminal Redis key/channel namespace |
| `SSH_TERMINAL_REDIS_PASSWORD`, `SSH_TERMINAL_REDIS_ENCRYPTION_KEY` | generated by `init.sh` / `init-redis.sh` | SSH-only Redis ACL password and AES-256-GCM sealing key |
| `WEB_SHADOW_ATTACH_STORE` | `disabled` | Enable shared Shadow ticket state only with `redis`; `memory` is test/development only |
| `SHADOW_ATTACH_REDIS_USERNAME` | `openbastion-shadow` | Dedicated Shadow Redis ACL identity |
| `SHADOW_ATTACH_REDIS_NAMESPACE` | `openbastion:gateway:shadow-attach` | Shadow-only Redis key namespace, distinct from SSH terminal |
| `SHADOW_ATTACH_REDIS_PASSWORD`, `SHADOW_ATTACH_REDIS_ENCRYPTION_KEY` | generated by `init.sh` / `init-redis.sh` | Shadow-only Redis ACL password and AES-256-GCM sealing key |
| `RDP_ENABLED` | `true` | RDP sessions (ADR-0088), with `--profile rdp-vnc`: `false` shuts them at the Broker and at the screen proxy; anything other than `true` or `false` stops both services |
| `DATABASE_ENGINES`, `DATABASE_TARGET_CA_FILE` | `postgresql`, none | with `--profile database`: the engines served, `postgresql`, `mysql` (MySQL and MariaDB), `redis` (Redis and Valkey), `mongodb` and `sqlserver` (empty: none), and the CA certificates of the database servers |
| `DATABASE_NATIVE_HOST`, `DATABASE_NATIVE_PORT`, `DATABASE_NATIVE_MYSQL_PORT`, `DATABASE_NATIVE_REDIS_PORT`, `DATABASE_NATIVE_MONGODB_PORT`, `DATABASE_NATIVE_SQLSERVER_PORT`, `DATABASE_NATIVE_CERT_FILE`, `DATABASE_NATIVE_KEY_FILE` | none, `15432`, `13306`, `16379`, `37017`, `11433`, none, none | with `docker-compose.native-database.yml`: the name and ports of native clients, and the certificate they check |
| `SESSION_TAKEOVER_ENABLED` | `false` | Takeover of an RDP or VNC session (ADR-0206): the Broker, the screen proxy and, at build time (`--build`), both interfaces |
| `WEB_TAKEOVER_ATTACH_STORE` | `disabled` | `redis` with the previous one; without its secrets the Gateway refuses to start |
| `TAKEOVER_ATTACH_REDIS_USERNAME`, `TAKEOVER_ATTACH_REDIS_NAMESPACE` | `openbastion-takeover`, `openbastion:gateway:takeover-attach` | Takeover-only Redis ACL identity and key namespace |
| `TAKEOVER_ATTACH_REDIS_PASSWORD`, `TAKEOVER_ATTACH_REDIS_ENCRYPTION_KEY` | generated by `init.sh` / `init-redis.sh` | Takeover-only Redis ACL password and AES-256-GCM sealing key |
| `PROXY_DRAIN_SECONDS` | `0` | How long a proxy that is stopped lets the open sessions finish, 0 to 3600 seconds; it takes no new one meanwhile. `0` cuts them at once (ADR-0241) |
| `PROXY_STOP_GRACE_PERIOD` | `30s` | When Docker kills a proxy that has not left: at least 30 s more than `PROXY_DRAIN_SECONDS`, `330s` for `300` |
| `WEB_SCREEN_ATTACH_STORE` | `memory` | Where the openings of screens and database workbenches are kept: `memory` for the one Gateway of this stack, `redis` when several share them (ADR-0241) |
| `SCREEN_ATTACH_REDIS_USERNAME`, `SCREEN_ATTACH_REDIS_NAMESPACE` | `openbastion-screen`, `openbastion:gateway:screen-attach` | Screens-only Redis ACL identity and key namespace |
| `SCREEN_ATTACH_REDIS_PASSWORD`, `SCREEN_ATTACH_REDIS_ENCRYPTION_KEY` | generated by `init.sh` / `init-redis.sh` | Screens-only Redis ACL password and AES-256-GCM sealing key |
| `MFA_REQUIRED_ROLES`, `MFA_SECRET_KEY_HEX` | off | Roles that need a second factor, and the key sealing the TOTP secrets; set both ([second factor](../../docs/administration/second-factor.md)). Observation and takeover are refused without one |
| `MFA_PHISHING_RESISTANT_ROLES`, `WEBAUTHN_RP_ID`, `WEBAUTHN_ORIGINS` | off | Security keys (ADR-0065) |
| `VIDEO_RECORDER_TRANSIT_ADDR`, `VIDEO_RECORDER_TRANSIT_KEY`, `VIDEO_RECORDER_TRANSIT_TOKEN_FILE`, `VIDEO_RECORDER_TRANSIT_CA_FILE` | required with `--profile recording` | Transit wrapping key and credentials for the Video Recorder (ADR-0070) |

## Limits

- PostgreSQL takes TLS 1.3 only from the network (`postgres/pg_hba.conf`), under the certificate
  the internal authority issues to `postgres`; each service verifies it by name
  (`sslmode=verify-full`, ADR-0189). The services still prove their role by password, not by a
  client certificate. `postgres-start.sh` reloads PostgreSQL (`SIGHUP`) within two minutes of the
  `pki` job renewing its certificate.
- Base images are pinned by digest (ADR-0051), which means they are not updated by themselves: to
  update one, read its new index digest (`docker buildx imagetools inspect <name>:<tag>`), replace it
  in the `Dockerfile` or here, build, and run `make test-compose`. `test/integration/images_test.go`
  refuses an image pulled without a digest. The build images use Go 1.27.5, the version of the CI (ADR-0052).
- One instance of each service.

## Test

`COMPOSE_TEST=1 go test -run TestCompose ./test/integration/` builds and starts this stack and
goes through the whole journey on the published ports (`test/integration/compose_test.go`).


## Budget PostgreSQL (ADR-0135)

Les huit services PostgreSQL (dont le Workflow Service) conservent les plafonds par défaut `DB_POOL_MAX_OPEN_CONNS=10` et `DB_POOL_MAX_IDLE_CONNS=10`. Chaque service possède ses variables hôte propres (par exemple `AUTHENTICATION_DB_POOL_MAX_OPEN_CONNS` et `AUTHENTICATION_DB_POOL_MAX_IDLE_CONNS`) ; elles sont injectées dans le conteneur sous les noms communs `DB_POOL_MAX_OPEN_CONNS` et `DB_POOL_MAX_IDLE_CONNS`. Pour un pool `max_open` inférieur à 10, abaissez aussi `max_idle`.

Le fichier `deploy/postgresql/capacity.yaml` est l'exemple de budget pour le cluster PostgreSQL partagé par ces bases. Ajustez `max_instances` à l'échelle et aux réplicas temporaires réels, et `max_open_per_instance` aux overrides de pool. Vérifiez avant démarrage avec `make db-pool-budget-check`. La réserve de 20 dans l'exemple est illustrative, pas une valeur par défaut de PostgreSQL.
