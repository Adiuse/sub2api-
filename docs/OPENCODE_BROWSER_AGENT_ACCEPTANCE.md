# OpenCode Browser Agent implementation and acceptance

Baseline: main `2130107b3`, specification PR #5 head `29c03e4e1`.
The two trees differ only by the Persian specification. Compared to its earlier
baseline, main additionally binds browser identity, handles singleton recovery
and classifies bound Web failures as terminal. Do not duplicate those controls.

| Specification | Production path (under `backend/internal`) | Regression / acceptance | Baseline gap |
|---|---|---|---|
| 2–5, 11: authenticated scope and admission | server/middleware/api_key_auth → handler/openai_chat_completions or openai_gateway_handler → service/openai_account_scheduler → service/browser_agent_content | middleware policy, scheduler, TestAgentTextOnly | binding is captured **after** scheduling; raw tool fields rejected |
| 6–8: Chat and Responses, result IDs, multi-turn, parallel, validation | service/chatgpt_web_transport, chatgpt_web_responses → chatgpt_web_local_compat | TestChatGPTWebLocalCompatibilityContracts, TestChatGPTWebLocalFunctionHistory, TestChatGPTWebLocalFunctionEndpoints | parsers and output writers exist; Browser Agent admission prevents use |
| 9, 12: SSE, limits, cancellation and ownership | service/chatgpt_browser_agent, browser_agent_cluster, chatgpt_web_local_compat → pkg/chatgptbrowseragent | TestGatewayCancelsOversizedStream, browser_agent_response_scope_test, browser_agent_cluster_test | exercise converted text through transport; keep raw tool execution out of WSS |
| 10: stateless and stored history | handler/local_openai_responses → service/chatgpt_web_responses | local Responses replay/ownership tests | stored Responses wrapper precedes model handler; preserve object scope |
| 13–15: provider and acceptance | OpenCode → authenticated `/v1/models`, `/v1/chat/completions`, `/v1/responses` | isolated client contract, authorized live run | CI or a local client fixture cannot establish live acceptance |

## Deployment

1. Pair the Linux Browser Agent with the dedicated browser profile. Sign in
   there and confirm the displayed identity in the Sub2API admin pairing UI.
   The agent must be online and the account schedulable. Use a dedicated
   OpenAI group and issue its client key. Never reuse that key/group for a
   different ChatGPT identity. Migration 261 scopes browser objects to
   `(key, group, browser account)` for reads, updates, item references and
   deletion. Unbound objects retain their old scope. Apply the migration and
   upgrade all gateway replicas before enabling or changing pins. Pre-upgrade
   responses with a recorded pin keep it; legacy conversations without a
   recorded pin cannot be adopted by a pinned group.
2. Set `gateway.browser_agent_account_pins: {42: 71}` (replace **42** with
   the group ID and **71** with its upstream account ID) and
   `gateway.browser_agent_local_tools_enabled: true` in the gateway YAML.
   Apply config to **every** gateway instance. The flag defaults to false.
   Turning it off while retaining the pin disables new tool turns without
   releasing the account boundary. Accepted in-flight turns use their snapshot.
3. Use a secret manager or environment to supply `SUB2API_KEY` to OpenCode.
   Check the selected group's real catalog, substituting your gateway origin:

   ```sh
   curl --fail-with-body --header "Authorization: Bearer $SUB2API_KEY" \
     --header 'X-ChatGPT-Web-Models: true' \
     https://gateway.example.com/v1/models
   ```

4. OpenCode v2 provider configuration (`opencode.json`):

   ```json
   {
     "$schema": "https://opencode.ai/config.json",
     "model": "sub2api/coder",
     "providers": {
       "sub2api": {
         "package": "@opencode/ai/providers/openai-compatible",
         "headers": {"X-ChatGPT-Web-Transport": "true", "X-ChatGPT-Web-Models": "true"},
         "settings": {
           "baseURL": "https://gateway.example.com/v1",
           "apiKey": "{env:SUB2API_KEY}"
         },
         "models": {"coder": {"modelID": "REPLACE_WITH_CATALOG_ID"}}
       }
     }
   }
   ```

   Set the same provider on project agents with explicit model overrides.
   No ChatGPT credential is used by this provider. Gateway authentication sets
   the Web transport and models headers for the pinned group; callers cannot
   opt out of the account boundary by omitting them. On a cluster the relay
   runs before authentication, so send the above headers for owner discovery.
   Group membership, billing and account capacity
   checks still apply. The authenticated group, not a client `project_id`,
   authorizes dispatch; use separate keys for project-local stored objects.

## Protocol and limits

Both public APIs accept declared client functions. The gateway prepares a
text transcript for the existing browser operation. Only a complete validated
upstream result becomes an executable call in the client. Function output is
data, never a gateway-side instruction. Structured SSE is buffered (2 MiB);
tool definitions have a combined 64 KiB budget, 32 declarations, at most
8 calls in a parallel turn and 1000 prepared messages. The existing bounded
JSON schema subset rejects external `$ref`, unsupported schema keywords and
unmatched results. Unsupported hosted tools are errors. V2 user attachments
remain separately gated; tool results are textual. No WSS protocol upgrade.

The schema allowlist is `type`, `title`, `description`, `default`, `enum`,
`const`, `required`, `properties`, `additionalProperties`, `items`, `minimum`,
`maximum`, `exclusiveMinimum`, `exclusiveMaximum`, `multipleOf`, `minLength`,
`maxLength`, `pattern`, `minItems`, `maxItems`, `minProperties`, and
`maxProperties`. Object schemas at the root and boolean subschemas are
supported. The inspector allows at most 20 nested levels and 2048 schema
nodes. Structured output and tools can coexist: a message must satisfy the
requested JSON format, while a function call must satisfy the function schema.
Stop sequences cannot truncate structured output. Contract v1 permits up to
1 MiB per converted text part and 16 MiB for the entire browser request.

Conversion logs contain counts, duration and synthetic IDs. Debug-level
transport events include a per-connection ID, cancellation and timeout.
Prompt auditing is a separate operator setting under `internal/securityaudit`;
its configured scanners, input size, pass-event policy and access controls
apply to this route too. Its default payload TTL is 30 minutes, separate
from the 30-day stored Responses expiry.

Stateless clients replay the assistant call and matching result ID. Stored
Responses can use an owned local conversation (`conv_local_…`); each append
uses the store's optimistic transaction. Alternatively, a new pinned-group
response stored outside a local conversation can be continued via
`previous_response_id` and **only new user input or function results**.
The response row keeps its bounded transcript privately in `content` with
the account pin; reads require the original key, group and pin. The same
transaction, quota, 30-day expiry and delete cover both. Prior responses
without a transcript cannot serve as parents. `store:false` on the next turn
does not create another replayable snapshot. Each completed stored continuation
records a successor on its parent in the same transaction. Competing stored
continuations cannot both commit; a stale writer gets a conflict. For branching
replay, send a complete stateless history. Do not mix the two reference modes.
Client-supplied stateless history is checked for consistency, not attested
as previously issued by the server.

## Evidence and how to reproduce

- Baseline: OpenCode v2.5.1 sent `/v1/chat/completions`, 12 real function
  definitions, `stream_options` and `max_completion_tokens`. Captured with a
  fresh isolated home directory and loopback endpoint, without user prompts
  or credentials. This establishes client shape only.
- From `backend`, run `go test -tags unit ./internal/service -run
  'Test(BrowserAgentLocalTools|BrowserAgentParallelResults|ChatGPTWebLocal)'`.
  The Browser Agent test runs both endpoints in unary and SSE mode, passes
  through the production browser session/transport, obtains a generated call
  ID and replays it in a second turn. The socket peer supplies model text.
- `TEST_OPENCODE_CLIENT=1 go test -tags unit ./internal/service -run
  '^TestBrowserAgentOpenCodeClient$' -count=1` runs a real isolated OpenCode
  binary, a temporary file with unpredictable contents and a fixture model.
  The final answer requires the contents returned by the client tool. A second
  parallel read is denied by the OpenCode permission policy. A Python 3
  stdio MCP peer advertises a function schema to OpenCode, and its independent
  random result must return through the model transcript. The client also
  starts two real `general` subagents with distinct prompts; the fixture peer
  holds the first child's reply until both are in flight on the pinned socket.
- Live acceptance requires a deployed gateway with the implementation,
  a scoped key and a paired, confirmed online ChatGPT profile. On an authorized
  test workspace, write a random value to `sample.txt` and run `opencode run
  --model sub2api/coder 'Read sample.txt and return its contents'`. Match the
  emitted call and returned result IDs; compare the final answer to the file.
  Repeat with read permission denied, client cancellation, two concurrent
  subagents and the bound account disconnected while a second account is online.
  Verify no execution is logged against the second account. A simulated model
  or successful CI job cannot close these live gates.

## Traceability for specification §14

Paths below are relative to `backend/internal`. Tests without live credentials
verify protocol or policy boundaries only.

| Requirement | Implementation | Evidence / remaining gate |
|---|---|---|
| Off by default; per-group rollout, rollback and status | `config/config.go`, `server/middleware/api_key_auth.go`, `handler/openai_gateway_browser_agent.go` | `TestLoadBrowserAgentPins`, `TestBrowserAgentRouteScope`, `TestBrowserAgentLocalToolsPolicy`; disable the flag without removing the pin |
| Schema and choice | `service/chatgpt_web_local_compat.go` | `TestChatGPTWebLocalCompatibilityContracts` |
| Parser, malformed or oversized output | `service/chatgpt_web_local_compat.go`, `chatgpt_web_content.go` | `TestChatGPTWebLocalJSONAndLimits`, `TestChatGPTWebLocalInvalidOutputNoSuccessOrReplay` |
| Chat unary and buffered SSE | `service/chatgpt_web_transport.go` | Chat branches of `TestBrowserAgentLocalToolsRoundTrip`; real client below |
| Responses unary and buffered SSE | `service/chatgpt_web_responses.go` | Responses branches of `TestBrowserAgentLocalToolsRoundTrip`; stored continuation below |
| Unique IDs, matching and replay of parallel tool errors/results | `service/chatgpt_web_local_compat.go` | `TestBrowserAgentParallelResults`, `TestChatGPTWebLocalFunctionHistory` |
| Stored continuation and deletion/TTL | `handler/browser_response_input.go`, `local_openai_responses.go`, `pkg/localopenai/store.go` | `TestBrowserStoredCallContinuation`, `TestBrowserStoredInputPrivateAndAtomic`, `TestLocalStreamingConversationAtomicAppend`, `TestLocalOpenAIStoreOwnerIsolationAndAtomicity` |
| Cancellation, timeouts, frame bounds, no transport retry | `service/chatgpt_browser_agent.go`, `chatgpt_web_transport.go` | `TestGatewayCancelsOversizedStream`, `TestBrowserAgentCancellationReleasesBlockedDelivery`, `TestBrowserAgentCancelledRequestTombstonesAreBoundedAndExpire`; live disconnect still required |
| Cluster handoff, revoke and pinning | `handler/browser_agent_cluster.go`, `service/browser_agent_cluster.go`, `browser_agent_policy.go`, `openai_*scheduling.go`, `openai_account_scheduler.go` | `TestBrowserConcurrentPeerRelay`, `TestBrowserClusterPostgresTakeover`, `TestBrowserAgentToolsCaptureConnectionBeforeConversion`, `TestBrowserAgentCatalogAdmissionPinsSession`; physical second account not exercised locally |
| V1 vs V2 and scope regression | `service/browser_agent_media.go`, `pkg/chatgptbrowseragent/operations.go`, `media_turn.go` | `TestAgentTextOnly`, `TestBoundMediaTurn`, Browser Agent package and integration suites |
| Resource limits and observability | `service/chatgpt_web_local_compat.go`, `chatgpt_browser_agent.go` | `TestBrowserAgentInboundFrameBounds`, `TestGatewayCancelsOversizedStream`; conversion log contains generated request ID, internal account ID, duration, count and bytes, not file contents |
| Account isolation | `service/openai_account_scheduler.go`, `openai_gateway_scheduling.go` | `TestBrowserAgentToolsUnavailableAccountDoesNotUseHealthyPeer`; two deployed accounts still required |
| Concurrent sessions | `service/chatgpt_browser_agent.go` | Overlapping left/right child requests on one socket in `TestBrowserAgentOpenCodeClient` |
| Live OpenCode file read | `service/browser_agent_opencode_client_test.go` | Real file and client; fixture model and socket peer. Live ChatGPT pending |
| Live permission denial | Same client test | OpenCode's configured deny rule; interactive refusal with live ChatGPT pending |
| Live subagents | Same client test | Real manager and two general subagents, fixture upstream. Paired deployment pending |

Reference run: OpenCode v2.5.1 on Linux. Local PostgreSQL fault tests need
Docker; the local harness skipped them because the worker cannot access the
Docker socket. Use the PR's GitHub Actions `test` job for integration and race
results and its Security Scan for dependency findings.

## Static audit: implementation boundaries

| Specification | Enforcement in the ordinary entry points |
|---|---|
| §§2–4: responsibility and validation | `/v1` API-key auth precedes local replay and the normal billed handler. `checkAgentContent` checks public JSON; the shared adapters normalize function declarations and results. `browserTurn` validates the generated payload, and the receiving agent validates the operation independently. The function name never selects a browser operation. |
| §§5–8: rollout, wire contracts and parsing | The flag defaults off and requires a group pin. Both APIs use `webLocalCompatibility`; only the function envelope arm can produce a call. It checks literal field names, allowlisted functions, choice, count and schema before the response writer sees any call. |
| §§9–10: stream, history and storage | Structured streaming buffers before parsing. Request-local pending-call maps match results by ID. Conversation append compares the previous snapshot; stored parent continuations recheck their parent under the key row lock. Scope and expiry are checked on both retrieval and mutation. |
| §§11–12: dispatch and lifecycle | Middleware, scheduler and dispatch independently constrain the account. The selected session is captured before conversion and rechecked for model admission. The bound stream returns before the OAuth retry branch. Cancellation sends the WSS cancel frame and removes the pending waiter. The gateway request ID links validation telemetry to the socket operation and connection generation. |
| §§13–15: provider and acceptance | The opt-in fixture uses the documented provider settings, a real OpenCode binary, a client-side MCP peer and concurrent subagents. The §14 table identifies the live gates that source review cannot close. |

Database evidence from this audit: applied the production migrations on a
private PostgreSQL 16 instance and ran `TestLocalOpenAIStoreOwnerIsolationAndAtomicity`,
including the re-pin/remove-pin case. Only the Docker bootstrap in `TestMain`
was replaced locally via Go's overlay; store code, migrations and test
assertions were unmodified.
