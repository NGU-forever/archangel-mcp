# v2 MCP 原生双能力开发文档（Resources + Prompts）

> 本文档定义 `sc-search` 在既有 **6 个正交只读 Tools** 之上，增量开放 MCP 协议另外两项原生能力——**`Resources`（只读上下文资源）** 与 **`Prompts`（用户可触发的结构化工作流入口）** 的架构设计、URI/参数契约、5.0 版本自适应策略与验收标准。
>
> 依赖版本：`github.com/modelcontextprotocol/go-sdk v1.8.0`（已内置 `AddResource`、`AddResourceTemplate`、`AddPrompt` 与 `uritemplate/v3`，零新增第三方依赖）。

---

## 1. 设计目标与优化思路

在仅暴露 `Tools` 的模式下，复杂问题（如配装、挖矿、买船、看版本更新）至少需要「模型思考 → 调 `sc_mechanics` → 再思考 → 调原子工具」**2~3 轮往返**；且用户必须手动输入完整背景条件。

通过引入 **Resources + Prompts** 并做四项关键优化，可将高频长链任务压缩至 **1 轮工具调用**，同时彻底兼容只支持 Tools 的旧客户端：

1. **Prompt + Resource 协同内嵌**：Prompt 在 `GetPrompt` 展开时直接把对应 `sc://mechanics/{topic}` 卡片与工具调用路线注入消息上下文，省去模型自己判断是否调用 `sc_mechanics` 的 1 轮 RTT 与规划 Token。
2. **静态清单 + 动态模板双轨**：部分客户端的 `@` 菜单只列出 `resources/list` 静态条目、不展示 `resources/templates/list`；因此将 5 个最高频资源注册为静态 Resource（开箱可见），将按 topic / version 细分的资源注册为 Resource Template（避免 UI 刷屏）。
3. **5.0 大版本自适应**：所有版本状态与 Patch Notes 资源均动态读取 SQLite（`LiveGameVersion` 与 `source='patch_notes'`），4.10 → 5.0 切换零硬编码、零改代码。
4. **增量暴露、零侵入降级**：原有 6 个正交 Tools 签名与行为 100% 保持不变；只支持 Tools 的宿主无感兼容；缺文件或空库时资源返回友好说明而非协议错误。

---

## 2. MCP Resources 契约设计

### 2.1 静态 Resources（`resources/list` 直接可见）

| URI | Name | MIME Type | 内容来源 | 典型用途 |
| :--- | :--- | :--- | :--- | :--- |
| `sc://meta/status` | `SC Knowledge DB Status` | `application/json` | `ingest_runs` + `LiveGameVersion` + 各宽表行数（`entities` / `item_profiles` / `prices` / `documents`） | 客户端/模型一眼确认当前 Live 版本（如 `4.10.3` / `5.0.0`）、数据新鲜度与覆盖规模 |
| `sc://mechanics/index` | `Mechanics Cards Index` | `text/markdown` | `internal/mechanics` 全量卡片目录（`topic` / `title` / `keywords` / `local_coverage`） | 用户或模型快速浏览全部 8 张因果图卡片清单 |
| `sc://patch-notes/latest` | `Latest Alpha Patch Notes` | `text/markdown` | `documents WHERE source='patch_notes'` 按语义版本倒序取最新 3 篇摘要 + URL | 5.0 等大版本更新后，直接 `@` 挂载即可聊版本改动 |
| `sc://memory/tips` | `User Private TIPS.md` | `text/markdown` | `~/.config/sc-search/TIPS.md`（走现有 `mtime` 热加载，不存在时返回引导模板） | 用户核对/挂载自己的私人避坑笔记与习惯 |
| `sc://memory/sources` | `User Private SOURCES.md` | `text/markdown` | `~/.config/sc-search/SOURCES.md`（不存在时返回默认配置说明） | 用户核对/挂载自己的私人宝藏外站列表 |

### 2.2 动态 Resource Templates（`resources/templates/list`）

| URI Template | Name | MIME Type | 解析逻辑 | 缺失处理 |
| :--- | :--- | :--- | :--- | :--- |
| `sc://mechanics/{topic}` | `Mechanics Causal Card` | `text/markdown` | 按 `topic`（如 `mining_and_crafting`、`ship_loadout`）返回完整因果图卡片原文（含问题扩写指引与 RS 信号速查） | 返回清晰错误并列出合法 `topic` 列表 |
| `sc://patch-notes/{version}` | `Patch Notes by Version` | `text/markdown` | 匹配 `documents WHERE source='patch_notes' AND title LIKE '%'||?||'%'`（如 `4.10.3` / `5.0.0`） | 返回未收录提示及本地已收录版本清单 |

### 2.3 安全与隐私边界
- **严格白名单**：只允许 `sc://` 协议下的上述 7 个只读端点，不接受任意文件路径。
- **零敏感泄露**：绝不读取或暴露 `config/.env`、`UEX_API_TOKEN` 或任何密钥文件。
- **只读与空库安全**：`db == nil` 时 `sc://mechanics/*` 与 `sc://memory/*` 仍可正常工作；依赖 DB 的资源返回结构化提示而非 panic。

---

## 3. MCP Prompts 契约设计（5 个高频玩家工作流）

每个 Prompt 均在客户端呈现为原生斜杠命令/表单（如 `/sc-search:ship_loadout`），返回 1 条结构化 `user` 消息（内嵌对应机制卡片 + 玩家参数 + 精确工具调用路线 + 成文风格约束）：

| Prompt 名称 | 描述 | 参数（`*` 必填） | 内嵌卡片 & 引导调用的原子工具 |
| :--- | :--- | :--- | :--- |
| `ship_loadout` | 舰船完整配装与预算清单 | `ship`*（船名/黑话）、`role`（PvE / PvP / 隐身 / 跑商 / 综合，默认综合）、`budget_auec`（可选） | 内嵌 `ship_loadout` 卡片 → 调 `sc_entity_facts(ship)` 取 `hardpoints_json` → 并行调 `sc_filter_entities(kind="item", ...)` 按挂点尺寸查组件与店铺买价 → 输出分槽位配装单与总花费 |
| `mining_plan` | 挖矿路线、配置与精炼规划 | `ship`（手挖 / ROC / Prospector / Golem / MOLE，默认 Prospector）、`goal`（卖矿赚钱 / 冲蓝图高品质材料，默认卖矿赚钱） | 内嵌 `mining_and_crafting` 卡片（含 RS 信号速查）→ 调 `sc_entity_facts(ship)` + `sc_filter_entities(kind="item", item_type="WeaponMining" / "MiningModifier")` + `sc_entity_facts("Quantainium (Raw)")` 取 `refinery_top_stations` + `sc_best_prices` |
| `ship_buy_advisor` | 买船 / 租船与成长路线顾问 | `budget_auec`*（预算）、`playstyle`（战斗 / 跑商 / 挖矿 / 拆船 / 多功能，默认多功能） | 内嵌 `ship_buying_and_progression` 卡片 → 调 `sc_filter_entities(kind="ship", max_price=...)` + `sc_operator(op="compare", ...)` → 对比买船 vs 日租价（`prices.side='rent'`）与回本周期 |
| `trade_route` | 跑商路线与风险收益规划 | `ship`*（货船名或货舱 SCU）、`capital_auec`（本金）、`system`（Stanton / Pyro / 不限，默认 Stanton） | 内嵌 `trading_and_hauling` 卡片 → 调 `sc_entity_facts(ship)` 取 `cargo_scu` → 调 `sc_operator(op="trade_plan", ...)` → 输出 2~3 条高利润路线 + 避坑提示（货梯/海盗/库存） |
| `patch_brief` | 版本更新速览与赚钱/配装影响 | `version`（可选，如 `5.0.0` / `4.10.3`，默认最新） | 内嵌 `sc://patch-notes/latest`（或指定版本文档）→ 结合 `sc://meta/status` 的版本新鲜度，用老玩家视角总结核心变动、对当前赚钱/配装的影响，以及需去外站核对的实时项 |

---

## 4. 模块落位与工程约束

严格遵守 `SIZE_RATCHET=1`（单文件 ≤ 500 行、单函数 ≤ 120 行）与零外部依赖增量：

```text
go/internal/mcp/
├── server.go                  # NewServerWithMode 增加 registerResources + registerPrompts（+2 行）
├── resources.go               # 新增（~220 行）：5 个静态 Resource + 2 个 Resource Template
├── prompts.go                 # 新增（~240 行）：5 个玩家工作流 Prompt 与卡片内嵌拼装
└── resources_prompts_test.go  # 新增（~180 行）：全量协议级单测（InMemoryTransport）
```

### 关键实现要点
- **`server.go` 能力声明**：`github.com/modelcontextprotocol/go-sdk v1.8.0` 在调用 `AddResource` / `AddResourceTemplate` / `AddPrompt` 时会自动开启对应 `ServerCapabilities`（`resources` 与 `prompts`），无需手改底层 JSON-RPC。
- **URI 参数解析**：在 `AddResourceTemplate` 的 handler 中从 `req.Params.URI` 提取 `{topic}` / `{version}`，做 `url.PathUnescape` 与 `strings.TrimSpace` 清洗，防御空值与路径遍历字符。
- **卡片复用**：直接复用 `internal/mechanics` 已有的 `LoadAll()` / `ByTopic()`，与 `sc_mechanics` 工具共享单一真源（Single Source of Truth），绝不复制卡片内容。
- **记忆复用**：直接复用 `internal/memory` 现有的 `TIPS.md` 与 `SOURCES.md` 读取逻辑（支持 `mtime` 热加载）。

---

## 5. 验收标准

1. **协议完整性（单测）**：
   - `resources/list` 返回全部 5 个静态资源；`resources/templates/list` 返回 2 个模板。
   - `resources/read` 覆盖全部 7 类 URI，含正常读取、缺失 `topic` / `version` 友好降级、`db == nil` 降级、私有文件不存在降级。
   - `prompts/list` 返回全部 5 个工作流 Prompt 及其参数 schema。
   - `prompts/get` 验证每个 Prompt 均正确注入参数、内嵌对应机制卡片或 Patch Notes，且对必填参数缺失返回明确错误。
2. **向后兼容**：
   - 既有 `tools/list` 仍严格保持 6 个正交工具（加开 `memory` 模式为 7 个），零回归。
   - `go test -race -count=1 ./...` 全绿、`SIZE_RATCHET=1 ./scripts/size_report.sh` **0 违规**。
3. **端到端 stdio 冒烟**：
   - 通过真实 `data/sc_knowledge.sqlite` 启动 `./go/sc-search mcp`，依次发送 `resources/list`、`resources/read(sc://meta/status)`、`resources/read(sc://patch-notes/latest)`、`prompts/list`、`prompts/get(ship_loadout, {"ship":"Cutlass Black","role":"PvE"})`，确认响应结构符合 MCP 2025-03-26 规范。
