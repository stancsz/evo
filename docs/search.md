# Search package

Local search is the default and requires both an explicit root and scope:

```text
lite-skill search --root <directory> --scope skill|project|wiki --query <terms>
lite-skill search --root <same-directory> --scope wiki --id <stable-section-id>
```

It reads Markdown beneath the supplied root, splits files into heading sections, ranks deterministically, and returns at most five compact hits. YAML frontmatter is returned as metadata. Stable hit IDs can retrieve a section with `--id`. Hidden files and directories, symlinks/reparse points, private-marked documents, and private/secret/hidden directory names are skipped. No root discovery, personal-folder scan, or provider access occurs in local mode.

Public web search is opt-in and separate from local search:

```text
lite-skill search --web --public-query "public topic" --provider api
```

Queries that look private, path-like or secret-like are rejected before credentials or providers are touched. The API provider reads `BRAVE_SEARCH_API_KEY` only when explicitly selected, uses a fixed HTTPS endpoint, disables redirects and does not print the key. Tests use a mock transport; no key or live request is required for the test suite.

The chromedp adapter is present but disabled. Its attach path can expose pre-existing target metadata; the CLI refuses before connecting, launching a browser or reading browser credentials. There is no fallback from this refusal to the API provider. Re-enable only after an isolation proof covers the pinned chromedp path.
