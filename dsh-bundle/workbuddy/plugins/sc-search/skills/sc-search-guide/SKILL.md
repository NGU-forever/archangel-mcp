---
name: sc-search-guide
description: 当用户询问《星际公民》（Star Citizen / SC）的游戏事实时使用，例如飞船性能、武器配件、商品价格、任务地点、蓝图材料、游戏机制或版本数值。典型说法：「SC 里某某船怎么样」「去哪儿买某个商品」「这个任务怎么做」「某武器的当前数值」。非事实类闲聊与主观评价不要触发。
---

# 星际公民资料检索

依赖 `sc-search` 连接器（本机 stdio MCP 服务）。所有工具只读本机 SQLite 快照，不联网、不写库。

## 使用步骤

1. **取证（双轨优先）**：事实类问题先用 `sc_ask`。首选把宿主已理解的结构一并传入：
   - `entities`：已识别实体/俗称 1~4 个；2~4 个同类型实体自动横向对比。
   - `intent`：`lookup` / `filter` / `compare` / `trade_plan` / `blueprint_chain` / `mission_lookup` / `guide`。
   - `constraints`：`min_cargo_scu`、`max_budget`、`system`、`manufacturer`、`exclude_manufacturer`、`career`、`buyable_only`、`exclude_illegal`、`round_trip`。
   - `format`：默认 `markdown`（紧凑 Fact-Sheet）；需要完整 JSON 时传 `json`。
   `question` 仍必填；不传结构化参数时服务端回退本地分类器。
2. **只看异常告警**：服务端已内吞词典补查、过滤放宽与地点上下级扩展，`next_calls` 只在真实实体歧义时出现。`verification_ok=true` 时没有 `⚠️ AUDIT_ALERTS`；只有出现该区块时才逐条处理 `ambiguous_entity` / `filter_relaxed` / `claim_gap` / `stale_price` / `verify_source`。`format="json"` 时 `answer_draft` 只是草稿，不得盲信。
3. **补查 / 外校**：仅当存在 `claim_gap`、`loadout`/`mining` 或用户明确要求「最新/实时」数据时，按 `verify_source` 的 URL + 英文 `search_term` 定向外部核对，并遵守 BrowserGate（`browser.wait_confirm=true` 先征得用户确认）。若仅 `stale=true` 且本地证据完整，先 1 轮按快照快速作答并注明版本即可。
4. **分层标注成文**：以本地证据为事实锚点，按「已核实 / 快照滞后 / 待 Live 确认」标注。数值、价格、手续费、冷却、店名、材料、版本只能来自工具返回的证据；库里没有就明确说明，不要编造具体数字。回答带 `stale=true` 时标明快照版本，但不要喧宾夺主。
5. 方案与推导可以放开：基于证据算账、给路线和取舍，引用通用 SC 机制；若库未精确命中（`no_match` / `partial`），说明缺失字段后给通用思路，并标注「通用思路，具体数值以当前 Live 为准」。
6. 跨领域问题（如「刷任务 + 卖货 / 路线 / 避坑」）可补调关联工具（`sc_best_prices`、`sc_filter_entities`、`sc_query_relations` 等）拼齐证据再成文；线索型问题可手调 `sc_query_relations`（配方原料/任务地点/敌舰反查）、`sc_filter_entities`（按货舱/厂家/预算筛船，按 `query`/`location_type` 查地点，按 `faction`/`rank_keyword` 查任务）、`sc_best_prices`（按货物或 `terminal` 查价）。默认不暴露的旧细粒度工具仅在 `--tools=full` 调试模式可用，不要主动建议用户手拼 DAG。
7. 回答开头用一行粗体结论，再展开关键数据、算账对比、实操避坑和可选下一步。

## 证据分层与公私边界

- **公共结构化库**（本机 SQLite）是硬事实与英文标准名锚点；`SOURCES.md` / `community_guides.json` 只决定去哪核对；本机 `TIPS.md` 只补个人经验，不覆盖库内数值；外部实时源按最新版本/时间核对并标注。
- `TIPS.md` 为用户私有，不写入公共库；`SOURCES.md` 为公共导航，可随插件分发。

## 边界

- 非事实题（问候、感谢、闲聊、「星际公民好玩吗」这类主观感受）不要调用 `sc_ask`，直接自然对话。若误调返回 `status=not_fact`，同样直接对话，不引用本地库。
- 连接器返回「需要连接 / 需要授权 / 未配置」时，停止重试，告知用户先在插件连接表单里填写 `sc-search` 快照路径，或确认本机已装 `sc-search` 命令。
- 不要修改或删除用户的知识库文件；本插件全程只读。
