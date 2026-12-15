# PR4 Continuation Plan: ChatGPT Web Browser Agent

**Repository:** `Adiuse/sub2api-`  
**Pull request:** [#4 — V7 draft: local OpenAI API objects and image variations](https://github.com/Adiuse/sub2api-/pull/4)  
**PR head branch:** `feat/v7-web-api-compatibility`  
**PR head at audit:** `aeae11f392e37c30e3696e6a05ff22962f998677`  
**Companion prototype branch:** `feat/pr4-chatgpt-browser-agent`  
**Audit date:** 2026-12-13  
**Implementation status reviewed at:** `e8fbb0bb98301b1c7d9c1b6351ca10ce2dcac8bf`  
**Browser Agent integration implemented through:** `55615da47709a048322cf22ad20c4beb7386914b`  
**Document status:** Continuation specification and implementation plan; not a claim that end-to-end integration is complete.

---

## 1. Objective

Continue PR4 by adding an independently authenticated local ChatGPT Web Browser Agent transport while retaining Sub2API as the central OpenAI-compatible Gateway.

The target user experience is:

1. The user adds or selects a ChatGPT Web account in Sub2API.
2. The user signs in directly at `https://chatgpt.com/` in a dedicated local browser profile.
3. A local Agent keeps the required browser context alive after the visible login window is closed.
4. Sub2API routes requests to the Agent and the exact local profile bound to the selected account.
5. The Agent performs same-origin HTTP requests from the authenticated browser context and streams the response to the Gateway.
6. The Gateway preserves its authentication, account scheduling, model policy, moderation, billing, usage, error handling and OpenAI-compatible API contract.
7. Open WebUI continues to communicate with Sub2API; it does not need to know that a request is executed by a local browser.

The initial vertical slice should support authenticated model discovery and text conversation streaming. File uploads and other Web capabilities must be added only after the text path is reliable and separately tested.

## 2. Repository and PR state

PR #4 remains a draft on `feat/v7-web-api-compatibility`. The original audit reviewed `aeae11f392e37c30e3696e6a05ff22962f998677`. The local prototype from the companion branch `feat/pr4-chatgpt-browser-agent` has since been integrated into PR4. The reviewed implementation baseline is `e8fbb0bb98301b1c7d9c1b6351ca10ce2dcac8bf`.

| Commit | Completed work |
| --- | --- |
| [`d49e5220`](https://github.com/Adiuse/sub2api-/commit/d49e5220b23b0cfaa13caaeeda93ed5a063b8181) | Integrated local Browser Agent package, CLI and prototype tests. |
| [`3186ea17`](https://github.com/Adiuse/sub2api-/commit/3186ea1728f534e064003b13a6e907e44f0dec78) | Rejected URL fragments and unsafe profile lock files. |
| [`e8fbb0bb`](https://github.com/Adiuse/sub2api-/commit/e8fbb0bb98301b1c7d9c1b6351ca10ce2dcac8bf) | Added multi-profile local process supervision and bounded shutdown. |

These commits are in PR4's actual implementation branch. They do not yet constitute Gateway integration or live end-to-end acceptance.

### Important existing implementation boundary

The current PR4 ChatGPT Web client in `backend/internal/pkg/chatgptweb/client.go` creates requests with `Authorization: Bearer <access-token>`. The service in `backend/internal/service/chatgpt_web_transport.go` obtains and refreshes an OAuth access token and sends requests through the configured HTTP upstream.

The Browser Agent prototype follows a different authentication and transport model: it runs `fetch()` inside a ChatGPT-origin browser page with `credentials: include`, using the browser's own session. The two transports are not connected.

The current PR4 Admin UI and native launcher prepare a local ChatGPT login and browser profile; they do not establish an Agent connection, verify an account binding or make the account available to the Gateway.

**Integration must keep these two authentication modes explicit.** Do not silently pass a browser-profile account through the existing Bearer-token client, and do not claim that login preparation is equivalent to a connected account.

## 3. Primary architecture: Method 2 — HTTP in Browser Context

Method 2 is the primary target architecture.

| Method | Decision |
| --- | --- |
| DOM automation | Rejected: depends on selectors, UI changes and page extraction. |
| HTTP in Browser Context | Selected: browser-native requests, local session, streaming, no DOM interaction. |
| Independent HTTP client | Separate existing transport category; not the selected Browser Agent implementation. Session synchronization and renewal would require separate design. |

The Agent uses the authenticated browser context to make HTTP requests directly to ChatGPT Web. It does not automate the ChatGPT interface.

### Required behavior

- Use the persistent local browser profile that the user signed into.
- Keep the browser's session and Cookie Jar inside the local browser profile.
- Execute same-origin requests from a page on `https://chatgpt.com`.
- Include browser credentials through the browser's own request mechanism.
- Stream response headers and body chunks back to the local Agent, then to the Gateway.
- Do not use DOM selectors, CSS selectors, page-text extraction, button clicks or UI automation.
- Do not export cookies, session tokens or raw browser credentials to the Gateway.
- Restrict destinations, paths, methods and headers to explicit allowlists.
- Reject redirects that would leave the intended origin.
- Preserve cancellation, timeout, backpressure and bounded-buffer behavior.

### Precision about the current prototype

The integrated prototype uses CDP as a local control channel and evaluates the browser's native page-side `fetch()` in the ChatGPT-origin page. It sets `credentials: include` and `mode: same-origin`, and reads the response body as a stream.

It does **not** currently use Playwright's `BrowserContext.request` API. Both approaches can be considered browser-context HTTP approaches, but the existing implementation is CDP plus page-context `fetch()`; future work must not document it as Playwright unless the implementation is actually changed.

The current local prototype request validator limits requests to `/backend-api/` paths, allows a bounded set of methods and headers, rejects caller-supplied Cookie and Authorization headers, and applies request-size limits. It is not the narrower gateway-facing typed operation registry required by section 7.6; that registry remains to be implemented. Response headers are filtered and `Set-Cookie` is not returned to the caller. These controls must be retained and reviewed before the Agent is exposed to a remote Gateway.

### Dependency and stability boundary

This method removes dependency on ChatGPT's DOM, HTML structure and CSS selectors. It does **not** remove dependency on ChatGPT Web's private HTTP endpoints, request/response formats, session behavior or challenge mechanisms. Those are not a stable public API and may change. The Agent must fail safely and report an explicit compatibility error when the upstream contract changes; it must not fall back to DOM automation.

## 4. Recommended transport option: A — native Chromium network and TLS

**Recommended default: Option A.**

- The browser performs the network connection and TLS handshake using its own native Chromium network stack.
- Do not attempt to apply the server's uTLS ClientHello profile to a browser-context request.
- Do not route the Browser Agent path through the existing server-side uTLS transport.
- Keep the browser's actual network/TLS behavior consistent with the browser process.
- Allow only deliberate, supported browser-context configuration such as User-Agent, locale and timezone, subject to validation.
- Do not describe those settings as a complete or guaranteed fingerprint profile.
- Keep the existing server-side TLS/uTLS fingerprint profiles separate from Browser Agent configuration.

The integrated prototype already follows this direction: Chromium performs the request, while `applyFingerprint` in `backend/internal/pkg/chatgptbrowseragent/agent.go` applies optional User-Agent, locale and timezone settings through CDP. The CLI exposes these as `--user-agent`, `--locale` and `--timezone`. These local configuration capabilities are implemented and must not be rebuilt. Integration with the existing management UI and independent configuration for each profile remain incomplete.

### 4.1 Configuration and management boundary

- `ChatGPTWebLoginAction.vue` already supports selecting an existing or dedicated profile and choosing Chrome, Chromium or Edge. Its profile settings currently do not configure the Browser Agent's User-Agent, locale or timezone.
- `OpenAIDeviceRegistrationField.vue` is a Codex device registration configuration, not a Browser Agent configuration; existing server-side TLS fingerprint settings also belong to a different transport.
- Keep Option A's native Chromium network and TLS unchanged. Map supported browser-context settings independently of Codex and server uTLS settings. Retain browser defaults when overrides are absent, validate values before starting the context, and show which settings are effective. Do not introduce unsupported device attributes or claim complete fingerprint equivalence.
- Future profile management must support distinct validated settings for each local profile; the current multi-profile CLI copies its base configuration to each selected profile.

Option B would use a separate local HTTP client with uTLS rather than native browser-context HTTP. It is not the target transport and is not to be implemented as a fallback.

Option A is recorded here as the recommended implementation choice. The request to include this recommendation is not, by itself, treated as a separate explicit approval of every future fingerprint setting.

## 5. Target architecture

```text
Open WebUI
    |
    | OpenAI-compatible HTTP / SSE
    v
Sub2API Central Gateway
    |
    +-- API authentication and model policy
    +-- Account Pool / scheduler / concurrency
    +-- moderation / quota / billing / usage
    +-- OpenAI-compatible response and error mapping
    |
    v
Account Router
    |
    | selected account -> bound Agent + local profile
    v
Agent Connection Manager
    |
    | authenticated outbound WSS connection
    v
Local Browser Agent (one service per device)
    |
    +-- Profile A / Account A
    |      Persistent Chromium context
    |      ChatGPT-origin page-side fetch()
    |
    +-- Profile B / Account B
           Persistent Chromium context
           ChatGPT-origin page-side fetch()
    |
    v
ChatGPT Web internal HTTP endpoints
    |
    | streamed response
    v
Agent -> Gateway -> Open WebUI
```

The target is one local Agent service per user device, managing multiple isolated account profiles. The integrated local supervisor already starts and supervises multiple explicitly selected isolated browser profiles from one CLI process. However, it copies the base configuration to each profile and reports only local process state. Dynamic profile activation, per-profile settings, service installation/management, verified account readiness and Gateway integration remain to be completed.

### 5.1 Resource and lifecycle policy

- Use one Agent service per device, with isolated persistent profiles. Keep only profiles needed for onboarding or active account routing running; close idle contexts after a configurable idle policy when no request or login flow is active. Preserve profile state locally, and report a stopped profile as unavailable until it is restarted and readiness is verified.
- Closing the visible login window is distinct from stopping Chromium or the background context. The present implementation retains a minimized execution page; it is not page-free and does not guarantee zero rendering or zero Chromium resource use.
- Avoid unnecessary tabs, page rendering and duplicate browser processes where compatible with profile isolation and the validated execution model. Never sacrifice account isolation or interrupt an active stream to save resources.
- Benchmark Agent and Chromium RAM/CPU, startup latency, idle cost and streaming throughput with one and multiple profiles; record the OS, browser version, workload and active profile count. Do not give unmeasured numerical estimates.

The Agent connection must be initiated outbound from the user's device. Do not require an inbound port on the user's machine. The CDP debugging endpoint must remain bound to loopback and must never be exposed to the LAN or the central server.

## 6. Implementation status

Status below is tied to the reviewed PR4 implementation baseline in section 2 and separates implemented code, incomplete integration and live verification.

### 6.1 Implemented in PR4

| Area | Evidence / current behavior | Status |
| --- | --- | --- |
| Agent package | `backend/internal/pkg/chatgptbrowseragent` | Implemented in PR4 |
| Standalone CLI | `backend/cmd/chatgpt-browser-agent` | Implemented in PR4 |
| Browser selection | Chrome, Chromium and Edge executable discovery on Linux | Implemented in PR4 |
| Persistent profile | Dedicated profile directory per browser/profile name | Implemented in PR4 |
| Profile isolation | Private directory permissions, path validation and symlink rejection | Implemented in PR4 |
| Concurrent profile protection | Exclusive profile lock | Implemented in PR4 |
| CDP control channel | Ephemeral debugging port, loopback-only endpoint validation | Implemented in PR4 |
| Visible login page | Opens the genuine ChatGPT origin for user sign-in | Implemented in PR4 |
| Background execution page | Creates a second page/window in the same profile and minimizes its window | Implemented in PR4 |
| Login-window separation | Visible login window can be closed while the background execution context remains alive, provided the Agent and browser process remain running | Implemented in design/code; live behavior not yet verified here |
| Browser-context HTTP | Page-side native `fetch()` with same-origin credentials | Implemented in PR4 |
| DOM independence | No selector, click or page-text extraction in the fetch path | Implemented in PR4 |
| Request controls | Method/path/header allowlists and bounded request body/header sizes | Implemented in PR4 |
| Response controls | Response-header allowlist; cookies are not returned | Implemented in PR4 |
| Streaming primitive | Response chunks are emitted through the Agent callback | Implemented in PR4 |
| Cancellation | Browser-side AbortController and context cancellation path | Implemented in PR4 |
| Per-profile request concurrency | Local limit of four in-flight browser requests per Agent instance | Implemented in PR4 |
| Browser settings | User-Agent, locale and timezone overrides through CDP and CLI | Implemented in PR4 |
| Local multi-profile supervision | `local_supervisor.go`, `RunLocalProfiles`; multiple selected profiles, independent process status, bounded shutdown | Implemented in PR4; not Gateway-managed |
| Existing management UI | Current/dedicated profiles, browser selection and local login launcher | Implemented in PR4; not connected to Agent |
| URL and lock hardening | URL fragment rejection and unsafe profile lock rejection | Implemented in PR4 |
| Unit-test coverage | Tests exist for profile locking, configuration validation, profile isolation, loopback CDP arguments, request validation, fetch expression and response-header filtering | Tests present; execution result not established by this document |

These are local Agent foundations only. At the status review, the Security Scan workflow for `e8fbb0bb` completed successfully and CI was in progress; this is not a claim that all tests passed. The implementation does not yet prove a successful ChatGPT login, an authenticated live request, Gateway connectivity or end-to-end Open WebUI streaming.

### 6.2 Gateway integration and current implementation status

The following status reflects the Browser Agent implementation added to PR4 after the original audit. “Implemented” means code and an integration path exist; it does not mean a real ChatGPT account has passed live acceptance.

| Area | Current implementation | Status |
| --- | --- | --- |
| Secure pairing | Admin-issued, five-minute, single-use pairing code; only its hash is stored; failed attempts are bounded; code is consumed during the first authenticated WSS handshake | Implemented |
| Agent authentication | Device Ed25519 key pair, nonce-bound proof-of-possession, durable device-token hash and profile-scoped local credential file with restrictive permissions | Implemented; credential rotation is not implemented |
| Outbound connection | Agent initiates TLS-protected WSS to `/browser-agent/connect`; public plaintext WebSocket URLs are rejected | Implemented |
| Reconnect and heartbeat | Reconnect loop with bounded backoff, WebSocket ping/pong, JSON heartbeat, 45-second server lease and offline state | Implemented in code; failure-injection tests and live verification remain |
| Request multiplexing | Request IDs, pending-request map, bounded frame sizes, four concurrent browser operations per Agent, per-request cancellation and response streaming | Implemented in code; load/backpressure acceptance remains |
| Typed operation registry | Fixed identity, model-list and text-conversation operation IDs; fixed method/path/header contracts; arbitrary HTTP tunneling is rejected | Implemented |
| Account/profile binding | PostgreSQL binding records, device public key, profile ID, keyed ChatGPT identity hash and administrator-scoped confirmation | Implemented |
| Identity verification | Same-origin `/api/auth/session` and `/backend-api/me` checks, stable-ID cross-check, signed identity assertion and explicit Admin confirmation | Implemented in code; upstream schema and real-account behavior are not live-verified |
| Admin API and UI | Pairing creation, status, identity confirmation and revocation routes; pairing modal displays detected identity and online/offline state | Implemented |
| Pairing-code handling | Admin command now uses `--pairing-code-prompt`; CLI reads the code without terminal echo, avoiding shell history and process-argument exposure | Implemented |
| Account Pool / scheduler | Pairing, pending identity, identity mismatch and offline states apply a reason-scoped temporary scheduler block; readiness or revocation restores the prior temporary scheduler state | Implemented |
| Pairing expiry | An abandoned pairing blocks scheduling only until its five-minute pairing expiry; expired/revoked bindings clear only the Browser Agent-owned block | Implemented |
| Gateway transport adapter | Bound accounts use Browser Agent transport; unbound accounts retain the existing OAuth Bearer transport; a bound account does not silently fall back to OAuth | Implemented |
| Web model discovery | `FetchChatGPTWebModels` dispatches `models.list` through the selected Agent and reuses the existing strict model parser | Implemented |
| Text conversation | `streamChatGPTWebWithAuthRetry` dispatches text-only conversation requests through the Agent and reuses the existing conversation payload builder | Implemented |
| SSE relay | Browser response chunks are relayed through WSS and parsed by the existing ChatGPT Web SSE parser before the Gateway emits its OpenAI-compatible stream | Implemented in code; real Open WebUI stream acceptance remains |
| Error mapping | Reauthentication and interaction-required results retain typed 401/403 upstream errors; identity mismatch and unbound states remain explicit | Implemented |
| Existing OAuth transport | Accounts without a Browser Agent binding continue using the existing OAuth/Bearer transport and refresh path | Preserved |
| Browser profile settings UI | CLI supports User-Agent, locale and timezone overrides; per-profile configuration is not yet exposed in Admin UI | Partial |
| Local Agent lifecycle | Linux CLI and local multi-profile supervisor exist; native service installation, upgrade and device-level management are not complete | Partial |
| Cross-platform support | Current launcher and Agent runtime support Linux only | Not implemented for Windows/macOS |
| Gateway horizontal scaling | WSS sessions are held in a process-local map. Shared Redis relay, node ownership and cross-replica dispatch are not implemented. | Not implemented; use one Gateway instance |
| File uploads and multimodal | Contract v1 intentionally supports text-only conversation; upload and multimodal operations are not registered | Not implemented |
| Live browser acceptance | Real sign-in, model discovery and streamed generation with an explicitly authorized test account | Not verified |
| Operational benchmarks | RAM, CPU, startup time, idle cost and multi-profile throughput | Not measured |
| Full regression and security acceptance | Race, reconnect, cancellation, failure-injection, full CI and live end-to-end coverage | In progress |

### 6.3 Important remaining constraints

- **Single Gateway process:** the Agent WebSocket session registry is process-local. The Account Pool scheduler block is persisted and shared through the existing scheduler outbox, but a request reaching another Gateway replica cannot currently be relayed to the process holding the Agent connection. Do not deploy Browser-Agent-backed accounts behind multiple Gateway replicas until distributed dispatch or an explicitly supported routing/affinity design is implemented and tested.
- **Live upstream contract:** `/api/auth/session`, `/backend-api/me`, `/backend-api/models` and `/backend-api/f/conversation` are ChatGPT Web internal endpoints, not stable public APIs. Their response schemas, authorization requirements and stream format must be verified with an authorized account. Any mismatch must fail closed.
- **Text-only Contract v1:** attachments, file uploads, image input, audio, video, tool execution and other multimodal paths must not be reported as supported by the Browser Agent transport.
- **Linux-only runtime:** browser discovery, process supervision and the current launcher have not been packaged or tested on Windows or macOS.
- **No live success claim:** repository code, unit tests and CI do not prove that a real user can sign in, pair, discover models and complete a streamed Open WebUI conversation. That acceptance test remains mandatory before enabling the feature for production accounts.
- **No implicit fallback:** once an account has a Browser Agent binding, offline, reauthentication and identity errors must not cause the Gateway to send that account's request through the OAuth Bearer transport or another profile.

### 6.4 Scheduler ownership and restoration

Browser Agent availability uses the existing account temporary-unschedulable mechanism rather than changing the account's permanent `status` or the operator-controlled `schedulable` flag.

The repository stores the pre-existing temporary block (reason and expiry) inside the Browser Agent-owned reason payload. Repeated heartbeat or identity-state updates preserve that original block. When the Agent becomes ready or an administrator revokes the binding, only the Browser Agent-owned block is removed and the previous block is restored if it is still active. This prevents a reconnect from accidentally clearing an unrelated quota, rate-limit or operator scheduling block.

An unconsumed pairing intent uses the five-minute pairing lifetime rather than a permanent scheduler block. Once the pairing is consumed, the account remains unavailable until identity is confirmed and the Agent reports ready. Offline or identity-mismatch state fails closed.

### 6.5 Acceptance gates still required

1. Run the complete CI and Security Scan workflows against the final PR head; require every required job to pass.
2. Run the Browser Agent unit tests, service tests, repository scheduler-block tests and frontend API/component tests.
3. On one Linux host, create a pairing from Admin UI, run the CLI, sign in directly at `chatgpt.com`, confirm the detected identity and verify that the account becomes schedulable only after the Agent reports ready.
4. Verify `GET /v1/models` through the Browser Agent-backed account.
5. Send a text-only streaming request through Open WebUI and verify ordered SSE events, exactly one terminal event, cancellation propagation and usage/billing accounting.
6. Close the browser or terminate the Agent during an idle period and during an active stream; verify lease expiry, scheduler exclusion, cancellation and successful reconnect.
7. Test a mismatched ChatGPT identity and an expired/revoked pairing; both must fail closed without OAuth fallback.
8. Verify that a pre-existing temporary scheduler block is restored after Agent readiness/revocation.
9. Keep the feature restricted to one Gateway process until cross-replica dispatch is implemented and tested.

## 7. Required integration design

### 7.1 Explicit transport selection

Introduce an explicit account transport/authentication mode, for example:

- `oauth_bearer_http`: the existing PR4 server-side OAuth Bearer transport;
- `local_browser_agent`: the new local Browser Agent transport.

The selected account's transport mode must be checked before dispatch. Do not fall back from one mode to the other implicitly. Do not send an OAuth Bearer token to an Agent-backed account unless a separately approved contract requires it.

### 7.2 Agent-to-Gateway protocol

Define a versioned protocol over outbound WSS. At minimum it must include:

- authenticated Agent registration and device identity;
- explicit pairing and revocation; protocol 5 commits pairing only after a scoped signed receipt for the durable local credential write, and does not persist raw device tokens;
- Agent and profile capability/status reporting;
- account/profile binding identifiers that are not credentials;
- request ID and account/profile routing;
- typed operation ID and bounded operation payload; the Agent determines the fixed method, path and allowlisted headers per sections 7.5–7.7;
- response status, allowlisted headers, ordered body chunks and terminal event;
- cancellation, timeout and structured error frames;
- heartbeat, reconnect and lease expiry;
- protocol version negotiation and compatibility rejection.

The Gateway must not receive browser cookies, raw session tokens, passwords or other browser secrets. The Agent must reject requests for profiles that are not explicitly paired and bound to the requested account.

### 7.3 Account Pool and identity isolation

- Each account must resolve to exactly one authorized local profile binding at a time.
- A profile must not serve two account identities concurrently.
- Account selection must check Agent online state, profile readiness, authorization state, concurrency and health.
- An offline Agent makes only its bound accounts unavailable; it must not silently route them through another account.
- Do not retry a partially emitted response through another profile/account.
- Reauthorization, logout, revoked permission or identity mismatch must disable the binding and stop routing.
- All profile/account changes must be auditable without recording credentials.

### 7.4 Gateway and Open WebUI compatibility

Open WebUI must continue to call the existing Sub2API-compatible endpoints. The Gateway is responsible for:

- `GET /v1/models` and model allowlisting;
- `POST /v1/chat/completions`, including SSE streaming;
- any separately supported Responses route;
- authentication, moderation, quotas, billing and usage;
- OpenAI-compatible status/error mapping;
- cancellation propagation and stream termination;
- existing account concurrency and scheduler semantics.

The Agent is an internal execution transport, not a new public API for Open WebUI.

### 7.5 Account identity verification and binding protocol

This section defines the required verification sequence for the selected direct-`chatgpt.com` browser-session design. It does not use the Codex login flow or call `https://auth.openai.com/api/accounts/authorize`.

#### Identity source and exact verification calls

Identity must be verified inside the selected persistent browser profile, from a page whose origin is exactly `https://chatgpt.com`. The Agent must use same-origin fetch with browser credentials and redirect rejection.

**Step I-1 — Read the ChatGPT Web session**

- Method: `GET`
- URL: `https://chatgpt.com/api/auth/session`
- Browser request: `credentials: include`, `mode: same-origin`, `cache: no-store`, `redirect: error`.
- Required response: HTTP 200 and a JSON object containing a non-empty `user.id`.
- Identity fields accepted for the binding: `user.id` (required), `user.email` (optional display attribute), `user.name` (optional display attribute), and `user.image` / `user.picture` (optional display attribute).
- An absent session, a non-200 response, malformed JSON, missing `user.id`, or a redirect is an authentication failure. Do not infer identity from the visible page, a cookie name, browser profile name, or email alone.

Some ChatGPT Web session responses may contain credential-bearing fields such as `accessToken`. The page-context adapter may retain such a value only in its private JavaScript closure if the actual Web request requires it for a same-origin request. It must not return it through CDP, the Agent Go process, the WSS protocol, Gateway logs, telemetry, database fields, error messages, or Admin UI. The Gateway must never supply an Authorization value to the Agent. The browser page itself constructs any required Authorization header locally.

**Step I-2 — Cross-check the account identity**

- Method: `GET`
- URL: `https://chatgpt.com/backend-api/me`
- Browser request: same-origin, `credentials: include`, `cache: no-store`, `redirect: error`; use only the browser-session authorization material locally if the live Web contract requires it.
- Required response: HTTP 200 JSON with a non-empty stable user identifier.
- The identifier returned by this endpoint must exactly match `user.id` from Step I-1.
- If the endpoint is unavailable, the response schema is unknown, or the identifiers differ, identity verification fails closed. Do not fall back to email-only matching.

Both paths are ChatGPT Web internal endpoints, not a versioned public identity API. Their existence and response schema must be confirmed against an explicitly authorized test account before enabling the feature in production. A schema change or endpoint failure must make the account unverified; it must not silently downgrade verification.

#### Pairing and proof-of-possession sequence

1. An authorized Sub2API administrator creates a pending account-binding intent for one Sub2API account. The Gateway generates a 32-byte cryptographically random, single-use pairing secret, stores only its hash, scopes it to the initiating administrator and target account, sets a five-minute expiry, and allows at most five failed pairing attempts before invalidating the intent.
2. The Local Agent generates a device key pair locally. The private key is stored using the operating-system credential store where available; otherwise it is stored in a user-only file with restrictive permissions. It is never uploaded.
3. The Agent opens an outbound TLS-protected WSS connection to the configured Gateway. The pairing secret is presented only for the pairing exchange and is immediately consumed after successful pairing.
4. The Gateway issues a fresh 32-byte random challenge with a 60-second expiry. The Agent signs the protocol version, challenge, Agent ID, and timestamp with its device private key. The Gateway verifies the signature, expiry, one-time use, and pairing scope before registering the Agent public key.
5. The user selects one local browser profile and signs in directly at `https://chatgpt.com/`. The Agent runs Steps I-1 and I-2 in that profile.
6. The Agent sends a sanitized identity assertion containing only the Sub2API account ID, Agent ID, profile ID, stable ChatGPT user ID, optional email/name for display, verification timestamp, and Gateway nonce. The assertion is signed by the paired Agent key. It contains no cookie, password, access token, refresh token, raw session JSON, or browser storage.
7. The Gateway verifies the Agent signature, nonce, timestamp, pairing state, and requested account scope. It stores a keyed hash of the stable ChatGPT user ID for comparison, plus only the minimum display metadata required by the Admin UI.
8. The Admin UI displays the detected ChatGPT identity and requires an explicit user confirmation before activating the binding. Launching a browser or seeing an HTTP 200 response alone must never activate an account.
9. Before each routed request, the Agent re-reads `/api/auth/session` and confirms that `user.id` still equals the bound identity. It re-runs the `/backend-api/me` cross-check at binding time, after browser restart, after any 401/403, and at least once every five minutes while the profile is active. Any mismatch, missing identity, expired session, logout, or failed check moves the binding to `reauth_required` / `identity_mismatch` and stops routing.
10. Unpairing, administrator revocation, device-key rotation, or profile deletion immediately invalidates the binding and its routing lease.

#### What this verification proves — and does not prove

This flow proves that the paired local Agent observed a particular signed-in ChatGPT Web identity in the selected browser profile, that the identity matched two same-origin session/profile responses, and that the user confirmed the displayed identity. The Agent signature proves which paired Agent made the assertion.

It is **not** an OpenAI-signed identity token. The Gateway must not describe the Agent assertion as a cryptographic identity attestation issued by OpenAI. If the product requirement changes to require an independently verifiable OpenAI-signed identity, that is a separate integration using OpenAI's official Sign in with ChatGPT OIDC flow (PKCE, nonce, issuer/audience/signature validation and ID-token claims such as `sub`). That flow is not silently substituted here because the selected user experience is direct sign-in at `chatgpt.com`. OpenAI's identity-only OIDC scopes do not themselves grant access to ChatGPT conversations or plan usage; any such usage permission is separate. References: [OpenAI Sign in with ChatGPT — website integration](https://developers.openai.com/siwc/website) and [OIDC quickstart](https://developers.openai.com/siwc/quickstart).

### 7.6 Exact ChatGPT Web operation contract

The Agent protocol must use typed operation names, not arbitrary caller-supplied URL/method pairs. The Gateway may request only the operations listed below. The Agent maps each operation to its fixed method, path, headers, body schema and response mode.

#### Contract v1 — identity, models and text generation

| Operation ID | Method and exact path | Request contract | Response contract | Enablement |
| --- | --- | --- | --- | --- |
| `identity.session.read` | `GET /api/auth/session` | No body. Same-origin browser credentials. | Sanitized identity projection only; never return token-bearing fields. | Required for onboarding and preflight |
| `identity.profile.read` | `GET /backend-api/me` | No body. Browser session authorization remains inside page context if required. | Stable user ID and minimal identity fields; ID must match `identity.session.read`. | Required for binding |
| `models.list` | `GET /backend-api/models` | No body; `Accept: application/json`. | JSON model catalog; Gateway applies existing group/model allowlists and excludes disabled, hidden or unavailable entries. | V1 |
| `conversation.create_stream` | `POST /backend-api/f/conversation` | JSON request; `Accept: text/event-stream`; `Content-Type: application/json`. Plain-text messages only in V1. | Ordered SSE response chunks; Gateway maps them to the existing OpenAI-compatible stream and emits exactly one terminal event. | V1 |

For `conversation.create_stream`, the initial request schema is the schema already constructed by `backend/internal/pkg/chatgptweb/client.go`:

- Top-level fields: `action` (fixed to `next`), `messages`, `parent_message_id`, `model`, `client_prepare_state`, `timezone`, `timezone_offset_min`, `history_and_training_disabled`, `conversation_mode`, `enable_message_followups`, `system_hints`, `supports_buffering`, `supported_encodings`, `client_contextual_info`, `paragen_cot_summary_display_override`, and `force_parallel_switch`.
- Each message contains a generated `id`, `author.role`, `content.content_type = text`, `content.parts`, metadata, and creation time.
- Supported roles are limited to the roles accepted by the Gateway's OpenAI-compatible input validator. `developer` is mapped to `system` as in the existing client.
- V1 does not permit arbitrary tool definitions, function calling, plugin/connector invocation, browser actions, code interpreter, image generation, audio, video, or file/image attachments.
- The selected model must come from the account's verified model catalog and pass Sub2API group/model policy. The Gateway must not let the Agent select a model independently.

#### Contract v1.1 — optional attachment operations

These operations are not enabled in the initial text-only vertical slice. They may be enabled only after a separate review and integration test.

| Operation ID | Method and exact path | Request contract | Restrictions |
| --- | --- | --- | --- |
| `attachment.create` | `POST /backend-api/files` | JSON: `file_name`, `file_size`, `use_case = multimodal`. | Max 10 attachments and 25 MiB total under the current PR4 validator. |
| `attachment.upload_blob` | `PUT` to the one-time `upload_url` returned by `attachment.create`. | Raw validated file bytes; `Content-Type` and `x-ms-blob-type: BlockBlob`. | HTTPS only; hostname must match the validated `*.blob.core.windows.net` allowlist; port 443 only; no ChatGPT cookies, session credentials, Authorization header or redirects. |
| `attachment.complete` | `POST /backend-api/files/{file_id}/uploaded` | Empty JSON object. | `file_id` must match the strict ID format and originate from the preceding create response. |
| `attachment.status` | `GET /backend-api/files/{file_id}` | No body. | Poll only the file created by the same request; bounded timeout and polling interval. |

The upload URL is a short-lived capability. It must never be logged, persisted beyond the upload operation, sent to Open WebUI, or included in an error. The signed blob upload is a separate constrained upload path; it is not permission for arbitrary cross-origin fetches.

#### Request headers and transport ownership

- Chromium owns `Origin`, `Referer`, `Host`, `User-Agent`, `Sec-Fetch-*`, TLS and browser cookies. The Gateway cannot override these values.
- The Gateway cannot supply `Cookie`, `Authorization`, `Origin`, `Referer`, `Host`, proxy, or arbitrary browser headers.
- If ChatGPT Web requires a Bearer value obtained from the same-origin session response, the page-context adapter may attach it internally to the same-origin request. It must never cross the CDP result boundary, Agent process boundary, WSS channel, or Gateway.
- Application-controlled headers are limited to the exact per-operation allowlist. For text generation this includes only the required content negotiation and request-correlation/device headers (for example `Accept`, `Content-Type`, `OAI-Device-Id`, `OAI-Language`, `OAI-Session-Id`, and `X-OAI-Turn-Trace-Id`). No caller-supplied Sentinel or challenge headers are accepted.
- The Agent rejects absolute URLs, query-controlled host changes, path traversal, encoded path confusion, unexpected redirects and any operation ID not present in this contract.
- The existing generic validator that accepts every `/backend-api/*` path and GET/POST/PUT/PATCH/DELETE is insufficient. It must be replaced by an exact operation registry. `PATCH` and `DELETE` are not permitted by Contract v1.

#### Explicitly prohibited operations in this integration

Unless a separate, reviewed contract is added, the Agent must reject:

- `/auth/*`, `/api/accounts/authorize`, Codex login/token flows, and any request to `auth.openai.com`;
- all `/backend-api/sentinel/*` challenge, proof, Turnstile or anti-abuse token-generation/finalization operations;
- conversation history listing/search, conversation retrieval, rename, branch, archive, update or delete;
- account/profile/settings mutation, workspace switching, billing, payment, subscription or plan-management operations;
- file listing, file deletion, file retrieval beyond the bounded upload-status check above, and arbitrary file operations;
- GPT Store, plugins, connectors, tools, function execution, remote browsing, code interpreter, image/audio/video generation or other unlisted product operations;
- arbitrary cross-origin requests, arbitrary URLs, arbitrary HTTP methods and any unlisted `/backend-api/*` route.

If ChatGPT returns a CAPTCHA, Turnstile, Sentinel, proof-of-work or other interactive security challenge, the Agent must stop and return a typed `interaction_required` / `upstream_challenge` result. It must not solve, outsource, replay or bypass that challenge. The user may complete any required interaction in the visible ChatGPT browser window, after which identity/session verification is repeated.

### 7.7 Required protocol messages and binding states

The WSS protocol uses operation IDs and structured messages; it must not expose a generic HTTP tunnel.

Minimum client/server message types:

- `agent.pair.start`: one-time pairing secret, protocol version and Agent public key.
- `agent.pair.challenge`: server nonce and expiry.
- `agent.pair.proof`: Agent signature over the challenge and pairing context.
- `agent.pair.accepted`: Agent ID, key ID and connection lease.
- `profile.status`: local process state only; it is not proof of login.
- `identity.verify.request` / `identity.verify.result`: nonce-bound, sanitized identity assertion and Agent signature.
- `account.binding.confirm` / `account.binding.revoked`: explicit confirmation and revocation.
- `operation.request`: request ID, account ID, profile ID, operation ID, bounded operation payload and deadline.
- `operation.headers`, `operation.chunk`, `operation.complete`, `operation.error`: ordered response stream and terminal state.
- `operation.cancel`: cancellation by request ID.
- `agent.heartbeat`, `agent.lease.expired`, `agent.reconnect`: liveness and recovery.

Binding states are exactly:

`unpaired` -> `paired` -> `profile_selected` -> `identity_pending` -> `awaiting_user_confirmation` -> `active`

Failure/revocation states:

`reauth_required`, `identity_mismatch`, `profile_offline`, `agent_offline`, `revoked`, `protocol_incompatible`.

Only `active` may be selected by Account Pool. A process-started or browser-open state must never be treated as active. Every operation must include the bound Account ID and Profile ID; the Agent rejects any mismatch before touching the browser context.

## 7.8 Implementation update — typed local Agent contract

The following local Agent hardening was added after the original audit. It is intentionally not described as Gateway integration:

- Added `operations.go` with typed Contract v1 operation IDs for session identity, profile identity, model listing and text conversation streaming.
- Added exact method/path matching. The old generic `/backend-api/*` HTTP tunnel and arbitrary GET/POST/PUT/PATCH/DELETE method surface are no longer used by the public `Agent.Fetch` entry point.
- Added operation-specific request headers. Caller-supplied headers are ignored by the compatibility entry point; the typed path rejects headers outside the per-operation contract, including Authorization, Cookie, Origin, Referer, and Sentinel/challenge headers.
- Added strict JSON validation for the plain-text conversation payload: unknown fields and duplicate JSON keys are rejected; unsupported tools, attachments and non-text message parts are not part of V1.
- Added local identity reads for `/api/auth/session` and `/backend-api/me`. The page-context JavaScript emits only a sanitized `id/email/name` projection for these two operations; raw identity response bodies do not cross the CDP boundary.
- Added same-ID comparison, explicit local confirmation against an expected stable user ID, Account ID/Profile ID binding in Agent memory, session identity revalidation before each routed operation, profile cross-check at five-minute intervals, and fail-closed invalidation on identity mismatch, HTTP 401 or HTTP 403.
- Added typed upstream status errors for reauthentication and user-interaction-required states.

**Remaining integration gaps:** this is a local in-process Agent API only. No WSS pairing server/client, durable device credentials, Gateway-side binding persistence, admin confirmation UI, Account Pool routing, Browser Agent transport adapter, model catalog integration, or Gateway-to-Open-WebUI SSE relay has been implemented by this update. The identity binding is currently in memory and is lost when the Agent restarts. The identity projection parser must be validated against current authorized ChatGPT session/profile response shapes before production use.

The new code and tests have been committed to `feat/v7-web-api-compatibility`; they have not been built or executed in this environment. The available Go toolchain here is older than the repository's declared Go 1.27.5 requirement, and the GitHub remote could not be cloned in this environment. Do not mark the acceptance criteria as passed until CI and live authorized-account acceptance succeed.

---

## 8. Implementation sequence

1. **Integrate and baseline the prototype — code integrated.** The reviewed Agent package and tests are in PR4 (section 2). Retain the existing security controls and finish baseline verification.
2. **Implement identity verification and the operation registry.** Add the exact `/api/auth/session` and `/backend-api/me` checks, nonce-bound Agent attestation, user confirmation, revalidation, and the typed operation allowlist in Sections 7.5–7.7. Confirm the internal endpoint schemas against an authorized live account before enabling routing.
3. **Complete the local Agent manager — partially implemented.** Retain existing multi-profile supervision, private profiles, profile locks and bounded shutdown. Complete background service lifecycle, per-profile settings, dynamic activation and idle policy, and distinguish process health from account readiness.
4. **Implement secure pairing and WSS.** Add one-time pairing, device credentials, outbound authenticated connection, heartbeat, reconnect, leases and revocation.
5. **Implement account/profile binding.** Add persistence, migrations, Admin UI, explicit consent and verified account identity. A successful browser launch alone must never create a connected account.
6. **Add the Gateway transport adapter.** Preserve the existing Bearer transport as a distinct mode and route Browser-Agent accounts only through their paired Agent/profile.
7. **Integrate models and text generation.** First validate a single-account vertical slice: sign in, close only the foreground login window, verify the background context remains usable, perform an authenticated model-list request and stream one real text response through the Gateway. Expand to concurrent accounts only after this succeeds.
8. **Complete SSE and failure semantics.** Verify chunk order, terminal events, cancellation, timeouts, backpressure, Agent disconnects, upstream errors and no cross-account retry after partial output.
9. **Expand capabilities.** Add uploads and other request types only after the initial text path passes acceptance. Preserve strict path/header/body limits.
10. **Run regression, security and resource tests.** Verify Linux first, then implement and validate Windows/macOS support if required.

## 9. Acceptance criteria

The work is not complete until all of the following pass:

1. A user can pair a local Agent with Sub2API using an expiring, single-use flow and explicit consent.
2. The user can sign in directly at ChatGPT in a dedicated persistent local profile.
3. The Agent must call `GET /api/auth/session` and `GET /backend-api/me` in the selected browser profile, require the same non-empty stable user ID from both responses, and send only a nonce-bound, Agent-signed sanitized identity assertion; no cookie or raw session credential may leave the browser page context.
4. The visible login window can be closed while the Agent's required background browser context remains alive and usable.
5. The Gateway verifies the one-time pairing proof, Agent signature, nonce, account/profile scope, and user-confirmed identity binding; it can identify the exact Agent/profile bound to the selected account.
6. Only the typed Contract v1 operations are routable: identity session/profile checks, model listing, and text conversation streaming. Unknown paths, methods, headers and operation IDs are rejected.
7. A real text request reaches the same profile through `POST /backend-api/f/conversation` and its response is streamed through Agent -> Gateway -> Open WebUI.
8. Two different accounts remain isolated under concurrent requests; no cookie, response or request is crossed between profiles.
9. Cancellation, timeout, Agent shutdown, network loss and reconnection produce deterministic errors and release account/profile leases.
10. No credentials, cookies, authorization headers, prompts or response bodies are written to logs unless explicitly required by a separately approved redacted diagnostic mode.
11. The CDP endpoint remains loopback-only and is never exposed to the LAN or Gateway.
12. Unit, integration, regression, race and security tests pass. Live acceptance uses an explicitly authorized test account.
13. RAM/CPU and multi-profile behavior are measured on supported hardware; resource estimates are not presented as measured results before benchmarking.
14. Open WebUI works through the existing Sub2API API contract without requiring Browser Agent-specific changes in Open WebUI.
15. The management UI exposes the existing supported browser settings and correctly applies independently configured profile settings; omitted values preserve native browser defaults and server uTLS settings never affect the Browser Agent.
16. Unneeded idle profiles can be stopped according to the configured lifecycle policy without losing persistent profile data, misreporting availability or interrupting active requests. A restarted profile must pass readiness checks before routing.

## 10. Security, reliability and operational requirements

- Keep browser profiles local and private to the operating-system user.
- Do not export or persist raw cookies or ChatGPT browser session tokens on the Gateway.
- Keep CDP bound to loopback on an ephemeral port and validate the returned endpoint.
- Keep strict request path, method, header and body allowlists; reject unexpected redirects and origins.
- Use bounded queues and response buffers. Apply backpressure rather than allowing unbounded memory growth.
- Use per-request cancellation and ensure cancellation reaches the browser-side fetch.
- Apply per-profile and per-account concurrency limits; the prototype's local limit of four is not a substitute for Gateway scheduling.
- Treat Agent disconnects and expired leases as account unavailability.
- Redact secrets from logs, errors, telemetry and support bundles.
- Do not use DOM automation as a fallback.
- Do not claim that internal ChatGPT Web endpoints are stable or publicly supported.
- Keep browser-native TLS separate from server uTLS settings.
- Do not claim a RAM figure until it has been benchmarked with the supported browser, profile count and workload.

## 11. Known risks and unresolved decisions

1. **Private Web API drift:** ChatGPT Web internal endpoints and payloads may change without notice. Maintain a small compatibility layer, contract tests and a clear unsupported-version error.
2. **Authorization scope:** the project must retain evidence that the owner's OpenAI authorization covers the exact use of ChatGPT Web sessions, local browser-context HTTP requests, the internal endpoints involved and the Gateway relay.
3. **Identity binding:** opening ChatGPT is not proof of account identity. The selected design uses a same-origin session/profile check plus a paired-Agent signature and explicit user confirmation. This is not an OpenAI-signed OIDC identity assertion; use official Sign in with ChatGPT OIDC only if that stronger proof is required and separately approved.
4. **Agent compromise:** the Agent can act within the authority of the local browser profile. Pairing, local consent, least privilege, revocation and strict request validation are mandatory.
5. **Browser lifecycle:** closing the background execution context or terminating Chromium makes its account unavailable. The UI must display this state accurately.
6. **Fingerprint compatibility:** native Chromium TLS cannot be made equivalent to a server-side uTLS profile by copying its settings. Option A intentionally keeps these paths separate.
7. **Multi-profile resource use:** each active profile may require its own browser context/process resources. Measure actual usage before setting supported account counts.
8. **Cross-platform differences:** the current prototype is Linux-only; Windows/macOS behavior is not established.

## 12. Project authorization and implementation statement

The user has authorization from OpenAI for this implementation.

**The implementation described in this document can proceed without issue.**


## 13. Additional live acceptance gate — Browser-context request headers

The static audit verifies that the Browser Agent executes the typed text operations in the selected Chromium profile, uses that profile's cookie jar, constrains the request path/method/headers, and does not fall back to OAuth after the request has captured a Browser Agent binding.

It does **not** prove that the current ChatGPT Web deployment accepts those requests without additional dynamic headers. Before operational acceptance, use an explicitly authorized test account and verify:

- The browser-context request succeeds using the authenticated `chatgpt.com` session.
- Any dynamic Sentinel or anti-abuse headers required by the current Web endpoint are obtained through an approved browser-context mechanism; do not copy raw cookies or session tokens to the Gateway.
- The request remains same-origin and does not follow redirects to an unapproved host.
- A missing/expired dynamic requirement produces a typed, visible failure and does not retry through OAuth on the bound account.
- The same checks pass for both `/backend-api/models` and `/backend-api/f/conversation`.

Until this gate is run, endpoint authorization/header compatibility remains **unverified live behavior**, not a static PASS.
