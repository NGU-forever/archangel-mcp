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

## Install, doctor and HTTP serve

```bash
# Global anchor: ~/.config/sc-search/config.json (Windows %APPDATA%\sc-search\config.json)
./go/sc-search install                 # also registers ~/.local/bin/sc-search on POSIX
./go/sc-search doctor [--json]         # 5 checks: binary/config, DB, freshness+overlay, private memory, host conflicts
./go/sc-search serve --addr 127.0.0.1:8787
SC_SEARCH_HTTP_TOKEN=secret ./go/sc-search serve --addr 0.0.0.0:8787
```

`serve` is a read-only, standard-library `net/http` gateway for Koishi /
NoneBot / AstrBot: `POST /v1/ask`, `GET /v1/meta`, `GET /v1/health`. Non-loopback
addresses require `SC_SEARCH_HTTP_TOKEN`; requests are capped at 64KB, 5s and use
a read-only SQLite handle. No ingest or private-memory write endpoint exists.

The optional `npx -y sc-search-mcp` launcher lives in
[`packages/sc-search-mcp`](../packages/sc-search-mcp/README.md).

## Tests

```bash
cd go && gofmt -l . && go vet ./... && go test -race -count=1 ./...
SIZE_RATCHET=1 ./scripts/size_report.sh
cd ../packages/sc-search-mcp && npm test
```