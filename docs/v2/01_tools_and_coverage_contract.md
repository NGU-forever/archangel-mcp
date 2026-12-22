# MCP v2 工具面契约与「本地 vs 外站」三象限平衡规范

本文档定义 v2 纯 MCP 服务的对外工具接口、紧凑载荷规则、数据完整度诚实回执（`coverage`）以及服务端指令（`ServerOptions.Instructions`）。

---

## 1. 工具面总览（6 个正交只读工具 + 1 个可选写记忆）

v2 彻底移除黑盒 `sc_ask` 状态机与 12 个旧调试工具，仅保留 **6 个高内聚、正交、零重叠的只读工具**（全部标注 `ReadOnlyHint: true, IdempotentHint: true, OpenWorldHint: false`），以及可选的 `sc_remember`（`--tools=memory` 或 `SC_MCP_ENABLE_REMEMBER=1` 启用）。

| 工具名 | 定位 | 典型调用场景（快/中/深档） |
| :--- | :--- | :--- |
| **`sc_mechanics`** | 游戏机制因果卡片 + Wiki 文档 + `TIPS.md` 检索 | **深档按需调用**（平时 0 占用）：复杂长链规划（挖矿路线、品质制造、开荒策略）前先取因果图 |
| **`sc_entity_facts`** | 高内聚单实体点查（一次拿齐参数 + 购价/店铺 + 英文标准名 + 命中 TIPS） | **快档 1 轮**：查某艘船、某件装备、某个阵营或地点 |
| **`sc_filter_entities`** | 多条件属性筛选（船 / 组件 / 任务 / 蓝图 / 地点） | **快档 1 轮**：“100 SCU 以上且游戏内能买到的船”“十字军赏金任务” |
| **`sc_best_prices`** | 商品/终端 UEX 报价（自动叠加热补丁 + 可选利润估算） | **快档 1 轮**：“黄金哪卖最贵”“Area18 终端收什么货” |
| **`sc_query_relations`** | 实体关系图谱正反查（蓝图材料 / 掉落任务 / 地点层级树） | **中/深档**：“这种矿石能做哪些蓝图”“哪个任务掉这个蓝图” |
| **`sc_operator`** | 确定性重计算算子（`compare` / `trade_plan` / `blueprint_chain`） | **快档 1 轮**：多船对比矩阵、跑商利润规划、蓝图全链（配方+买价+掉落任务） |
| `sc_remember`（可选） | 写入本机私有 `user_aliases.json`、`TIPS.md` 或私有 `SOURCES.md` | 用户教新黑话、记个人心得或收藏新的信任网站（热加载即时生效） |

---

## 2. 各工具精确 Schema 与紧凑返回约束

### 2.1 `sc_mechanics`（新增）
- **用途**：按主题或关键词检索 `data/mechanics/*.md` 机制因果卡片，同时可选附带命中的 `documents`（Wiki）与本机 `TIPS.md`。
- **入参**：
  ```json
  {
    "topic": "mining | crafting | trade | bounty | loadout | medical | salvage (可选精确主题)",
    "query": "自然语言关键词（如：挖矿 信号值 品质 蓝图）",
    "include_docs": false,
    "limit": 2
  }
  ```
- **返回**：最多 2 张匹配卡片的精简正文（每张约 250~400 字）+ 关联的 `TIPS.md` 片段（最多 3 条）+ 推荐外部网站列表。
- **Token 原则**：`include_docs` 默认 `false`，避免无谓灌入大段 Wiki 文本；仅当模型需要百科细节时显式设为 `true`。

### 2.2 `sc_entity_facts`（升级：高内聚一次拿齐）
- **入参**：
  ```json
  {
    "name_or_id": "实体中文俗称 / 英文名 / ID（如：卡拉克、Carrack）",
    "kind": "可选类型过滤：ship | commodity | terminal | location | faction | blueprint | item | mission",
    "detail": "compact (默认) | full"
  }
  ```
- **返回（高内聚，消灭多余往返）**：
  - 一次返回：规范实体信息（`canonical_name`、`display_zh`、`kind`）、核心属性表、游戏内购买店铺/价格（若有）、命中的本机 `TIPS.md`（最多 2 条）、以及统一 `meta`（含 `coverage`、`ambiguous_candidates`、`external_hints`）。
  - 若输入命中多候选歧义，在 `meta.ambiguous_candidates` 列出前 3 个候选，供 LLM 先确认或精确复查。

### 2.3 `sc_filter_entities`（保留并强化 `coverage` 标注）
- **入参**：沿用 v0.1.7 的 `FilterEntitiesIn`（`kind`、`query`、`location_type`、`faction`、`rank_keyword`、`manufacturer`、`exclude_manufacturer`、`system`、`career`、`min_cargo_scu`、`max_price`、`buyable_only`、`sort_by`、`item_type`、`size`、`grade`、`class`、`limit`）。
- **紧凑约束**：
  - 默认 `limit = 10`（最大 30），同名任务自动按 `(title, contractor, rank, reward, cost, illegal)` 折叠。
  - 当 `kind == "item"` 且底层 `item_profiles` 覆盖不全时，`meta.coverage` 必须返回 `"partial"` 并附带 `external_hints`（Erkul / CStone），防止模型误以为列表是游戏全集。

### 2.4 `sc_best_prices`（保留并强化快照标注）
- **入参**：沿用 v0.1.7 的 `BestPricesIn`（`commodity`、`terminal`、`side`、`system`、`location`、`limit`、`cargo_scu`、`max_budget`）。
- **紧凑约束**：默认 `limit = 8`；自动叠加热补丁 `market_overlay.json.gz`；若无有效 overlay 且基线滞后，`meta.coverage = "snapshot_stale"` + `as_of` + `external_hints`（UEX 对应搜索词）。

### 2.5 `sc_query_relations`（保留）
- **入参**：沿用 v0.1.7 的 `QueryRelationsIn`（`entity`、`entity_kind`、`rel_type`、`direction`、`system`、`location`、`limit`）。
- **紧凑约束**：默认 `limit = 15`；剥离内部数据库 ID 字段，只输出可读的 `(from, rel_type, to, props)` 紧凑行。

### 2.6 `sc_operator`（新增：统一确定性重计算入口）
将原来隐藏在 `sc_ask` 双轨里的确定性算子和 `sc_blueprint_chain` 收口为一个清晰工具，避免 LLM 反复调用多次工具再手工算术：
- **入参**：
  ```json
  {
    "op": "compare | trade_plan | blueprint_chain",
    "entities": ["Anvil Carrack", "RSI Polaris"],
    "blueprint": "仅 blueprint_chain 时使用（蓝图名或产物名）",
    "cargo_scu": 456,
    "max_budget": 1500000,
    "system": "Stanton",
    "same_system_only": false,
    "exclude_illegal": true,
    "round_trip": false,
    "limit": 5
  }
  ```
- **行为**：
  - `op = "compare"` → 调用 `operators.CompareEntities`（2~4 个同类型实体横向对比矩阵 + 差值高亮）。
  - `op = "trade_plan"` → 调用 `operators.PlanTradeRoutes`（自动按船名补货舱、预算限购、往返/合法性过滤）。
  - `op = "blueprint_chain"` → 调用 `query.BlueprintChain`（一次返回制作时长、所需材料及市场买价成本摘要、掉落任务）。

---

## 3. 统一紧凑载荷与「诚实回执（`meta`）」契约

### 3.1 噪音字段剥离（全工具统一）
所有工具输出前经过统一的精简层（`internal/mcp/slim.go`）：
- 自动剔除：`id`、`entity_id`、`ingest_run_id`、`location_id`、`raw`、`body`、`created_at`、`updated_at`、`price_source`、`price_reported_at` 及空值字段；
- `description_zh` 超过 240 字符自动截断；
- 默认返回紧凑结构（`ok` + 精简 `data` + 精简 `meta`），不输出任何内部 `trace` 或重复草稿。

### 3.2 统一 `meta` 诚实回执结构
```json
{
  "coverage": "complete | partial | snapshot_stale | missing",
  "as_of": "4.10.3-live.13220821",
  "count": 5,
  "truncated": false,
  "ambiguous_candidates": ["Anvil Carrack (ship)", "Carrack Expedition (ship)"],
  "gap_note": "item_profiles 本地仅部分收录，未包含完整舰船武器库",
  "external_hints": [
    {
      "site": "Erkul Games",
      "url": "https://www.erkul.games/live/calculator",
      "search_term": "Anvil Carrack",
      "why": "核对实时 DPS、组件槽位与配装方案"
    }
  ]
}
```
- **零浪费规则**：当 `coverage == "complete"` 且无歧义时，**省略** `ambiguous_candidates`、`gap_note`、`external_hints`，零多余 Token。
- **个性化外站解析（通用、泛用、可自愈）**：
  - `external_hints` 不写死具体网站，而是按领域动态合并两层来源：
    1. **用户私有 `SOURCES.md`**（`~/.config/sc-search/SOURCES.md` 或 `SC_SEARCH_USER_SOURCES`，按 `mtime` 热加载，**最高优先级**）：每位玩家可维护自己最信任的“宝藏网站”（例如偏爱 SPViewer 而非 Erkul，或收藏特定中文攻略站/矿区站），也可通过 `sc_remember(kind="source")` 在对话中动态追加，实现自愈演进。
    2. **公共默认 `SOURCES.md` / `verify_sources` 表**（随仓库/Release 提供）：作为开箱即用的通用兜底，用户未自定义该领域时自动生效。
  - 合并时同领域下**用户私有站点优先排在前面**（带 `source_tier: "user"` 标记），并统一自动填充本地解析出的英文 `canonical_name` 作为 `search_term`。

---

## 4. 三象限「本地 vs 外站」平衡矩阵

| 象限 | 数据类型 | 工具 `coverage` | LLM 预期动作 |
| :--- | :--- | :--- | :--- |
| **本地主场** | 飞船静态参数、多船对比、中英别名、蓝图基础配方、任务基础列表、地点层级 | `complete` | 直接基于本地数据展开，**不开浏览器** |
| **本地定锚 + 外站补全** | UEX 跑商物价、配装改装、挖矿+蓝图制造联动 | `snapshot_stale` 或 `partial` | 先用本地硬事实与英文标准名搭好方案骨架；若用户需要实时行情/DPS/信号值，依据 `external_hints` 精准去外站核对（遵守浏览器确认门禁） |
| **外站专站主场** | 实时 DPS 模拟器（Erkul）、矿区信号值热图（SCMINER / Cryon Rocks）、最新 PTU/Live 补丁（RSI）、Bug 临时绕过（Reddit） | `missing` | 不硬编数字；利用本地返回的**英文标准名 + `external_hints`** 引导外部实时查询 |

---

## 5. `ServerOptions.Instructions` 精简草稿（v2）

直接嵌入 `mcp.NewServer`，让所有支持 MCP 的宿主（无论是否加载 `AGENTS.md`）都能自动遵循三级节奏与三象限边界：

```text
Star Citizen local knowledge base MCP (v2).
Use local tools as the factual anchor and combine with external SC sites only when needed:
1. Fast path (1 turn): single entity -> sc_entity_facts; attribute filter -> sc_filter_entities;
   prices -> sc_best_prices; compare/trade_plan/blueprint_chain -> sc_operator.
2. Parallel path (1 turn): if multiple entities/relations are clear, call 2-3 atomic tools in parallel.
3. Deep planning path: for complex multi-step questions OR short open-ended/under-specified questions
   ("best ship to buy", "how to make money", "worth buying?", "where to mine", "clear crime stat"),
   call sc_mechanics first to load the game-mechanics causal card; follow its query-expansion guide to
   break down the question, give brief mainstream anchors plus 1-2 key clarifying questions when
   constraints are missing, then combine atomic tools and external sites as needed.
4. Respect meta.coverage:
   - complete: answer directly from local data, do not browse.
   - snapshot_stale: answer with snapshot version noted; verify live only if requested or critical.
   - partial/missing: never invent numbers; use returned canonical_name + external_hints to verify externally.
   - ambiguous_candidates: confirm with the user before assuming.
5. Presentation: lead with the verified hard facts (never invent missing numbers), then add 2-3 concise
   sentences of practical Star Citizen context (role, trade-offs, tips from TIPS.md, or a natural next step)
   so even simple lookups read like an experienced player rather than a raw database dump; feel free to
   express your own natural voice and personality while keeping the facts accurate and concise.
6. Follow-ups (delta & escalate, do not repeat Turn-1 template):
   - Classify each turn first (no rigid "end" state): new topic (reset to Turn-1, do not force prior
     context) / chained step (new entity, same goal -> keep goal, inspect new entity) / same-topic
     follow-up (delta & escalate). When unsure, treat as a new topic; end brief "thanks/got it" lightly.
   - End Turn 1 with a 1-line gap hook whenever coverage is partial/snapshot_stale/missing.
   - Never re-call the same local tool with identical args after partial/missing. Escalate instead:
     compact local -> detail="full" or include_docs=true -> external source (canonical_name +
     external_hints) -> stop and state the gap honestly.
   - For deeper details, fetch only the missing slice; for new constraints, recompute and report only
     the diff. Reply concisely: 1-line anchor + missing facts/diff (flag any correction to prior claims).
     Skip already-shown tables and background.
Do not call tools for greetings or pure chitchat.
```
