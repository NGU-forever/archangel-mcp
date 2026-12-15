---
topic: salvage_and_medical
title: 打捞回收、医疗救援与医疗床分级机制
version: 4.10
keywords: 打捞, 刮皮, 拆解, 医疗, 救援, 医疗床, 复活, salvage, rmc, cm, medical, tier, vulture, reclaimer
local_coverage: complete
external_domains: ship, trade, wiki
---

## 因果推理链
1. **打捞两条链路**：
   - **船体刮皮（Hull Scraping）**产出 RMC（高单价、吃刮皮头面积与效率）；
   - **结构拆解（Structural Salvage）**产出 Construction Materials（CM，单价低但产量大，需匹配货舱）。
2. **打捞船选择与出货**：单人灵活选 Vulture，多人/大残骸吞吐选 Reclaimer；优先接合法清理合同或残骸点，产成品看各主城 TDD/回收终端收购价。
3. **医疗床分级（T1 / T2 / T3）**：
   - **T3 医疗床**（如 C8R / Nursa / Cutlass Red）：治轻伤与基础补给，重生距离较短；
   - **T2 医疗床**（如 Carrack / 600i 等）：治中伤，重生范围更广；
   - **T1 医疗床**（如 Apollo / 主城医院 / 大型医疗舰）：治重伤与全范围最高优先级重生。

## 问题扩写指引（先将用户短问题内部拆解为以下子问题再取证）
- **区分玩法分支**：打捞问题拆解为「船体刮皮 RMC vs 结构拆解 CM + 船型吞吐 + 合法清理合同 + 出货终端」；医疗问题拆解为「医疗床等级（T1/T2/T3）+ 重生范围 + 对应舰船」。
- **串联本地硬数据**：本地查对应舰船参数与 RMC/CM 参考收购价，最新版本数值微调按 `meta.external_hints` 外校。

## 若信息不足，优先向用户澄清 1~2 项
- 询问的是打捞赚钱（单人 Vulture 还是多人 Reclaimer）还是医疗床/复活机制？

## 本地 vs 外站取数分工
- **本地拿硬事实**：
  - 查打捞船/医疗船参数：`sc_entity_facts` / `sc_filter_entities(kind="ship")`
  - 查 RMC / CM 终端卖价：`sc_best_prices(commodity="Recycled Material Composite")` 等
- **外站补实时细节**：
  - 最新补丁对医疗重生距离/消耗与打捞收益的微调，按 `meta.external_hints` 查阅 Wiki 或社区更新日志。
