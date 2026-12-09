# SC Search (Go)

Go-only MCP server + ingest CLI for the Star Citizen local knowledge base.

**MCP tools:** resolve, prices, freshness, entity facts, missions, locations, docs,
relation graph (`sc_query_relations`), attribute filter (`sc_filter_entities`),
blueprint chain (`sc_blueprint_chain`), intents, route, worker, query_plan,
and full `sc_answer`.

**Ingest:** `sc-search ingest init|status|sync|consolidate`.

- `sync aliases|wiki|localization|uex|scmdb|scw|scw-blueprints` writes one source
  (`zh` is an alias of `localization`).
- `consolidate [--report]` stages every source into `src_*`, merges duplicates
  into one canonical entity (kind + normalized key, no game_version), cleans
  placeholders/localization pseudo-entities, rebuilds facts/relations/prices/
  docs, and materializes the serving tables. It is local, idempotent and takes
  a few seconds on the full DB. The report defaults to
  `data/consolidate_report.json`.

```bash
./go/sc-search ingest consolidate --report
```

Source staging is build-time only: `scripts/package_release.sh` drops the
`src_*` tables (and VACUUMs) before shipping the SQLite file.

## Build

```bash
cd go
go build -o sc-search ./cmd/sc-search
```

End users: download a GitHub Release zip (binary + SQLite) and run `../scripts/setup_mcp.sh` — no Go required.

## Run MCP (stdio)

```bash
./go/sc-search mcp
# or
./scripts/run_mcp.sh
./scripts/setup_mcp.sh   # write config/mcp_config.json + .mcp.json / .cursor/mcp.json
```

Agent「初始化」会读 `config/mcp_config.json`（含 `client_hints`）适配不同宿主。模板：`config/mcp_config.example.json`。

Cursor / client config（只需 command + args + env；`cwd` 非 MCP 标准字段，不要依赖）：

```json
{
  "mcpServers": {
    "sc-search": {
      "command": "/ABS/PATH/SC_Search/go/sc-search",
      "args": ["mcp"],
      "env": {
        "SC_SEARCH_DB": "/ABS/PATH/SC_Search/data/sc_knowledge.sqlite"
      }
    }
  }
}
```

## Tests

```bash
cd go && go test ./...
```
