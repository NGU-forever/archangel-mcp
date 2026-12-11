# SC Search — 问答编排（开发说明）

> **非运行时真相源。** Agent 默认只调 **`sc_ask(question=…)`**（Go 状态机：`go/internal/orchestrate`）。分类、旁路、route/worker、最多 1 次回退、成文草稿与浏览器门禁均在服务端完成。

## 权威来源

| 用途 | 位置 |
| :--- | :--- |
| 多实体/约束抽取（`ExtractContext`） | [`go/internal/query/extract.go`](go/internal/query/extract.go) |
| `Domain × QueryShape` 单点分类（`RouteClassify`） | [`go/internal/query/route_classify.go`](go/internal/query/route_classify.go) |
| 意图 / 槽位 / 条件化 `nodes` DAG / path | [`go/internal/router/intent_tools.json`](go/internal/router/intent_tools.json)（与 `sc_intents` 一致） |
| DAG 展开与 `when` 谓词 | [`go/internal/router/dag.go`](go/internal/router/dag.go) |
| 状态机设计与契约 | [`docs/state_machine_orchestration_design.md`](docs/state_machine_orchestration_design.md) |
| Agent 入口 + 初始化 | [AGENTS.md](AGENTS.md) |

## 运行时数据流（已由 `sc_ask` 执行）

```text
question
  → ExtractContext       多实体分桶（ship/commodity/terminal/location/faction/
                         blueprint/item/mission/dictionary_term）+ 约束槽位
                         （min_cargo_scu / max_price / max_craft_seconds /
                         buyable_only / manufacturer / career / system / side /
                         location_type / sort_by …）+ RelCue
  → RouteClassify        Domain × QueryShape → RouteDecision
                         QueryShape: EntityLookup | AttributeFilter |
                                     RelationTraversal | CompositeChain |
                                     DictionaryOrGuide
  → ExpandDAG            intent_tools.json 的 nodes 按 when 谓词激活；
                         每个依赖 resolve 的节点绑定自己的 $r_<slot>
  → Worker               原生工具按依赖并行执行
  → Semantic Retry       最多 1 次 replan + 1 次 slot_retry：
                         Filter Relaxation / chain→inbound relation /
                         窄 kind 回落
  → Present              filter / relation / blueprint / mission projector
                         → answer_draft / answer_blocks
  → BrowserGate          wait_confirm / leave_open；MCP 不主动开浏览器
```

- **新工具已是 `sc_ask` 一等公民**：`sc_filter_entities`、`sc_locations`、
  `sc_query_relations`、`sc_blueprint_chain`、`sc_terminal_prices` 都写在
  `intent_tools.json` 的 `nodes` 中，由 `when` 谓词决定是否运行，不再只是
  `extra_tools` 的旁路暴露。
- **零实体筛选**（如「100 SCU 以上且游戏内能买到的运输船」）走
  `AttributeFilter` → `sc_filter_entities`；**多实体价格交叉**
  （如「黄金在 Area18 什么价」）同时调 `sc_best_prices` 与
  `sc_terminal_prices`；**材料反查蓝图 / 地点反查任务** 走
  `RelationTraversal` + `sc_query_relations(inbound)`；**蓝图全链** 走
  `CompositeChain` + `sc_blueprint_chain`。
- **词典兜底**：仅命中 `loc_dictionary` 时标记 `DictionaryOrGuide`，保留
  中英对照与 `kind_hint`，不把词条塞进 `ship`/`blueprint` 槽位。
- `nodes` 的 `when` 支持 `shapes` / `exclude_shapes` / `has_slots` /
  `has_any_slots` / `missing_slots` / `entity_kinds`；没有 `nodes` 的旧条目
  自动按 `tools` 降级兼容，19 个 `primary` 名称保持不变。

## 宿主验真协议（Phase 4）

`sc_ask` 返回 `answer_draft` 的同时透传 `audit`。**`answer_draft` 只是草稿**，宿主必须按下列 4 步闭环处理：

1. **取证**：`sc_ask(question=用户原话)`；非事实题返回 `status=not_fact` 且无 `audit`，直接自然对话。
2. **核对 `audit`**：
   - `bound_entities`：`canonical_name` / `kind` 是否绑对；`ambiguous_candidates` 非空时先确认或改用精确名。
   - `filter_audit.relaxed_or_dropped`：被放宽/丢弃的槽位；回答必须显式说明，不能把放宽后的结果说成原条件命中。
   - `claim_gaps`：缺失字段 / 未收录项；对应内容禁止补数字。
   - `next_calls`：`tool` + `args` 可直接执行，用于 1–2 次本地补查。
   - `verify_sources`：需要外校的站点与英文 `search_term`。
3. **补查 / 外校**：优先按 `next_calls` 用英文标准名或明确 `slots` 本地复查；仅当存在 `claim_gaps`、`loadout`/`mining` 或用户明确要求最新实时数据时，按 `verify_sources` 的 URL + `search_term` 定向核对并遵守 BrowserGate。仅 `stale=true` 且本地已有数据时先 1 轮快答并提示快照版本，避免无谓拉长首轮耗时。
4. **分层标注成文**：`已核实` / `快照滞后`（注明快照版本）/ `待 Live 确认`，不要把推测写成硬事实。

| `audit` 字段 | 主要含义 | 宿主动作 |
| :--- | :--- | :--- |
| `bound_entities` | 实体绑定、`match_source`、歧义候选 | 绑错或歧义先确认 |
| `filter_audit` | 请求/实际约束、`relaxed_or_dropped`、原因 | 回答里披露放宽 |
| `claim_gaps` | 缺失字段、缺价材料、词典无属性 | 不补数字，标缺口 |
| `freshness_gate` | `stale`、`game_version`、`stale_sources`、`needs_live_verify` | 需要时外校 |
| `next_calls` | 可直接调用的补查建议 | 按需执行 1–2 次 |
| `verify_sources` | 公共站点 + 英文 `search_term` | 定向外部核对 |
| `verification_ok` | 无放宽/缺口/歧义且不需外校 | `false` 时必须按上面处理 |

**三层仲裁**：Layer 1 公共结构化库（`sc_knowledge.sqlite`）是硬事实与英文标准名锚点；Layer 2A `SOURCES.md` / `community_guides.json` 只决定去哪核对；Layer 2B 本机 `TIPS.md` 只补个人经验；Layer 3 外部实时源用于补缺/校验陈旧项，须标版本与时间。冲突时数值以 Layer 1 为准，`stale=true` 时以 Layer 3 最新结果并标注「外部实时，截至 <日期/版本>」。

**公共 / 私有边界**：`SOURCES.md`、`data/community_guides.json`、`data/sc_knowledge.sqlite` 为公共资产，可随 Release 分发、整库覆盖；`TIPS.md` 为用户私有（`.gitignore` 排除），仅运行时按 `mtime` 热加载，不写入公共库。`SOURCES.md` 由 `ingest sync sources` 解析进 `verify_sources`。

## 调试细粒度工具

默认 MCP 仅暴露 **5 个正交工具**：`sc_ask` / `sc_entity_facts` / `sc_filter_entities` / `sc_best_prices` / `sc_query_relations`。`sc_locations` 与 `sc_list_missions` 已并入 `sc_filter_entities(kind=location|mission, ...)`，`sc_terminal_prices` 已并入 `sc_best_prices(terminal=...)`，默认不可直接调用；`sc_resolve_name` / `sc_search_docs` / `sc_data_freshness` / `sc_blueprint_chain` / `sc_answer` / `sc_route` / `sc_worker_run` / `sc_query_plan` / `sc_intents` 也已转内部或仅作研发调试。worker 原生分发器的 14 个工具保持不变，`sc_ask` 内部 DAG 能力零删减。

需要手调 `sc_route` / `sc_worker_run` / `sc_query_plan` / `sc_intents` / `sc_answer` 等全量工具时，用调试模式启动：

```bash
SC_MCP_TOOLS=full ./go/sc-search mcp
# 或（CLI 优先于环境变量）
./go/sc-search mcp --tools=full
```

不带参数默认启动 5 工具正交模式。合法 `primary` 以 `sc_intents` / `intent_tools.json` 为准，勿在 Markdown 里维护第二份剧本表。

回退信号：`replan_suggested`（改 primary/slots）；`slot_retry_suggested`（改检索词）。`sc_ask` 已自动各最多执行 1 次。

## 浏览器门禁（摘要）

- `mcp_only` + 高置信 → 不开浏览器。
- `mcp_then_browser` / `browser_only` / `wait_confirm=true` → 先成文，征得用户确认后再开。
- **loadout**：社区主源 = [Erkul Browse](https://erkul.games/browse)；Reddit 可补充但只采**最新**讨论并核对 Live 版本，旧贴勿当现行。先摘要 Browse/最新社区草稿，用户确认后再开 Browse 或 Calculator；`leave_open` 时摘要后把页面留给用户。
- **mining**：先主流草稿，确认后再开采矿计算站。
- 搜索词用证据里的**英文标准名**；外搜须含 `星际公民` / `Star Citizen` / `SC`。

## 成文

数字、店名、任务名等只能来自证据；缺则写「本地未收录」。勿把 UEX 旧 `game_version` 当成当前 Live（看 `meta.stale` / `sc_data_freshness`）。
