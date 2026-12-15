# Host adapter guide

`lite-skill` is a local, dry-run protocol adapter. It reads only the project root supplied by the caller, validates a deliberately small `lite-skill.yaml` subset, and never launches a skill, shell, editor, or other agent. Actual implementation or other execution must be dispatched through Offload; a route suggestion is not authorization.

## Build and check

Build from this module with Go 1.23 or newer:

```sh
go build -o lite-skill ./cmd/lite-skill
lite-skill check ./examples/hello-lite --action inspect
lite-skill check ./examples/hello-lite --action preflight
lite-skill route --scope go
lite-skill context refresh ./examples/hello-lite
lite-skill checkpoint ./examples/hello-lite --id before-change
lite-skill resume ./examples/hello-lite --id before-change
lite-skill check ./examples/hello-lite --action complete
```

Checks fail closed if `lite-skill.yaml` is absent or malformed, either mandatory phase lacks required files or hashes, a declared file is missing/non-regular/a symlink, a path escapes the root, or a SHA-256 differs. The manifest is bounded to 256 declared files, 8 MiB per file, and 64 MiB total. `inspect` validates the manifest and declared files without phase checks. The manifest cannot describe commands or executable hooks. State is written only under the project `.lite-skill/state` directory by `context refresh` and `checkpoint`; `resume` is read-only. `--cache ABSOLUTE_PATH` explicitly opts into an alternate local state location. Hash deltas contain paths and digests only, not file contents.

`route --scope inspect` suggests a read-only explorer; `go` suggests a Go specialist for advice; `execute` selects Offload. All scopes state that actual execution requires Offload. This library does not dispatch work.

## Read-only MCP stdio

Start the server with an explicit absolute or relative project root (the CLI resolves it once):

```sh
lite-skill mcp --root /path/to/project
```

The server exposes only `list_files`, bounded `read_file`, and bounded `show_evidence`. It serves manifest-declared paths and evidence IDs, rejects traversal and symlinks, and has no write or execution tool. Do not start it with a broad home-directory root.

### Codex CLI

Add a project-specific server entry to Codex configuration only if the user wants this adapter enabled. Replace the placeholder with the intended project path:

```toml
[mcp_servers.lite_skill]
command = "lite-skill"
args = ["mcp", "--root", "/absolute/path/to/project"]
```

This is an example configuration, not an automatic host edit. Restart or reload Codex after a deliberate configuration change, then confirm the three read-only tools are present.

### Claude Code

Add an MCP server entry to the chosen project's `.mcp.json` only with the user's authorization. Replace the placeholder path:

```json
{
  "mcpServers": {
    "lite-skill": {
      "command": "lite-skill",
      "args": ["mcp", "--root", "/absolute/path/to/project"]
    }
  }
}
```

The project config is shown for documentation only; this runtime never edits host configuration. Start/reload the server in Claude Code and verify its tools remain read-only.

## Example workflow

```sh
lite-skill check ./examples/hello-lite --action preflight
lite-skill route --scope execute
# Dispatch real execution through Offload; do not run a skill via this adapter.
lite-skill context refresh ./examples/hello-lite
lite-skill checkpoint ./examples/hello-lite --id reviewed
# After a separately authorized change:
lite-skill resume ./examples/hello-lite --id reviewed
lite-skill check ./examples/hello-lite --action complete
```

The checkpoint is project-scoped, contains only SHA-256 inventory metadata, and does not authorize or perform edits.
