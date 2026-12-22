# Sub2API+ Dot tools (OpenCode v2)

This is the local client side of the connector, not a ChatGPT API, model provider, or working remote Dot connector. It uses the official OpenCode v2 plugin SDK.

```sh
npm ci --ignore-scripts
npm test
npm run typecheck
```

Do not enable on a live account until Sub2API exposes a reviewed authenticated mount of `NewLocalHandler` backed by a real authorized transport. The package is intentionally not auto-loaded by Sub2API. No gateway route is deployed by installing these files. The future deployment would load this plugin in OpenCode and provide `SUB2API_DOT_GATEWAY_URL` (its own HTTPS gateway or loopback address, including mount prefix) and `SUB2API_DOT_GATEWAY_TOKEN` (a dedicated local gateway credential, **not** a ChatGPT cookie or access token) in the process environment. Never put tokens in model inputs, project config, or logs.

Tools: submit (owner-authorized write, at most one local dispatch attempt for a request ID), status (local journal), refresh (one read-only reconciliation). Preserve request_id across retries; after ambiguous delivery, do not resend. Completion requires explicit evidence. No account failover or substitute model is used. Gateway authorization and actual binding resolution are required on the server; OpenCode tool descriptions are not a security boundary.

See [implementation status](../../docs/DOT_CONNECTOR_IMPLEMENTATION_FA.md).
