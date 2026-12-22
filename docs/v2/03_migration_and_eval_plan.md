# MCP v2 分步重构实施指南与验收方案

本文档将 v2 彻底重构拆分为 **5 个可独立提交、每步都能编译通过并跑绿测试的里程碑（Step 1 ~ Step 5）**，确保整个过程风险可控、不破坏现有 `v0.1.7` 主干（建议在新分支 `v2-clean` 推进）。

---

## Step 1：创建机制因果卡片与 `internal/mechanics` 包（零破坏增量）

**目标**：先立起 v2 的“游戏机制星图”层，不动任何旧代码。

- **新增文件**：
  - `data/mechanics/mining_and_crafting.md`
  - `data/mechanics/crafting_and_blueprints.md`
  - `data/mechanics/trading_and_hauling.md`
  - `data/mechanics/missions_and_reputation.md`
  - `data/mechanics/ship_loadout.md`
  - `data/mechanics/salvage_and_medical.md`
  - `go/internal/mechanics/cards.go`（Frontmatter 解析、目录热加载 + 内置回退、打分检索）
  - `go/internal/mechanics/cards_test.go`（解析、排序、热加载单测）
- **验收**：`go test -race ./internal/mechanics/...` 全绿。

---

## Step 2：实现统一紧凑载荷层与 `coverage` 诚实回执 + 新工具 `sc_mechanics` / `sc_operator`

**目标**：让 6 个目标正交工具全部就位并自带统一的噪音剥离与三象限边界回执。

- **新增 / 修改文件**：
  - `go/internal/mcp/slim.go`：统一的字段剥离（移除 `id`/`raw`/`uuid`/`ingest_run_id`/`created_at` 等）与 `description_zh` 截断。
  - `go/internal/mcp/coverage.go`：统一的 `meta` 装配器，按数据状态产出 `coverage`（`complete` / `partial` / `snapshot_stale` / `missing`）、`ambiguous_candidates`、`gap_note` 与 `external_hints`（运行时按领域动态合并**用户私有 `SOURCES.md`（优先，mtime 热加载）+ 公共 `SOURCES.md` / `verify_sources` 表**，自动带入英文 `canonical_name`）。
  - `go/internal/memory/`：新增 `ResolveUserSourcesPath()` 与 `LoadUserSources()`（与 `TIPS.md`/`user_aliases.json` 相同的私有隔离与热加载机制），并支持 `sc_remember(kind="source")` 追加用户信任的外部站点。
  - `go/internal/mcp/tools_mechanics.go`：注册 `sc_mechanics`。
  - `go/internal/mcp/tools_operator.go`：注册 `sc_operator`（路由到 `operators.CompareEntities`、`operators.PlanTradeRoutes`、`query.BlueprintChain`）。
  - 升级 `tools_entities.go`（`sc_entity_facts` 一次合并返回基础参数 + 购买店铺 + 命中 `TIPS.md` + 歧义候选 + `coverage`）、`tools_relations.go`（`sc_filter_entities` 对 `kind=item` 显式标 `coverage="partial"`）、`tools_prices.go`（`sc_best_prices` 标 `snapshot_stale` + UEX 外链）。
- **验收**：`go test -race ./internal/mcp/...` 全绿，验证所有只读工具 `ReadOnlyHint=true, IdempotentHint=true, OpenWorldHint=false`，`coverage == "complete"` 时零多余审计字段。

---

## Step 3：切换 MCP 工具面为纯 v2（6 正交只读工具 + 可选 `sc_remember`）

**目标**：切换对外契约，替换 `ServerOptions.Instructions`，下线旧 `sc_ask` 与 12 个旧调试工具。

- **修改 / 删除文件**：
  - `go/internal/mcp/server.go`：
    - `ToolMode` 精简为 `default`（6 工具）和 `memory`（6 工具 + `sc_remember`）；
    - 更新 `serverInstructions` 为 v2 三级节奏 + 三象限边界版本（见 [01_tools_and_coverage_contract.md](01_tools_and_coverage_contract.md)）。
  - **删除**：
    - `go/internal/mcp/tools_orchestration.go`
    - `go/internal/mcp/tools_meta.go`
    - `go/internal/mcp/tools_missions.go`
    - `go/internal/mcp/ask_markdown.go`、`ask_markdown_test.go`
    - `go/internal/mcp/ask_compact.go`
    - `go/internal/mcp/types.go` 中废弃的 `AskIn`/`RouteIn`/`WorkerRunIn`/`AnswerIn`/`QueryPlanIn`/`ResolveNameIn`/`SearchDocsIn`/`TerminalPricesIn`/`ListMissionsIn`/`LocationsIn`/`DataFreshnessIn`/`BlueprintChainIn`/`EmptyIn`。
  - 更新 `go/internal/mcp/server_test.go` 全面覆盖 6 工具面、`sc_remember`、`coverage` 回执与 `Annotations`。
- **验收**：`go test -race ./internal/mcp/...` 全绿，MCP 客户端 `ListTools` 精确返回 6 个（或 7 个）工具。

---

## Step 4：彻底清除废弃包与弱宿主代码（核心减重 ~18,000 行）

**目标**：一次性清空不再被任何代码引用的历史包袱。

- **彻底删除的整包**：
  - `rm -rf go/internal/router`
  - `rm -rf go/internal/worker`
  - `rm -rf go/internal/httpapi`
  - `rm -rf go/internal/orchestrate`
- **清理 `go/internal/query/` 旧分类与草稿文件**：
  - 删除：`answer.go`、`answer_*.go`、`plan.go`、`plan_browser.go`、`classification.go`、`intents.go`、`intents_catalog.json`、`intents_test.go`、`action.go`、`action_test.go`、`chitchat.go`、`chitchat_test.go`、`route_classify.go`、`route_classify_test.go`、`route_shape.go`、`extract.go`、`extract_constraints.go`、`extract_test.go`、`constraints_items.go`。
- **清理 `go/cmd/sc-search/`**：
  - 删除 `ask.go`、`ask_test.go`；
  - 从 `main.go`、`commands.go` 移除 `serve`、`ask` 子命令与相关 usage 文本；
  - 保留核心子命令：`mcp`、`install`、`doctor`、`ingest`（含 `export-db`、`export-overlay`）、`update`（含 `--db`/`--all`）、`remember`、`mcp-config`、`version`。
- **验收**：
  - `cd go && gofmt -l . && go vet ./... && go test -race -count=1 ./...` 100% 全绿（无任何需要绑定本地端口失败的 `httpapi` 测试！）；
  - `SIZE_RATCHET=1 ./scripts/size_report.sh` 0 违规；
  - 重新编译 `go build -o sc-search ./cmd/sc-search`，确认二进制体积和启动速度。

---

## Step 5：文档、打包脚本与 v2 验收测试同步

**目标**：让文档、打包脚本与新架构完全一致。

- **文档整理**：
  - 将 `ORCHESTRATION.md`、`docs/answer_templates.md`、`docs/state_machine_orchestration_design.md` 移入 `docs/archive/`；
  - 精简重写 `AGENTS.md`、`README.md`、`go/README.md`，说明 v2 的 6 工具正交面、机制卡片、三象限「本地 vs 外站」分工以及 `sc-search update --all` 云端更新；
  - 更新 `scripts/package_release.sh`，把 `data/mechanics/` 打进 Release zip。
- **v2 验收标准（合并回 `main` 前必达）**：
  1. **代码规模与质量**：`go/internal/` 净减重 ≥ 15,000 行；`go test -race ./...` 100% 通过；`SIZE_RATCHET=1 ./scripts/size_report.sh` 0 违规。
  2. **快档效率（单点事实）**：查船/查价/对比/跑商/蓝图链均支持 1 次工具调用完成，且 `coverage == "complete"` 时响应体无多余审计字段、无内部 ID 噪音。
  3. **深档质量（复杂长链实测）**：在真实 MCP 宿主（Cursor / Claude / Antigravity）中实测 5 类复杂长链问题：
     - 「帮我规划一下挖矿路线（结合品质与蓝图制造）」→ 命中 `mining_and_crafting` 卡片、合理澄清或结合本地矿船/蓝图 + SCMINER / Cryon Rocks 引导；
     - 「100 SCU 以上且游戏内能买到的货船，顺便帮我对比前两艘」→ 并行或两步调用 `sc_filter_entities` + `sc_operator(compare)`，不开浏览器；
     - 「卡拉克配一套 PVE 护盾和跃迁引擎」→ 本地先定锚船参，识别 `item_profiles` 为 `partial`，给出 Erkul 精准链接，不编造缺失组件参数；
     - 「黄金现在在哪卖最贵」→ 命中 overlay 或标明 `snapshot_stale` 版本 + UEX 核对指引；
     - 「你好 / 谢谢」→ 零工具调用，自然对话。
  4. **数据分发兼容**：`sc-search ingest export-db` 与 `sc-search update --db` / `--all` 保持 100% 兼容，老用户升级零成本。
