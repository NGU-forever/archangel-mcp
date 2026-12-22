# 游戏机制因果图卡片（`data/mechanics/`）设计与实现规范

本文档定义 v2 核心创新模块——**声明式游戏机制因果图卡片**的文件格式、内容规范、渐进式检索机制与 Go 加载器实现方案。

---

## 1. 设计目标与边界

- **是什么**：给 LLM 看的**精炼游戏机制“星图/推理骨架”**（每张 250~450 字），说明某类复杂玩法在当前 SC 版本中的因果依赖链、缺失关键信息时该向用户澄清什么、哪些环节本地有数据、哪些环节必须去哪个外部专站核对。
- **不是什么**：
  - **不是硬编码执行 DAG**：不强制后端按步骤运行，不剥夺 LLM 自由发散与组合工具的权力。
  - **不是死板回答模板**：不规定输出必须写成第 1/2/3 段表格，只保证模型在发散推理时**不漏掉游戏真实机制、不拿老版本过时认知瞎编**。
- **省 Token 铁律（渐进式披露）**：
  - 卡片**不注入** `ServerOptions.Instructions`；简单查询（查船/查价/对比）完全不加载，**零额外 Token**；
  - 仅在复杂规划问题中，由 LLM 主动调用 `sc_mechanics` 按需拉取最匹配的 1~2 张卡片。

---

## 2. 目录结构与卡片标准格式

```text
data/mechanics/
├── mining_and_crafting.md   # 挖矿、信号值、矿石品质与蓝图制造联动
├── crafting_and_blueprints.md # 蓝图获取、材料采购、制作耗时与成本评估
├── trading_and_hauling.md   # 跑商、货舱/本金/供需/风险与合法性决策
├── missions_and_reputation.md # 赏金/货运/佣兵任务与阵营声望解锁链
├── ship_loadout.md          # 舰船改装配装、组件分工与 Erkul 核对边界
└── salvage_and_medical.md   # 打捞回收、医疗救援与救援信标机制
```

### 标准文件格式（极简 YAML Frontmatter + Markdown）
> 为了保持纯 Go 零额外依赖（不引入第三方 YAML 库），Frontmatter 仅使用单行 `key: value` 与逗号/方括号列表，由 ~40 行标准库代码解析。

```markdown
---
topic: mining_and_crafting
title: 挖矿、信号值、品质与蓝图制造联动
version: 4.10
keywords: 挖矿, 采矿, 信号值, RS, 矿石品质, 精炼, 矿船, 挖矿路线, 制造材料, mining, quantanium
local_coverage: partial
external_domains: mining, trade, crafting
---

## 因果推理链
1. **先分目标**：玩家是「直接卖矿/精炼赚 aUEC」（看单位时间收益与精炼产率）还是「为蓝图制造攒高纯度原料」（看矿石品质阈值）？目标不明时优先反问或给两条分支建议。
2. **定位矿源与信号值**：不同矿种分布于特定星系/小行星带/行星表面，扫描时通过 RS 信号值（Signature）规律区分岩石类型与集群规模。
3. **采矿门槛与配置**：岩石质量与阻力决定单人矿船（Prospector / Golem）或多人矿船（MOLE）及采矿头、被动/主动模组需求。
4. **品质与制造联动**：原料纯度/品质直接影响蓝图制造产物的属性档位；高品矿通常优先留作制造而非直接抛售。
5. **精炼与出货**：不同空间站精炼厂对不同矿石存在产率加成，精炼方式在「耗时 vs 产率 vs 费用」间权衡；最终卖价受终端供需波动。

## 若信息不足，优先向用户澄清 1~2 项
- 当前使用的采矿船型（单人手挖 / Prospector / MOLE）与预算？
- 目标是直接卖矿赚钱，还是冲高品质材料制造指定蓝图？

## 本地 vs 外站取数分工
- **本地拿硬事实**：
  - 查采矿船参数：`sc_filter_entities(kind="ship", career="mining")` 或 `sc_entity_facts`
  - 查蓝图所需矿石与获取任务：`sc_operator(op="blueprint_chain", blueprint=...)` 或 `sc_query_relations`
  - 查矿石/精炼产物参考售价：`sc_best_prices(commodity=...)`
- **外站补实时细节**（本地无实时矿区热图、最新 RS 信号值表与精炼站加成）：
  - 根据返回 `meta.external_hints` 中按 `external_domains` 动态解析的站点（**优先使用用户私有 `SOURCES.md`，再回退公共默认 `SOURCES.md`**）核对实时分布、信号值与行情。
```

---

## 3. 首批 6 张核心卡片规划

| 文件名 | `topic` | 核心覆盖的因果链 | 本地主力工具 | 核心外站补全 |
| :--- | :--- | :--- | :--- | :--- |
| `mining_and_crafting.md` | `mining_and_crafting` | 目标(赚钱/制造) → 矿区与信号值 → 采矿头门槛 → 品质影响制造 → 精炼与出货 | `sc_filter_entities` / `sc_operator(blueprint_chain)` / `sc_best_prices` | SCMINER / Cryon Rocks / UEX |
| `crafting_and_blueprints.md` | `crafting_and_blueprints` | 目标产物 → 蓝图掉落任务/阵营 → 材料清单与买价 → 品质与制作耗时 | `sc_operator(blueprint_chain)` / `sc_query_relations` | SCMDB / UEX |
| `trading_and_hauling.md` | `trading_and_hauling` | 货舱与本金 → 合法/非法风险 → 买点库存与卖点需求 → 单程/往返利润与防截胡 | `sc_operator(trade_plan)` / `sc_best_prices` | UEX |
| `missions_and_reputation.md` | `missions_and_reputation` | 玩法偏好(赏金/货运/地堡) → 阵营声望等级解锁 → 收益/共享/合法性 → 推荐船型 | `sc_filter_entities(kind="mission")` / `sc_query_relations` | SC Wiki / SCMDB |
| `ship_loadout.md` | `ship_loadout` | 使用场景(PVE/PVP/隐身/跑货) → 舰船基础槽位与定位 → 护盾/跃迁/武器/冷却取舍 | `sc_entity_facts` / `sc_filter_entities(kind="item")` | Erkul Browse & Calculator |
| `salvage_and_medical.md` | `salvage_and_medical` | 船型(Vulture/Reclaimer 或医疗船) → 刮皮/结构拆解/RMC 与 CM 产销 或 医疗床分级(T1/T2/T3) | `sc_filter_entities` / `sc_best_prices` | UEX / SC Wiki |

---

## 4. Go 加载与检索实现（`go/internal/mechanics/`）

保持模块极简（总计 ≤ 250 行），不依赖 CGO、不依赖外部库：

### 4.1 双层加载策略（开箱即用 + 本地热更新）
1. **默认内置（`//go:embed`）**：编译时将 `data/mechanics/*.md` 嵌入二进制（或在 `go/internal/mechanics/cards/` 同步），保证单二进制/Release 包零配置即可工作。
2. **本地目录覆盖（热加载）**：若运行时存在 `<repoRoot>/data/mechanics/`（或环境变量 `SC_SEARCH_MECHANICS_DIR`），按目录 `mtime` 热加载并覆盖同 `topic` 卡片，开发者或高级玩家改完 Markdown **无需重新编译**即生效。

### 4.2 检索排序逻辑（`Search(topic, query string, limit int) []Card`）
1. 若 `topic` 非空且精确命中某卡片 `topic`，直接返回该卡片（O(1)）；
2. 否则对 `query` 做小写子串与分词匹配：
   - 命中 `topic` / `title`：+10 分
   - 每命中一个 `keywords` 词条：+5 分
   - 命中正文词条：+1 分
3. 按得分降序取前 `limit`（默认 2，最多 3），过滤得分为 0 的卡片。
4. 在 `sc_mechanics` 工具层顺手调用 `query.MatchUserTips(query, terms, 3)` 拼接本机私有 `TIPS.md` 匹配片段，并依据卡片的 `external_domains` 动态解析「用户私有 `SOURCES.md` > 公共 `SOURCES.md`」装配 `meta.external_hints`（不写死任何具体外站 URL）；仅当 `include_docs=true` 时追加 `query.SearchDocs(db, query, 3)`。

### 4.3 维护与版本演进
- 游戏大版本更新（如 4.10 → 4.11）时，只需按新机制更新对应 `.md` 文件的 `version` 和因果链段落，**零 Go 代码修改**。
- 可通过 `scripts/package_release.sh` 将 `data/mechanics/` 随 Release 一并分发。
