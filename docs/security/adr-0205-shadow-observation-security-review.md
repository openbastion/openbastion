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
- `TestMetadataHead_AnAlteredHeadIsRefused`
- `TestPostgresMetadataHeads_TheEventAndTheHeadTogether`
- `TestPostgresMetadataHeads_AHeadThatMovedWritesNothing`

### Recorder-before-observer ordering

The graphical relay records each frame and waits for the matching durable Video Recorder acknowledgement before delivering the frame to the primary screen sink. Shadow fan-out wraps that same sink: a failed primary send does not publish frame content to observers. If recording is lost, the observer receives only the terminal `recording_lost` marker and the subscription closes.

Relevant regression coverage:

- `TestServeScreen_AmbiguousRecorderAcknowledgementNeverReachesOperator`
- `TestShadowFanoutNeverPublishesUnacknowledgedFrameAndPropagatesRecordingLoss`
- `TestShadowScreenStreamsOnlyExistingFramesAndRejectsClientInput`

### Cross-replica attachment capability

The browser-facing cookie and app ticket are distinct from the private Proxy capability. Gateway replicas store only token digests and an AES-256-GCM sealed Proxy capability in an isolated Redis namespace. Atomic Redis scripts enforce one-shot consumption, active-attachment ownership and rate limiting across replicas. The cross-replica HTTP/WebSocket regression uses two Gateway instances with independent Redis clients/stores; one issues the browser capability and the other consumes it and dials the Proxy. Reuse on the first replica is rejected.

Relevant regression coverage:

- `TestShadowAttachRedisStoreCrossReplicaOneShotAndRevocation`
- `TestShadowAttachRedisStoreConcurrentConsumptionIsAtomic`
- `TestShadowAttachRedisStoreUnavailableFailsClosedAcrossReplicas`
- `TestGatewayShadowAttachRedisCrossReplicaWebSocket`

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

The following proxy and Gateway package tests also passed with `-race`:

```sh
GOWORK=$PWD/go.work go test -race \
  ./pkg/proxycore \
  ./services/proxy/rdp-vnc-proxy/internal/interfaces \
  ./services/access/api-gateway/internal/interfaces \
  -count=1 -timeout=240s
```

The real Redis/mTLS cross-replica test is environment-gated by `SHADOW_ATTACH_REDIS_ADDR`; it is wired into the dedicated integration workflow that provisions ephemeral mTLS Redis credentials. A local run without that environment skips the real Redis test and does not count as evidence that the Redis integration passed.

## Residual limitations

- This review does not replace external penetration testing or an independent cryptographic design review.
- The Redis/mTLS end-to-end assertion must pass in CI; a local skip is not a pass.
- Shadow remains limited to RDP/VNC. SSH observation is outside ADR-0205 scope.
- A recorder failure terminates the graphical session under the existing recording-required policy; Shadow does not attempt best-effort delivery or resume unrecorded frames.
