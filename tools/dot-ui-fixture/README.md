# Synthetic Chromium UI fixture
Uses the exact fixed expression emitted by the Go test, not a separately maintained copy. All browser requests are intercepted; generated HTML represents the controls only. No account, cookies, or live ChatGPT traffic.

From this directory on a Linux x64 system:
```sh
npm ci --ignore-scripts
node --test probe.test.mjs
```

Set `GO_BINARY` only if the matching Go binary is not in PATH. This is a fixture, not a live-account acceptance harness.
