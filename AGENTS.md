# SC Search — Agent 入口

本工作区默认在 **《星际公民》（Star Citizen / SC）** 语境下工作。

## 事实问答（MCP v2 六工具正交面）

默认 MCP 暴露 **6 个高内聚正交只读工具**（加开 `SC_MCP_TOOLS=memory` 或 `SC_MCP_ENABLE_REMEMBER=1` 可启用 `sc_remember`）：

| 工具 | 定位 | 典型用途 |
| :--- | :--- | :--- |
| `sc_mechanics` | 检索 `data/mechanics/*.md` 游戏机制因果图卡片 + 命中 `TIPS.md` + 外部专站导航 | 跨系统玩法逻辑、前置解锁链、短小开放/欠约束问法时按需拉取 |
| `sc_entity_facts` | 单实体高内聚点查（参数 + 游戏内购价/店铺 + 命中 `TIPS.md` + 英文标准名） | 查船 / 装备 / 任务 / 阵营 / 蓝图 / 商品 / 地点详情 |
| `sc_filter_entities` | 按属性筛船 / 组件 / 任务 / 蓝图 / 地点 | 按货舱、预算、职业、阵营、槽位尺寸/等级等条件筛选 |
| `sc_best_prices` | 按商品或终端查价（自动叠加热补丁 + 可选利润估算） | 查商品最优买卖点、终端货架价与估算利润 |
| `sc_query_relations` | 关系图谱正反查（蓝图材料 / 掉落池 / 任务阵营、声望与地点 / 精炼加成） | 顺着关系边追查前置条件、掉落来源或上下游关联 |
| `sc_operator` | 确定性重计算（`compare` 多实体对比 / `trade_plan` 跑商 / `blueprint_chain` 蓝图全链） | 多船横向对比、跑商路线规划、蓝图配方与掉落全链 |

同时原生暴露 **MCP Resources**（`sc://meta/status`、`sc://mechanics/index`、`sc://mechanics/{topic}`、`sc://patch-notes/latest`、`sc://patch-notes/{version}`、`sc://memory/tips`、`sc://memory/sources`）与 **5 个 Prompts**（`ship_loadout`、`mining_plan`、`ship_buy_advisor`、`trade_route`、`patch_brief`）。

### 关键约定

1. **证据闭环驱动（由模型自主决定轮次，不硬卡几轮）**：
   - **以“足以完整回答用户真实意图”为终止条件**：纯单点参数/查价（如“C2 货舱多大”），1 次查询信息已闭环就直接收尾；但表面很短、背后暗含前置依赖与逻辑链的问题（如“某蓝图怎么刷”，需要从蓝图全链 → 掉落合约 → 解锁合约的阵营与声望门槛 → 刷新地点一并查清），不要查完第一跳就强行停手，顺着证据链继续补齐再答。
   - **能并行则并行，克制收敛省 Token**：互相独立的查询尽量同轮并行，多跳链路通常在 2~3 轮内收敛；列表结果只深挖最关键的 Top 1~2 项（绝不逐条穷举），撞到本地 `partial`/`missing` 边界时立即停手改用 `external_hints` 补充或明示缺口，不反复换词试探本地库。遇到跨系统联动或欠约束开放问法，按需调 `sc_mechanics` 取因果骨架，缺关键条件时先给主流锚点并澄清 1~2 项。非事实闲聊不调工具。
2. **尊重 `meta.coverage`**：
   - `complete`：本地数据完整，直接展开作答，不开浏览器。
   - `snapshot_stale`：按本地快照作答并注明 `as_of` 版本；用户要求实时数据时按 `external_hints` 核对。
   - `partial` / `missing`：禁止编造缺失数字；用本地返回的英文 `canonical_name` + `external_hints` 去外站核对。
   - `ambiguous_candidates`：先向用户确认候选，别硬猜。
3. **成文扩写（有温度、有个性、不编数）**：哪怕是简单单点题，也先给出工具返回的硬事实，再补充 **2~3 句老玩家视角的简短实用点评**（定位、优缺点、常见用法/避坑，自然融入命中的 `TIPS.md`，可选带 1 句延伸方向）；成文风格可以带有你自己的个性与自然语气，但严禁编造工具未返回的精确数值，篇幅保持精炼。
4. **追问增量与信源升级（多轮闭环）**：
   - **先判关系再选模式**（不硬设“结束状态”）：
     - **新话题**（无指代、实体与目标均切换，如问完挖矿改问卡拉克）→ 重置为首轮完整回答，**不强行关联上文**。
     - **顺链延伸**（实体切换但目标延续，如挖矿→问开什么矿船）→ 保留前文目标前提，对新实体正常查事实并聚焦该目标。
     - **同题追问**（强指代/补约束/回应钩子/纠偏）→ 走下方增量与升级策略。拿不准时宁可按新话题完整答；纯“懂了/谢谢”直接轻收尾不调工具。
   - **首轮留钩子**：若 `meta.coverage` 为 `partial` / `snapshot_stale` / `missing`，结尾用 1 句明示缺口（如“本地未收录实时 DPS，需要可去 Erkul 核对”），方便后续衔接。
   - **按病因分流（禁原地复查）**：
     - 漏答 / 不够细：复用已知 `canonical_name`，仅补查细节（`detail="full"` 或补 1 个定向工具）。
     - 缺失 / 过期：**禁止重复调用同一参数的本地工具**，按阶梯升级：`本地精简事实 → include_docs=true / full → 外部实时源（优先私有 SOURCES.md + external_hints）→ 仍无结果则如实摊牌并止损`。
     - 理解偏了 / 黑话歧义：直接承认偏差并切换实体重查；若是新黑话/新经验/新站点，必要时提示用 `sc_remember` 沉淀。
     - 补充新约束（预算/人数/偏好）：保留原骨架，仅带入新约束重算，只讲变化部分。
   - **增量作答（禁复读模板）**：追问轮采用「一句承接 → 补齐缺口 / 给出差异 → 若推翻前文则显式标注更正」；不重复已贴过的参数表和开场背景，也不强凑套话点评。
5. **三层资产与私人宝藏网站**：
   - **Layer 1 公共库**（`data/sc_knowledge.sqlite`）：硬事实与英文标准名锚点；`sc-search update --db` / `--all` 可直接从 GitHub Releases 拉取更新。
   - **Layer 2 私有记忆**（`~/.config/sc-search/`，`mtime` 热加载、整库更新不覆盖）：`user_aliases.json`（个人黑话）、`TIPS.md`（个人笔记）、**私有 `SOURCES.md`（个人信任网站，优先级高于公共 `SOURCES.md`）**；可通过 `sc_remember(kind="alias|tip|source")` 或 `sc-search remember` 写入。
   - **Layer 3 外部实时源**：按 `external_hints` 定向核对（外搜 query 须含 `星际公民` / `Star Citizen` / `SC`），打开交互站前先征得用户确认。

v2 架构与契约见 [`docs/v2/00_overview_and_cleanup.md`](docs/v2/00_overview_and_cleanup.md)。

## 用户说「初始化」时（Agent 必跑）

触发词（任一即可）：`初始化` / `init` / `setup` / `帮我配置 MCP` / 首次使用且库或二进制明显缺失。

**目标**：本机可查询；MCP 能被当前客户端加载。按序执行，能自动做的不要甩给用户。

### 0. 定位根目录并判定模式

定位 `ROOT`（含 `scripts/setup_mcp.sh` / `data/` 的目录；Release 包根有 `.sc-search-root`）。

**Release / 已就绪**（满足即可走快路径，**禁止**再 `go build` / `sync_all`）：

- 存在可执行的 `go/sc-search`（或 Windows 下 `go/sc-search.exe`），**且**
- 存在非空的 `data/sc_knowledge.sqlite`

否则为 **源码开发树**，走完整构建+同步。

### A. Release / 已就绪（快路径）

1. `chmod +x "$ROOT/scripts/setup_mcp.sh" "$ROOT/scripts/run_mcp.sh" 2>/dev/null || true`
2. 执行：
   ```bash
   cd "$ROOT" && ./scripts/setup_mcp.sh
   # Windows: .\scripts\setup_mcp.ps1
   ```
   脚本写入 **`config/mcp_config.json`**（权威、含本机绝对路径 + `client_hints`），并顺带写 `.mcp.json` / `.cursor/mcp.json`。**不编译、不改库**。模板见 [`config/mcp_config.example.json`](config/mcp_config.example.json)。
3. **按当前客户端适配 MCP**（宿主各异，禁止假设人人都用 Cursor）：
   - 读取 `$ROOT/config/mcp_config.json`；用 `client_hints.<key>.aliases` 匹配宿主，对不上用 `unknown`。
   - JSON `mcpServers`（Cursor / Claude / Kimi / Antigravity 等）：合并 `sc-search`，**绝对路径**。
   - ChatGPT / Codex：写 TOML `mcp_servers`（见 `toml_example`）。
   - ZCode：优先 `.zcode` 的 `mcp.servers`，或设置页粘贴。
   - 豆包等无文件 UI：用 `ui_table` 列表格。
   - **只依赖** `command` + `args` + `env`。`cwd` 不是 MCP stdio 契约的一部分。
4. 可选自检：`./go/sc-search ingest status`；或从任意目录 STDIO 握手（绝对路径 `command` + `SC_SEARCH_DB`）。
5. 收尾：请用户 **重载 MCP / 新开对话**；以后需要刷新数据直接对 Agent 说 **「更新数据」**（默认走 `sc-search update --all` 免 Token 几秒拉取云端最新库，不必跑 `sync_all` 也不必装 Go）。

### B. 源码开发树（完整路径）

1. **检查 Go**：`go version`；若无 Go，优先引导去 [GitHub Releases](https://github.com/NGU-forever/archangel-mcp/releases) 下对应平台 zip；仅开发才需 Go 1.26+。
2. **构建**：
   ```bash
   cd "$ROOT/go" && go build -o sc-search ./cmd/sc-search
   chmod +x "$ROOT/scripts/"*.sh 2>/dev/null || true
   ```
3. **可选 UEX**：需要实时物价且无 Token 时，打开 [UEX My Apps](https://uexcorp.space/api/apps)，写入 `config/.env`（可从 `config/.env.example` 复制）。**不要编造 Token**；用户说跳过则跳过 `sync uex`。
4. **建库并同步**：
   ```bash
   cd "$ROOT" && ./scripts/sync_all.sh
   # Windows: .\scripts\sync_all.ps1
   ```
5. **写入 MCP**：`./scripts/setup_mcp.sh`，再读 `config/mcp_config.json` 按当前客户端适配（同 A.3）。
6. 自检与收尾同 A。

禁止：未就绪时假装 MCP 可用；相对路径写入 mcp / `mcp_config`；Release 树上仍装 Go / 重同步；自己能跑终端却甩一长串命令给用户；假定所有宿主同一配置路径。

## 用户说「更新数据 / 同步数据库」时（Agent 必跑）

触发词（任一即可）：`更新数据` / `更新数据库` / `同步数据` / `同步数据库` / `升级到 5.0` / `刷新物价`。

**原则**：99% 的用户只需从云端 `data-latest` 拉取 GitHub Actions 自动维护好的最新快照，**不要**把普通用户拖进需要 `UEX_API_TOKEN` 的全量爬取 `sync_all.sh`。能自己跑终端的直接帮用户跑完，不要甩命令。

### 默认快路径（云端一键更新，免 Token、免 Go、几秒完成）

按本机可用方式选其一执行（优先用用户当前安装方式）：

1. **项目 / Release 解压目录**（存在 `./go/sc-search` 或 `.\go\sc-search.exe`）：
   ```bash
   ./go/sc-search update --all
   # Windows: .\go\sc-search.exe update --all
   ```
2. **已全局安装 / 插件用户**（`PATH` 中有 `sc-search`）：
   ```bash
   sc-search update --all
   ```
3. **`npx` 零配置用户**（未单独解压 zip）：
   ```bash
   npx -y sc-search-mcp update --all
   ```

- 仅刷新每日 UEX 物价时可改跑 `update`（不含 `--all`）；仅刷新全量库可跑 `update --db`。
- 该命令带 SHA256 校验与原子替换，**绝不覆盖** `~/.config/sc-search/` 下的个人黑话、`TIPS.md` 与私有 `SOURCES.md`。
- **收尾**：向用户汇报更新后的 `game_version` 与实体数（运行中的 MCP 服务端已支持原子替换后的**无缝自动热切换**，一般无需重启客户端；如发现旧版本客户端仍读旧数据再重载 MCP）。

### 开发者自建路径（仅当用户明确说“从上游源头重爬 / 本地自建”）

- **快速热更蓝图与物价**（几秒完成，需 `config/.env` 含 `UEX_API_TOKEN` 才含物价）：`./go/sc-search ingest sync fast`
- **全量重建所有源**：`./scripts/sync_all.sh`（Windows：`.\scripts\sync_all.ps1`）

### MCP 运行时（Go）

```bash
cd go && go build -o sc-search ./cmd/sc-search   # 开发
./scripts/setup_mcp.sh && ./scripts/run_mcp.sh   # Release / 已有二进制
```

运行时只需 `command` + `args=mcp` + `SC_SEARCH_DB`（绝对路径）。打包：`./scripts/package_release.sh`；`v*` tag 触发 [`.github/workflows/release.yml`](.github/workflows/release.yml)。Ingest：`./scripts/sync_all.sh`。详见 [`go/README.md`](go/README.md)。
