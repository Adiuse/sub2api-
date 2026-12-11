# OpenAI Client Identity Manager — Design & Implementation Plan

**Status:** Proposal / planning document  
**Target baseline:** V5, commit `614afa334d07fe8ea42290cffaf16e3f7831e8c9`  
**Implementation strategy:** Incremental, reviewable work across separate sessions and pull requests  
**Scope:** OpenAI client identity configuration and outbound request metadata

## 1. Purpose

Evolve the current Codex-focused device configuration into an extensible **OpenAI Client Identity Manager**.

The goal is to let Sub2API represent supported OpenAI client types independently, validate each client profile on the backend, and generate the outbound identity metadata required by that client type. The feature must not assume that every client uses the same User-Agent format or the same set of headers.

This document is a planning baseline. It does not claim that every proposed client type or header format is already supported or publicly documented. Each client adapter must be backed by verified protocol evidence, existing project behavior, or an explicitly recorded compatibility fixture before implementation.

## 2. Current V5 baseline

V5 introduced selectable device/client settings and server-managed Codex User-Agent generation.

The current implementation is Codex-oriented and includes concepts such as:

- Client type and supported client version.
- Operating system and architecture.
- Runtime / terminal environment.
- Backend-owned validation and User-Agent generation.
- A generated identity preview in the frontend.
- Compatibility handling for previously stored legacy values.

The current Codex-style identity is conceptually represented as:

```text
codex_cli_rs/<version> (<OS>; <architecture>) <runtime>
```

For example, the UI may preview a value such as:

```text
codex_cli_rs/0.175.0 (Windows 11; x86_64) WindowsTerminal
```

This is a Codex identity example, **not** a generic OpenAI identity format.

Before implementation starts, contributors should re-check the V5 source and tests at the target baseline rather than relying solely on this summary.

## 2.1 Protocol research findings (2026-12-11)

This section records the initial source review for the proposed Web/browser adapter. It distinguishes documented contracts from observations in project code and upstream open-source code.

### A. There are three different request surfaces; do not call all of them "OpenAI Web"

| Surface | Endpoint / authentication in the reviewed project | Current conclusion |
|---|---|---|
| Codex using ChatGPT sign-in | `https://chatgpt.com/backend-api/codex/responses`; ChatGPT OAuth credential | This is the current first-party inference route in Sub2API and the route covered by the Codex identity logic. |
| OpenAI Platform API | `https://api.openai.com/v1/responses`; API-key account path | This is a separate public API route and authentication contract. It is not the ChatGPT Web browser client. |
| ChatGPT Web application in a browser | The reviewed documentation does not establish that the browser app uses the Codex inference route or define a contract for it | No public, stable User-Agent / Originator contract was found in the reviewed official OpenAI documentation for treating ChatGPT Web as a selectable client profile on the Codex endpoint. Keep it unsupported until authoritative evidence exists. |

The two upstream URLs above are defined separately in Sub2API's `openai_gateway_service.go`: `chatgptCodexURL` and `openaiPlatformAPIURL`. See [the V5 gateway URL and Codex UA constants](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/service/openai_gateway_service.go#L27-L48).

### B. What OpenAI officially documents for ChatGPT sign-in

OpenAI's [Connect Codex to a gateway](https://learn.chatgpt.com/docs/enterprise/connect-to-a-gateway#sign-in-with-chatgpt-through-a-gateway) documentation says that ChatGPT sign-in for first-party inference requires the gateway to send model requests to `https://chatgpt.com/backend-api/codex` and forward the developer's ChatGPT credential. It shows `Authorization: Bearer <ChatGPT token>`, an optional `ChatGPT-Account-ID`, and a separate gateway credential delivered by cookie or custom header.

The same documentation describes the supported setup surfaces as the Codex CLI and desktop app. It does **not** publish a ChatGPT Web browser User-Agent template, a Web Originator value, or a complete Web-app inference header contract. The documented gateway path is therefore evidence for Codex CLI/Desktop using ChatGPT sign-in—not evidence that the ChatGPT Web application is a supported Codex client.

OpenAI's public [API reference request-header section](https://developers.openai.com/api/reference/overview#request-headers) mentions `User-Agent` as a common HTTP header and sets header-size guidance; it does not define a ChatGPT Web identity profile for the ChatGPT OAuth / Codex endpoint.

### C. What the official open-source Codex client shows

The official [OpenAI Codex `default_client.rs`](https://github.com/openai/codex/blob/main/codex-rs/login/src/auth/default_client.rs#L1152-L1214) constructs its Codex User-Agent from the process `originator`, the Codex build version, OS name/version, architecture, and terminal/runtime string. Its [default headers](https://github.com/openai/codex/blob/main/codex-rs/login/src/auth/default_client.rs#L1472-L1501) set `originator` and `User-Agent` together.

That source also recognizes `codex_atlas` and `codex_chatgpt_desktop` as first-party *chat originator* values. This is useful evidence that OpenAI has distinct first-party chat surfaces, but the helper alone does not publish a ChatGPT Web browser profile, explain those identifiers as a Web-app contract, or establish which complete headers a third-party gateway should emit. In particular, do not assume that `codex_atlas` means a generic Chrome profile. Do not turn those names into selectable profiles by inference.

### D. What the current Sub2API V5 code actually does

- The OAuth inference URL is `https://chatgpt.com/backend-api/codex/responses`; the Platform API fallback is `https://api.openai.com/v1/responses` ([gateway constants](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/service/openai_gateway_service.go#L27-L48)).
- The Codex identity resolver pairs a supported Codex User-Agent with its matching `originator`; the outbound enforcement step writes the resolved `User-Agent`, `originator`, and `version` together ([identity resolver and enforcement](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/service/openai_codex_identity.go#L136-L250)).
- A regression test explicitly marks a conventional Mozilla/Chrome User-Agent as **not** a valid Codex identity ([browser-UA rejection test](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/pkg/openai/request_identity_test.go#L60-L80)). An invalid browser UA therefore cannot be treated as a valid Codex profile; the Codex resolver falls back to its canonical supported identity.
- The project also has a Chrome-impersonating HTTP client factory for a different purpose: the OAuth flow uses it for ChatGPT account/subscription metadata and the privacy setting endpoints. Those calls target paths such as `/backend-api/accounts/check`, `/backend-api/subscriptions`, and `/backend-api/settings/account_user_setting`; they are not the Codex inference request ([OAuth service factory comment](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/service/openai_oauth_service.go#L18-L36), [privacy/account calls](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/service/openai_privacy_service.go#L38-L65)). This Chrome impersonation must not be interpreted as evidence that inference uses a ChatGPT Web identity.

### E. Research decision

**Decision: do not add Chrome, Firefox, or Edge as a selectable identity under the current Codex OAuth inference route. Do not append browser tokens to the Codex CLI User-Agent.**

For the current V5 route, retain the verified Codex identity behavior. Keep the ChatGPT Web/browser adapter disabled and out of the selectable catalogue. The fact that a browser is used to complete OAuth sign-in does not make the browser the inference client: Sub2API's backend sends the model request to the Codex endpoint.

If a future requirement specifically means the public OpenAI Platform API, implement and document that as a separate **OpenAI Platform API** adapter with its own API-key contract—not as "OpenAI Web". If it specifically means the ChatGPT Web application, first obtain an authoritative protocol contract or controlled, reproducible evidence for its actual inference path, identity fields, and authentication. Until then, its profile remains unsupported.


## 3. Product principles

1. **Client types are distinct.** Codex CLI/Desktop, the OpenAI Platform API, and the ChatGPT Web application are different request surfaces and must not be represented by one interchangeable profile.
2. **No invented protocol formats.** Do not append a browser name to a Codex User-Agent or invent headers to make a profile look browser-like.
3. **Backend is authoritative.** The frontend submits structured selections; the backend validates them and generates the effective outbound metadata.
4. **Per-client contracts.** Each supported client type owns its profile schema, validation, version source, identity builder, and tests.
5. **Explicit support catalogue.** Only client types and profile tuples with verified support are selectable.
6. **Backward compatibility.** Existing V5 settings and legacy stored values must remain readable and must not be silently reinterpreted as a different client type.
7. **Minimal impact on transport.** Keep TLS behavior, OAuth/token handling, routing, and unrelated gateway behavior unchanged unless a separately reviewed requirement proves a change is necessary.
8. **Observable, testable output.** The effective outbound headers should be testable without exposing credentials or logging sensitive request data.

## 4. Target conceptual architecture

```text
OpenAI Client Identity Manager
|
+-- Client Type Registry
|   +-- Codex OAuth inference adapter (current verified Sub2API path)
|   +-- OpenAI Platform API adapter (separate API-key contract; separate scope)
|   +-- ChatGPT Web/browser adapter (disabled until its contract is verified)
|   +-- Future verified client adapters
|
+-- Client Profile
|   +-- Client-specific version
|   +-- Operating system (when applicable)
|   +-- Architecture (when applicable)
|   +-- Runtime / terminal (when applicable)
|   +-- Browser family/version (only when applicable)
|
+-- Identity Builder (one implementation per client type)
|   +-- User-Agent
|   +-- Originator
|   +-- Version and other client-specific headers
|
+-- Backend validation
|
+-- Outbound request builder
```

The registry should avoid a single universal structure that forces irrelevant fields onto every client. Shared fields may be factored out only where their semantics are genuinely shared.

### 4.1 Client Type Registry

Each adapter should declare, at minimum:

- Stable internal client-type identifier.
- Human-readable display name and description.
- Whether the adapter is enabled.
- Its profile schema and supported value catalogue.
- How supported versions are obtained and constrained.
- Which outbound headers it owns.
- An identity builder.
- Validation and test fixtures.

Unknown client types must be rejected by the backend.

### 4.2 Client Profile

Profiles are client-specific. Potential fields include:

| Field | Codex OAuth inference | OpenAI Platform API | ChatGPT Web/browser |
|---|---|---|---|
| Authentication | ChatGPT OAuth credential | OpenAI API key | Not established for this gateway use case |
| Client version | Supported Codex version policy | SDK/application version only if required by the chosen integration | No verified profile |
| OS / architecture | Current Codex profile dimensions | Not assumed | No verified profile |
| Runtime / terminal | Current Codex profile dimension | Not applicable by default | No verified profile |
| Browser family/version | Not applicable | Not applicable by default | Do not expose until a real Web contract is established |

The table describes candidate dimensions, not permission to fabricate values or headers.

### 4.3 Identity Builder

An adapter returns a typed, validated identity result rather than allowing arbitrary frontend-supplied header strings.

The result may contain:

- User-Agent.
- Originator.
- Client/version headers.
- Other explicitly verified client-specific metadata.

The builder must define which values are required, optional, derived, or forbidden. It must not emit headers belonging to another adapter.

### 4.4 Backend validation and outbound request construction

The backend must:

- Validate client type and profile as one coherent tuple.
- Reject unsupported, incomplete, malformed, or mismatched selections.
- Resolve effective versions from an authoritative supported-version source where applicable.
- Generate identity headers server-side.
- Apply the selected adapter consistently to the relevant outbound OpenAI request path.
- Preserve existing authentication, account selection, retry, streaming, and transport semantics.
- Avoid trusting a frontend-generated User-Agent as the source of truth.

## 5. Client categories

### 5.1 Codex CLI

This is the existing V5 implementation and the first adapter to preserve and formalize.

Requirements:

- Keep the existing supported OS / architecture / runtime catalogue unless new evidence justifies a reviewed change.
- Keep server-managed version selection and the minimum-version policy.
- Preserve the current Codex User-Agent format and any associated Originator/version-header behavior.
- Keep compatibility with existing V5 settings and legacy records.
- Add adapter-level tests around the complete generated identity and the final outbound request.

### 5.2 ChatGPT Web / Browser client

**Status after initial protocol research: unsupported / not selectable.**

The initial review did not establish a public, stable ChatGPT Web browser identity contract for Sub2API's current `https://chatgpt.com/backend-api/codex/responses` inference route. OpenAI's gateway documentation describes Codex CLI/Desktop using ChatGPT sign-in; it does not define the browser app's User-Agent, Originator, or complete inference headers.

Important distinctions:

- A browser used to complete OAuth sign-in is not automatically the inference client.
- The current inference request is created by the Sub2API backend. Selecting "Chrome" in the admin panel would therefore be a claim about the upstream client identity, not a way to make the request originate from the administrator's browser.
- A generic Mozilla/Chrome User-Agent is not a complete ChatGPT Web identity. It does not establish the corresponding Originator, version, authentication, cookies, or other request metadata.
- The current Codex identity tests reject a conventional browser User-Agent as a Codex identity. The Codex enforcement path must remain separate. The default Sub2API Codex CLI suffix is explicitly built as `(Ubuntu 22.4.0; x86_64) xterm-256color`, rather than derived from an administrator's browser.
- The project's Chrome-impersonating client is used for account/subscription metadata and privacy settings; it is not evidence that the Codex inference path uses a browser identity.

Do not expose a Browser family/version selector or send a Chrome/Firefox/Edge User-Agent to the Codex inference endpoint unless a later research phase produces an authoritative contract or controlled, reproducible fixtures for the actual supported Web inference path.

If the product requirement instead means the public OpenAI Platform API, track it as a separate **OpenAI Platform API** adapter with API-key authentication and the `/v1/responses` route. Do not label that adapter "OpenAI Web".

### 5.3 Future client types

Additional clients may be added through the registry when there is a concrete supported use case and a verified request contract. Do not add speculative client names merely to make the UI appear comprehensive.

## 6. Frontend requirements

The settings UI should be organized around **OpenAI Client Identity**, rather than presenting Codex-specific fields as universal fields.

Expected interaction:

1. User selects a supported Client Type.
2. The UI displays only fields relevant to that adapter.
3. Options are populated from backend-supported catalogues or validated server responses.
4. The UI displays a read-only generated identity preview.
5. Save submits structured profile settings, not a manually authored User-Agent.
6. Unsupported or stale saved values are explained and safely handled; they are not silently converted to another client type.

The UI must clearly distinguish:

- Device / OS profile.
- Client profile.
- Browser profile, if and only if the selected adapter supports it.
- Generated outbound identity preview.

The current Codex form should remain familiar and functionally compatible during the first refactor.

## 7. Persistence, API, and compatibility

- Review the existing settings DTO, handler, persistence, and runtime resolution path before changing schemas.
- Prefer an explicit client-type discriminator and versioned structured profile over a growing set of unrelated global fields.
- Define defaults and migration behavior before adding persisted fields.
- Existing V5 Codex settings must continue to resolve to the same effective identity.
- Legacy values must remain readable according to the current compatibility policy; do not silently promote arbitrary legacy User-Agent strings into a verified adapter.
- API validation must reject unknown client types and fields that do not belong to the selected adapter.
- Ensure settings responses do not leak secrets.

## 8. Testing and acceptance criteria

Each adapter must have independent unit and integration coverage.

### Backend

- Valid profile produces the expected exact identity fixture.
- Invalid client type is rejected.
- Invalid or unsupported profile tuple is rejected.
- Missing required fields are rejected.
- Fields belonging to another adapter are rejected or safely ignored according to an explicit API contract.
- Version selection and minimum-version behavior are deterministic and tested.
- Legacy V5 settings resolve without behavior changes.
- Final outbound request contains the adapter-generated headers.
- Authentication, TLS, retries, streaming, and routing regressions are covered where relevant.

### Frontend

- Only supported client types are selectable.
- Adapter-specific fields appear and disappear correctly.
- Unsupported/stale options are handled clearly.
- Preview updates when selections change.
- Preview is read-only and matches the backend contract.
- Save/reload preserves the structured profile.
- Legacy settings remain understandable and do not produce invalid selectable values.

### End-to-end

- A test request using each enabled adapter reaches the expected outbound request builder.
- Captured test headers match fixtures exactly.
- No credentials, tokens, or sensitive account data are written to logs.
- Existing Codex behavior remains unchanged unless an explicitly reviewed change says otherwise.

A UI preview alone is not sufficient evidence that the final outbound request uses the expected headers.

## 9. Phased implementation plan for separate sessions

Each phase should be independently reviewable. Do not combine all phases into one large implementation PR.

### Phase 0 — Protocol and code-path research

Deliverables:

- Map the current V5 settings path from frontend to persistence, runtime resolution, and outbound request.
- Inventory the exact headers currently generated and sent for Codex.
- Record reliable sources or reproducible fixtures for any proposed non-Codex client.
- The initial public-source review for ChatGPT Web is recorded in Section 2.1; it did not establish a supported Web identity contract for the Codex inference endpoint.
- Complete the remaining frontend-to-persistence-to-runtime audit and verify the exact outbound header set with tests.
- Keep ChatGPT Web disabled unless new authoritative evidence changes the current conclusion.

Exit criteria: a reviewed client support matrix with evidence and explicit unknowns. The initial protocol review is complete; the full V5 settings-path audit remains a Phase 0 task.

### Phase 1 — Identity abstraction (Codex-only, no behavior change)

Deliverables:

- Introduce the client-type/adapter boundary.
- Move current Codex profile validation and identity generation behind the Codex adapter.
- Preserve API behavior, persisted settings, and generated outbound headers.
- Add characterization tests proving byte-for-byte compatible Codex identity output.

Exit criteria: all existing Codex tests pass and no observable request-identity change occurs.

### Phase 2 — Generic settings contract and frontend structure

Deliverables:

- Introduce the client-type discriminator in the settings/API contract if needed.
- Render adapter-specific fields from supported backend metadata.
- Keep Codex as the only enabled adapter if no other adapter has passed Phase 0.
- Preserve legacy settings and save/reload behavior.

Exit criteria: frontend and backend agree on the structured profile contract; Codex remains unchanged.

### Phase 3 — ChatGPT Web/browser adapter (deferred; conditional)

**Current status: blocked by missing public/verified protocol contract.** Deliverables only if new evidence establishes a valid and supportable contract:

- Implement a separate Web/browser identity adapter.
- Add only evidence-backed browser and OS choices.
- Generate its own User-Agent and headers; do not reuse or mutate the Codex string.
- Add validation, fixtures, and outbound request tests.

Exit criteria: the actual relevant OpenAI request path accepts the verified adapter contract in integration tests.

If evidence is insufficient, this phase remains deferred and no Browser option is exposed.

### Phase 4 — Additional verified adapters

Add further client types individually, each with its own design note, fixtures, validation, and tests.

### Phase 5 — Documentation and operational verification

- Document supported client types and limitations.
- Document version-source behavior and fallback policy.
- Verify settings persistence and final outbound headers.
- Run backend/frontend test suites and build checks.
- Verify deployment and rollback using the project's existing operational process.

## 10. Explicit non-goals

Unless a separate proposal is approved, this work does not:

- Change OAuth flows, tokens, account selection, or credential storage.
- Change TLS fingerprints, TLS impersonation, or transport behavior.
- Make the admin's local browser determine the outbound OpenAI identity.
- Append Chrome/Firefox/Edge tokens to a Codex CLI User-Agent.
- Claim that a browser-based identity is supported without evidence.
- Allow arbitrary free-form User-Agent or arbitrary outbound headers.
- Add speculative client types or unsupported version values.
- Change unrelated provider identities (for example, Claude) as part of this OpenAI-specific work.

## 11. Risks and open questions

1. What exact OpenAI request endpoint and authentication mode would a proposed Web/browser adapter use in this project?
2. Is there a stable, documented or reproducible web-client request identity contract for that endpoint?
3. Which headers are required by the endpoint versus incidental headers emitted by a particular browser build?
4. Are browser and OS values configurable, or must they be derived from an actual supported client?
5. Which version source is authoritative for each client type, and what is the safe behavior when it is unavailable?
6. Should identity be configured per account, per account group, or at gateway settings level? Preserve the current V5 scope until this is explicitly decided.
7. Which request paths (HTTP, streaming, WebSocket) must use the same adapter output, and are there protocol-specific differences?

These questions must be answered with code inspection, tests, and reliable evidence—not assumptions.

## 12. Definition of done

The Client Identity Manager is complete when:

- The enabled client types are explicitly documented and evidence-backed.
- Each client type has an independent profile schema, validator, version policy, and identity builder.
- Backend-generated identity is the only source of outbound client identity headers.
- The frontend exposes only supported, relevant selections.
- Existing V5 Codex settings and behavior remain compatible.
- Unit, API, integration, and frontend tests cover all enabled adapters.
- Final outbound request headers are verified, not inferred from the UI preview.
- No unrelated TLS, authentication, or gateway behavior has regressed.
