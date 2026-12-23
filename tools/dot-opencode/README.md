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
6. Owner can run the exact same HTTP client outside OpenCode to test wiring without sending: `node smoke.mjs default owner~first` (use an authorized configured ID). A successful smoke establishes UI access only. Probe requests have a persistent per-account cooldown shared across connections and Gateway restarts; do not loop or rotate accounts.

## Tests

```sh
npm ci --ignore-scripts
npm test
npm run typecheck
```

The previous `localDotClient` job contract remains internally testable but is **not registered** as an operational tool. Until a verified room and delivery/feed transport exists, submit/status/refresh are not deployed; automatic sending, response delivery, attachments, task state and approvals are still unimplemented. This is intentionally not an automatic Dot connector. See [implementation status](../../docs/DOT_CONNECTOR_IMPLEMENTATION_FA.md).

## Owner-run, redacted UI-contract diagnostic

The remaining blocker for a real UI sending/receiving adapter is whether the current public Dot UI offers an observable, stable room/message binding. The selected upstream Tincan implementation identifies the composer and Send button, but its source explicitly says the Dot page URL does not identify a thread and its response is confirmed using a separate feed. This connector does not use that feed or any undocumented authentication route.

After updating and building **both** Gateway and Browser Agent from this revision, with the same pairing, grant and environment as above, run:

```sh
node smoke.mjs default 'YOUR_CONFIGURED_COMPOUND_DOT_ID' --diagnose
```

Replace `default` with the selected local alias if using multiple accounts. The command does not submit a message or read message content. It uses the same restricted CDP probe and outputs only a fixed-size versioned set of selector-candidate buckets: **0** = none observed, **1** = one, **2** = two or more. Candidate marker types on the composer ancestors are reported separately; visible message-marker/role/log/link/control buckets are also included. The Agent waits for equal samples spanning at least 1.2 seconds to reduce early-render false negatives. Stable zero is not proof of absence. No Dot/account IDs, URLs, credentials, DOM contents or attribute values are printed in diagnostic mode.

For a useful comparison, use a dedicated test Dot/room you own. Run once before a manually sent harmless synthetic test message and once after its reply is visible, observing the probe cooldown (at least 10 seconds between API requests). Share only the two JSON objects. The diagnostic does not click Send, download a file, approve anything, infer an actual room ID, or confirm reply delivery; both verification flags deliberately remain false. If no stable candidate appears, a fully automatic room/receipt adapter cannot be completed using this UI-only method without a different supported interface or further public UI evidence. Do not retry repeatedly or switch accounts to get around a hold.


### Read-only acceptance report

`node smoke.mjs default YOUR_DOT_ID --audit` gathers the same redacted
production probe (no sends, history, credentials or room claims) and emits
all 16 acceptance statuses. Exit 3 means the full connector remains
unavailable; exit 1 denotes an actual probe/configuration failure. The
ordinary `--diagnose` output and exit convention are unchanged. Rebuild
both Gateway and Browser Agent from the same commit for the new error
classification. Older peers keep the v5 bounded Error field and see a
generic failure instead of a protocol violation. No fallback or automatic retry.
Gateway system logs can be searched under `audit.dot_connector`; Agent
stdout uses `dot_ui_probe_finished` with the WSS correlation UUID.


## Synthetic storage regression (no live account)

The dormant job/consumer contract now uses migrations 265–266: re-pair
preserves a non-content dispatch guard, and the feed cursor advances only
after an exact durable consumer acknowledgement. The consumer must deduplicate
repeated deliveries; no exactly-once external delivery is claimed. These
changes do not register submission/history/file/approval tools. See
[static re-audit and PostgreSQL evidence](../../docs/DOT_CONNECTOR_ACCEPTANCE_REAUDIT_FA.md).
Use only an isolated local `dot_connector_test` database for the storage
regression; never a deployment database.


The latest static audit uses migration 267 for the read-only probe's
per-account hold. A successful response requires confirmed disposal of
the probe target; if cleanup or the authorized binding cannot be verified,
the probe fails closed. See the [16-criterion independent audit](../../docs/DOT_CONNECTOR_STATIC_AUDIT_16_FA.md).


## Requirement-by-requirement audit

See [the 58-row traceability matrix](../../docs/DOT_CONNECTOR_REQUIREMENT_TRACE.csv)
and [the independent final audit](../../docs/DOT_CONNECTOR_REQUIREMENT_AUDIT_FINAL_FA.md).
Migrations 268–269 implement a durable per-account operation reservation /
Retry-After hold and a metadata-only single-attempt approval journal. Local
recovery, task results and bounded attachment validation are exercised with
synthetic adapters and real PostgreSQL. No additional operational OpenCode
tools are registered; those functions require a verified permitted upstream
contract, real owner authorization, and acceptance on the owner's deployment.
