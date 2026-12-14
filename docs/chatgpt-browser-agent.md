# ChatGPT Browser Agent — Gateway-integrated Contract v1

This document describes the local Browser Agent and its current integration with the Sub2API Gateway. The supported Gateway contract is text-only: model discovery and streamed text conversations. It does not claim support for uploads or multimodal requests.

## Architecture

- The Admin UI creates a short-lived, single-use pairing intent for one Sub2API account and one local browser profile.
- The standalone Linux Agent opens a dedicated persistent Chrome, Chromium or Edge profile and the genuine `https://chatgpt.com/` site. The user signs in directly at ChatGPT; no Codex OAuth flow is used.
- The Agent initiates an outbound TLS-protected WSS connection to `/browser-agent/connect`. The Gateway does not connect to the user's machine.
- The Agent proves possession of a device key, verifies the signed-in ChatGPT identity inside the browser profile and reports a sanitized identity projection.
- An administrator explicitly confirms the detected identity before the account becomes routable.
- The Gateway uses the Agent for model discovery and text conversation streaming only when the account has a confirmed Browser Agent binding. Unbound accounts retain the existing OAuth Bearer transport. A bound account never silently falls back to OAuth when its Agent is offline or identity verification fails.

The Agent is an internal execution transport. Open WebUI continues to use the existing Sub2API-compatible Gateway API.

## Build and run

From the repository's backend directory:

```bash
go build -o ./bin/chatgpt-browser-agent ./cmd/chatgpt-browser-agent
```

For local profile inspection without Gateway pairing:

```bash
./bin/chatgpt-browser-agent --browser chromium --profile personal
```

For Gateway pairing, create a pairing intent in Admin UI, then run the command shown there. The command uses a hidden terminal prompt so the one-time pairing code is not placed in shell history or process arguments:

```bash
./bin/chatgpt-browser-agent \
  --gateway-url "https://sub2api.example" \
  --browser chromium \
  --profile personal \
  --pairing-code-prompt
```

The Agent prompts for the pairing code without echoing it. Use an interactive terminal. The CLI then opens the dedicated ChatGPT profile; sign in directly at `chatgpt.com`. Keep the Agent process and its background browser page running.

Supported browser values are `chrome`, `chromium`, and `edge`. Profile names are limited to lowercase letters, digits, underscores, and hyphens. The current native launcher and Agent runtime support Linux only.

Optional browser-context overrides:

```bash
./bin/chatgpt-browser-agent \
  --browser chromium \
  --profile personal \
  --user-agent "Mozilla/5.0 ..." \
  --locale en-US \
  --timezone Europe/Amsterdam
```

Stop the Agent with Ctrl+C. Stopping the Agent closes the managed browser process. The profile remains on disk so the user's ChatGPT login can be reused on the next launch.

## Profile storage and isolation

Profiles are stored below the operating system user config directory:

```text
<user-config>/sub2api/chatgpt-browser/profiles/<browser>/<profile>/
```

The Agent creates profile directories with owner-only permissions (0700), rejects symlinked profile directories and takes an exclusive profile lock. Each browser/profile pair receives a separate user-data directory.

Do not point the Agent at an everyday personal browser profile. Use a dedicated Sub2API profile so the browser process and debugging endpoint are isolated from normal browsing.

The durable Agent device credential is stored in a private local file (0600) under the profile configuration. The server stores only a hash of the device token and the public device key. Revoking the binding invalidates the server-side credential immediately. An online Agent removes its matching device file on revoke. Offline devices must reconnect for definitive rejection or have the file removed locally. Unlinking cannot guarantee physical erasure on SSDs, snapshots or backups.

## Identity and authorization

Identity is checked inside the selected persistent browser profile from a ChatGPT-origin page:

- `GET https://chatgpt.com/api/auth/session`
- `GET https://chatgpt.com/backend-api/me`

The Agent requires a stable user identifier from both responses and requires them to match. It sends only a sanitized identity projection and a signed assertion to the Gateway. Credential-bearing session fields, cookies, passwords and browser tokens are not sent through WSS or stored by Sub2API.

The Gateway binds the detected identity to the selected Sub2API account only after explicit administrator confirmation. A changed identity, expired session, logout or failed identity check disables routing for that binding.

These are ChatGPT Web internal endpoints, not stable public APIs. Their response schemas and authorization requirements must be verified with an explicitly authorized test account. Any schema change or endpoint failure must fail closed; the implementation must not downgrade to email-only matching.

## Supported operation contract

Contract v1 registers only these typed operations:

| Operation | Purpose | Upstream path |
| --- | --- | --- |
| `identity.session.read` | Read sanitized ChatGPT session identity | `/api/auth/session` |
| `identity.profile.read` | Cross-check stable account identity | `/backend-api/me` |
| `models.list` | Retrieve the signed-in profile's model catalog | `/backend-api/models` |
| `conversation.create_stream` | Create a text-only conversation and stream its response | `/backend-api/f/conversation` |

The Agent determines the fixed HTTP method, path and allowlisted headers for each operation. The Gateway cannot ask the Agent to fetch an arbitrary URL or perform an arbitrary HTTP request. Browser cookies remain inside Chromium. The Agent uses the page's native same-origin `fetch()` API and does not depend on DOM selectors, click automation or page-text extraction.

Conversation payloads containing attachments or non-text parts are rejected by Contract v1. File uploads, images, audio, video, tools/function calling and other multimodal operations are not supported by this Browser Agent transport.

## Gateway and Account Pool behavior

- A pending pairing temporarily removes the target account from scheduling for the five-minute pairing lifetime.
- A paired account remains unavailable while identity is pending, mismatched, offline or not ready.
- After identity confirmation and Agent readiness, only the Browser Agent-owned scheduler block is removed. Any pre-existing temporary quota, rate-limit or operator block is restored if it is still active.
- On Gateway startup, persisted Browser Agent bindings are marked unavailable until their Agent reconnects and reports ready. Stale Browser Agent-only scheduler blocks are reconciled.
- Agent request IDs, bounded frames, per-request cancellation, heartbeat and lease expiry are handled by the WSS transport.
- Reauthentication and interaction-required responses preserve typed 401/403 errors. Identity mismatch and missing binding are explicit errors.

## Current deployment constraints

- **One Gateway process only.** WSS sessions are held in a process-local map. The scheduler block is persisted, but distributed WSS relay and cross-replica dispatch are not implemented. Do not deploy Browser-Agent-backed accounts behind multiple Gateway replicas.
- **Linux only.** Windows/macOS launchers, browser discovery and service packaging have not been implemented.
- **Text-only.** No upload or multimodal operation is registered.
- **Live acceptance pending.** Repository code and CI do not prove that a real user can sign in, pair, list models and complete a streamed Open WebUI conversation. This must be tested with an explicitly authorized account before production use.
- **Internal upstream API.** ChatGPT Web endpoints can change without notice. Changes must be validated and must fail closed if the contract no longer matches.

## Acceptance checklist

1. Create a pairing from Admin UI and run the CLI with `--pairing-code-prompt`.
2. Sign in directly at `chatgpt.com` using the dedicated profile.
3. Verify that Admin UI shows the expected sanitized identity and that the administrator must explicitly confirm it.
4. Verify that the account becomes schedulable only after the Agent reports ready.
5. Call `GET /v1/models` through the Browser Agent-backed account.
6. Send a text-only streaming request through Open WebUI; verify ordered SSE events, terminal event, cancellation and usage/billing accounting.
7. Terminate the Agent during an idle period and during an active stream; verify scheduler exclusion and reconnect.
8. Test identity mismatch, expired pairing and revocation; each must fail closed without OAuth fallback.
9. Verify restoration of a pre-existing temporary scheduler block.
10. Keep the deployment single-instance until cross-replica dispatch is implemented and tested.

## Identity key and recovery

Before pairing, generate 32 random bytes once with `openssl rand -base64 32`. Put the result in the deployment secret manager as `BROWSER_AGENT_IDENTITY_HASH_KEY` and set `BROWSER_AGENT_IDENTITY_HASH_KEY_VERSION` to 1. Inject the same values at every restart. Missing key disables pairing and connections. Invalid configured values fail startup. Never commit the secret. Migration 259 blocks legacy JWT-derived bindings. Revoke and re-pair them after checking the account in its local profile. For rotation drain Agents, replace the secret, increment the version, restart Gateway and re-pair. Old digests cannot be recovered from hashes alone.

A 403 blocks routing. Complete the challenge in the paired profile and explicitly confirm the newly observed account within two minutes. Reconnect to refresh an expired observation. Binding checks session, profile and catalog again. The catalog cannot prove a conversation-specific challenge is resolved. Another 403 blocks the account again. Internal endpoints have no stability guarantee. Test fixtures are synthetic and must be checked against authorized sanitized responses before rollout. Never store raw sessions, tokens or cookies in fixtures.

## Binding protocol 2

Deploy the Gateway and Agent together. The typed operation contract stays at v1. The WSS hello and proof challenge now require protocol 2. A legacy peer must be upgraded before pairing. A mismatch does not revoke a stored credential. Each bind now requires a fresh, scoped ready response within two minutes. A missing, expired, cross-profile or replayed reply fails closed. A profile exit notification is best effort. Network loss without notification is reported as an offline Agent.

The [phase 1 and 2 audit](pr4-phase12-audit-fa.md) lists the evidence and remaining live checks.

## Phase 3 rollout and acceptance

Deploy migration 260, Gateway, panel and Agent together. Drain connections first. Check for duplicate web identities with
`SELECT array_agg(account_id) FROM chatgpt_browser_agents WHERE chatgpt_user_id_hash IS NOT NULL GROUP BY chatgpt_user_id_hash HAVING count(*)>1;`
Resolve duplicates with owners before migrating. The unique index intentionally fails on conflicts. Legacy bindings without launch settings require explicit Disconnect and pairing again. Old pending codes must be replaced. Do not mix builds.

### A — account and profile

1. Create a regular OpenAI OAuth pool entry using the existing account form, assign its OpenAI group, then open Browser Agent. OAuth is mandatory for admission. Authentication at chatgpt.com is independent. The operator must compare the displayed identity to the intended account before confirmation. Current opens a standalone local tab only and cannot activate a remote account.
2. Select a dedicated browser and a distinct profile per account. Blank overrides inherit native defaults. Use an HTTP or SOCKS5 host and port only. Never put passwords in the panel, command, or logs. For HTTP authentication use a native prompt if supported. Authenticated SOCKS and stored proxy passwords are unsupported. Use a managed local forwarder if needed. The browser uses its native TLS stack. Server-side proxy settings and uTLS do not configure this profile or its network path. The browser proxy does not configure the Agent WSS connection.
3. Issue a code then Disconnect before use. Verify the old code fails. Issue another, run the POSIX command, sign in inside the dedicated window and confirm. Check status becomes active only after ready. Try a second account with the same ChatGPT ID and verify no second activation. Re-login with another identity must block. Disconnect explicitly before replacing a binding.
4. Restart using the command in the status card without the prompt. Verify settings survive and another profile is unchanged. Change one flag and verify the Gateway rejects reconnect. Settings report Agent configuration, not measured browser behavior. For each proxy type use an authorized test proxy, verify requests to chatgpt.com appear at the proxy, disable it and verify an uncached request fails. Verify another profile still works. Never capture cookies or request bodies.

### B — Open WebUI

Use Admin Panel → Settings → Connections → OpenAI → add/edit an OpenAI-compatible connection. Use a Gateway API key restricted to a dedicated OpenAI group containing only confirmed Agent accounts, with allowed models. Unbound accounts can otherwise take the regular OAuth route. Base URL is https://gateway.example/v1 for direct connections. Set connection headers as JSON where supported:
`{"X-ChatGPT-Web-Models":"true","X-ChatGPT-Web-Transport":"true"}`.
Check both catalog refresh and chat. If either misses a header, point this connection at https://web-agent.internal/v1 via a dedicated private reverse proxy. Example Nginx location inside a TLS virtual host restricted to the Open WebUI backend, with a trusted upstream CA configured:

```nginx
location /v1/ {
    proxy_pass https://gateway.example;
    proxy_ssl_server_name on;
    proxy_ssl_verify on;
    proxy_ssl_trusted_certificate /etc/ssl/certs/ca-certificates.crt;
    proxy_set_header Host gateway.example;
    proxy_set_header X-ChatGPT-Web-Models true;
    proxy_set_header X-ChatGPT-Web-Transport true;
    proxy_buffering off;
    proxy_read_timeout 300s;
}
```

Source review of the OpenAI router in [0.6.18](https://github.com/open-webui/open-webui/blob/v0.6.18/backend/open_webui/routers/openai.py) and [0.6.32](https://github.com/open-webui/open-webui/blob/v0.6.32/backend/open_webui/routers/openai.py) found no generic connection headers merge there. [0.8.0](https://github.com/open-webui/open-webui/blob/v0.8.0/backend/open_webui/routers/openai.py) merges headers in get_headers_and_cookies but also uses send_get_request for catalog discovery. Prefer the dedicated proxy for these versions. No live version is certified.

Use GET /v1/models and POST /v1/chat/completions with text, including SSE. POST /v1/responses uses a compatibility adapter with input validation. Limit this Agent acceptance to text. Do not assume native Responses state, attachments, hosted tools or full API parity.
On staging set STAGING_BASE to the private proxy URL ending in /v1 and inject STAGING_KEY from a secret manager. Run `node docs/open-webui-smoke.mjs` with Node 24. Repeat in Open WebUI, check error rendering with an invalid test key, stop an active stream and verify upstream cancellation. With two approved accounts isolate each in turn and check the selected account ID and model list in Gateway telemetry. Then restore both and verify concurrent conversations stay separate. A client abort alone cannot establish upstream cancellation.
