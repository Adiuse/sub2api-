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
| Independent ChatGPT Web transport | internal/pkg/chatgptweb/client.go; service/chatgpt_web_transport.go; service/chatgpt_web_responses.go | Separate Web model/conversation requests, OAuth-only account eligibility, account proxy/concurrency, optional operator-managed Requirements Broker; one forced OAuth refresh retry after HTTP 401. Enabled per request with X-ChatGPT-Web-Transport: true for Chat Completions and ordinary Responses (unary and SSE). Text-only; no tools, multimodal input, or live-provider acceptance claimed |
| Web models for a real account | handler/openai_codex_models_handler.go and gateway model route | GET /v1/models with X-ChatGPT-Web-Models: true selects a regular OAuth account and queries /backend-api/models; group model allowlist filters the returned catalog; no live-provider acceptance claimed |
| Conversations | handler/local_openai.go and local_openai_responses.go | CRUD plus item CRUD; max 20 supplied items per create request; stable item pagination and page boundaries; unary and streaming Responses replay for text messages, user image/file input, function and custom tool calls, string and typed text/image/file tool outputs, and assistant refusals, with optimistic conflict detection; two message include selectors supported; other item types remain unsupported |
| Retrieve/delete stored responses | handler/local_openai_responses.go, local_openai.go | store defaults to true; unary and streamed responses are stored for 30 days unless store:false; streamed terminal events are forwarded only after persistence commits, otherwise an SSE error event is sent; GET/DELETE /v1/responses/:id; streaming conversation append uses the same atomic transaction and optimistic conflict detection as unary |
| Files | handler/local_openai.go | Local multipart create, list, get, content, delete; create accepts expires_after[anchor] and expires_after[seconds]; list supports purpose, asc/desc, after, limit 1–10000 (default 10000), first_id and last_id; per-owner storage caps still apply |
| Multipart uploads | handler/local_openai.go | Create, add part, complete ordered part IDs, optional MD5 integrity verification, cancel; one-hour upload expiry; expires_after sets the resulting file expiration (created_at, 3600–2592000 seconds) |
| Very long text via attachments | handler/local_openai_attachments.go | Explicit local file_id becomes an inline file_data reference for ordinary OpenAI Responses and Chat Completions (including root aliases); conversation replay resolves historical IDs after reconstruction, including user image file IDs as inline image_url; no automatic prompt-to-file conversion, no claim that an upstream accepts any particular file or exceeds native context |
| Text Batch | Existing V6 image worker is not a text worker | Not implemented; durable dispatch must revalidate authorization, account scheduling, rate limits and billing without retaining plaintext client credentials |
| Image variations | handler/local_openai_variations.go and server/routes/gateway.go | POST /v1/images/variations (also root alias); one fully decoded PNG/JPEG/WebP, explicit model (required for group allowlist enforcement), n=1–10 (subject to the existing native image capability/scheduler), b64_json, optional supported size; rewrites through the existing image edits route after group/model policy. This is an edit-based approximation, not a native upstream variation API |

## ChatGPT Web requirements and authentication

The Web transport is isolated from Codex and is selected only when the caller
explicitly sends `X-ChatGPT-Web-Transport: true` to ordinary OpenAI chat-completions or Responses routes. The Responses adapter accepts text input and messages, instructions, stream and store; unsupported parameters are rejected. It uses the existing Responses scheduler, moderation, billing and local response/conversation persistence. It emits locally generated response/message IDs and ordered Responses SSE events, not upstream Responses IDs; `X-Sub2API-Usage-Estimated: true` marks the adapter's estimated usage. It accepts regular OpenAI OAuth accounts only; PAT, SetupToken, Agent Identity and credential-shadow accounts are rejected before scheduling, token use and forced refresh. A Web HTTP 401 invalidates the cached access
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

## Local storage

Migration 253 creates PostgreSQL objects scoped by API key ID and group ID.
There is no filesystem store or new credential storage. All mutations lock the
existing API key row and verify active ownership, serialize per-key limits and
commit atomically. The key/group scope is shared across replicas through SQL,
so there is no separate Redis cache of sensitive objects. Explicit caps:
25 MiB per file/upload, 2 MiB metadata, 128 MiB and 1000 objects per key,
100 parts per upload, 1000 items per conversation. The Files list contract accepts up to 10,000 entries per page; the independent owner quota remains 1,000 objects. Batch-purpose files expire in 30 days unless Files Create or Upload specifies a different valid file expiry. Expired upload/file/response objects are inaccessible immediately and reclaimed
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

- The independent Web transport includes a local text-only Responses adapter;
  no tool/function calls, multimodal transport, JSON mode, or unsupported sampling
  controls. Its usage counters are estimates. A live authorized OAuth account
  and the actual upstream protocol/model catalog must be tested separately.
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
- Conversation replay supports messages (including refusals), function and custom
  tool calls, and string or typed text/image/file tool outputs. The supported `include` selectors are
  `message.input_image.image_url` and `message.output_text.logprobs`;
  unsupported selectors/item types are rejected rather than fabricated. Item creation, listing and retrieval consistently project the supported selectors without removing stored replay content.
- The 25 MiB local object cap is materially smaller than the public Uploads
  API's maximum; it is a deliberate PostgreSQL/memory protection, not an
  assertion of full size compatibility. Removing it requires a bounded,
  streaming storage design and corresponding quota/migration tests.
- Long-context automation must not promise to exceed a model's own context
  window. Local attachment resolution does not make Web or other providers
  support files. Inline UTF-8 plain-text and image attachments are included in the existing current-user moderation extraction; format-specific binary document extraction and live policy acceptance are not established. Automatic prompt-to-file conversion and chunk aggregation
  remain unimplemented.
- Text batches are not implemented. Acceptance requires durable scoped jobs
  and items, worker claims across replicas, cancellation and terminal output/
  error files, credential-free job records, authorization and group membership
  revalidation at dispatch, preserved prompt audit/billing/rate-limit paths,
  and an explicit policy for ambiguous interrupted billable requests (no
  automatic duplicate execution). The image batch worker alone is not evidence.
- Image variations remain an edit-based approximation with an explicitly
  allowlisted model and base64 response; requests for multiple images require a capable existing image-edits account; upstream support is not
  guaranteed. Do not add synthetic URLs or unverified model defaults.

Contract references:
[Files list](https://developers.openai.com/api/reference/resources/files/methods/list),
[Create upload](https://developers.openai.com/api/reference/resources/uploads/methods/create),
[Create conversation items](https://developers.openai.com/api/reference/resources/conversations/subresources/items/methods/create),
[List conversation items](https://developers.openai.com/api/reference/resources/conversations/subresources/items/methods/list).
