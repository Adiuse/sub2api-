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
| Independent ChatGPT Web transport | V6 service/openai_gateway_service.go; the reference uses private Web endpoints and challenge handling | Not implemented: no supported authorized transport contract or live evidence |
| Web models for a real account | Existing V6 Codex discovery is not a Web catalog | Not implemented for the same reason |
| Conversations | handler/local_openai.go and local_openai_responses.go | CRUD plus message CRUD; unary Responses text-message conversation replay, optimistic conflict detection; tools, multimodal and streaming conversation generation not supported |
| Retrieve/delete stored responses | handler/local_openai_responses.go, local_openai.go | Explicit store:true on non-streaming /v1/responses in OpenAI groups, original response IDs scoped locally; default and streaming storage semantics unchanged |
| Files | handler/local_openai.go | Local multipart create, list, get, content, delete |
| Multipart uploads | handler/local_openai.go | Create, add part, complete ordered part IDs, cancel; one-hour expiry |
| Very long text via attachments | handler/local_openai_attachments.go | Explicit local file_id becomes an inline file_data reference for OpenAI requests; no automatic prompt-to-file conversion, no claim that an upstream accepts any particular file or exceeds native context |
| Text Batch | Existing V6 image worker is not a text worker | Not implemented; durable dispatch must revalidate authorization, account scheduling, rate limits and billing without retaining plaintext client credentials |
| Image variations | handler/local_openai_variations.go | One supplied PNG/JPEG/WebP, explicit model, n=1, b64_json; rewrites before group model policy to the existing image edits route |

## Local storage

Migration 253 creates PostgreSQL objects scoped by API key ID and group ID.
There is no filesystem store or new credential storage. All mutations lock the
existing API key row and verify active ownership, serialize per-key limits and
commit atomically. The key/group scope is shared across replicas through SQL,
so there is no separate Redis cache of sensitive objects. Explicit caps:
25 MiB per file/upload, 2 MiB metadata, 128 MiB and 1000 objects per key,
100 parts per upload, 1000 messages per conversation. Expired upload objects
are inaccessible and lazily reclaimed on the next successful owner mutation.
Hard deletion of a key/group cascades; soft-deleted keys are inaccessible
through the normal authentication path, but their objects are not yet
automatically purged. Do not use as a production retention system until a
scheduled retention/cleanup policy has been reviewed.

Conversation and response data is stored in the deployment's PostgreSQL
database. Backups and access controls must account for it. A successful
upstream request can still be billable if the local storage transaction fails
or a conversation changes concurrently; the request returns an error rather
than falsely reporting local persistence. There is no automatic retry of this
operation. The variation endpoint is an edit-based approximation, not a new
upstream model or a native variation contract.

## Verification

- Unit: local upload part ordering, duplicate/missing parts and cancellation;
  message role preservation, unsupported content rejection, unauthenticated
  access, variation rewrite and validation, delayed unary response.
- PostgreSQL integration: isolation between keys in the same group, scoped
  pagination, cross-key delete denial, rollback, expired uploads and deletion.
- No live ChatGPT Web credentials, authorized Web protocol, or live model list
  are available. No live-provider acceptance is claimed.
- The exact Go 1.27.5 toolchain was obtained from the release used by CI.
  The existing GitHub Actions workflow remains the compilation/test/lint gate.
  This draft is not a release or production acceptance.
