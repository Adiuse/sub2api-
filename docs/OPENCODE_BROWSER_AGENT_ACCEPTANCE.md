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
