# SC Search (Go)

Go-only MCP server + ingest CLI for the Star Citizen local knowledge base.

**MCP tools (default, 5 orthogonal):** `sc_ask` (one-shot orchestration),
`sc_entity_facts` (point lookup), `sc_filter_entities` (ships / missions /
blueprints / locations), `sc_best_prices` (commodity and/or terminal UEX
prices), `sc_query_relations` (relation graph).

- `sc_filter_entities` absorbs `sc_locations` and `sc_list_missions`:
  `kind=location` accepts `query` / `location_type` / `system`; `kind=mission`
  accepts `faction` / `rank_keyword` / `system` (`query` also works as a mission
  keyword fallback) and returns `meta.total` / `meta.truncated`.
- `sc_best_prices` absorbs `sc_terminal_prices`: pass `terminal` with or without
  `commodity`. Terminal-only lists that terminal's shelf (buy+sell); both fields
  cross-check one commodity there. `commodity` + `terminal` both empty returns
  `isError=true`.
- The other 12 tools (`sc_resolve_name`, `sc_search_docs`, `sc_terminal_prices`,
  `sc_list_missions`, `sc_locations`, `sc_data_freshness`, `sc_intents`,
  `sc_route`, `sc_worker_run`, `sc_answer`, `sc_query_plan`,
  `sc_blueprint_chain`) are hidden by default but remain available in full
  debug mode. The internal worker registry keeps all 14 native tools either way.

**Ingest:** `sc-search ingest init|status|sync|consolidate`.

- `sync aliases|wiki|localization|uex|scmdb|scw|scw-blueprints` writes one source
  (`zh` is an alias of `localization`). Every write is mirrored into the
  `src_*` staging layer and the previous snapshot for that source is reset, so
  the raw per-source rows (including facts/relations that later lose
  arbitration) stay available.
- `consolidate [--report]` reads `src_*` only, merges duplicates into one
  canonical entity (kind + normalized key, no game_version), cleans
  placeholders/localization pseudo-entities, rebuilds facts/relations/prices/
  docs, creates the unique `(kind, canonical_key)` index, and materializes the
  serving tables + `blueprint --crafts--> item/ship` edges. It is local,
  idempotent and takes a few seconds on the full DB. The report defaults to
  `data/consolidate_report.json`. If a source has canonical rows but no
  staging yet (legacy DB), only that source is bootstrapped.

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
./go/sc-search mcp                    # default: 5 orthogonal tools
./go/sc-search mcp --tools=full       # debug: 17 tools + opt-in sc_remember
./go/sc-search mcp --tools=memory     # default 5 tools + sc_remember
SC_MCP_TOOLS=full ./go/sc-search mcp  # same via env (CLI --tools wins)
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