---
topic: missions_and_reputation
title: 赏金、货运、佣兵任务与阵营声望解锁链
version: 4.10
keywords: 任务, 声望, 赏金, 货运, 地堡, 佣兵, 阵营, 赚钱, 开荒, mission, bounty, reputation, faction
local_coverage: complete
external_domains: mission, ship
---

## 因果推理链
1. **玩法偏好定位**：赏金（空战/组队刷高阶目标）、地堡/FPS（近战摸箱/蓝图）、货运合同（零本金稳定拉货）或打捞清理。
2. **声望阶梯解锁**：高收益任务依赖对应星系阵营的声望等级（如 HRT/VHRT/ERT 赏金资质、高阶货运合同）；前期需先清低阶认证任务冲声望。
3. **合法性与惩罚**：区分合法阵营合同与非法/海盗任务（如 Vaughn），接非法任务可能触发犯罪等级（CS）并被送进 Klescher 监狱。
4. **船型与装备匹配**：依据任务交火强度或货箱尺寸匹配船型与武器配置。

## 若信息不足，优先向用户澄清 1~2 项
- 偏好哪种玩法（空战赏金 / FPS 地堡 / 零本金货运合同），当前在哪个星系？
- 是否有指定阵营声望目标，或单人/多人组队？

## 本地 vs 外站取数分工
- **本地拿硬事实**：
  - 筛选任务与阵营：`sc_filter_entities(kind="mission", faction=..., system=...)`（已折叠同名变体）
  - 查阵营/任务关联地点与蓝图掉落：`sc_query_relations`
- **外站补实时细节**：
  - 实时任务刷新 Bug 绕过、最新版本声望经验数值按 `meta.external_hints` 查阅社区攻略/Wiki。
