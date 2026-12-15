# Search package

Local search is the default and requires both an explicit root and scope:

```text
lite-skill search --root <directory> --scope skill|project|wiki --query <terms>
lite-skill search --root <same-directory> --scope wiki --id <stable-section-id>
```

It reads Markdown beneath the supplied root, splits files into heading sections, ranks deterministically, and returns at most five compact hits. Use an explicit section ID to inspect the full metadata. Stable hit IDs can retrieve a section with `--id`. Hidden files and directories, symlinks/reparse points, private-marked documents, and private/secret/hidden directory names are skipped. No root discovery, personal-folder scan, or provider access occurs in local mode.

Public web search is opt-in and separate from local search:

```text
lite-skill search --web --public-query "public topic" --provider api
```

Queries that look private, path-like or secret-like are rejected before credentials or providers are touched. The API provider reads `BRAVE_SEARCH_API_KEY` only when explicitly selected, uses a fixed HTTPS endpoint, disables redirects and does not print the key. Tests use a mock transport; no key or live request is required for the test suite.

Use a dedicated credential-free Chromium endpoint on the local machine for browser search.

```sh
lite-skill search --web --public-query "Go release notes" --cdp-endpoint "$LITE_CDP_WS" --cdp-isolated
```

The endpoint must be a browser WebSocket on a loopback IP. The client creates an isolated browser context, opens a background page in it, attaches only to that target and disposes the context. It does not enumerate targets or reuse tabs. The CDP tests use a loopback protocol fixture. Provider availability and live page layouts are separate checks. A CDP failure does not switch to a paid API.
