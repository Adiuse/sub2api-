# Sub2API+ Dot tools (OpenCode v2)

This package registers only three concrete read-only tools. OpenCode uses Sub2API's own authenticated gateway, which uses the original pinned Browser Agent WSS and CDP connection. It is not OpenAI Custom MCP and does not access ChatGPT credentials.

## Local setup (account-owner only)

1. Build the Gateway and Browser Agent from the same Draft PR7 revision. Retain the existing Browser Agent pairing and explicit group-to-account pin (`gateway.browser_agent_account_pins`); no account pool substitution is allowed.
2. On both Gateway and Agent set `BROWSER_AGENT_DOT_UI_PROBE_ENABLED=1`.
3. On the Gateway, explicitly set `BROWSER_AGENT_DOT_GATEWAY_GRANTS` with comma-separated entries of `keyID:adminID:accountID:compoundDotID`. These are **numeric database IDs**, not API key secrets. Synthetic example: `5:7:42:owner~first,5:7:42:owner~second`. The API key must be active, belong to the same active administrator that created the binding, and be in the pinned OpenAI group. Other keys and accounts are denied. A malformed entry disables the entire grant set. Limit: 64 entries, 16 Dots per key. Do not list a Dot without the owner's authorization.
4. Configure the plugin in your local OpenCode v2 plugin configuration using the repository's `index.ts`. After `npm ci --ignore-scripts`, set in the OpenCode process environment (via your own secret manager or shell, not the model or committed config):
   - `SUB2API_DOT_GATEWAY_URL=https://YOUR_GATEWAY/v1/sub2api/dot` (HTTP loopback allowed for local development).
   - `SUB2API_DOT_GATEWAY_TOKEN`: your existing **Sub2API API key** that matches the grant. Never a ChatGPT cookie/token or admin JWT.
5. For multiple independent accounts, instead of `SUB2API_DOT_GATEWAY_TOKEN`, set `SUB2API_DOT_CONNECTIONS=home:SUB2API_DOT_KEY_HOME,clinic:SUB2API_DOT_KEY_CLINIC` and set those two environment variables to the separately pinned, granted Sub2API API keys. Never place their values in tool arguments. With a single key use alias `default`. The tools `sub2api_dot_connections`, `sub2api_dot_targets` and `sub2api_dot_probe` are available after plugin load; every target or probe call must explicitly select an alias. Targets are **operator configured**, not upstream room discovery. Probe opens a disposable tab in the paired profile and checks visible composer; it always reports `room_verified=false`, `delivery_verified=false`. A returned manual handoff URL must be opened by the owner in the correct paired browser profile; select the room and send there personally. None of these tools submits a message or returns replies.
6. Owner can run the exact same HTTP client outside OpenCode to test wiring without sending: `node smoke.mjs default owner~first` (use an authorized configured ID). A successful smoke establishes UI access only. Probe requests have a per-connection cooldown; do not loop or rotate accounts.

## Tests

```sh
npm ci --ignore-scripts
npm test
npm run typecheck
```

The previous `localDotClient` job contract remains internally testable but is **not registered** as an operational tool. Until a verified room and delivery/feed transport exists, submit/status/refresh are not deployed; automatic sending, response delivery, attachments, task state and approvals are still unimplemented. This is intentionally not an automatic Dot connector. See [implementation status](../../docs/DOT_CONNECTOR_IMPLEMENTATION_FA.md).
