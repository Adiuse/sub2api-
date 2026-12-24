# ChatGPT Browser Agent — deployment and contracts

Contract V1 covers model discovery and streamed text. Opt-in V2 adds image and plain text attachments to the final user turn. See S2 and S4 for rollout and acceptance.

## Architecture

- The Admin UI creates a short-lived, single-use pairing intent for one Sub2API account and one local browser profile.
- The standalone Agent opens a dedicated persistent Chrome, Chromium or Edge profile and the genuine `https://chatgpt.com/` site. The user signs in directly at ChatGPT; no Codex OAuth flow is used.
- The Agent initiates an outbound TLS-protected WSS connection to `/browser-agent/connect`. The Gateway does not connect to the user's machine.
- The Agent proves possession of a device key, verifies the signed-in ChatGPT identity inside the browser profile and reports a sanitized identity projection.
- An administrator explicitly confirms the detected identity before the account becomes routable.
- Confirm identity before routing. Browser-only entries stay blocked until ready and have no OAuth fallback. Legacy unbound OAuth entries retain their existing transport.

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

The Agent prompts for the pairing code without echoing it. Use an interactive terminal. During initial interactive pairing the CLI opens only its visible login window; complete sign-in and any website challenge manually at `chatgpt.com`, then type `READY` and press Enter in the terminal at the owner-confirmation prompt. Blank lines and other input do not count as confirmation. Only after that explicit action does the Agent create its separate minimized processing window and commence pairing. The prompt is not identity verification: the existing Gateway binding and administrator confirmation still apply. Ctrl+C or closing the browser cancels the unsent pairing attempt. Keep the Agent process and its background browser page running once paired. Local-only profile mode (no Gateway URL) does not create a processing window. The pairing lifetime starts when the Admin issues the code, not when `READY` is entered.

Supported browser values are `chrome`, `chromium`, and `edge`. Profile names are limited to lowercase letters, digits, underscores, and hyphens. Native launch paths are defined for Linux, Windows and macOS. Platform acceptance is pending.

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

Contract V1 rejects attachments. The separate v2.multimodal operation allows v2.image.input and v2.file.upload under S4. Only text responses are streamed. Image generation, audio, video and tools have no approved upstream operation here.

## Gateway and Account Pool behavior

- Pairing codes expire after fifteen minutes. Browser-only accounts stay unavailable after expiry or revocation until pairing and readiness succeed.
- A paired account remains unavailable while identity is pending, mismatched, offline or not ready.
- After identity confirmation and Agent readiness, only the Browser Agent-owned scheduler block is removed. Any pre-existing temporary quota, rate-limit or operator block is restored if it is still active.
- On Gateway startup, persisted Browser Agent bindings are marked unavailable until their Agent reconnects and reports ready. Stale Browser Agent-only scheduler blocks are reconciled.
- Agent request IDs, bounded frames, per-request cancellation, heartbeat and lease expiry are handled by the WSS transport.
- Reauthentication and interaction-required responses preserve typed 401/403 errors. Identity mismatch and missing binding are explicit errors.

## Current deployment constraints

- **One elected WSS owner per cluster.** Multiple ingress replicas relay to that owner. This provides failover but does not shard connected profiles. See S2.
- **Desktop login required.** A user session with a graphical browser is required on all three platforms.
- **Opt-in media.** Set BROWSER_AGENT_MEDIA_V2=true in both Gateway and Agent processes and restart. Mixed capability deployments are unsupported.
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
10. Run S2 with two replicas, then repeat S4 via the follower.

## Identity key and recovery

Before pairing, generate 32 random bytes once with `openssl rand -base64 32`. Put the result in the deployment secret manager as `BROWSER_AGENT_IDENTITY_HASH_KEY` and set `BROWSER_AGENT_IDENTITY_HASH_KEY_VERSION` to 1. Inject the same values at every restart. Missing key disables pairing and connections. Invalid configured values fail startup. Never commit the secret. Migration 259 blocks legacy JWT-derived bindings. Revoke and re-pair them after checking the account in its local profile. For rotation drain Agents, replace the secret, increment the version, restart Gateway and re-pair. Old digests cannot be recovered from hashes alone.

A 403 blocks routing. Complete the challenge in the paired profile and explicitly confirm the newly observed account within two minutes. Reconnect to refresh an expired observation. Binding checks session, profile and catalog again. The catalog cannot prove a conversation-specific challenge is resolved. Another 403 blocks the account again. Internal endpoints have no stability guarantee. Test fixtures are synthetic and must be checked against authorized sanitized responses before rollout. Never store raw sessions, tokens or cookies in fixtures.

## Binding protocol 5

Deploy the Gateway and Agent together. The typed operation contract stays at v1. The WSS hello and proof challenge now require protocol 5. A legacy peer must be upgraded before pairing. A mismatch does not revoke a stored credential. Each bind now requires a fresh, scoped ready response within two minutes. A missing, expired, cross-profile or replayed reply fails closed. A profile exit notification is best effort. Network loss without notification is reported as an offline Agent.

The [phase 1 and 2 audit](pr4-phase12-audit-fa.md) lists the evidence and remaining live checks.

## Phase 3 rollout and acceptance

Deploy migration 260, Gateway, panel and Agent together. Drain connections first. Check for duplicate web identities with
`SELECT array_agg(account_id) FROM chatgpt_browser_agents WHERE chatgpt_user_id_hash IS NOT NULL GROUP BY chatgpt_user_id_hash HAVING count(*)>1;`
Resolve duplicates with owners before migrating. The unique index intentionally fails on conflicts. Legacy bindings without launch settings require explicit Disconnect and pairing again. Old pending codes must be replaced. Do not mix builds.

### A — account and profile

1. In Accounts choose the new Browser Agent action, enter a unique name and select an active OpenAI group that permits non-OAuth accounts. POST /api/v1/admin/accounts/browser-agent/new creates an account and group membership atomically. Use the same admin to pair. Regular OAuth entries remain available for existing deployments. Compare the detected identity before confirmation.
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

## Phase 4 deployment and verification

**Upgrade boundary.** Deploy Agent and Gateway together. Protocol 5 scopes request and cancel frames to Agent, account and profile. Before upgrading drain traffic and revoke legacy devices with the old Agent online. Pair again one at a time after upgrade. Credentials now persist the normalized Gateway URL and launch settings, checked before browser startup. Windows credentials use current-user DPAPI. Use a private, local user config directory and restrict it to the interactive user. Never share profiles or use a network drive.

**S1.** Pair each profile separately using the panel prompt and the default credential location. Stop each foreground Agent before starting the supervisor. For profiles using the same browser and gateway:

```sh
./chatgpt-browser-agent --gateway-url https://gateway.example --browser chrome --profile work --profile home
```

Each has its own WSS connection, credential, browser and request map. The cap is eight profiles, four parallel browser calls per profile, five minutes per request. There is no hard CPU or RAM quota. Use separate processes for different browser families. Verify two simultaneous accounts with distinct messages, inspect account IDs, interrupt one browser and check the other stream. Check the restarted identity before routing. Use --idle-timeout 30m for opt-in shutdown after an idle heartbeat with no active requests. Idle shutdown needs manual restart. The default is always on. With --control-dir pointing to an existing private absolute directory, create work.pause inside it to drain work, remove it to resume. Monitor log events and the admin status separately. Ready requires explicit confirmation and a valid lease.

**S2.** Standalone mode leaves BROWSER_AGENT_NODE and BROWSER_AGENT_PEERS empty and rejects a second owner. For multiple gateways set BROWSER_AGENT_NODE to a unique ID per process (a or b) and configure the identical BROWSER_AGENT_PEERS JSON on both, for example `{"a":"https://gw-a.internal","b":"https://gw-b.internal:9443"}`. Use direct TLS origins with trusted certificates, no path or shared load balancer. Restrict peer ingress to cluster nodes, preserve the public Host and WebSocket upgrade, disable SSE buffering and trust forwarded client addresses only from known proxies. Use the same database, DB role, identity key and key version. Reserve a session and at least one other pool connection. Transaction pooling is incompatible.

The advisory lock publishes its node via the PostgreSQL session. Send concurrent Web requests and an Agent connection through both replicas. Verify one owner, one billing event per completed request and isolated cancellation. Stop that owner. Followers compete every three seconds after PostgreSQL releases the session. Expect temporary 503 or 502 during transition, then reconciliation, reconnect and a new ready signal. Interrupted streams are not resumed or replayed. Test database loss and an unknown node label. Both must fail closed. For rollback drain traffic and stop all but one process before unsetting cluster variables.

**S3.** Use Python 3.10+ as the interactive user. Start the user service after pairing. Use the actual signed or locally verified binary path and a trusted Gateway. Linux uses systemd graphical-session.target, macOS a LaunchAgent, Windows an interactive per-user scheduled task. This starts at graphical login, not unattended boot. Use PowerShell on Windows and pass the executable path ending in .exe.

```sh
python3 scripts/browser-agent-service.py install --binary ./chatgpt-browser-agent --gateway https://gateway.example --browser chrome --profile work --profile home
python3 scripts/browser-agent-service.py upgrade --binary ./agent-new --gateway https://gateway.example --browser chrome --profile work --profile home
python3 scripts/browser-agent-service.py remove
```

Use a new binary path for controlled upgrades. Verify --version and both profiles after restarting the graphical session. Re-run upgrade with the previous version to roll back only if protocol and credentials match. Remove leaves profile data intact. Revoke separately before decommissioning. The service control directory is ~/.sub2api-agent. Check permissions, shutdown, revocation, crash recovery and browser discovery separately on each OS.

**S4.** Enable BROWSER_AGENT_MEDIA_V2=true in each process environment. For foreground runs prefix the Agent command with this variable. Managed services must also receive it. The Gateway accepts up to ten final-user PNG/JPEG and UTF-8 text/plain attachments, 8 MiB total, within a 16 MiB encoded operation. A single WSS request carries the manifest and bytes. Validation consumes 64 KiB chunks in memory. Scope includes account, agent, profile and request UUID. The Agent checks SHA-256, type and complete raster decode before upload. No local paths or temporary files are accepted. Browser upload uses create, signed HTTPS blob PUT without credentials, completion and bounded status checks before conversation streaming. Failure after transfer can leave a provider-side upload. No automatic replay is allowed.

Set STAGING_MEDIA_V2=true for the smoke script in B to verify two unique file markers and rejection of corrupt images. Use an authorized Open WebUI connection from B. Send a small PNG and text question via Chat and a text file via Responses. Verify upload completion before the first answer, preserved part order and cancellation. Repeat with V2 off, corrupt bytes, an oversized file and a tool call. Verify rejection without a partial answer. Check legacy text requests in both modes. Actual browser CORS, provider compatibility and live acceptance require this exercise.

### Durable pairing receipt (protocol 5)

After device proof, the Gateway sends a credential offer scoped to the handshake. The Agent stores the private device credential, synchronizes the file and performs a durable replacement before signing the receipt. The Gateway verifies the receipt and commits the token hash and one-time intent consumption in the same transaction. The final paired acknowledgement contains no token. If the acknowledgement is lost after commit, reconnect uses the saved credential. If the receipt or transaction fails before commit, no registered orphan is created; a running Agent can retry the still-valid original pairing intent after definitive rejection of the pending token. After process exit, an uncommitted intent may require entering a valid pairing code again. A revoked or expired intent is never reused successfully. Upgrade both peers together; keep the existing private credential and browser profile unless explicitly revoking. The receipt confirms the trusted Agent's durable-write path, not physical storage hardware behavior.
