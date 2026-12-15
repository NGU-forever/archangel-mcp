---
topic: trading_and_hauling
title: 跑商、货舱、本金、供需与合法性决策
version: 4.10
keywords: 跑商, 贸易, 拉货, 货船, 利润, 买价, 卖价, 终端, 走私, 非法货物, trade, hauling, cargo, scu
local_coverage: snapshot_stale
external_domains: trade, ship
---

## 因果推理链
1. **约束先齐**：货舱容量（SCU）、可用本金（aUEC）、当前所在星系（Stanton / Pyro / Nyx）、是否接受非法货物（违禁品需在无扫描黑市出货）与是否要求往返。
2. **单位利润 vs 资金周转**：低本金阶段优先选高回报率商品（如轻货高毛利）；高本金大货船优先看高总利润与终端库存深度。
3. **供需与刷新限制**：终端存在最大收购量与刷新周期，大船切忌只看最高单价而忽略库存/需求深度，必要时拆单或走多点补货。
4. **航线风险**：热门高利润点（如无保护前哨站、Pyro 区域）存在劫船与清货风险，需权衡安全区空间站/主城贸易。

## 若信息不足，优先向用户澄清 1~2 项
- 当前开的什么船（或多少 SCU 货舱）以及手里有多少启动本金（aUEC）？
- 仅在安全区/单一星系跑，还是接受跨星系或高风险/非法货物？

## 本地 vs 外站取数分工
- **本地拿硬事实**：
  - 确定性跑商路线计算：`sc_operator(op="trade_plan", ...)`（自动关联船货舱与本金上限）
  - 单品/单终端货架查价：`sc_best_prices(commodity=..., terminal=...)`
  - 筛选货船：`sc_filter_entities(kind="ship", min_cargo_scu=..., buyable_only=true)`
- **外站补实时细节**：
  - 本地 UEX 为快照数据（若无最新 overlay），实时库存余量与当前即时价差按 `meta.external_hints` 去 UEX 核对。
