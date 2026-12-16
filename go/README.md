# SC Search (Go)

Go-only MCP server + ingest CLI for the Star Citizen local knowledge base (v2).

**MCP tools (default, 6 orthogonal):**
- `sc_mechanics`: game-mechanics causal cards (`data/mechanics/*.md`), matched private `TIPS.md`, and personalized external site hints
- `sc_entity_facts`: high-cohesion point lookup (attributes, buy shops, matched `TIPS.md`, canonical English name, coverage)
- `sc_filter_entities`: ships / missions / blueprints / locations / items
- `sc_best_prices`: commodity and/or terminal UEX prices (with overlay & `trade_profit`)
- `sc_query_relations`: relation graph traversal
- `sc_operator`: deterministic `compare`, `trade_plan`, and `blueprint_chain`

Enable `sc_remember` (`alias` / `tip` / `source`) via `--tools=memory`, `SC_MCP_TOOLS=memory`, or `SC_MCP_ENABLE_REMEMBER=1`.

**MCP Resources & Prompts (native):**
- Resources: `sc://meta/status`, `sc://mechanics/index`, `sc://mechanics/{topic}`, `sc://patch-notes/latest`, `sc://patch-notes/{version}`, `sc://memory/tips`, `sc://memory/sources`
- Prompts: `ship_loadout`, `mining_plan`, `ship_buy_advisor`, `trade_route`, `patch_brief`

## Build & Run

```bash
cd go && go build -o sc-search ./cmd/sc-search
./sc-search mcp                  # default: 6 orthogonal tools
./sc-search mcp --tools=memory   # 6 tools + sc_remember
```

## Cloud DB & Overlay Updates

```bash
./go/sc-search update            # update daily UEX market overlay
./go/sc-search update --db       # update full sc_knowledge.sqlite from GitHub Releases (data-latest)
./go/sc-search update --all      # update both DB and overlay
```

## Ingest & Export

```bash
./go/sc-search ingest status
./go/sc-search ingest consolidate --report
./go/sc-search ingest export-db --out dist/db
./go/sc-search ingest export-overlay --out dist/overlay
```

## Install, Doctor & Tests

```bash
./go/sc-search install
./go/sc-search doctor [--json]
cd go && gofmt -l . && go vet ./... && go test -race -count=1 ./...
SIZE_RATCHET=1 ./scripts/size_report.sh
```
