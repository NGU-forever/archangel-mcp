# sc-search MCP for DeepSeek Harness

A configuration-only bundle: it inserts one `@deepseek-ai/dsh-mcp-client` row that
launches the local `sc-search` binary in stdio mode and exposes its tools as
`mcp__sc-search__<tool>`. It ships no JavaScript and no binary of its own.

## Prerequisites

The bundle wires an MCP server that must already exist on the machine. Two things:

1. **The `sc-search` executable.** Build it from the repository
   (`cd go && go build -o sc-search ./cmd/sc-search`), unpack a release archive, or
   point `SC_SEARCH_BIN` at wherever it lives.
2. **The knowledge snapshot** at `<root>/data/sc_knowledge.sqlite`, created by the
   repository's sync scripts (`./scripts/sync_all.sh`, or
   `./go/sc-search ingest sync <source>` for one source).

The binary resolves the snapshot itself: it looks for the repository root, then falls
back to `<directory above the binary>/data/sc_knowledge.sqlite`. A release layout

```
SC_Search/
├── go/sc-search
└── data/sc_knowledge.sqlite
```

therefore needs no configuration at all. Install the binary on `PATH` (for example a
symlink or wrapper in `~/.local/bin`) so the default `command: sc-search` resolves.

## Configuration

Both variables are optional and are read from the Harness environment:

| Variable | Default | Meaning |
|---|---|---|
| `SC_SEARCH_BIN` | `sc-search` | Absolute path to the binary; overrides the `PATH` lookup |
| `SC_SEARCH_DB` | `<root>/data/sc_knowledge.sqlite` | Absolute path to the SQLite snapshot |

The MCP client scrubs ambient `DSH_*` names and names matching
`/KEY|PASSWORD|SECRET|TOKEN/i` before spawning the child; both variables pass through.

`failOnStartupError` is `false`, so a missing binary or snapshot leaves the bundle
enabled with no tools instead of rejecting activation. Fix the prerequisite and
restart the session; the tools appear then.

## Behaviour and limits

- Read-only: every tool opens the SQLite file, nothing is written, and no network
  request is made.
- Refreshing data is not a plugin version bump: run the sync script, then reconnect or
  restart the session. Answers carry the snapshot's game version.
- Removing the bundle does not delete the binary or the snapshot; both live outside it.
- The tools are registered under the server name `sc-search`. Another MCP entry using
  the same name fails to load, so remove a duplicate `.mcp.json` entry for the same
  server before enabling this bundle.
