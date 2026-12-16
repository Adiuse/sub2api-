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
   different ChatGPT identity: persisted local objects belong to `(key, group)`.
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
   opt out by omitting them. Group membership, billing and account capacity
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

Stateless clients replay the assistant call and matching result ID. Stored
Responses can use an owned local conversation (`conv_local_…`); each append
uses the store's optimistic transaction. Alternatively, a new pinned-group
response stored outside a local conversation can be continued via
`previous_response_id` and **only new user input or function results**.
The response row keeps its bounded transcript privately in `content` with
the account pin; reads require the original key, group and pin. The same
transaction, quota, 30-day expiry and delete cover both. Prior responses
without a transcript cannot serve as parents. `store:false` on the next turn
does not create another replayable snapshot. Do not mix the two reference modes.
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
  The final answer requires the contents returned by the client tool.
- Live acceptance requires a deployed gateway with the implementation,
  a scoped key and a paired, confirmed online ChatGPT profile. On an authorized
  test workspace, write a random value to `sample.txt` and run `opencode run
  --model sub2api/coder 'Read sample.txt and return its contents'`. Match the
  emitted call and returned result IDs; compare the final answer to the file.
  Repeat with read permission denied, client cancellation, two concurrent
  subagents and the bound account disconnected while a second account is online.
  Verify no execution is logged against the second account. A simulated model
  or successful CI job cannot close these live gates.
