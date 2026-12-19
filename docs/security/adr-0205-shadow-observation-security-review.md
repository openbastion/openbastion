# ADR-0205 — Shadow observation security review

**Status:** implementation evidence for PR #514  
**Scope:** RDP/VNC read-only observation of an already active, recorded session  
**Review boundary:** code and regression tests in this repository; this document is not a penetration-test certification or a production security attestation.

## Security properties reviewed

### Session metadata integrity

`Session.ShadowRequestID` and `Session.ShadowStateDigest` extend the ADR-0116 canonical session metadata. The digest is SHA-256 over the canonical Shadow request and cumulative-budget projection. Both fields are covered by the session HMAC when populated; the empty optional tail preserves verification of legacy session rows.

Relevant regression coverage:

- `TestShadowStateDigest_BindsEveryAuthorizationRelevantField`
- `TestShadowStateDigestMatchesPostgresTimestampPrecision`
- `TestMetadata_EveryProtectedFieldIsCovered` and `TestMetadata_OnlyAnAttestedRowIsUsed`
- `TestPostgresShadowStore_TamperedProjectionFailsClosed`
- `TestPostgresShadowStore_TamperedBudgetFailsClosed`

### State transitions, budget and audit obligations

Shadow request and budget transitions are serialized with the session row. The cumulative observation budget is persisted across requests and reconnects. A state transition is not acknowledged to its caller until the corresponding signed Audit Service attestation has been accepted. Reads fail closed when the independently verified audit head, the locked session snapshot, or the signed projection disagree.

Relevant regression coverage:

- `TestShadowBudget_ReservationAndConsumptionNeverExceedOneHour`
- `TestShadowBudget_ExpiredUnattachedTicketReleasesReservation`
- `TestPostgresShadowStore_LifecycleAndCumulativeBudgetAreBoundToSessionMAC`
- `TestPostgresShadowStore_ConcurrentRequestsAndReservationsAreSerialized`
- `TestPostgresShadowAuditOutbox_EndAndAuditObligationCommitAtomically`
- `TestPostgresShadowAuditOutbox_ClaimedEventIsRecoveredAfterBrokerRestart` — PostgreSQL-backed crash window after claim: the next Broker Store adapter reclaims the same event only after lease expiry, with a new fencing token and incremented attempt count.
- `TestMetadataHead_AnAlteredHeadIsRefused`
- `TestPostgresMetadataHeads_TheEventAndTheHeadTogether`
- `TestPostgresMetadataHeads_AHeadThatMovedWritesNothing`

### Renewable Proxy lease and partition safety

Each active observation has an opaque 256-bit `lease_id` persisted in `session_shadow_requests` and included in the signed Shadow projection. The Session Broker renews the deterministic Proxy owner every five seconds; the Proxy enforces a 15-second monotonic local lease and preserves the immutable absolute `ObservationExpiresAt` fixed at establishment. A heartbeat is accepted only for the exact `{session_id, request_id, lease_id}` while an observer WebSocket is attached. It cannot create a missing lease, revive a revoked lease, or extend the original business deadline.

When both Broker replicas are unavailable, the Proxy closes only the observer WebSocket at lease expiry and emits `lease_expired`; the primary TigerVNC screen and its target connection remain active. The Broker callback is retried with a bounded timeout. If the callback cannot be delivered during the partition, the actor can reconcile/revoke after recovery and the normal durable deadline reconciler remains the fallback. Legacy active observations without a lease are explicitly revoked on the first new Broker renewal pass rather than being left attached without a local expiry.

Relevant regression coverage:

- `TestShadowObserverHubLeaseExpiresAndClosesOnlyObserver`
- `TestShadowObserverHubRenewalExtendsLeaseButNeverPastBusinessDeadline`
- `TestShadowObserverHubRenewalCannotResurrectRevokedLease`
- `TestShadowObserverHubRenewalRacingRevocationCannotRearmLease`
- `TestShadowService_RenewsOnlyPersistedActiveLeaseAndKeepsBusinessDeadline`
- `TestShadowService_RenewalTransportFailureDoesNotBecomeSuccess`
- `TestProxyPool_ShadowAttachAndRevokeUseSameDeterministicOwnerAcrossBrokerReplicas`
- `TestPostgresShadowStore_LifecycleAndCumulativeBudgetAreBoundToSessionMAC` (active lease rediscovery through a new Store adapter)

### Recorder-before-observer ordering

The graphical relay records each frame and waits for the matching durable Video Recorder acknowledgement before delivering the frame to the primary screen sink. Shadow fan-out wraps that same sink: a failed primary send does not publish frame content to observers. If recording is lost, the observer receives only the terminal `recording_lost` marker and the subscription closes.

Relevant regression coverage:

- `TestServeScreen_AmbiguousRecorderAcknowledgementNeverReachesOperator`
- `TestShadowFanoutNeverPublishesUnacknowledgedFrameAndPropagatesRecordingLoss`
- `TestShadowScreenStreamsOnlyExistingFramesAndRejectsClientInput`

### Explicit revocation queue semantics

An explicit requester or authorized third-party revoke is an immediate confidentiality boundary at the Proxy. Before publishing the terminal `shadow_revoked` marker, the Proxy drains the observer's bounded outbound frame queue; a frame that was queued but not yet delivered cannot cross the revocation boundary. The owner screen and target transport are not touched.

Relevant regression coverage:

- `TestShadowObserverHubRejectsDuplicateAndClosesOnRevokeOrEnd` — queues a frame before revoke and asserts the next observer message is the terminal marker.
- `TestEstablishAndRevokeShadowAttachmentUseOneUseProxyOnlyTicket` — exercises the same queue-drain invariant through the mTLS HTTP adapter and verifies idempotent revoke.

### Cross-replica attachment capability

The browser-facing cookie and app ticket are distinct from the private Proxy capability. Gateway replicas store only token digests and an AES-256-GCM sealed Proxy capability in an isolated Redis namespace. Atomic Redis scripts enforce one-shot consumption, active-attachment ownership and rate limiting across replicas. The cross-replica HTTP/WebSocket regression uses two Gateway instances with independent Redis clients/stores; one issues the browser capability and the other consumes it and dials the Proxy. Reuse on the first replica is rejected.

Relevant regression coverage:

- `TestShadowAttachRedisStoreCrossReplicaOneShotAndRevocation`
- `TestShadowAttachRedisStoreConcurrentConsumptionIsAtomic`
- `TestShadowAttachRedisStoreUnavailableFailsClosedAcrossReplicas`
- `TestGatewayShadowAttachRedisCrossReplicaWebSocket`

## Failure-injection matrix

The regression suite exercises the dependency failures below at the narrowest layer that can deterministically assert the security invariant. These tests are complementary: a package-level fault-injection test is not represented as a full distributed chaos test.

| Failure injected | Required behavior | Regression evidence | Test boundary |
|---|---|---|---|
| Audit unavailable while requesting Shadow | Do not persist a request or issue an observation capability; return unavailable. | `TestShadowService_AuditFailureIsFailClosed` | Session Broker application |
| Audit unavailable after the Proxy has armed an attachment | Revoke the just-created Proxy capability and release the reserved observation budget; do not activate Shadow. | `TestShadowService_StartObservationAuditFailureRevokesProxyAndReleasesBudget` | Session Broker application |
| Audit unavailable during explicit end/revoke | Do not claim a successful terminal transition without the required audit obligation. | `TestShadowService_EndByActorFailsClosedOnAuditOrProxyPartition` | Session Broker application |
| Broker stops after claiming a terminal audit obligation | Keep the event durable; after the claim lease expires, a restarted Broker reclaims the same event with a new fencing token. | `TestPostgresShadowAuditOutbox_ClaimedEventIsRecoveredAfterBrokerRestart` | PostgreSQL-backed repository test modeling process restart; not a multi-process chaos test |
| Recorder acknowledgement lost or primary screen delivery fails | Never fan out an unacknowledged frame; publish only the `recording_lost` terminal marker, then close the observer stream. | `TestShadowFanoutNeverPublishesUnacknowledgedFrameAndPropagatesRecordingLoss` | RDP/VNC Proxy interface |
| Video Recorder process is terminated during a live graphical session | The Proxy emits `recording_lost`, closes the screen and target instead of forwarding an unrecorded frame; new sessions are refused while the Recorder is down; after process restart against the same PostgreSQL, object store and KEK, a new session records and replays the acknowledged frame. | `TestScreenFlow_VNCFromThePublicAPIToTheTargetAndBack_AcrossRealProcesses`, subtest `Video Recorder process loss is fail-closed and process restart restores recording` | Process-level integration with real Video Recorder, RDP/VNC Proxy, Gateway and target; PostgreSQL-backed recording metadata |
| Explicit requester/third-party revoke while frames are queued | Drain the bounded observer queue before the terminal marker; no queued frame is emitted after the revoke boundary; owner session remains independent. | `TestShadowObserverHubRejectsDuplicateAndClosesOnRevokeOrEnd`; `TestEstablishAndRevokeShadowAttachmentUseOneUseProxyOnlyTicket` | Proxy hub unit and HTTP adapter tests, both race-enabled |
| Audit Service process restart | The signed chain and external anchor remain verifiable after the Audit Service process is stopped and restarted with the same database, chain key and anchor file. | `TestPostgresFlow_OldMonthsAreArchivedOutOfTheDatabase_AndArchivedInjectionsSurviveRestart` | Process-level PostgreSQL integration; real Audit Service binary |
| Proxy owner partition during establish/revoke | Do not fail over the session to a non-owner Proxy; keep the operation unconfirmed until the deterministic owner is reachable. | `TestProxyPool_ShadowAttachmentFailsClosedOnDeterministicOwnerPartitionAcrossBrokerReplicas`; `TestShadowService_RevocationDuringProxyPartitionRemainsPendingUntilRetry` | Broker proxy pool and application |
| Redis unavailable across Gateway replicas | Registration, one-shot consumption, release and rate-limit checks fail closed; no in-memory fallback is accepted. | `TestShadowAttachRedisStoreUnavailableFailsClosedAcrossReplicas` | Gateway Redis store integration |
| Redis-backed cross-replica attachment | A capability issued by one Gateway store is consumed once by another; replay/reuse is rejected. | `TestGatewayShadowAttachRedisCrossReplicaWebSocket`; `TestShadowAttachRedisStoreMutualTLSLifecycle` | CI integration with independent stores and Redis TLS/mTLS |
| Real VNC target during Shadow observation | Reuse the one existing TigerVNC target connection; deliver refreshed frames; reject observer input; preserve requester input and session ownership. | `TestScreenFlow_VNCFromThePublicAPIToTheTargetAndBack_AcrossRealProcesses`, subtest `ADR-0205 Shadow reuses the real TigerVNC connection and cannot send input` | PostgreSQL CI job with real TigerVNC and independent X11 input oracle |
| Both Broker replicas partition while a real TigerVNC observer is attached | After a healthy renewal beyond 15 seconds, stop both Brokers; Proxy emits `shadow_lease_expired` and closes only the observer; owner input still reaches X11; Brokers resume and requester revocation is reconciled. | `TestScreenFlow_VNCFromThePublicAPIToTheTargetAndBack_AcrossRealProcesses`, subtest `ADR-0205 Shadow reuses the real TigerVNC connection and cannot send input` | PostgreSQL CI job with real TigerVNC, two Brokers, two Gateways and two RDP/VNC Proxies; compiled locally, execution gated on `TEST_DATABASE_URL` and `OPENBASTION_VNC_TARGET` |
| Requester revokes a real VNC Shadow attachment from another Gateway replica | A requester authenticated through Gateway/Broker A revokes an observation attached through Gateway/Broker B; the observer WebSocket closes, the TigerVNC target connection remains singular, and requester input continues. | `TestScreenFlow_VNCFromThePublicAPIToTheTargetAndBack_AcrossRealProcesses`, subtest `ADR-0205 Shadow reuses the real TigerVNC connection and cannot send input` (second observation / cross-replica requester revoke) | PostgreSQL CI job with real TigerVNC, independent X11 input oracle, two Gateways, two Brokers and two RDP/VNC Proxies |

The Redis outage unit/integration test and the real Redis TLS/mTLS workflow are distinct evidence. The latter proves the configured Redis transport and cross-replica lifecycle; it must not be inferred from a local run that lacks the CI-provided Redis credentials. Likewise, the real TigerVNC subtest is only considered exercised when the dedicated CI job sets `OPENBASTION_VNC_REQUIRED=1` and supplies `OPENBASTION_VNC_TARGET`.

## Validation performed

The following focused race-enabled test command passed on the reviewed PR head before this evidence note was added:

```sh
GOWORK=$PWD/go.work go test -race \
  ./services/access/session-broker/internal/domain \
  ./services/access/session-broker/internal/application \
  ./services/access/session-broker/internal/infrastructure \
  ./services/recording-audit/audit-service/internal/application \
  ./services/recording-audit/audit-service/internal/infrastructure \
  -count=1 -timeout=240s
```

The real-process VNC flow additionally covers the Video Recorder crash/restart lifecycle: a running session is terminated with `recording_lost` after the recorder process disappears, a new connection is refused before contacting the target while the recorder is down, and a restarted recorder accepts a new session whose acknowledged frame is available from the durable replay endpoint. This is a process-level assertion, not a mock recorder failure.

The Audit Service process restart and post-restart chain verification are covered by `TestPostgresFlow_OldMonthsAreArchivedOutOfTheDatabase_AndArchivedInjectionsSurviveRestart`, which runs the real binary against PostgreSQL and the external anchor file.

The explicit-revocation queue-drain correction was reviewed and validated with:

```sh
go test -race ./services/proxy/rdp-vnc-proxy/internal/infrastructure ./services/proxy/rdp-vnc-proxy/internal/interfaces -count=1
go vet ./services/proxy/rdp-vnc-proxy/internal/infrastructure ./services/proxy/rdp-vnc-proxy/internal/interfaces
```

Both commands passed after adding queued-frame regression coverage at the hub and HTTP adapter boundaries.

The following proxy and Gateway package tests also passed with `-race`:

```sh
GOWORK=$PWD/go.work go test -race \
  ./pkg/proxycore \
  ./services/proxy/rdp-vnc-proxy/internal/interfaces \
  ./services/access/api-gateway/internal/interfaces \
  -count=1 -timeout=240s
```

The real Redis/mTLS cross-replica test is environment-gated by `SHADOW_ATTACH_REDIS_ADDR`; it is wired into the dedicated integration workflow that provisions ephemeral mTLS Redis credentials. A local run without that environment skips the real Redis test and does not count as evidence that the Redis integration passed. The new TigerVNC lease-renewal/partition scenario is likewise gated by `TEST_DATABASE_URL` and `OPENBASTION_VNC_TARGET`; local compilation or a skip is not represented as a successful E2E execution.

A consolidated race-enabled regression run was also executed locally on implementation head `04acb66b` while preparing this update; every listed package passed:

```sh
GOWORK=$PWD/go.work go test -race \
  ./services/access/session-broker/internal/domain \
  ./services/access/session-broker/internal/application \
  ./services/access/session-broker/internal/infrastructure \
  ./services/access/api-gateway/internal/infrastructure \
  ./services/access/api-gateway/internal/interfaces \
  ./services/proxy/rdp-vnc-proxy/internal/interfaces \
  ./services/proxy/rdp-vnc-proxy/internal/infrastructure \
  ./services/recording-audit/video-recorder/internal/application \
  -count=1 -timeout=300s
```

## Residual limitations

- This review does not replace external penetration testing or an independent cryptographic design review.
- The Redis/mTLS end-to-end assertion must pass in CI; a local skip is not a pass.
- Shadow remains limited to RDP/VNC. SSH observation is outside ADR-0205 scope.
- A recorder failure terminates the graphical session under the existing recording-required policy; Shadow does not attempt best-effort delivery or resume unrecorded frames.
