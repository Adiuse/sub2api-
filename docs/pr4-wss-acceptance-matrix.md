# PR4 WSS requirement -> code -> test -> result matrix

Scope: the 20 findings in the WSS audit of 89b6925. This document distinguishes
source implementation, committed tests, CI evidence and live acceptance.
A committed test is not a passing test.

| # | Requirement | Code / Producer | Binding / Validator | Test / acceptance |
|---|---|---|---|---|
| 1 | Shared error constants | connection_errors.go | ConnectionErrorCode | TestSharedConnectionClassification |
| 2 | Typed error and cause | NewConnectionError; ClassifyConnectionError | errors.As / errors.Is; sanitized Error | TestSharedConnectionClassification |
| 3 | Transport errors | classifyDialError; ClassifyConnectionError | HTTP status, DNS, timeout, WS close; never infer rejection | TestSharedConnectionClassification |
| 4 | Distinct rate limit | CodeRateLimited | independent floor in reconnectPolicy.failure | TestReconnectPolicyFallbackAndJitter |
| 5 | Gateway and Agent shared contract | browserAgentConnectionErrorFrame | remoteHandshakeError; remoteActiveError | TestBrowserAgentGatewayErrorProducer; TestWSSAllErrorStages |
| 6 | Protocol validation | BindingProtocol=5; challenge, credential receipt and welcome | exact version/scope validation | TestRemoteProtocolValidators; TestWSSAllErrorStages |
| 7 | Identity recovery | suspendIdentity; acceptIdentity; owner fencing | signed identity, confirmation and nonce-bound Ready | TestActiveErrorScopeAndReadyAck; TestBrowserAgentPostgresTransportOutageAndGatewayRestart |
| 8 | Jitter | boundedJitter | min/max clamp | TestReconnectPolicyFallbackAndJitter |
| 9 | Retry-After | HTTP header or retry_after_ms | typed duration, remote delay floor | TestSharedConnectionClassification; TestRemoteRecoveryAndRevocation |
| 10 | Failure budget | reconnectPolicy.failure | configurable consecutive failure threshold | TestReconnectPolicyBoundsAndCooldown |
| 11 | Circuit / cooldown | reconnectPolicy.open | failed half-open reopens circuit | TestReconnectPolicyBoundsAndCooldown |
| 12 | Recovery after cooldown | waitRemoteReconnect / loop | cancel-aware wait, same credential | TestRemoteRecoveryAndRevocation |
| 13 | Stable reset | Gateway ready_ack after activation and scheduler restoration | exact scope/nonce and post-Ready heartbeat evidence over a sustained interval | TestActiveErrorScopeAndReadyAck; TestReconnectPolicyBoundsAndCooldown |
| 14 | Structured logging | slog reconnect/ownership events | safe codes/attempt/delay only; no remote diagnostic text | source inspection, runtime log acceptance pending |
| 15 | Handshake and active tests | real WebSocket fixtures | pairing vs reconnect, 3 stages, 12 error variants | TestWSSAllErrorStages (72 scenarios) |
| 16 | Reconnection integration | PostgreSQL advisory lock and service lifecycle | real TCP connection outage, exclusive ownership, rebind, real SQL, routed operation | TestBrowserAgentPostgresTransportOutageAndGatewayRestart; TestBrowserAgentOwnershipFenceDrainsOldGeneration |
| 17 | Go modules | backend/go.mod | go mod tidy -diff | CI |
| 18 | TypeScript | browserLaunch.ts | compatible replace regex | frontend CI |
| 19 | Linter | previously reported format/staticcheck fixes | golangci-lint | CI |
| 20 | Windows | browser-agent-service.py UTF-8 output | service preview validation | Browser Agent platforms CI |

Prior CI evidence at 8c4f769: backend unit/integration job, frontend, all three platform jobs and Security Scan passed; lint reported six gofmt issues. The intermediate 012141b lint run reported only two remaining gofmt issues, which were subsequently corrected in source. The final head requires a fresh CI result.

The new integration test cuts real connections to the test PostgreSQL server and
recreates the real Gateway service; its fixture supplies signed device/identity
frames, not a live ChatGPT account. It is not a full server binary restart or
live Open WebUI acceptance. Full CI and Security Scan must pass at the final
head. Protocol 5 peers must be updated together. The PR remains Draft.

## Static audit follow-up (base cccc18e0)

The base CI, platform workflow and security scan passed. The follow-up fixes require fresh CI. Session mutations retain the registry lock through validation and SQL/scheduler effects; registration rechecks persisted binding after proof and serializes with revocation. Stale dispatch cannot restore a revoked block; pending pairing retains its original expiry. Pairing offers a token before consuming the intent, receives a scoped signed receipt after the Agent's durable write, and only then commits the hash and consumes the code. Loss of the final acknowledgement can be recovered using the saved token. An explicit rejection of an uncommitted pending credential can retry the original still-valid intent in the same process; after process exit the operator may need to re-enter a pairing code. Raw pairing codes are not persisted locally. Wrong-scope active errors are classified before mutation. Tests: TestBrowserAgentStaleSessionCannotMutate, TestBrowserAgentCredentialReceiptScope, TestActiveErrorValidationPrecedesMutation, TestRemotePairingReceiptRecovery, the SQL recovery fixture (including interruption before receipt, lost commit acknowledgement, active request revocation and stale proof rejection), and the scoped race CI step.

The current 20-item WSS requirements specify bounded failure bursts, a cooldown and a half-open probe. Unknown codes follow that policy rather than a permanent five-attempt stop; genuine credential rejection is terminal. Historical phase audit rows describing a permanent stop are superseded by this policy. No automated security-challenge handling is added. Live acceptance, full binary restart and resource measurements remain separate gates.
