# V7 local OpenAI-compatible objects (draft)

Base: V6 merge d6c92031bec851cfc3052c1dcde2aee765c21d7d.
Reference: 5yu4n/gptweb2api at 985f4f45a49fbfdb2f8524686ab25759fd5195bb.
MIT notice: [gptweb2api](third-party/gptweb2api-LICENSE).

This draft adapts local object contracts, ordered multipart completion and the
variation-via-edit approach. It deliberately does not copy the reference's
single global API key/filesystem store or private Web challenge mechanisms.
The existing V6 dispatcher, API-key authentication, group/model policy,
account selection, moderation, rate/billing and usage paths remain responsible
for actual generation.

| Requested capability | Implementation evidence | Status / limitations |
| --- | --- | --- |
| Independent ChatGPT Web transport | internal/pkg/chatgptweb/client.go; service/chatgpt_web_transport.go; service/chatgpt_web_responses.go | Separate Web model/conversation requests, OAuth-only account eligibility, account proxy/concurrency, optional operator-managed Requirements Broker; one forced OAuth refresh retry after HTTP 401. Enabled per request with X-ChatGPT-Web-Transport: true for Chat Completions and ordinary Responses (unary and SSE). Text output; bounded UTF-8 document and raster image input in the final user message through Web upload; gateway-local client function calling, JSON object/schema verification, stop sequences and visible-output token bounds; native hosted tools, audio/video and non-default sampling remain unsupported; no live-provider acceptance claimed |
| Independent ChatGPT Web account onboarding | B01–B08 below; existing OAuth/credential/validation and fingerprint modules audited | Local-device login preparation and in-panel genuine profile selection with an opt-in Linux native launcher implemented; account linking and Web inference remain open. No Codex registration, browser-session extraction, fingerprint impersonation or simulated account connection is accepted |
| Web models for a real account | handler/openai_codex_models_handler.go and gateway model route | GET /v1/models with X-ChatGPT-Web-Models: true selects a regular OAuth account and queries /backend-api/models; group model allowlist filters the returned catalog; no live-provider acceptance claimed |
| Conversations | handler/local_openai.go and local_openai_responses.go | CRUD plus item CRUD; max 20 supplied items per create request; stable item pagination and page boundaries; unary and streaming Responses replay for text messages, user image/file input, function and custom tool calls, string and typed text/image/file tool outputs, and assistant refusals, with optimistic conflict detection; additional structured items (reasoning, compaction, computer, file/web search, code interpreter, image generation, shell, patch, MCP and tool search calls) are preserved; all eight documented include selectors; advanced replay requires native Responses and originating account for provider state (reasoning-only history can use its original Codex OAuth account); owned local portable item references can be snapshotted; opaque upstream/provider-bound references are not resolved |
| Retrieve/delete stored responses | handler/local_openai_responses.go, local_openai.go | store defaults to true; unary and streamed responses are stored for 30 days unless store:false; streamed terminal events are forwarded only after persistence commits, otherwise an SSE error event is sent; GET/DELETE /v1/responses/:id; streaming conversation append uses the same atomic transaction and optimistic conflict detection as unary |
| Files | handler/local_openai.go | Local multipart create, list, get, content, delete; create accepts expires_after[anchor] and expires_after[seconds]; list supports purpose, asc/desc, after, limit 1–10000 (default 10000), first_id and last_id; per-owner storage caps still apply |
| Multipart uploads | handler/local_openai.go; pkg/localopenai/blob.go; migration 256 | Create, add part, complete ordered part IDs, optional MD5 integrity verification, cancel; uploads up to 8 GiB with bounded 1 MiB SQL chunks and 64 MiB parts; one-hour upload expiry; expires_after sets the resulting file expiration (created_at, 3600–2592000 seconds) |
| Very long text via attachments and chunk aggregation | handler/local_openai_attachments.go; local_openai_long_context.go; pkg/localopenai/long_context.go; migration 257 | Explicit local file_id becomes inline file_data; opt-in long user text becomes an inline UTF-8 text file. Scoped long-context Batch splits a text file, executes each chunk, then runs a final synthesis over complete text results. Native OpenAI file routing requires positively configured Responses/file capability; dedicated Anthropic/Gemini groups support final-user UTF-8 text and raster-image adapters, and explicit Web routing supports its bounded upload contract. No claim of exceeding a model's context window |
| Text Batch | handler/local_openai_batch.go; pkg/localopenai/batch.go; migration 255 | Scoped create/list/get/cancel, immutable JSONL input, 24-hour window, cross-replica claims/leases, ordinary gateway dispatch, terminal output/error Files, bounded local quota and no automatic redispatch after an ambiguous interruption. Unit and integration fixtures; no live acceptance claimed |
| Image variations | handler/local_openai_variations.go and server/routes/gateway.go | POST /v1/images/variations (also root alias); one fully decoded PNG/JPEG/WebP, explicit model (required for group allowlist enforcement), n=1–10 (subject to the existing native image capability/scheduler), b64_json, optional supported size; rewrites through the existing image edits route after group/model policy. This is an edit-based approximation, not a native upstream variation API |

## ChatGPT Web requirements and authentication

The Web transport is isolated from Codex and is selected only when the caller
explicitly sends `X-ChatGPT-Web-Transport: true` to ordinary OpenAI chat-completions or Responses routes. The Responses adapter accepts text input and messages, instructions, stream, store and supported inline user attachments. The gateway-local compatibility adapter accepts declared client functions, matched function results, JSON object/schema formats and local visible-output limits; unsupported hosted tools and effective upstream sampling controls are rejected. Neutral defaults are accepted. It uses the existing Responses scheduler, moderation, billing and local response/conversation persistence. It emits locally generated response/message IDs and ordered Responses SSE events, not upstream Responses IDs; `X-Sub2API-Usage-Estimated: true` marks estimated usage on both Chat Completions and Responses, in unary and streaming modes. The official `usage` field is null when upstream counts are unavailable; the separate `sub2api_usage_estimate` extension contains local text-token estimates (including UTF-8 document text, excluding unknown image and upstream internal tokens). Existing internal billing uses these estimates, not measured Web usage. For Chat SSE, the estimate is emitted in a separate final usage-only chunk when `stream_options.include_usage` is true. Unknown Web Chat fields are rejected rather than silently ignored. It accepts regular OpenAI OAuth accounts only; PAT, SetupToken, Agent Identity and credential-shadow accounts are rejected before scheduling, token use and forced refresh. A Web HTTP 401 invalidates the cached access
token and enters the existing distributed OAuth refresh/CAS path. The retry
compares against the exact bearer token used by the rejected request, not an
older scheduler snapshot or a mutable Account pointer. The request
is retried once only when no response text has been emitted. A 403, 429, broker
failure or partial stream is not retried as an authentication refresh. EOF without an explicit terminal event and upstream error events fail rather than manufacturing a successful completion; partially executed unary and streaming requests are not replayed through account failover.

An optional operator-managed Requirements Broker can provide short-lived
allowlisted request headers. Configure it with:

- `GATEWAY_CHATGPT_WEB_REQUIREMENTS_BROKER_URL`
- `GATEWAY_CHATGPT_WEB_REQUIREMENTS_BROKER_KEY` (optional bearer key)
- `GATEWAY_CHATGPT_WEB_REQUIREMENTS_BROKER_TIMEOUT_SECONDS` (default 10, max 60)

Leave the URL and key empty to disable the broker. Its response contract is
`{"headers":{...}}`; unsupported header names, duplicate names, CR/LF values,
oversized values, redirects and oversized responses are rejected. Broker input
contains only the model, non-credential prepare context and a small header
allowlist. Duplicate JSON header keys are rejected before map decoding. Web model discovery acquires and releases the existing account concurrency slot, including scheduler wait plans. Prompts, OAuth access/refresh tokens, cookies, account IDs, User-Agent,
Origin and Referer are never sent to the broker. The broker itself is an
operator-managed dependency and must be secured and monitored separately.
No challenge solver or credential harvesting is included.


### Independent ChatGPT Web account onboarding (B01–B08)

Required user journey (distinct from the existing OpenAI/Codex account import):

| ID | Required behavior | Acceptance evidence |
| --- | --- | --- |
| B01 | The operator selects **Add ChatGPT Account** in the Sub2API account management interface. | The account-add action identifies this as ChatGPT Web, not Codex, and starts an explicit onboarding attempt. |
| B02 | A real browser running on the operator's own device opens https://chatgpt.com/ using the selected local browser profile. | No server-side, remote or embedded browser; navigation to the genuine ChatGPT site, without intercepted login forms or a Codex authorization page. |
| B03 | The user signs in to their own ChatGPT account on that site. | Authentication, MFA and any account/workspace selection occur on OpenAI's own site. Sub2API never asks for the ChatGPT password, OTP or browser session cookie. |
| B04 | After authentication, the user reaches the actual ChatGPT chat interface. | Browser acceptance check with an authorized test account; merely opening the home page or receiving an OAuth identity token is not proof. |
| B05 | The user explicitly authorizes linking the signed-in account to Sub2API for independent Web requests. | A supported authorization handoff, verified identity and Web-specific permission, server-side account persistence through existing account management, successful authenticated Web model discovery and a real Web generation request. A cancelled/expired/denied attempt creates no connected account. |
| B06 | Before opening the login, the operator can select a genuine local browser profile using a settings control beside the account action. The default is the profile currently running the Sub2API interface. | The chosen actual browser/profile and its native configuration are used. No synthetic device identity, TLS impersonation or fabricated fingerprint is generated or supplied for ChatGPT authentication. |
| B07 | Keep any browser profile, credentials and cookies on the operator's device. If direct native profile selection requires a local companion, it must run with the operator's explicit consent and limited privileges. | No server-side browser, exported browser state, cookie copying, credential scraping or exposed browser debugging interface. Browser opening alone never reports that an account is connected. |
| B08 | Preserve the selected real profile's ownership for authorized requests, independent of Codex. | Verify identity, profile association and Web-specific authorization before scheduling; require reauthorization on expiry/revocation and stop on access restrictions rather than retrying through a different identity. End-to-end acceptance with a consenting account includes actual generation, not just login. |

#### Reuse audit and implementation gate

- The existing `TLSFingerprintProfilesModal.vue` and
  `internal/model/tls_fingerprint_profile.go` manage server-side TLS
  ClientHello templates, not browser profiles. The existing
  `openai_codex_fingerprint.go` is scoped to Codex request metadata. Neither
  module selects or manages an installed browser on the operator's device;
  neither should be applied to the independent Web onboarding flow.
- The browser currently displaying the admin UI can open ChatGPT directly with
  a normal user-initiated link. Selecting another genuine native profile must
  be done through the browser's profile UI or an explicitly installed local
  companion using ordinary OS facilities. The server cannot select a local
  browser profile merely by adding a frontend button. A browser-open action
  must be presented as login preparation, not successful account creation.

- The existing admin account creation UI and account persistence are reusable.
  `CreateAccountModal.vue`, `useOpenAIOAuth.ts`, `OpenAIOAuthService`,
  the OAuth session store and PKCE/state helpers provide existing building blocks.
  However, `internal/pkg/openai/oauth.go:OAuthClientConfigByPlatform`
  currently selects the Codex client and enables its simplified flow.
  The existing OpenAI account authorization flow therefore cannot be relabeled as B01–B05.
- The previous UI session-token option is explicitly disabled in
  `CreateAccountModal.vue` (`show-session-token-option=false` and
  `handleValidateSessionToken` is a removed-validation stub). It is not a working
  independent ChatGPT Web authorization or automatic browser handoff.
- `internal/pkg/chatgptweb/client.go` and
  `service/chatgpt_web_transport.go` can be reused for permitted Web model
  discovery and generation, but assume a usable bearer credential already exists.
  They do not establish a browser-to-Sub2API authorization grant. The requirements
  broker is for request headers only; it is not a credential transfer service.
- OpenAI's documented [Sign in with ChatGPT open-source flow](https://developers.openai.com/siwc/token-sharing-open-source/sign-in)
  provides independent client registration, PKCE, consent, a loopback callback,
  and permission for eligible requests to the documented Responses API.
  It is distinct from acquiring permission to use the browser's private ChatGPT
  session or the Web transport. See [open-source overview](https://developers.openai.com/siwc/token-sharing-open-source)
  and [plan usage](https://help.openai.com/en/articles/20001542-using-your-chatgpt-plan-in-other-apps-and-sites).
  The documented plan usage is Work/Codex allowance or applicable credits;
  it must not be advertised as private ChatGPT Web chat usage. A separate
  Responses-only onboarding contract requires product approval and is outside
  B01–B05 rather than an implicit fallback.

**Implemented login preparation and local profile selection:** `AccountsView.vue`
reuses the existing account table action slot and `ChatGPTWebLoginAction.vue`
reuses `BaseDialog`. By default the user-initiated login link opens the fixed
genuine ChatGPT origin in the current local browser without an opener or
referrer. The settings dialog also allows a named dedicated profile with an
installed Chrome, Chromium or Edge browser on Linux. The browser/profile choice
is saved only as a local UI preference; it is not an account binding.

The dedicated-profile launcher (`backend/cmd/chatgpt-browser`) is a local,
opt-in executable that accepts only a bounded browser/profile selection.
It requires explicit confirmation on the operator device, creates a private
persistent directory per browser and profile name, and opens only
https://chatgpt.com/ in the native browser. No arbitrary destination, browser
flags, fingerprint overrides, credential access, debugging interface, server
connection or automated browser commands are accepted. Install the launcher
on the operator's Linux desktop (not the Sub2API server) from the same checkout:

```sh
cd backend
mkdir -p "$HOME/.local/bin"
go build -o "$HOME/.local/bin/sub2api-chatgpt-browser" ./cmd/chatgpt-browser
"$HOME/.local/bin/sub2api-chatgpt-browser" --install-handler
```

The installer registers a terminal-based desktop protocol handler using
`xdg-mime`, for environments supporting desktop scheme handlers. Choose a
dedicated browser and local profile name in the account page, save, select
ChatGPT Web Login, and approve the native launch prompt. Reusing the same
browser and name selects the same local directory; native profile settings,
sign-in and logout remain under the user's control. Without the launcher or
on other operating systems, use the current browser or native profile manager.
`main_test.go` covers validation, directory isolation, explicit consent and
handler registration syntax; `ChatGPTWebLoginAction.spec.ts` covers UI choices.
The OS registration and authenticated browser flow require live desktop
acceptance. Neither path verifies login, creates a connected account or
schedules Web inference.

**Verification gate:** ordinary login at chatgpt.com is not delegated
authorization to a different origin. Until a supported Web-specific authorization
grant and callback are established, B05/B08 remain blocked; the complete journey must not be reported as
implemented. Do not extract browser cookies, Web session tokens or credentials
from the ChatGPT page, automate credential capture, substitute the Codex client,
or mark an account connected merely because the user opened ChatGPT. No UI
or code path should imply successful connection before verified authorization;
cancellation, replay/CSRF, expired attempts and wrong-account handling must fail
closed. Store only credentials explicitly granted for this integration through
the existing account security and redaction mechanisms. Live acceptance requires
a consenting test account and successful B01–B08 end-to-end, not only mock tests.


## Local storage

Migration 253 creates PostgreSQL objects scoped by API key ID and group ID.
There is no filesystem store or new credential storage. All mutations lock the
existing API key row and verify active ownership, serialize per-key limits and
commit atomically. The key/group scope is shared across replicas through SQL,
so there is no separate Redis cache of sensitive objects. Explicit caps:
25 MiB per direct Files Create or inline payload, 2 MiB metadata, 128 MiB
and 1000 inline objects per key; 100 parts for legacy small uploads, 1000
parts for chunked uploads, and 1000 items per conversation. Migration 256
adds large upload/file manifests with 1 MiB database chunks, 64 MiB parts,
and a separate 8 GiB total per-key declared large-object reservation across
groups. Completion transfers the manifest to its file without copying bytes;
content downloads stream ordered chunks. Cancel, expiry and deletion reclaim
chunks through scoped foreign keys. Part ingress is bounded, with temporary
multipart disk spooling; the existing configurable gateway body limit and
deployment disk/database capacity still apply. Large files cannot be inlined
into generation requests or parsed as local Batch inputs. The Files list contract accepts up to 10,000 entries per page; the independent owner quota remains 1,000 objects. Batch-purpose files expire in 30 days unless Files Create or Upload specifies a different valid file expiry. Expired upload/file/response objects are inaccessible immediately and reclaimed
both lazily on the next successful owner mutation and by a scheduled cleanup
worker. The worker also purges objects belonging to soft-deleted API keys,
including objects created before a group reassignment; hard deletion of a key/group continues to cascade. Cleanup runs in bounded
batches and uses row-level SKIP LOCKED coordination across replicas.

Conversation and response data is stored in the deployment's PostgreSQL
database. Backups and access controls must account for it. A successful
upstream request can still be billable if the local storage transaction fails
or a conversation changes concurrently; the request returns an error rather
than falsely reporting local persistence. There is no automatic retry of this
operation. The variation endpoint is an edit-based approximation, not a new
upstream model or a native variation contract. A full image decode and decoded-memory reservation are required before rewriting the request.

## Local text Batch

Migration 255 adds durable owner-scoped jobs and items. POST /v1/batches
accepts a local purpose=batch JSONL file, a 24h completion window and endpoint
/v1/chat/completions or /v1/responses. Each line has a unique custom_id,
method POST, the matching URL and a self-contained non-streaming body.
GET /v1/batches, GET /v1/batches/:id and POST /v1/batches/:id/cancel expose
status, counts, pagination and cancellation. Limits: 1000 entries, 25 MiB
input, 2 MiB per request/result, 25 MiB combined JSONL output/errors, two
active jobs per key and 1000 retained jobs. Independent requests are processed
serially per batch; each replica has one worker. Reservations prevent other
local writes from consuming capacity needed for final output/error files.
The worker stores no client API credential; it revalidates the original
key/group and security IP at ordinary gateway dispatch, preserving
model policy, prompt moderation, scheduling, quota, billing and rate limits.
In-progress claims have a five-minute lease and a bounded four-minute
dispatch deadline. Cancellation does not replay an already running request;
an ambiguous interrupted claim becomes an error, never automatically
requeued. In one transaction terminal JSONL files become available through
Files, staging rows are deleted and reservations are released. Terminal jobs
and result files are retained 30 days. These local resource limits are
deliberate and not advertised as full public Batch service capacity.

## Long-context request extensions

For ordinary OpenAI Chat Completions and Responses (including root aliases),
send `X-Sub2API-Long-Context: attachment` to convert user text parts of at
least 64 KiB into inline UTF-8 text attachments, preserving original bytes,
short task instructions and other roles. The gateway still enforces its body
budget and the 25 MiB local attachment cap. This is an explicit representation
change, not transparent model context expansion. It is rejected for local conversation replay rather than changing previously stored history silently. Web and dedicated Anthropic/Gemini groups accept the final user attachment subject to their limits.

Local file-data rewriting, including explicit local file IDs, marks the
request for scheduling to a native OpenAI API-key account with positive
Responses endpoint support and operator-confirmed account extra
`openai_local_file_input_confirmed: true`. This flag is an operator assertion
based on testing the account's models, not an automatic provider discovery
claim. Unknown OpenAI API-key accounts and incompatible conversion paths are
not eligible for this native OpenAI file capability. The flag is preserved
in the scheduling projection. Explicit Web routing instead uses the separate
Web OAuth capability and uploads local bytes via its attachment protocol.
Dedicated Anthropic and Gemini groups convert the final user UTF-8 file to
the existing native document/text representation, or a Responses raster image
to the native image representation. A selected account with a different
platform, adaptive or credential-shadow routing is rejected before dispatch.
Gemini represents plain text documents as text parts; this is not a claim of
a provider file-storage service or increased context capacity. Other groups
and binary document formats are not enabled by this local attachment path.

For text requiring multiple model calls, POST `/v1/sub2api/long-context/batches`
with `input_file_id` (local UTF-8 file, purpose user_data or assistants),
`endpoint` (/v1/responses or /v1/chat/completions), `completion_window` (24h),
`model`, `chunk_task`, and `aggregate_task`. Optional `chunk_bytes` defaults
to 32768 (1024–131072); `aggregate_bytes` defaults to 262144 (4096–2097152).
The user chooses these bounds for the model; they are byte limits, not
token guarantees. All source bytes are retained in order, with chunk
boundaries at valid UTF-8 and nearby newlines when available. Migration 257
designates precisely one final reducer item. The worker performs map requests
through the ordinary gateway, then claims the aggregation request only when
all chunks have complete text output. Rejected, interrupted, incomplete,
nontext or oversize chunks/results prevent synthesis and appear in the error
file, rather than silently dropping context. The ordered output JSONL includes
each chunk and the final `aggregate` item; ordinary Batch get/list/cancel
apply. The map and reduce calls are separately billable; this is not a
lossless semantic substitute for a single full-context inference.

## Verification

- Unit: local upload part ordering, duplicate/missing parts and cancellation;
  item role and call-ID preservation, supported structured replay, include projection, pagination, upload checksum and expiry; unsupported content rejection, unauthenticated
  access, variation rewrite/route aliases and real image decoding; Requirements
  Broker allowlist, redirect/error/size handling and credential non-disclosure;
  OAuth 401 refresh, concurrent token-rotation reuse and no-refresh-on-403;
  Web Responses text validation, unary output and ordered SSE, and no replay
  or false completion after a partial upstream stream. Default response storage and retention,
  incomplete/contradictory terminal SSE sequences, rollback before terminal
  forwarding, store:false and normal HTTP errors, gateway-sized request bodies,
  streamed conversation ordering and atomic rollback on concurrent changes,
  and cleanup worker start/stop/bounded batches are covered by regression tests.
- Text Batch unit fixtures cover JSONL validation, output formatting,
  credential-free ordinary dispatch and ambiguous interruption. PostgreSQL
  integration fixtures cover cross-key denial, replica claim exclusion, late
  completion denial, cancellation and output/error finalization. Chunked
  upload integration fixtures cover ordered download, checksum rollback,
  scoped access, and cascading deletion. Long-context unit fixtures cover
  byte-exact attachment conversion, UTF-8 splitting, ordered aggregation,
  incomplete result rejection and fail-closed file capability; the integration
  fixture claims the final reducer after map results commit. Execution against a live PostgreSQL
  deployment and full-size throughput/retention validation remain required.
- PostgreSQL integration: isolation between keys in the same group, scoped
  pagination, Files purpose filtering and both cursor directions, cross-key delete denial, rollback, expired uploads and deletion. Scheduled retention
  tests cover expired objects, soft-deleted keys after group reassignment, and
  preservation of active objects.
- No live ChatGPT Web credentials, authorized Web protocol, or live model list
  are available. No live-provider acceptance is claimed.
- The exact Go 1.27.5 toolchain was obtained from the release used by CI.
  The existing GitHub Actions workflow remains the compilation/test/lint gate.
  This draft is not a release or production acceptance.

## Acceptance and remaining gaps

The V7 API remains a **draft**, not a complete replica of the official OpenAI API.
Source anchors for the local production path are
`server/routes/gateway.go:RegisterGatewayRoutes`,
`handler/local_openai.go:Register`,
`handler/local_openai_responses.go:WrapResponses`,
`handler/local_openai_attachments.go:ResolveFileReferences`, and
`pkg/localopenai/store.go:Mutate`. Existing authentication, model policy and
conflicting-field rejection precede the local wrappers; the existing gateway
dispatcher still performs prompt auditing, model scheduling and billing.
The ordinary generation aliases use the same wrappers; Codex-specific routes
and non-OpenAI groups retain their pre-existing generation behavior.

Release blockers and limitations must not be represented as implemented:

- W11–W14: Web returns text and supports real attachment upload for inspected UTF-8 text (text/*, JSON, XML, JavaScript, YAML, CSV, NDJSON, SQL) and PNG/JPEG/GIF/WebP images, up to 10 files and 25 MiB total in the
  final user message only. Inline base64 input (including owner-checked local
  file references) is validated before upload. Remote URLs, opaque upstream file IDs,
  audio/video, unsupported binary documents and historical Web attachments are
  rejected. Upload creation, signed HTTPS Azure Blob PUT, completion and bounded
  processing polling precede the conversation; OAuth headers are never forwarded
  to the blob host; automatic retry/failover is stopped once upload can have begun.
  Private Web protocol reference: [gptweb2api direct transport](https://github.com/5yu4n/gptweb2api/blob/985f4f45a49fbfdb2f8524686ab25759fd5195bb/docs/DIRECT_TRANSPORT.md)
  and [compatibility notes](https://github.com/5yu4n/gptweb2api/blob/985f4f45a49fbfdb2f8524686ab25759fd5195bb/docs/API_COMPATIBILITY.md).
  Neither reference establishes native arbitrary custom tools/function calls, JSON
  mode, effective sampling/output-token controls, or exact token usage. The Web
  transport remains independent of Codex. W11/W13 now provide explicitly local
  compatibility in ordinary Chat Completions and Responses: declared client
  functions (up to 32), auto/none/required/named choice and bounded parallel calls,
  matching text-only function result history, JSON object output and a bounded
  nonreferential JSON Schema subset (object properties/required/additionalProperties,
  items, scalar types, enum/const, numeric/string/array/object bounds and pattern).
  Chat's legacy functions/function_call also reuse the existing API adapter.
  The gateway prompts the Web model for a JSON envelope, verifies the entire
  result, function allowlist and argument schema, and returns standard tool-call
  objects; only the client executes functions. Chat stop sequences and local
  visible-output token limits are enforced after generation using the existing
  tokenizer (structured results that exceed a limit fail rather than becoming
  malformed). These are not native constrained decoding or upstream generation
  limits. Compatibility responses are marked X-Sub2API-Web-Compatibility: local;
  local SSE output is buffered until validated, then emitted in ordered API
  events. Invalid or noncompliant model output returns an error, never a forged
  tool call or successful partial structured response. Tool-result moderation
  uses the existing current-input audit. Hosted/native tools, arbitrary JSON
  Schema dialects/references/combinators, audio/video and non-default sampling
  remain unsupported. W14 remains estimated only; no token counts are invented
  as measured usage. Live OAuth upload/model/function/usage acceptance remains
  pending.
- Local response persistence follows the Responses API default store=true
  behavior for unary and streaming responses, with a 30-day
  local retention period. For streaming requests, nonterminal events are
  forwarded immediately but the terminal response event is withheld until the
  storage transaction commits. If storage fails, the terminal success event is
  replaced with a standard SSE error event. Upstream error events (including
  late errors), incomplete/duplicate terminal frames, terminal type/status
  mismatches, and streams without a terminal response object are never stored.
  The metadata cap limits stored output and conversation replay, not ordinary
  request bodies (the existing gateway body limit still applies). Conversation streaming uses the same replay and append logic as unary; the
  terminal event is withheld until the response and conversation transaction
  succeeds, including when `store:false` only appends the conversation.
- C13: In addition to messages, refusals, function/custom tool calls and their
  outputs, the local storage/replay path recognizes reasoning, compaction,
  computer call/output, file and Web search calls, code interpreter and image
  generation calls, local shell/shell call-output, apply patch call-output, MCP
  list/call/approval request-response, tool search call/output and additional tools. Advanced input items
  require a native OpenAI API-key account with positively confirmed Responses
  support; provider-generated advanced items retain their origin account and
  original upstream IDs internally. Reasoning-only replay may use the original
  regular Codex OAuth account (its existing stateless encrypted-reasoning adapter
  strips upstream-only IDs). Account-bound caller items without owned
  provenance and opaque upstream `item_reference` items fail closed. The local
  Conversations API resolves owner-scoped local message and client call/result
  item references into content snapshots before storage/replay, assigning new
  local IDs when stored; provider-bound item references and duplicate references
  to items already in a replay history are rejected. Web supports replay of
  matched client function calls and text results (string or input_text parts)
  through the local adapter, not arbitrary advanced native tool/provider state.
  No tool is executed by the local store or Web adapter.
  Item creation/list/retrieve consistently project `message.input_image.image_url`,
  `message.output_text.logprobs`, `file_search_call.results`, `web_search_call.results`,
  `web_search_call.action.sources`, `computer_call_output.output.image_url`,
  `code_interpreter_call.outputs` and `reasoning.encrypted_content` without deleting
  any stored replay fields. Upstream optional content is retained only when
  supplied by the provider. New/unknown item types and full live model-specific
  compatibility remain outside the verified contract.
- The Uploads size contract now permits 8 GiB with chunked SQL storage.
  Direct Files Create, attachment inlining and Batch input retain their 25 MiB
  bound. The new per-key reservation, configurable gateway limit, PostgreSQL
  disk capacity and 1000-part limit remain operational constraints; an actual
  8 GiB end-to-end upload has not been accepted in a running deployment.
- Long-context automation must not promise to exceed a model's own context
  window. A07 expands local owner-checked attachment routing to the bounded Web
  upload and dedicated Anthropic/Gemini conversion paths above, not all models
  or providers. Inline UTF-8 plain-text and image attachments are included in the
  existing current-user moderation extraction; format-specific binary document
  extraction and live policy acceptance are not established. Automatic prompt-to-file conversion and chunk aggregation
  are implemented as explicit opt-in local extensions above; no live provider
  compatibility or arbitrary-context accuracy is asserted.
- Text Batch is implemented for self-contained, non-streaming text requests
  through Chat Completions and Responses; live-provider and PostgreSQL
  acceptance remain pending. The bounded local worker is not the public
  OpenAI Batch service, and does not promise upstream batch pricing or throughput.
- Image variations remain an edit-based approximation with an explicitly
  allowlisted model and base64 response; requests for multiple images require a capable existing image-edits account; upstream support is not
  guaranteed. Do not add synthetic URLs or unverified model defaults.

Contract references:
[Files list](https://developers.openai.com/api/reference/resources/files/methods/list),
[Create upload](https://developers.openai.com/api/reference/resources/uploads/methods/create),
[Create conversation items](https://developers.openai.com/api/reference/resources/conversations/subresources/items/methods/create),
[List conversation items](https://developers.openai.com/api/reference/resources/conversations/subresources/items/methods/list).
