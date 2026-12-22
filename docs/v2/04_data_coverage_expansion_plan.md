# v2 数据覆盖率补全开发文档（Data Coverage Expansion Plan）

> 本文档定义 `SC_Search` 知识库（`data/sc_knowledge.sqlite`）在 v2 架构下的三档数据补全路线，重点解决「舰船组件/装备库缺口」「租船与精炼经济数据」「4.x 版本机制与 Patch Notes」三大高频盲区，同时保持纯 Go、免 CGO、低体积与全量分发链路（GitHub Releases `data-latest` / `sync_all.sh` / `db_snapshot.yml`）兼容。

---

## 1. 现状诊断

当前本地库（`data/sc_knowledge.sqlite`）在舰船、任务、蓝图、大宗商品与地点层级上已较完整，但存在三个结构性缺口：

| 领域 | 现状 | 影响的高频玩家问题 |
| :--- | :--- | :--- |
| **舰船组件与 FPS 装备** | `item_profiles` 仅 **47 条**（旧离线 Python 仅从已有实体反查），且 `consolidate` 未物化 `item_profiles` | 配装选型（护盾/量子引擎/发电/冷却/舰炮/导弹/采矿头/个人枪甲）几乎全部退化为 `partial` 或 `missing` |
| **租船 / 组件店铺价 / 精炼加成** | UEX 仅同步了商品价与买船价，未拉取租船价、组件商店价、精炼站加成与方式 | 「新手租什么船」「哪家空间站精炼 Quantanium 加成高」「FR-76 哪买」缺本地硬数据 |
| **近期 Patch Notes 与 4.x 新玩法** | `documents` 偏静态 Wiki，缺少最近 2~3 个 Live 版本的改动摘要 | 「4.x 这版本什么改了 / 什么赚钱 / Pyro 争夺区机制」容易给出过时回答 |

---

## 2. 三档补全优先级总览

| 优先级 | 批次 | 数据源 | 鉴权 | 预估新增量 | 落地状态 |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **P1** | 全量舰船组件与 FPS 装备 + `consolidate` 原生物化 | `https://api.star-citizen.wiki/api/items` | **免鉴权** | **~3,987 条**（21 个核心品类，实测 4.10.3-LIVE） | **本轮立即实施** |
| **P2** | 租船价 / 组件商店价 / 精炼加成 / 舰船挂载点 | UEX v2 API (`vehicles_rentals_prices_all`, `items_prices_all`, `refineries_yields`, `refineries_methods`) + SC Wiki `/api/vehicles?include=ports` | UEX 需 `UEX_API_TOKEN`；SCW 免鉴权 | ~2,000 条价格 + 精炼表 + 挂载点关系 | 第二批迭代 |
| **P3** | 近期 Patch Notes + 4.x 新机制 Wiki | RSI Patch Notes 公开页 + `starcitizen.tools` 4.x 词条 | 免鉴权 | 20~50 篇高密度 `documents`（FTS5） | 第三批迭代 |

---

## 3. P1 详细设计（全量组件/装备库：`scw-items`）

### 3.1 数据源实测与品类范围

经实测，`https://api.star-citizen.wiki/api/items` 支持 `page[size]=200` 与 `filter[type]=<Type>`，无需 API Key，单条记录自带：
- 基础标识：`uuid`, `slug`, `name`, `class_name`, `type`, `sub_type`, `version`（如 `4.10.3-LIVE.13165946`）
- 规格与属性：`size`, `grade`（A/B/C/D）, `class`（Military/Industrial/Civilian/Stealth/Competition）, `mass`, `manufacturer.{name,code}`, `is_craftable`, `is_lootable`
- 双语描述：`description.zh_CN` / `description.en_EN`
- 品类专属数值块：`shield`, `quantum_drive`, `power_plant`, `cooler`, `vehicle_weapon`, `missile`, `missile_rack`, `turret`, `mining_laser`, `mining_module`, `weapon_modifier`, `personal_weapon`, `suit_armor`, `radar`, `mining_gadget` 等

本次纳入同步的 **21 个核心品类**（实测合计 **3,987 条**）：

| 分组 | SC Wiki `filter[type]` | 实测条数 | 归一化 `item_type` | 抽取核心数值块 |
| :--- | :--- | ---: | :--- | :--- |
| 舰船核心系统 | `Shield` | 67 | `Shield` | `shield`（`max_health`, `regen_rate`, `regen_delay`） |
| | `QuantumDrive` | 57 | `QuantumDrive` | `quantum_drive`（`quantum_speed`, `spool_time`, `fuel_rate`, `cooldown_time`） |
| | `PowerPlant` | 84 | `PowerPlant` | `power_plant`（`power_output` / `resource_network`） |
| | `Cooler` | 77 | `Cooler` | `cooler`（`cooling_rate`） |
| | `Radar` | 66 | `Radar` | `radar` |
| 舰船武器与挂载 | `WeaponGun` | 177 | `WeaponGun` | `vehicle_weapon`（`damage`, `dps`, `rpm`, `range`, `mode`） |
| | `Missile` | 65 | `Missile` | `missile`（`damage`, `signal_type`, `lock_time`, `speed`） |
| | `MissileLauncher` | 148 | `MissileLauncher` | `missile_rack`（`max_missiles`, `min_size`, `max_size`） |
| | `Turret` | 250 | `Turret` | `turret`（`max_mounts`, `min_size`, `max_size`） |
| 工业（采矿/拆船） | `WeaponMining` | 21 | `WeaponMining` | `mining_laser`（`power_transfer`, `optimal_range`, `resistance`, `instability`, `module_slots`） |
| | `MiningModifier` | 31 | `MiningModifier` | `mining_module` / `mining_modifier` |
| | `Gadget` | 18 | `Gadget` | `mining_gadget` / `mining_modifier` |
| | `SalvageHead` | 6 | `SalvageHead` | `vehicle_weapon` |
| | `SalvageModifier` | 6 | `SalvageModifier` | `weapon_modifier` |
| 单兵武器与护甲 | `WeaponPersonal` | 439 | `WeaponPersonal` | `personal_weapon`（`class`, `rpm`, `effective_range`, `damage`） |
| | `Char_Armor_Helmet` | 680 | `Armor`（`sub_type=Helmet`） | `suit_armor` / `temperature_resistance` / `radiation_resistance` |
| | `Char_Armor_Torso` | 482 | `Armor`（`sub_type=Torso`） | `suit_armor` / `inventory` |
| | `Char_Armor_Arms` | 467 | `Armor`（`sub_type=Arms`） | `suit_armor` |
| | `Char_Armor_Legs` | 475 | `Armor`（`sub_type=Legs`） | `suit_armor` / `inventory` |
| | `Char_Armor_Backpack` | 157 | `Armor`（`sub_type=Backpack`） | `suit_armor` / `inventory` |
| | `Char_Armor_Undersuit` | 214 | `Armor`（`sub_type=Undersuit`） | `suit_armor` / `temperature_resistance` |

> 注：排除服饰（`Char_Clothing_*`）、食物饮料、家具杂物等非战斗/非生产物品，避免 15,000+ 噪声条目稀释检索精度与增大发布包体积。

### 3.2 写入契约（Layer 1 Staging → Canonical → Layer 3 Serving）

1. **新模块**：`go/internal/ingest/scw_items.go`（严格 ≤ 500 行，单函数 ≤ 120 行）。
   - `source = "scw_items"`；`uuid = "scw-item-" + item.uuid`。
   - 写入前调用 `ClearStagedSource(conn, "scw_items")`、`ClearSourceFactsRelations(conn, "scw_items", ...)` 与 `DELETE FROM aliases WHERE source = 'scw_items'`，保证幂等重同步。
   - 写入实体：`UpsertEntity(conn, "item", name, version, slug, "scw-item-"+uuid)`。
   - 写入别名：仅写入 `name`、`slug`（如不同）及中文本地化名称（如有），不写入通用分类词避免别名污染。
   - 写入 `facts`：
     - `item_type`（归一化大类，如 `Shield` / `QuantumDrive` / `WeaponGun` / `Armor`）
     - `sub_type`（细分类型，如 `Helmet` / `Torso` / `LaserRepeater`）
     - `manufacturer`、`manufacturer_code`
     - `size`（数值 `value_num`）、`grade`、`class`、`mass`（`kg`）
     - `is_craftable`、`is_lootable`
     - `key_stats_json`（精简后的紧凑 JSON 对象，单条 ≤ 1KB，只保留对选型有意义的数值字段）
     - `description_zh`（截断至 800 字符）
2. **对齐与优先级（`go/internal/ingest/consolidate_align.go`）**：
   - `kindSourceOrder["item"]` 设为 `{"scw_items", "scmdb", "scw_blueprint"}`，保证 `scw_items` 的标准名与数值优先，同时保留 `scmdb` 蓝图/掉落关联与 `localization` 中文名对齐。
3. **Serving 物化（`go/internal/ingest/consolidate_write.go` & `consolidate_serve.go`）**：
   - `clearCanonical(tx)` 增加清空 `item_profiles`。
   - `materializeServing(tx, repoRoot)` 新增调用 `materializeItemProfiles(tx)`，直接从 `entities (kind='item')` + `facts` + `prices` 物化 `item_profiles` 宽表。
   - 彻底解耦对旧 Python `items_sync.py` 的依赖；离线增强（`enhance-all`）仅负责拼音索引与语义向量。
4. **MCP 覆盖度判定（`go/internal/mcp/tools_relations.go`）**：
   - `sc_filter_entities(kind="item")` 改为动态检查 `item_profiles` 条数：当本地 `item_profiles >= 200` 时返回 `coverage: complete`；仅当老库/空库不足 200 条时才降级为 `partial` 并附带 `gap_note`。
5. **CLI 与自动化流水线**：
   - `go/cmd/sc-search/main.go` 增加 `sc-search ingest sync scw-items`。
   - `scripts/sync_all.sh` 与 `.github/workflows/db_snapshot.yml` 在 `consolidate` 前增加 `ingest sync scw-items`。

---

## 4. P2 设计概要（第二批迭代）

### 4.1 UEX 经济补全（需 `UEX_API_TOKEN`）
- **租船价格**：`GET /2.0/vehicles_rentals_prices_all` → 写入 `prices`（`side='rent_1d'` / `'rent_3d'` / `'rent_7d'` 或 `facts` 中的 `rent_price_1d` + 终端）。
- **组件商店价**：`GET /2.0/items_prices_all` → 按 `canonical_key` 对齐 `kind='item'`，写入 `prices(side='buy')`，自动回填 `item_profiles.min_buy_price` 与 `min_buy_terminal`。
- **精炼站加成**：`GET /2.0/refineries_yields` + `GET /2.0/refineries_methods` → 写入 `facts` 或独立物化表 `refinery_bonuses`，服务「哪家精炼站炼 Quantanium/Taranite 收益最高」。

### 4.2 舰船挂载点（Hardpoints）
- `GET https://api.star-citizen.wiki/api/vehicles/{slug}?include=ports` → 抽取各舰船默认护盾/量子引擎/武器/导弹挂点数量与尺寸，写入 `facts(key='hardpoints_json')`，让 LLM 在做配装建议时直接知道某船是「2×S2 护盾 + 1×S2 量子引擎」。

### 4.3 矿物 RS 信号值表
- 在 `data/mechanics/mining_and_crafting.md` 中补充当前版本主要可采矿物的基础 RS 信号倍数（1700/1800/1900/2000 等常见区间）与推荐采矿头/模块搭配思路，低维护成本、高问答命中率。

---

## 5. P3 设计概要（第三批迭代）

- **近期 Patch Notes**：新增 `sc-search ingest sync patch-notes`（拉取最近 3 个 Live 大版本摘要），写入 `documents`（`source='rsi_patch_notes'`）供 FTS5 检索。
- **4.x 新玩法词条**：扩展 `wiki` 同步白名单，纳入 `Pyro`、`Contested Zone`、`Executive Hangar`、`Headhunters`、`Citizens for Prosperity`、`Rough & Ready`、`Base Building`、`Crafting` 等词条。

---

## 6. 验收标准（P1 落地）

1. **代码与红线**：`gofmt -l .` 为空、`go vet ./...` 通过、`go test -race -count=1 ./...` 全绿、`SIZE_RATCHET=1 ./scripts/size_report.sh` **0 违规**。
2. **实库指标**：
   - `item_profiles` 从 47 条扩充至 **3,500+ 条**，覆盖全部 21 个核心品类。
   - `Shield` / `QuantumDrive` / `PowerPlant` / `Cooler` / `WeaponGun` / `WeaponMining` / `WeaponPersonal` / `Armor` 均可按 `size`、`grade`、`class`、`manufacturer` 精确筛选。
3. **MCP 端到端**：
   - `sc_entity_facts(name="FR-76")` 返回 `coverage: complete` 与完整 S2 A 级军用护盾参数。
   - `sc_filter_entities(kind="item", item_type="Shield", size=2, grade="A")` 返回 `coverage: complete` 与 S2 A 级护盾列表。
   - `sc_filter_entities(kind="item", item_type="WeaponMining")` 返回采矿激光头列表。
