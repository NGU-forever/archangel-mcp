---
name: sc-search-guide
description: 当用户询问《星际公民》（Star Citizen / SC）的游戏事实时使用，例如飞船性能、武器配件、商品价格、任务地点、蓝图材料、游戏机制或版本数值。典型说法：「SC 里某某船怎么样」「去哪儿买某个商品」「帮我规划挖矿路线」「某武器的当前数值」。非事实类闲聊与主观评价不要触发。
---

# 星际公民资料检索（MCP v2）

依赖 `sc-search` 连接器（本机 stdio MCP 服务）。默认暴露 **6 个正交只读工具**，所有查询只读本机 SQLite 快照，不联网、不写库。

## 工具分工与三档节奏

1. **快档（1 轮直达）**：
   - 查单个实体（参数 + 购价/店铺 + 英文标准名 + 命中 `TIPS.md`）→ `sc_entity_facts`
   - 按属性筛船 / 组件 / 任务 / 蓝图 / 地点 → `sc_filter_entities`
   - 查商品或终端报价（自动叠加每日热补丁 + 可选利润测算）→ `sc_best_prices`
   - 多船对比 / 跑商路线 / 蓝图全链（配方+买价+掉落任务）→ `sc_operator(op="compare|trade_plan|blueprint_chain")`
2. **中档（1 轮并行）**：涉及 2~3 个明确实体或关系反查时，同轮并行调用 `sc_entity_facts` / `sc_query_relations` / `sc_best_prices` 拼齐证据。
3. **深档（按需探索）**：遇到复杂长链规划（如挖矿路线 + 信号值 + 品质影响蓝图制造、综合配装），先调 `sc_mechanics` 读取游戏机制因果卡片；若缺关键条件（船型/预算/目标）先简短反问 1~2 项，再组合原子工具与外部站点作答。

## 尊重 `meta.coverage`（防幻觉边界）

- `complete`：本地数据完整，直接展开作答，不要浪费时间开浏览器。
- `snapshot_stale`：按本地快照作答并注明 `as_of` 版本；仅在用户要求实时数据或关键决策时按 `external_hints` 外校。
- `partial` / `missing`：禁止编造缺失数字；使用本地返回的英文 `canonical_name` 与 `meta.external_hints`（优先使用用户私有 `SOURCES.md`，再回退公共 `SOURCES.md`）去外部专站核对。
- `ambiguous_candidates`：先向用户确认候选实体，不要硬猜。

## 边界

- 非事实题（问候、感谢、闲聊）不要调用工具，直接自然对话。
- 连接器返回未配置或数据库缺失时，停止重试，提示用户先安装 `sc-search` 或运行 `sc-search update --db` 获取快照。
- 不要修改或删除用户的知识库文件；个人私有 `TIPS.md`、`user_aliases.json` 与私有 `SOURCES.md` 均独立于公共库存放。
