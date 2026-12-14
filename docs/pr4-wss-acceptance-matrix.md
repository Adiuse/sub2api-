# PR4 WSS acceptance matrix

This is a code/test traceability document, not a declaration of live acceptance.

| Requirement | Producer / implementation | Validator / test |
|---|---|---|
| Shared codes, typed errors, cause | connection_errors.go; browserAgentConnectionErrorFrame | TestSharedConnectionClassification |
| Transport classification | classifyDialError; ClassifyConnectionError | TestSharedConnectionClassification |
| Rate limiting | Retry-After HTTP/date and retry_after_ms; reconnectPolicy.failure | TestSharedConnectionClassification; TestReconnectPolicyBoundsAndCooldown |
| Handshake, welcome, active | ServeConnection; runRemoteSession; protocol 4; scoped active error | TestWSSAllErrorStages; TestActiveErrorScopeAndReadyAck |
| Identity and interaction | existing identity state machine; normal revalidation; cooldown | TestWSSAllErrorStages; existing identity confirmation tests |
| Jitter, retry budget, circuit and cooldown | reconnect_policy.go; half-open probe | TestReconnectPolicyBoundsAndCooldown; TestRemoteRecoveryAndRevocation |
| Stable reset | nonce-bound ready_ack after scheduler availability restoration | TestReconnectPolicyBoundsAndCooldown; existing binding tests |
| Structured events | reconnect attempt, delay, classification, cooldown entry/exit, ready, permanent rejection | source inspection; runtime log acceptance pending |
| Module, frontend, lint, Windows | go.mod; browserLaunch.ts; Go formatting; installer UTF-8 output | CI, platform workflow |

A real PostgreSQL outage, Gateway process restart, live authorized browser sign-in, and live Open WebUI generation must not be inferred from local WebSocket fixtures. Full CI and Security Scan must pass at the final head. Protocol 4 peers must be updated together. The PR remains Draft.
