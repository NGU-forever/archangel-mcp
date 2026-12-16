---
topic: pyro_and_crime_survival
title: Pyro（派罗）星系生存、犯罪等级（CS）消红与监狱越狱机制
version: 4.10
keywords: 派罗, pyro, 无政府, 太阳耀斑, 红名, 犯罪等级, cs, 消红, 监狱, klescher, 越狱, 复活点, 跳跃点, jump point, crime stat, prison, imprint
local_coverage: partial
external_domains: mission, trade, wiki
---

## 因果推理链
1. **Pyro（派罗）法外星系生存**：
   - 无 Stanton 式安保警察网，跳跃点航线与无保护前哨站常有玩家拦截/蹲守；单人勿带全副身家裸闯，优先隐蔽停船或组队护航。
   - 关注恒星耀斑（CME）干扰与空间站补给安全；到达新空间站（如 Ruin Station / Checkmate / Orbituary）第一时间去诊所终端绑定复活点（Imprint）。
   - Pyro 高收益循环集中在本地阵营赏金/佣兵叠加、高阶货运与阵营专属劫货/清剿任务。
2. **犯罪等级（Crime Stat, CS 1~5）与消红**：
   - **CS 1~2（轻罪）**：通常可直接在各主城/空间站罚款终端（Fine Terminal）交钱合法消红。
   - **CS 3~5（重罪/通缉）**：无法直接交罚款，需在安全站（如 Security Post Kareah）用黑客芯片（CryptoKey）黑入终端消红，或主动投案/被赏金猎人击杀进入 Klescher 监狱服刑。
3. **Klescher 监狱减刑与越狱**：
   - **稳妥减刑**：携带多用途工具进矿洞手挖矿石交给回收终端，或接监狱内氧气/维修维护任务大幅减刑。
   - **非法越狱**：走通风管道与地表逃生路线离开 Aberdeen，需要朋友接应（或抢载具）并前往安全站消红；越狱途中死亡会大幅加刑。

## 问题扩写指引（先将用户短问题内部拆解为以下子问题再取证）
- **区分意图分支**：把“去派罗要注意什么 / 怎么消红 / 进监狱怎么办”拆解为「星系准备与复活点绑定」「具体 CS 等级对应合法/非法消红路径」「监狱合法减刑 vs 越狱风险」。
- **结合本地任务与地点**：涉及 Pyro 阵营任务、地点层级或物价时，先查本地硬数据，再提示法外区 PVP 风险。

## 若信息不足，优先向用户澄清 1~2 项
- 问的是 Pyro 开荒生存/赚钱，还是当前已经红名（CS 几级）或已经进了 Klescher 监狱？

## 本地 vs 外站取数分工
- **本地拿硬事实**：
  - 查 Pyro 星系地点与终端：`sc_filter_entities(kind="location", system="Pyro")`
  - 查 Pyro 阵营任务：`sc_filter_entities(kind="mission", system="Pyro")`
  - 查 Pyro 终端物价：`sc_best_prices(system="Pyro", ...)`
- **外站补实时细节**：
  - 最新补丁的越狱路线图、黑客芯片购买点变动与阵营机制微调，按 `meta.external_hints` 查阅 Wiki 或社区最新攻略。
