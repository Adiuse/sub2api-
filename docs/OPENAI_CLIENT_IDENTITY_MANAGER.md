# OpenAI Client Identity Manager — Design & Implementation Plan

**Status:** Implementation in progress — Codex-only Phase 1  
**Target baseline:** V5, commit `614afa334d07fe8ea42290cffaf16e3f7831e8c9`  
**Implementation strategy:** Incremental, reviewable commits on this PR branch for the Codex-only implementation; future client adapters remain separately gated by protocol evidence  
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


## 2.2 V5 UI-to-backend audit (2026-12-11)

**Audit baseline:** commit `614afa334d07fe8ea42290cffaf16e3f7831e8c9`. This is a source-code trace from the admin UI through HTTP handlers, services, persistence, runtime identity resolution, and the final HTTP/WebSocket request builders. It records current behavior; it does not change runtime code.

### A. V5 has two distinct configuration scopes

The existing implementation is not one global "device setting". It has two related but separate layers:

1. **Global Codex defaults** in Admin → Settings. These determine the canonical Codex User-Agent fingerprint and effective client version used by the gateway.
2. **Per-account device profile** in the OpenAI OAuth account form. This can override the OS / architecture / terminal fingerprint for one account while continuing to use the server's effective version.

The public OpenAI Platform API account route is separate. The device-profile control is only rendered for `platform === "openai"` and `type === "oauth"`; it is not a browser profile and is not an API-key setting.

### B. Global settings: UI → settings API → persistence → runtime

**Read path**

```text
SettingsView.vue
  -> adminAPI.settings.getSettings()
  -> GET /admin/settings
  -> SettingHandler.GetSettings
  -> SettingService.GetAllSettings + Codex profile/version resolver
```

- The settings page reads and displays `openai_codex_user_agent`, `openai_codex_client_version`, the read-only synced version, and the auto-sync toggle.
- The same response also returns `openai_codex_device_profiles`, `openai_codex_effective_client_version`, and `openai_codex_minimum_client_version`. These three fields are server-generated read data, not user-authored profile definitions.
- Route, API client, UI, and response mapping: [admin routes](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/server/routes/admin.go#L578-L579), [frontend settings API](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/frontend/src/api/admin/settings.ts#L1113-L1134), [SettingsView Codex controls](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/frontend/src/views/admin/SettingsView.vue#L5700-L5825), [GetSettings DTO construction](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/handler/admin/setting_handler.go#L128-L151).

**Save path**

```text
SettingsView.vue save payload
  -> adminAPI.settings.updateSettings()
  -> PUT /admin/settings
  -> SettingHandler.UpdateSettings
  -> UpdateSettingsWithAuthSourceDefaultsOmitting
  -> SettingService.SetMultiple
  -> settings repository
```

The settings page submits only the editable Codex fields: `openai_codex_user_agent`, `openai_codex_client_version`, and `openai_codex_version_auto_sync_enabled`. It does not submit the synced version or the backend profile catalogue. The handler preserves omitted fields, trims the User-Agent and applies a 512-character maximum, validates the manual version format, and carries the synced version forward unchanged. The service persists the three editable values and invalidates the relevant runtime caches. See [request handling and validation](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/handler/admin/setting_handler_update.go#L493-L535), [Codex validation](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/handler/admin/setting_handler_update.go#L1438-L1455), [settings mapping](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/handler/admin/setting_handler_update.go#L1774-L1793), and [persistence/cache refresh](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/service/setting_update.go#L35-L51).

**Effective version policy**

The runtime resolver uses this order:

1. Admin's explicit `openai_codex_client_version`.
2. `openai_codex_client_version_synced`, maintained by the background sync service.
3. The compiled-in Codex CLI fallback version.

The sync service is started by the service provider, checks the official `openai/codex` release stream, filters stable `rust-v*` client tags, and runs on a six-hour interval when auto-sync is enabled. The manual version always takes precedence over the synced value. Turning auto-sync off stops future refreshes; it does **not** delete the last synced value, which remains the fallback if the manual version is blank. The synced setting is deliberately not overwritten by the Admin settings save. See [version selection/cache](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/service/setting_gateway_runtime.go#L290-L405), [sync service](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/service/openai_codex_version_sync_service.go#L10-L160), and [service startup](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/service/wire.go#L415-L424).

The global User-Agent setting contributes a candidate Codex identity/fingerprint, not an immutable literal header. The canonical resolver checks it with the Codex identity parser, replaces its version segment with the effective server version, and falls back to the built-in Codex CLI identity if the configured value is not a recognized Codex identity. The upstream minimum at this V5 baseline is `0.144.0`; the effective-version response includes the same floor used by outbound validation. [Canonical resolver and minimum](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/service/setting_gateway_runtime.go#L502-L527), [minimum-version constant](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/service/openai_codex_identity.go#L14-L20).

### C. Per-account profile: UI → account API → account Extra

**Eligibility and UI**

- `supportsOpenAITLS` is exactly `platform === "openai" && type === "oauth"`. The device-profile control is hidden for API-key and setup-token accounts; Edit also hides it for Spark shadow accounts.
- Create and Edit render `OpenAIDeviceRegistrationField`. The component loads the backend profile catalogue, effective version, and minimum version using `GET /admin/settings`. It derives the OS, architecture, and terminal selectors from the returned tuples and shows a read-only User-Agent preview.
- The component explicitly says that it does not detect or change the physical device running the admin panel. The profile is an administrator-selected, self-reported request identity, not browser/device detection.
- See [eligibility helper](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/frontend/src/components/account/openaiAdvancedSettings.ts#L1-L20), [profile component](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/frontend/src/components/account/OpenAIDeviceRegistrationField.vue#L1-L220), [Create form](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/frontend/src/components/account/CreateAccountModal.vue#L3387-L3403), and [Edit form](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/frontend/src/components/account/EditAccountModal.vue#L1960-L1978).

**Serialization and save semantics**

The frontend helper stores the profile under `extra.local_registered_device_v1`. The legacy versioned User-Agent is stored separately under `extra.openai_manual_client_ua` only for pinned/legacy compatibility. `extra.openai_device_id` is a separate installation identifier; TLS fingerprint settings, credentials, and session IDs are also separate.

- `auto`: stores an explicit auto mode and clears the legacy manual-UA key. Runtime then uses the existing credential identity/global canonical fallback.
- `manual + latest`: stores structured profile fields and no versioned manual UA. The backend resolves the current effective version at request time, avoiding a stale persisted version.
- `manual + pinned`: retained for legacy compatibility; the helper builds the old versioned UA key. The current selector exposes a saved pinned version only when it is already present and still meets the minimum; it does not provide a general free-form version editor.
- Device name is a local label; it is not included in the outbound User-Agent.

Create has a separate apply checkbox; unchecked means imported account metadata is preserved. The Codex Session and Codex PAT import helpers call `buildOpenAICodexImportExtra()`, which reuses `buildOpenAIExtra()`, so an explicitly applied profile is included in those import payloads too. Edit loads the saved profile from `account.extra` and only writes it when the field has been changed. See [serialization helpers](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/frontend/src/components/account/openaiDeviceSettings.ts#L1-L150), [Create payload builder/import paths](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/frontend/src/components/account/CreateAccountModal.vue#L6065-L6177), and [Edit load/save](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/frontend/src/components/account/EditAccountModal.vue#L4965-L4990).

**Account API and persistence**

```text
Create:
  POST /admin/accounts
  or POST /admin/accounts/import/codex-session
  or POST /admin/openai/create-from-codex-pat

Edit:
  PUT /admin/accounts/:id

All paths pass Extra to adminServiceImpl.CreateAccount / UpdateAccount
  -> accountRepo.Create / Update
  -> account Extra JSONB
```

The regular Create/Edit calls are made by `adminAPI.accounts.create/update`; Codex session and PAT import use their dedicated endpoints. The handlers pass the submitted `Extra` map into `adminService`. Admin account creation persists the resulting `Extra`; Edit normalizes the supplied map and replaces `account.Extra` after restoring a defined set of server-managed keys. A separate `UpdateAccountExtra` method performs key-level JSONB merging, but the account Edit modal uses the general account update request. See [frontend account API](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/frontend/src/api/admin/accounts.ts#L175-L245), [account routes](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/server/routes/admin.go#L366-L386), [Create/Update handlers](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/handler/admin/account_handler.go#L1020-L1080), [session import handler](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/handler/admin/account_codex_import.go#L118-L157), [PAT import handler](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/handler/admin/openai_oauth_handler.go#L379-L467), and [AdminService persistence/update semantics](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/service/admin_account.go#L503-L568).

### D. Runtime resolution and final outbound headers

The account getter selects a valid manual profile User-Agent first and otherwise falls back to the account credential's existing `user_agent`. New-style `latest` profiles are rebuilt by the backend on each request. The backend requires `client === "codex_cli_rs"` and an exact tuple from its own five-entry catalogue:

| OS | Version | Architecture | Terminal |
|---|---|---|---|
| Ubuntu | 22.4.0 | x86_64 | xterm-256color |
| Windows | 11 | x86_64 | WindowsTerminal |
| Mac OS X | 14.0 | arm64 | iTerm |
| Ubuntu | 22.4.0 | x86_64 | screen |
| Linux | 6.8 | x86_64 | *(none)* |

For a latest profile, the backend obtains the current canonical version and constructs the UA itself. A present but unsupported/malformed new-style profile is not converted into an arbitrary UA; it is ignored by the runtime profile builder and falls back to the existing credential/global identity. Legacy pinned profiles use the separate legacy UA key and are still parsed/checked before use. [Catalogue, validation, and runtime builder](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/service/openai_manual_client.go#L1-L210), [account User-Agent getter](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/service/account.go#L1990-L2000).

The final Codex identity is resolved as a coherent tuple: `User-Agent`, `originator`, and `version`. The account override contributes only a recognized Codex client/OS/architecture/terminal fingerprint; the version is rebuilt from the effective server version. An account-pinned version is accepted only when it matches the version in the candidate UA and meets the upstream minimum. If `ForceCodexCLI` is enabled, the per-account override is ignored.

The same final identity enforcement is present in:
- Normal HTTP forwarding: [target selection and final headers](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/service/openai_gateway_forward.go#L1473-L1508) and [identity enforcement](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/service/openai_gateway_forward.go#L1590-L1662).
- HTTP passthrough: [final identity enforcement](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/service/openai_gateway_passthrough.go#L650-L698).
- WebSocket handshakes: [shared WebSocket header builder](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/service/openai_ws_forwarder_payload.go#L78-L181).

OAuth accounts use `https://chatgpt.com/backend-api/codex/responses`; API-key accounts use `https://api.openai.com/v1/responses` or their configured compatible base URL. The Codex identity enforcement applies to the ChatGPT/Codex protocol path when `originator` is present. Compatibility-message bridge paths deliberately remove `originator` and are not rewritten as Codex identity traffic. [Gateway URLs](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/service/openai_gateway_service.go#L29-L44), [identity resolver](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/service/openai_codex_identity.go#L136-L250).

### E. Audit findings and follow-up

**Finding 1 — Admin API profile validation is not wired into the paths used by the UI. <high priority>**

The backend helper `validateOpenAICodexDeviceProfileForAccount` exists and has unit tests for valid tuples, unsupported tuples, malformed modes, auto mode, legacy pinned mode, and API-key non-applicability. It is also called by `AccountService.Create/Update`.

However, the actual admin UI routes use `adminServiceImpl`, not `AccountService`:
- `AccountHandler.Create/Update` pass the Extra map to `adminService.CreateAccount/UpdateAccount` without calling the device-profile validator.
- The Codex session import handler also passes the merged Extra map to `adminService.CreateAccount/UpdateAccount` without calling it.
- The Codex PAT creation handler passes Extra to `adminService.CreateAccount` without calling it.
- `adminServiceImpl.CreateAccount/UpdateAccount` do not invoke the validator.

Result: an unsupported or malformed profile can be accepted and persisted through the admin APIs. The runtime profile builder still checks the exact catalogue before generating a UA, so this does not mean an arbitrary UA is emitted; instead the invalid profile is silently ignored and the account falls back to its credential/global identity. The UI can therefore save a value that the runtime will not apply.

Evidence: [validator](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/service/openai_manual_client.go#L58-L105), [validator calls in AccountService](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/service/account_service.go#L228-L250) and [Update](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/service/account_service.go#L338-L365), versus [admin Create](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/service/admin_account.go#L503-L568) and [admin Update](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/service/admin_account.go#L608-L780). The validator's current unit coverage is in [openai_manual_client_test.go](https://github.com/Adiuse/sub2api-/blob/614afa334d07fe8ea42290cffaf16e3f7831e8c9/backend/internal/service/openai_manual_client_test.go#L267-L340).

**Implementation in this PR:** the validator is now wired into `adminServiceImpl.CreateAccount` and `UpdateAccount`, the shared boundary used by account CRUD, Codex session import, and Codex PAT creation. Update validates the effective account type, including a type change when `Extra` is omitted. New service tests cover rejected create/update payloads and ensure rejected changes are not persisted; handler-boundary tests cover forwarding the profile and propagating the HTTP 400 error. Existing validator tests continue to cover supported tuples, `auto`, legacy pinned metadata, and API-key non-applicability. This closes the persistence-boundary gap. The same PR now routes the verified Codex profile through a Codex-only adapter, resolves explicit per-account manual profiles for normal HTTP, passthrough, and WebSocket inference, fails closed when a stored manual profile is invalid, and gives an explicit manual profile precedence over `ForceCodexCLI`. `auto` remains the explicit opt-in to the existing credential/global identity policy. Helper-level and request-builder regression tests are added, including assertions for the final `User-Agent`, `originator`, and `version` across normal HTTP, passthrough, and WebSocket. CI verification remains outstanding.

**Finding 2 — full Extra update semantics need to be respected. <medium priority>**

The Edit modal copies the account's existing `extra` snapshot, changes the device keys, and submits the full map. AdminService normalizes and replaces the account Extra map while restoring a defined set of server-managed fields. A separate key-level merge method exists for runtime-only updates. Future identity settings should avoid accidentally overwriting unrelated runtime metadata if the edit flow is changed or made asynchronous.

**Finding 3 — test coverage is strongest at helper/component level, not end-to-end UI/API wiring. <medium priority>**

The frontend `openaiDeviceSettings.spec.ts` covers serialization, legacy behavior, supported catalogue selectors, and preview. Backend tests cover the profile validator and outbound identity resolver. In the reviewed Create/Edit modal test files, I did not find assertions that a selected profile is carried through each create/edit/import API request and then rejected/accepted by the actual admin endpoint. Add those tests alongside Finding 1.

### F. Audit conclusion

- The current V5 implementation already has a server-owned Codex identity pipeline and a per-account Codex CLI fingerprint override; it does **not** have a general OpenAI Web/browser identity adapter.
- The only selectable client type in the device component is `codex_cli_rs`; the backend catalogue contains five exact OS/architecture/terminal tuples. No Chrome/Firefox/Edge selector or browser UA mutation is justified.
- Global version and User-Agent defaults are resolved centrally; per-account profiles can alter only an accepted Codex fingerprint while preserving a coherent `User-Agent` / `originator` / `version` tuple.
- Normal HTTP, passthrough, and WebSocket Codex paths share the same final identity enforcement.
- Phase 0 source audit is complete. This PR now includes the AdminService validation boundary, a Codex-only adapter registry, and authoritative runtime resolution for stored manual profiles across HTTP, passthrough, and WebSocket. No ChatGPT Web or Platform API adapter has been enabled.

## 3. Product principles

1. **Client types are distinct.** Codex CLI/Desktop, the OpenAI Platform API, and the ChatGPT Web application are different request surfaces and must not be represented by one interchangeable profile.
2. **No invented protocol formats.** Do not append a browser name to a Codex User-Agent or invent headers to make a profile look browser-like.
3. **Backend is authoritative.** The frontend submits structured selections; the backend validates them and generates the effective outbound metadata.
4. **Per-client contracts.** Each supported client type owns its profile schema, validation, version source, identity builder, and tests.
5. **Explicit support catalogue.** Only client types and profile tuples with verified support are selectable.
6. **Backward compatibility.** Existing V5 settings and legacy stored values must remain readable and must not be silently reinterpreted as a different client type.
7. **Minimal impact on transport.** Keep TLS behavior, OAuth/token handling, routing, and unrelated gateway behavior unchanged unless a separately reviewed requirement proves a change is necessary.
8. **Observable, testable output.** The effective outbound headers should be testable without exposing credentials or logging sensitive request data.
9. **Stored identity is authoritative.** An explicitly saved manual client profile is the source of truth for that account's outbound client identity. Its validated client type and profile fields must be reflected in the final outbound identity; a global default, credential User-Agent, or another adapter must not silently replace it. Invalid or unsupported saved manual profiles must fail closed rather than silently falling back. `auto` is the explicit opt-in to the configured automatic/global identity policy.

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
- An explicit manual per-account profile must take precedence over global force/default settings; automatic mode may use the configured global/credential identity policy.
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

### Phase 0 — Protocol and code-path research (completed)

Deliverables completed:

- Reviewed the official/public protocol evidence for Codex and the proposed ChatGPT Web adapter (Section 2.1).
- Traced global Admin settings from UI/API through handler, service persistence, caches, and the version-sync service.
- Traced per-account profile settings from Create/Edit/import UI through admin routes and Extra persistence.
- Traced runtime profile resolution and the final identity headers for normal HTTP, passthrough, and WebSocket requests.
- Recorded the admin API validation wiring gap and the required follow-up in Section 2.2.
- Kept ChatGPT Web disabled because no reliable browser identity contract was established.

Exit criteria: the V5 settings path and current support matrix are documented against the pinned V5 commit. Phase 0 is complete; the validation wiring fix is a prerequisite before starting the adapter refactor.

### Phase 1 — Identity abstraction (Codex-only; preserve supported formats and honor stored identity)

**Implementation progress on this PR branch:** AdminService validation is wired and covered by service/handler-boundary tests. The Codex-only adapter owns supported-profile validation, latest-version User-Agent construction, and Codex outbound identity resolution. Explicit stored manual profiles now take precedence over `ForceCodexCLI`; invalid stored profiles fail closed instead of falling back to credential/global identity. `auto` explicitly delegates to the automatic policy. Transport-level request-builder assertions now verify the exact final `User-Agent`, `originator`, and `version` on HTTP, passthrough, and WebSocket. The audit follow-up also covers Messages forwarding and OAuth connectivity probes, validates effective profile merges in bulk/extra writes and reauthorization, rejects malformed manual profiles (while retaining unchanged supported legacy markers), preserves the selected device when a pinned version needs upgrading, and keys pooled WebSocket connections by the final identity tuple. The critical frontend suite covers create/import/edit and reload behavior. CI verification is tracked against the PR head.

Deliverables:

- [x] Introduce the client-type/adapter boundary with Codex CLI as the only enabled adapter.
- [x] Move current Codex profile validation and latest-version User-Agent construction behind the Codex adapter.
- [x] Validate profiles at the AdminService persistence boundary.
- [x] Make explicit stored manual profiles authoritative at runtime and fail closed for invalid stored profiles.
- [x] Add request-builder characterization tests proving the final outbound header tuple on HTTP, passthrough, and WebSocket.
- [ ] Confirm byte-for-byte compatibility for supported existing profile fixtures and complete CI.

Exit criteria: all existing Codex tests pass; admin endpoints reject invalid new-style profiles; a valid saved manual profile produces the matching final outbound identity on normal HTTP, passthrough, and WebSocket; invalid saved manual profiles fail closed; and automatic mode retains its explicitly documented behavior.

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
