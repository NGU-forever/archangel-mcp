---
topic: mining_and_crafting
title: 挖矿、信号值、品质与蓝图制造联动
version: 4.10
keywords: 挖矿, 采矿, 信号值, RS, 矿石品质, 精炼, 矿船, 挖矿路线, 制造材料, mining, quantanium, prospector, mole
local_coverage: partial
external_domains: mining, trade, crafting
---

## 因果推理链
1. **先分目标**：玩家是「直接卖矿/精炼赚 aUEC」（看单位时间收益与精炼产率）还是「为蓝图制造攒高纯度原料」（看矿石品质阈值）？目标不明时优先反问或给两条分支建议。
2. **定位矿源与信号值**：不同矿种分布于特定星系/小行星带/行星表面，扫描时通过 RS 信号值（Signature）规律区分岩石类型与集群规模。
3. **采矿门槛与配置**：岩石质量与阻力决定单人矿船（Prospector / Golem）或多人矿船（MOLE）及采矿头、被动/主动模组需求。
4. **品质与制造联动**：原料纯度/品质直接影响蓝图制造产物的属性档位；高品矿通常优先留作制造而非直接抛售。
5. **精炼与出货**：不同空间站精炼厂对不同矿石存在产率加成，精炼方式在「耗时 vs 产率 vs 费用」间权衡；最终卖价受终端供需波动。

## 问题扩写指引（先将用户短问题内部拆解为以下子问题再取证）
- **界定“高质量/好矿”含义**：用户是要「冲高纯度/高品质原料用于蓝图制造」，还是找「高单价矿种（如 Quantanium 等）精炼卖钱」？未明说时给出两条分支或反问确认。
- **反推载具与破矿门槛**：结合用户船型（手挖 / ROC / Prospector / Golem / MOLE）判断是否需要特定采矿头与模组。
- **锁定矿区与 RS 信号值**：将“在哪挖”拆解为具体星系/小行星带/星表分布 + 对应 RS 信号值识别特征 + 就近精炼站加成。
- **串联取证**：本地先查矿船参数、关联蓝图所需矿石与参考售价，再结合 `meta.external_hints` 引导去采矿专站核对实时分布与信号值。

## 若信息不足，优先向用户澄清 1~2 项
- 当前使用的采矿船型（单人手挖 / Prospector / MOLE）与预算？
- 目标是直接卖矿赚钱，还是冲高品质材料制造指定蓝图？

## 常见岩石 RS 信号值倍数速查（识别矿群规模与岩类）
> 扫描器显示的 RS 信号值通常是单块岩石基础倍数的整数倍（如 3 块 1800 型岩石集群 ≈ 5400）。不同补丁可能微调，以实时专站核对为准：
- **1700 倍数**：常见星表/小行星基础矿岩（多为 C-Type / 常规金属与硅酸盐类）
- **1800 倍数**：常见混合/中高阶矿岩（M-Type / S-Type，含 Gold、Taranite、Bexalite 等常见目标）
- **1900 倍数**：高价值矿脉常见区间（Q-Type / 含 Quantanium 或高密度稀有矿脉，需重点近距扫描确认）
- **2000 倍数**：冰岩/特殊表层矿岩（多见于冰质卫星如 Lyria / Clio / Euterpe，或大型高阻力岩群）
- **实用口诀**：先看信号值是否整除上述基数估算集群数量；单人 Prospector/Golem 遇到高阻力大岩优先配 `Helix I` + 被动降阻/增功率模组（本地可用 `sc_filter_entities(kind="item", item_type="WeaponMining")` 与 `item_type="MiningModifier"` 查具体型号）。

## 本地 vs 外站取数分工
- **本地拿硬事实**：
  - 查采矿船参数与挂载点：`sc_filter_entities(kind="ship", career="mining")` 或 `sc_entity_facts`
  - 查采矿头与模组：`sc_filter_entities(kind="item", item_type="WeaponMining")` / `item_type="MiningModifier"`
  - 查精炼站加成与矿石卖价：`sc_entity_facts(name_or_id="Quantanium")`（含 `refinery_top_stations`）+ `sc_best_prices(commodity=...)`
  - 查蓝图所需矿石与获取任务：`sc_operator(op="blueprint_chain", blueprint=...)` 或 `sc_query_relations`
- **外站补实时细节**（本地无实时矿区热图与具体星球最新矿脉刷新率）：
  - 根据返回 `meta.external_hints` 中按 `external_domains` 动态解析的站点（优先使用用户私有 `SOURCES.md`，再回退公共默认 `SOURCES.md`）核对实时分布与行情。
