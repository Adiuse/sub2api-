# PR4 Continuation Plan: ChatGPT Web Browser Agent

**Repository:** `Adiuse/sub2api-`  
**Pull request:** [#4 — V7 draft: local OpenAI API objects and image variations](https://github.com/Adiuse/sub2api-/pull/4)  
**PR head branch:** `feat/v7-web-api-compatibility`  
**PR head at audit:** `aeae11f392e37c30e3696e6a05ff22962f998677`  
**Companion prototype branch:** `feat/pr4-chatgpt-browser-agent`  
**Audit date:** 2026-12-13  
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

## 2. Repository and PR state at the audit

PR #4 is open and remains a Draft. Its current head is `feat/v7-web-api-compatibility` at `aeae11f392e37c30e3696e6a05ff22962f998677`.

The local Browser Agent prototype exists on the separate branch `feat/pr4-chatgpt-browser-agent`. That branch was found in the repository, but it is not the head branch of PR #4 and no PR associated with that branch was found during this audit. The prototype must therefore be integrated into PR #4 deliberately; its presence on the companion branch must not be reported as code already included in PR #4.

### Important existing implementation boundary

The current PR4 ChatGPT Web client in `backend/internal/pkg/chatgptweb/client.go` creates requests with `Authorization: Bearer <access-token>`. The service in `backend/internal/service/chatgpt_web_transport.go` obtains and refreshes an OAuth access token and sends requests through the configured HTTP upstream.

The Browser Agent prototype follows a different authentication and transport model: it runs `fetch()` inside a ChatGPT-origin browser page with `credentials: include`, using the browser's own session. The two transports are not connected.

The current PR4 Admin UI and native launcher prepare a local ChatGPT login and browser profile; they do not establish an Agent connection, verify an account binding or make the account available to the Gateway.

**Integration must keep these two authentication modes explicit.** Do not silently pass a browser-profile account through the existing Bearer-token client, and do not claim that login preparation is equivalent to a connected account.

## 3. Primary architecture: Method 2 — HTTP in Browser Context

Method 2 is the primary target architecture.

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

The companion-branch prototype uses CDP as a local control channel and evaluates the browser's native page-side `fetch()` in the ChatGPT-origin page. It sets `credentials: include` and `mode: same-origin`, and reads the response body as a stream.

It does **not** currently use Playwright's `BrowserContext.request` API. Both approaches can be considered browser-context HTTP approaches, but the existing implementation is CDP plus page-context `fetch()`; future work must not document it as Playwright unless the implementation is actually changed.

The current request validator limits requests to `/backend-api/` paths, allows a bounded set of methods and headers, rejects caller-supplied Cookie and Authorization headers, and applies request-size limits. Response headers are filtered and `Set-Cookie` is not returned to the caller. These controls must be retained and reviewed before the Agent is exposed to a remote Gateway.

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

The companion prototype already follows this direction: Chromium performs the request, while the Agent can apply limited User-Agent, locale and timezone overrides through CDP. Full integration with the existing fingerprint settings UI is not implemented.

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

The target is one local Agent service per user device, managing multiple isolated account profiles. The current prototype starts one browser/profile per Agent process. A profile manager and multi-profile lifecycle are therefore required before the target one-Agent-per-device design is complete.

The Agent connection must be initiated outbound from the user's device. Do not require an inbound port on the user's machine. The CDP debugging endpoint must remain bound to loopback and must never be exposed to the LAN or the central server.

## 6. Implementation status

Status below distinguishes code present on the companion prototype branch from code integrated into PR4 and from behavior that has not been verified in a live environment.

### 6.1 Implemented in the companion prototype branch

| Area | Evidence / current behavior | Status |
| --- | --- | --- |
| Agent package | `backend/internal/pkg/chatgptbrowseragent` | Implemented on companion branch |
| Standalone CLI | `backend/cmd/chatgpt-browser-agent` | Implemented on companion branch |
| Browser selection | Chrome, Chromium and Edge executable discovery on Linux | Implemented on companion branch |
| Persistent profile | Dedicated profile directory per browser/profile name | Implemented on companion branch |
| Profile isolation | Private directory permissions, path validation and symlink rejection | Implemented on companion branch |
| Concurrent profile protection | Exclusive profile lock | Implemented on companion branch |
| CDP control channel | Ephemeral debugging port, loopback-only endpoint validation | Implemented on companion branch |
| Visible login page | Opens the genuine ChatGPT origin for user sign-in | Implemented on companion branch |
| Background execution page | Creates a second page/window in the same profile and minimizes its window | Implemented on companion branch |
| Login-window separation | Visible login window can be closed while the background execution context remains alive, provided the Agent and browser process remain running | Implemented in design/code; live behavior not yet verified here |
| Browser-context HTTP | Page-side native `fetch()` with same-origin credentials | Implemented on companion branch |
| DOM independence | No selector, click or page-text extraction in the fetch path | Implemented on companion branch |
| Request controls | Method/path/header allowlists and bounded request body/header sizes | Implemented on companion branch |
| Response controls | Response-header allowlist; cookies are not returned | Implemented on companion branch |
| Streaming primitive | Response chunks are emitted through the Agent callback | Implemented on companion branch |
| Cancellation | Browser-side AbortController and context cancellation path | Implemented on companion branch |
| Per-profile request concurrency | Local limit of four in-flight browser requests per Agent instance | Implemented on companion branch |
| Limited browser settings | User-Agent, locale and timezone overrides | Implemented on companion branch |
| Unit-test coverage | Tests exist for profile locking, configuration validation, profile isolation, loopback CDP arguments, request validation, fetch expression and response-header filtering | Tests present; execution result not established by this document |

These are local Agent foundations only. They do not prove a successful ChatGPT login, an authenticated live request, Gateway connectivity or end-to-end Open WebUI streaming.

### 6.2 Not yet implemented or not yet verified

| Area | Remaining work | Status |
| --- | --- | --- |
| PR integration | Bring the reviewed Agent prototype into PR #4's actual head branch without overwriting unrelated PR4 work | Not integrated |
| Agent service lifecycle | Run and supervise one local Agent service per device | Incomplete |
| Multi-profile manager | Manage multiple isolated account profiles from one Agent service | Not implemented |
| Secure pairing | One-time, expiring device pairing and explicit user consent | Not implemented |
| Agent authentication | Device-scoped credentials, rotation, revocation and secure local storage | Not implemented |
| Outbound connection | Authenticated WSS channel from Agent to Gateway | Not implemented |
| Connection resilience | Heartbeat, reconnect, lease expiry, duplicate-session handling and offline state | Not implemented |
| Request multiplexing | Correlation IDs, bounded queues, backpressure and per-request cancellation across the channel | Not implemented |
| Account/profile binding | Persist and validate the mapping between a Sub2API account, Agent and local profile | Not implemented |
| Account identity verification | Prove which ChatGPT account is signed into a profile before enabling it for routing | Not implemented |
| Account Pool | Include Agent-backed accounts in selection, availability, concurrency and scheduling | Not implemented |
| Gateway transport adapter | Route eligible requests to the Agent rather than the current Bearer-token HTTP upstream | Not implemented |
| Models endpoint | Retrieve the signed-in profile's available Web models through the Agent and apply existing group/model policy | Not integrated |
| Chat generation | Forward a selected account's request to the correct Agent/profile | Not integrated |
| End-to-end SSE | Relay Agent chunks through Gateway with correct OpenAI-compatible event framing and terminal events | Not implemented |
| Admin UI | Pair Agent, select profile, verify identity, show online/offline/expired state and safely unbind | Not implemented |
| Existing login action | Replace or extend login-preparation-only behavior so it can start the actual Agent onboarding flow | Not integrated |
| Fingerprint settings | Define a safe mapping for supported browser settings; do not reuse server uTLS profiles | Incomplete |
| Cross-platform support | Windows and macOS packaging, lifecycle and browser discovery | Not implemented; current prototype is Linux-only |
| Live browser acceptance | Real sign-in, model discovery and a real streamed request using an authorized test account | Not verified |
| Operational benchmarks | Measure RAM, CPU, startup time and behavior with multiple profiles on supported hardware | Not measured |
| Security and regression suite | Agent/Gateway threat review, integration tests, race tests, reconnect tests and regression suite | Not completed |

### 6.3 Current PR4 behavior that must not be misreported

- PR4's current ChatGPT Web service uses OAuth Bearer-token requests through the server-side HTTP upstream.
- The separate Browser Agent prototype uses a local browser session and is not connected to that service.
- The current account UI supports login preparation/profile selection; it does not yet pair an Agent or prove account connectivity.
- The current PR4 draft documentation identifies independent Web account authorization and end-to-end acceptance as gates. This continuation plan must be reconciled with those requirements rather than silently treating them as already satisfied.
- No live ChatGPT account, model-list or generation test is claimed as passed in this document.

## 7. Required integration design

### 7.1 Explicit transport selection

Introduce an explicit account transport/authentication mode, for example:

- `oauth_bearer_http`: the existing PR4 server-side OAuth Bearer transport;
- `local_browser_agent`: the new local Browser Agent transport.

The selected account's transport mode must be checked before dispatch. Do not fall back from one mode to the other implicitly. Do not send an OAuth Bearer token to an Agent-backed account unless a separately approved contract requires it.

### 7.2 Agent-to-Gateway protocol

Define a versioned protocol over outbound WSS. At minimum it must include:

- authenticated Agent registration and device identity;
- explicit pairing and revocation;
- Agent and profile capability/status reporting;
- account/profile binding identifiers that are not credentials;
- request ID and account/profile routing;
- request method, path, allowlisted headers and bounded body;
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

## 8. Implementation sequence

1. **Integrate and baseline the prototype.** Review the companion branch against PR4 head, bring the local Agent package and tests into PR4, resolve package/config conflicts, and record the exact integrated commit.
2. **Define the authorization and identity contract.** Specify the allowed account/session use, identity verification, consent, revocation and the exact Web operations covered by the project owner's OpenAI authorization.
3. **Build the local Agent manager.** Support one device service managing multiple independent persistent profiles, graceful shutdown, profile locks and health reporting.
4. **Implement secure pairing and WSS.** Add one-time pairing, device credentials, outbound authenticated connection, heartbeat, reconnect, leases and revocation.
5. **Implement account/profile binding.** Add persistence, migrations, Admin UI, explicit consent and verified account identity. A successful browser launch alone must never create a connected account.
6. **Add the Gateway transport adapter.** Preserve the existing Bearer transport as a distinct mode and route Browser-Agent accounts only through their paired Agent/profile.
7. **Integrate models and text generation.** First make authenticated model discovery work; then implement a single text conversation end-to-end.
8. **Complete SSE and failure semantics.** Verify chunk order, terminal events, cancellation, timeouts, backpressure, Agent disconnects, upstream errors and no cross-account retry after partial output.
9. **Expand capabilities.** Add uploads and other request types only after the initial text path passes acceptance. Preserve strict path/header/body limits.
10. **Run regression, security and resource tests.** Verify Linux first, then implement and validate Windows/macOS support if required.

## 9. Acceptance criteria

The work is not complete until all of the following pass:

1. A user can pair a local Agent with Sub2API using an expiring, single-use flow and explicit consent.
2. The user can sign in directly at ChatGPT in a dedicated persistent local profile.
3. The Agent can identify and verify the signed-in account using an approved, documented verification mechanism without exporting cookies or raw session credentials.
4. The visible login window can be closed while the Agent's required background browser context remains alive and usable.
5. The Gateway can identify the exact Agent/profile bound to the selected account.
6. An authenticated model-list request reaches the correct profile and returns only models permitted by the existing group/model policy.
7. A real text request reaches the same profile and its response is streamed through Agent -> Gateway -> Open WebUI.
8. Two different accounts remain isolated under concurrent requests; no cookie, response or request is crossed between profiles.
9. Cancellation, timeout, Agent shutdown, network loss and reconnection produce deterministic errors and release account/profile leases.
10. No credentials, cookies, authorization headers, prompts or response bodies are written to logs unless explicitly required by a separately approved redacted diagnostic mode.
11. The CDP endpoint remains loopback-only and is never exposed to the LAN or Gateway.
12. Unit, integration, regression, race and security tests pass. Live acceptance uses an explicitly authorized test account.
13. RAM/CPU and multi-profile behavior are measured on supported hardware; resource estimates are not presented as measured results before benchmarking.
14. Open WebUI works through the existing Sub2API API contract without requiring Browser Agent-specific changes in Open WebUI.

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
3. **Identity binding:** opening ChatGPT is not proof of account identity or permission. A verified identity-binding mechanism is required before routing.
4. **Agent compromise:** the Agent can act within the authority of the local browser profile. Pairing, local consent, least privilege, revocation and strict request validation are mandatory.
5. **Browser lifecycle:** closing the background execution context or terminating Chromium makes its account unavailable. The UI must display this state accurately.
6. **Fingerprint compatibility:** native Chromium TLS cannot be made equivalent to a server-side uTLS profile by copying its settings. Option A intentionally keeps these paths separate.
7. **Multi-profile resource use:** each active profile may require its own browser context/process resources. Measure actual usage before setting supported account counts.
8. **Cross-platform differences:** the current prototype is Linux-only; Windows/macOS behavior is not established.

## 12. Project authorization declaration

**Project-owner statement:** The user/project owner states that they have obtained authorization from OpenAI for the intended implementation. The project plan therefore proceeds on the basis of that stated authorization, and the Browser Agent approach is not treated as blocked solely by an assumption that no authorization exists.

This records the project owner's representation; it is not an independent verification of the authorization document or its scope. The authorization retained in the project records must cover the specific use being implemented, including the relevant ChatGPT Web session, browser-context HTTP requests, internal endpoints, local Agent execution and Gateway relay.

**Technical conclusion:** Method 2 with Option A is technically implementable without DOM automation and can preserve the existing Open WebUI-facing Gateway contract. That does not mean the end-to-end feature is already implemented or tested. Completion still requires the integration, security, live-account and acceptance work listed above. Internal endpoint compatibility must be treated as changeable, not guaranteed.
