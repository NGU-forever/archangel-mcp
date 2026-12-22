# SC Search MCP v2 重构总纲与代码瘦身清单

> **定位**：纯粹的《星际公民》（Star Citizen）本地知识库 MCP 服务端。  
> **核心转变**：从 v0.x/v1 的“后端写死 `primary` + 固定 DAG + 16 行死模板”全面升级为 **「高内聚正交原子工具 + 声明式游戏机制因果卡片 + 诚实数据边界回执」**，把复杂拆解、发散思考与多源决策权交还给大语言模型，同时守住**低延迟、省 Token、硬事实不幻觉**的底线。

---

## 1. 为什么做 v2 彻底重构

### v1（0.1.x）的结构性局限
1. **后端过度替模型做决定**：维护了 19 个固定 `primary`、`intent_tools.json` DAG、`worker` 波次执行器、十余个正则分类器与 10 个投影成文文件（总计 ~1.8 万行）。
2. **限制大模型发散**：遇到“帮我规划挖矿路线（涉及信号值 → 品质 → 蓝图制造联动）”这类表面很短、因果链极长的复杂问题时，固定剧本和 16 行截断模板会提前裁掉上下文，让模型只能照表念经。
3. **本地与外部网站边界模糊**：本地库并非全量数据库（例如 `item_profiles` 稀疏、无实时矿区信号值热图、无实时 DPS 模拟），缺少清晰透明的「本地 vs 外站」分工信号。

### v2 核心设计原则
1. **数据锚定，推理开放**：Go 后端只负责提供**准确、紧凑、带完整度标注的原子事实与确定性计算**；问题拆解、澄清反问、跨领域串联与最终成文全部交给 LLM。
2. **快慢分级，Token 花在刀刃上**：
   - 简单单点题（查船/查价/对比/跑商/蓝图链）→ **1 轮调用高内聚工具直接结束**，零多余轮次、零多余字段；
   - 复杂长链规划（挖矿+制造、综合配装等）→ **按需拉取机制因果卡片（渐进式披露，平时 0 Token 占用）**，允许 LLM 并行/多步深度取证。
3. **诚实边界，精准导航外站**：每个工具返回统一的 `coverage` 标志；本地完整则直接答、不开浏览器；本地残缺/过期则诚实标出，并附带本地已锚定的**英文标准名 + 最对口社区专站 URL**。

---

## 2. 明确的边界：向后兼容（不可破坏）与 Non-Goals

### ✅ 严格保留且 100% 兼容的分发与资产
- **现有分发渠道全部保留不受影响**：
  - GitHub Releases 6 平台发行包（`.github/workflows/release.yml`、`scripts/package_release.sh`）
  - **DSH 插件市场**（`dsh-bundle/sc-search-mcp`、`dsh-bundle/index.json`、`scripts/release_dsh_bundle.sh`）
  - **WorkBuddy 插件市场**（`dsh-bundle/workbuddy/`）
  - `npx -y sc-search-mcp` 启动器（`packages/sc-search-mcp/`）
- **云端整库与物价分发保持原样**：
  - GitHub Releases `data-latest` 滚动数据库（`db_snapshot.yml`、`scripts/publish_db_release.sh`、`sc-search update --db/--all`）与 `gh-pages /overlay` 每日物价补丁完全兼容，用户下载或本地拷贝 `sc_knowledge.sqlite` 依旧开箱即用。
- **用户资产完整保留并升级**：
  - `TIPS.md`（个人经验笔记）、`user_aliases.json`（个人黑话别名）和 **`SOURCES.md`（升级为「公共默认 + 个人私有可覆盖」的宝藏网站导航）** 全部保留，整库更新绝不覆盖用户私有文件。

### ❌ Non-Goals（v2 明确不做 / 彻底移除）
- **不做桌宠 / 独立 Agent Harness**：留待 v2 纯 MCP 稳定后的未来阶段再规划。
- **不保留 QQ / KOOK 等弱宿主兼容层**：彻底删除 `httpapi/`、`sc-search serve` 子命令以及 `orchestrate/focus_stack.go`（对话上下文完全由现代 MCP 宿主维护）。
- **不再维护后端意图分类器、固定 DAG 与中文草稿生成器**：删除 `router/`、`worker/`、`orchestrate/` 状态机与 `query/` 旧正则分类/草稿代码。
- **不保留 12 个历史调试工具**（`--tools=full` 中的 `sc_route`/`sc_worker_run`/`sc_answer`/`sc_query_plan` 等）。

---

## 3. 代码保留 / 精简 / 彻底删除清单

基于 v0.1.7 实测代码量（`go/internal/` 约 44,000 行），预计**彻底删除 ~18,000 行（减重 >40%）**。

### 🟢 100% 保留（核心资产，~23,000 行）
| 目录 / 模块 | 职责说明 |
| :--- | :--- |
| `go/internal/ingest/` | 多源数据抓取（SCMDB / SCW / UEX / Wiki / 汉化 / SOURCES）与 `consolidate` 实体合并 |
| `go/internal/search/` | 纯 Go 内存混合检索（精确哈希 + 自动机 + 拼音纠错 + int8 向量 + mtime 热加载） |
| `go/internal/overlay/` | 每日 UEX 物价热补丁 + GitHub Releases `data-latest` 整库原子更新 |
| `go/internal/operators/` | 确定性重计算算子：`CompareEntities`（多实体对比矩阵）、`PlanTradeRoutes`（跑商利润规划） |
| `go/internal/memory/` | 用户私有记忆层：`user_aliases.json`（个人黑话）+ `TIPS.md`（个人笔记），与公共库物理隔离 |
| `go/internal/db/` | SQLite 只读连接池（`OpenReadOnly`）与写入打开 |
| `go/internal/repo/`、`doctor/`、`anyx/`、`version/`、`testfixture/` | 路径解析、环境体检 `doctor`/`install`、公共工具与测试固件 |
| `tools/offline/` | 离线构建拼音表、向量表、地点拓扑（`enhance-all`） |
| `go/internal/query/`（**仅保留原子数据查询**） | `resolve.go`、`search_bridge.go`、`entities.go`、`entity_context.go`、`ship_filters.go`、`item_filter.go`、`filter_fusion.go`、`filter_career.go`、`filter_params.go`、`locations.go`、`ancestry.go`、`missions.go`、`mission_fold.go`、`prices.go`、`scope_prices.go`、`overlay_bridge.go`、`relations.go`、`relations_scope.go`、`search.go`、`freshness.go`、`user_tips.go`、`verify_sources.go`、`calc_summary.go`、`guides.go`、`system_match.go`、`scan.go`、`operators_compat.go`（及对应单测） |

### 🔴 彻底删除（历史包袱，~18,000 行）
| 目录 / 文件 | 行数参考 | 删除理由 |
| :--- | :---: | :--- |
| `go/internal/router/`（整包） | ~1,708 | 不再由后端展开固定 `primary` + `intent_tools.json` DAG |
| `go/internal/worker/`（整包） | ~1,960 | 不再需要后端 DAG 波次执行器与 mismatch 猜测 |
| `go/internal/httpapi/`（整包） | ~1,088 | 不再维护 QQ/KOOK HTTP 网关与 `SessionFocusMap` |
| `go/internal/orchestrate/`（整包） | ~8,344 | 删除多阶段状态机、正则分类、10 个投影成文文件、`focus_stack.go`；仅将其中的 `verify_sources`/边界判断提炼为轻量 `coverage` 辅助函数 |
| `go/internal/query/` 旧分类与草稿文件 | ~5,500 | 删除：`answer.go` 及全部 `answer_*.go`、`plan.go`、`plan_browser.go`、`classification.go`、`intents.go`、`intents_catalog.json`、`action.go`、`chitchat.go`、`route_classify.go`、`route_shape.go`、`extract.go`、`extract_constraints.go`、`constraints_items.go`（及对应测试） |
| `go/cmd/sc-search/commands.go` 中的 `runServe` | ~30 | 移除 `serve` 子命令 |
| `go/cmd/sc-search/ask.go`、`ask_test.go` | ~200 | 不再以旧 `sc_ask` 状态机为 CLI 评测入口（改由工具直测与新 eval） |
| 旧架构文档 | - | 将 `ORCHESTRATION.md`、`docs/answer_templates.md`、`docs/state_machine_orchestration_design.md` 移入 `docs/archive/` |

### 🟡 精简重构与新增
| 目录 / 模块 | 变更内容 |
| :--- | :--- |
| `data/mechanics/*.md`（**新增**） | 声明式游戏机制因果图卡片（挖矿与品质制造、蓝图、跑商、赏金声望、配装、医疗/打捞） |
| `go/internal/mechanics/`（**新增**，~250 行） | 卡片加载（内置 embed + 本地目录覆盖热加载）、主题/关键词匹配、按需返回紧凑卡片 |
| `go/internal/mcp/`（**瘦身至 ~900 行**） | 移除旧 `sc_ask` 与 12 个调试工具；统一为 **6 个正交只读原子工具**（+ 可选 `sc_remember`）+ 统一紧凑载荷裁剪 + 统一 `coverage` 诚实回执 |

---

## 4. 文档导航

| 文档 | 内容 |
| :--- | :--- |
| [00_overview_and_cleanup.md](00_overview_and_cleanup.md) | 本文档：架构总纲、Non-Goals、保留/删除清单 |
| [01_tools_and_coverage_contract.md](01_tools_and_coverage_contract.md) | 6 个正交 MCP 工具 Schema、紧凑载荷规范、三象限「本地 vs 外站」平衡与 `coverage` 回执协议 |
| [02_mechanics_cards_spec.md](02_mechanics_cards_spec.md) | `data/mechanics/*.md` 机制因果卡片格式规范、首批 6 张卡片规划与检索实现 |
| [03_migration_and_eval_plan.md](03_migration_and_eval_plan.md) | 5 步渐进式重构实施路线、依赖解耦清单、测试与验收标准 |
