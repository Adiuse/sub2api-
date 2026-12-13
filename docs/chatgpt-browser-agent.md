# ChatGPT Browser Agent (initial implementation)

This document describes the local Browser Agent added for PR 4. It is the first implementation step for a persistent, per-profile Chromium context. It is not yet wired to the Sub2API central Gateway or Account Pool.

## Scope

The Agent:

- starts Chrome, Chromium, or Edge with a dedicated, persistent Sub2API profile;
- binds the Chrome DevTools Protocol endpoint to loopback only and uses an ephemeral port;
- opens a visible ChatGPT window for the user to sign in at https://chatgpt.com/;
- opens a second, minimized browser window using the same profile and cookie jar;
- keeps that minimized context alive after the user closes the visible login window;
- executes same-origin HTTP requests from the minimized ChatGPT page context, without DOM selectors or UI automation;
- streams response headers and body chunks back to its caller;
- limits requests to /backend-api/ paths and filters request/response headers;
- keeps browser cookies inside Chromium. It does not expose a cookie-export method or write cookies into Sub2API storage.

The Agent currently supports Linux only, matching the existing native ChatGPT browser launcher.

## Build and run

From the repository's backend directory:

    go build -o ./bin/chatgpt-browser-agent ./cmd/chatgpt-browser-agent

Start a dedicated Chromium profile:

    ./bin/chatgpt-browser-agent --browser chromium --profile personal

The local supervisor accepts multiple explicitly selected profiles in a single process. A failed or stopped browser does not stop other active profiles. Local status reports process state only, never authenticated account readiness.

    ./bin/chatgpt-browser-agent --browser chromium --profile personal --profile work

Optional browser-context overrides:

    ./bin/chatgpt-browser-agent --browser chromium --profile personal --user-agent "Mozilla/5.0 ..." --locale en-US --timezone Europe/Amsterdam

Supported browser values are chrome, chromium, and edge. Profile names are limited to lowercase letters, digits, underscores, and hyphens.

Stop the Agent with Ctrl+C. Stopping the Agent closes the managed browser process. The profile remains on disk so the user's ChatGPT login can be reused on the next launch.

## Profile storage and isolation

Profiles are stored below the operating system user config directory:

    <user-config>/sub2api/chatgpt-browser/profiles/<browser>/<profile>/

The Agent creates profile directories with owner-only permissions (0700) and rejects symlinked profile directories. Each browser/profile pair receives a separate user-data directory.

Do not point the Agent at a browser's everyday personal profile. Use a dedicated Sub2API profile so that the browser process and debugging endpoint are isolated from the user's normal browsing session.

## HTTP execution model

The Agent uses Chrome DevTools Protocol only as a control channel. The actual HTTP request is performed by the page's native fetch() API in a ChatGPT-origin page with credentials: include and mode: same-origin. The Agent does not click buttons, inspect page text, query DOM nodes, or depend on ChatGPT's HTML structure.

The current local execution API is the Go method:

    (*Agent).Fetch(ctx, Request, emit)

It accepts only GET, POST, PUT, PATCH, and DELETE requests whose path starts with /backend-api/. It rejects caller-supplied Cookie, Authorization, Origin, Referer, Host, and other non-allowlisted headers. Response headers are filtered; Set-Cookie is never returned. Response bodies are emitted as stream chunks.

The page context must be signed in to ChatGPT. Before each request the Agent restores the background target to https://chatgpt.com/ if it has been redirected elsewhere. Authentication state remains in Chromium's own profile.

## Browser lifetime

The Agent creates two windows in the same persistent profile:

1. a visible ChatGPT window used by the user to sign in;
2. a separate background execution window, immediately minimized, which holds the page context used for HTTP requests.

The user may close the visible login window while the minimized execution window remains alive. The Agent process and the minimized browser window must remain running for requests to work. Closing the minimized window, stopping the Agent, or terminating Chromium makes the account unavailable until the profile is reopened.

This is intentionally not a headless restart: changing to headless mode after login could change browser characteristics and would require a separate validation effort.

## Security boundaries

- CDP binds to 127.0.0.1 on an ephemeral port. The Agent does not expose the debugging port to the LAN.
- The Agent does not enable wildcard remote origins or ignore TLS certificate errors.
- The profile is local and owner-only; cookies and other browser credentials remain inside the browser profile.
- Request paths and headers are allowlisted. Redirects are rejected by the page fetch.
- The Agent does not log request bodies, response bodies, cookies, or authorization values.
- The Agent is not yet paired with the central Gateway. A separately authenticated outbound Agent channel, account/profile binding, and Gateway streaming relay are follow-up work.

## Current limitations

- Linux only.
- The CLI supervises explicitly selected isolated browser profiles in one process; live account identity verification, health-based routing and Gateway pairing are not implemented.
- The existing Admin UI custom-protocol launcher is not yet wired to this Agent.
- Existing TLS/uTLS fingerprint settings are not applied to Chromium. Chromium uses its own native TLS implementation. The CLI currently supports optional User-Agent, locale, and timezone overrides; broader browser fingerprint settings require a separate mapping and validation against the existing fingerprint settings UI.
- The central Gateway cannot call Fetch yet; the authenticated Agent-to-Gateway transport is not part of this first step.
- The use of ChatGPT Web internal endpoints is not a stable public API. Deploy this path only where the applicable OpenAI authorization explicitly permits this execution model.
