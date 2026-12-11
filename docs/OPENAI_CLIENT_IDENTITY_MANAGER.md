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

## 3. Product principles

1. **Client types are distinct.** Codex CLI and an OpenAI web/browser client are not interchangeable profiles.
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
|   +-- Codex CLI adapter
|   +-- OpenAI Web / Browser adapter (only after protocol verification)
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

| Field | Codex CLI | Web/browser client |
|---|---|---|
| Client version | Required when defined by the Codex contract | Only if the verified web-client contract requires it |
| OS | Supported profile dimension in current V5 | Only if the verified contract uses it |
| Architecture | Supported profile dimension in current V5 | Only if the verified contract uses it |
| Runtime / terminal | Supported profile dimension in current V5 | Not assumed |
| Browser family/version | Not applicable to the Codex CLI profile by default | Only if verified as part of the actual client contract |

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

### 5.2 OpenAI Web / Browser client

This is a proposed future adapter, **not an assumption that a browser identity is currently supported by the endpoint used by Sub2API**.

Before implementation, research and record:

- Whether the relevant OpenAI endpoint supports or expects a distinct web-client identity.
- Whether the actual web client uses a browser User-Agent, an application-specific User-Agent, or another request identity.
- Which headers are required and which are generated dynamically.
- Whether browser family/version and OS are truly configuration inputs or are derived by the real client.
- Whether the web-client flow is compatible with the account authentication and API route used by this project.
- Whether the behavior is stable and appropriate to support.

Only after this evidence is reviewed should a Browser family/version selector be added. If no reliable contract is established, keep this adapter out of the selectable catalogue and document the limitation.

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
- Decide whether an OpenAI Web / Browser adapter has enough evidence to implement.

Exit criteria: a reviewed client support matrix with evidence and explicit unknowns.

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

### Phase 3 — Web/browser adapter (conditional)

Deliverables, only if Phase 0 establishes a valid contract:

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
