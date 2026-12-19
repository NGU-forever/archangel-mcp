# SC Search v1.0 — 《星际公民》本地知识库 MCP

在 **Cursor / Claude / Antigravity / WorkBuddy / DeepSeek Harness / 豆包 / Codex** 等支持本地 STDIO MCP 的 AI 客户端中，用**纯本机 SQLite 知识库**查询《星际公民》（Star Citizen）全量数据，并与外部专站协同完成复杂规划。

- **零依赖开箱即用**：普通用户直接下载 [Releases (`v1.0.2`)](https://github.com/NGU-forever/archangel-mcp/releases/latest) 解压即用（内置 Go 单二进制与知识库，**无需安装 Go / Python**）；有 Node.js ≥ 18 时亦可直接 `npx -y sc-search-mcp`。
- **数据不出本机，云端一键更新**：查询全程纯本地只读；后续版本（含 **Alpha 5.0**）只需一条 `sc-search update --all` 即可原子拉取最新知识库与每日物价热补丁，绝不覆盖你的个人黑话、笔记与私有网站列表。

---

## v1.0 核心能力一览

### 1. 完整 MCP 三能力（Tools + Resources + Prompts）

| 能力面 | 名称 | 作用 |
| :--- | :--- | :--- |
| **Tools（6 个默认正交只读）** | `sc_mechanics` | 检索 8 张游戏机制因果图卡片（含问题扩写指引、挖矿 RS 信号表）+ 命中私有 `TIPS.md` + 外部专站导航 |
| | `sc_entity_facts` | 单实体高内聚点查（基础参数、舰船挂载点 `hardpoints_json`、买价/日租价、精炼站加成、英文标准名、覆盖度回执） |
| | `sc_filter_entities` | 多条件筛选舰船 / 3,600+ 舰船组件与单兵装备 / 任务 / 蓝图 / 地点 |
| | `sc_best_prices` | 大宗商品最高卖价 / 最低买价 / 终端货架 / 利润测算（自动叠加热补丁） |
| | `sc_query_relations` | 关系图谱正反查（蓝图原料 / 任务掉落 / 精炼站产率加成 / 地点四级层级树） |
| | `sc_operator` | 确定性重计算（`compare` 多实体对比 / `trade_plan` 跑商路线 / `blueprint_chain` 蓝图全链） |
| **Resources（只读挂载）** | `sc://meta/status`、`sc://mechanics/index`、`sc://mechanics/{topic}`、`sc://patch-notes/latest`、`sc://patch-notes/{version}`、`sc://memory/tips`、`sc://memory/sources` | 在支持 `@` 资源挂载的客户端中零轮次挂入库状态、机制卡片、最新 Patch Notes 与私有笔记 |
| **Prompts（快捷工作流）** | `ship_loadout`、`mining_plan`、`ship_buy_advisor`、`trade_route`、`patch_brief` | 客户端原生斜杠入口，内嵌因果卡一步触发配装、挖矿、买船、跑商与版本速览 |

> 如需让 AI 对话直接写入个人黑话、笔记或私有网站，可用 `--tools=memory` 或环境变量 `SC_MCP_TOOLS=memory`（或 `SC_MCP_ENABLE_REMEMBER=1`）开启第 7 个可选工具 `sc_remember(kind="alias|tip|source")`。

### 2. 本地知识库覆盖范围（`data/sc_knowledge.sqlite`）

| 领域 | 收录规模 | 典型可问问题 |
| :--- | :--- | :--- |
| **舰船与挂载点** | 366 艘舰船（285 艘含结构化 `hardpoints_json`）+ 买船价 + 339 条日租价 | 「弯刀黑挂点规格是什么？」「300 万预算买什么船或先租什么？」 |
| **舰船组件与 FPS 装备** | **3,609 项**（护盾/量子引擎/发电/冷却/舰炮/导弹/采矿头/模组/枪械/护甲），其中 **1,348 项**含游戏内店铺买价 | 「S2 A 级军用护盾有哪些、FR-76 在哪买？」「Prospector 配什么采矿头和模组？」 |
| **跑商与精炼经济** | **13,003 条** UEX 报价 + 215 条精炼站产率加成 + 9 种精炼方式对比 | 「黄金现在在哪卖最贵？」「Quantanium 去哪家精炼站加成最高？」 |
| **任务、蓝图与地点** | SCMDB 全量任务/声望/蓝图掉落池 + 四级地点拓扑树 | 「红风 Junior 能接什么任务？」「某蓝图需要什么材料、哪个任务掉？」 |
| **版本更新与 4.x 玩法** | 最新 8 篇 Alpha Patch Notes + 25 篇 4.x 核心词条（Pyro / 争夺区 / 行政机库 / 制造 / 工程等） | 「最新这版本改了什么？」「Pyro 争夺区怎么进？」 |
| **中英俗称与混合检索** | 汉化组 `global.ini` + 民间黑话 + 100% 拼音索引 + 128d 语义向量 | 「大白鲨是哪艘船？」「卡拉克和毛虫对比」 |

> **诚实边界（`meta.coverage`）**：本地查不到的实时 DPS 模拟、实时矿脉热图或最新官方动态，工具会显式返回 `partial` / `snapshot_stale` / `missing` 与英文标准名，并结合你的私有 `SOURCES.md` 与公共导航引导去对应外站核对，绝不编造数值。

---

## 快速安装与接入

### 方式 1：npx 零配置（推荐，需 Node.js ≥ 18）

无需下载 zip、无需配 `PATH`、无需手填路径。首次启动自动拉取当前平台运行时并校验 SHA256：

```json
{
  "mcpServers": {
    "sc-search": {
      "command": "npx",
      "args": ["-y", "sc-search-mcp"]
    }
  }
}
```

- 国内镜像：设置 `SC_SEARCH_RELEASE_BASE=https://你的镜像/releases/v{version}`。
- 细节与排错见 [`packages/sc-search-mcp/README.md`](packages/sc-search-mcp/README.md)。

### 方式 2：下载 Release 压缩包（免 Go / 免 Node）

1. 打开 [Releases](https://github.com/NGU-forever/archangel-mcp/releases/latest)，按系统下载对应包：
   - Windows 64 位：`sc-search-*-win64.zip`（ARM64 选 `win-arm64.zip`）
   - Apple Silicon Mac（M 系列）：`sc-search-*-mac64.zip`（Intel Mac 选 `mac-intel.zip`）
   - Linux：`sc-search-*-linux-x64.zip` / `sc-search-*-linux-arm64.zip`
2. 解压到任意目录（例如 `~/Apps/sc-search-1.0.2-mac64/`），确认包含 `go/sc-search`（Windows 为 `go/sc-search.exe`）与 `data/sc_knowledge.sqlite`。
3. 接入 AI 客户端（任选一种）：
   - **Cursor / Claude Code / Antigravity 等 Agent**：打开解压目录，直接发送 **`初始化`**，Agent 会自动运行 `setup_mcp` 并按当前宿主写入绝对路径配置。
   - **手动脚本**：macOS / Linux 运行 `./scripts/setup_mcp.sh`；Windows 运行 `.\scripts\setup_mcp.ps1`，随后在客户端重载 MCP。
   - **豆包工作（本地自定义连接器）**：传输类型选 **STDIO**，命令填 `go/sc-search` 绝对路径，参数填 `mcp`，环境变量填 `SC_SEARCH_DB` = `data/sc_knowledge.sqlite` 绝对路径。

### 方式 3：插件市场一键接入（WorkBuddy / DeepSeek Harness）

插件只负责「接线」，请先按方式 2 解压 Release 包并把 `go/sc-search` 加入 `PATH`（或运行一次 `./go/sc-search install` 注册 `~/.local/bin/sc-search`）：

- **WorkBuddy**：左侧 **插件 → +**，添加市场地址 `https://ngu-forever.github.io/archangel-mcp/workbuddy/`，安装 **星际公民资料检索**。
- **DeepSeek Harness（DSH）**：启用自定义插件索引后，在 **Discover → Add index source** 填入 `https://ngu-forever.github.io/archangel-mcp/index.json`，安装 **星际公民资料检索**（详见 [`dsh-bundle/sc-search-mcp/README.md`](dsh-bundle/sc-search-mcp/README.md)）。

> **注意**：若本机已通过 `.mcp.json` 手动配置过同名 `sc-search`，装插件前请先移除手动条目，避免重名冲突。

---

## 日常维护：怎么更新本地数据库（3 秒免配置）

云端 GitHub Actions 每 12 小时自动探测上游数据源并持续更新 `data-latest` 快照与每日物价热补丁。**普通玩家不需要配 UEX Token，也不需要跑 `sync_all.sh`**，按你的安装方式任选其一即可：

- **最简单（对话触发）**：直接在 Cursor / Claude Code / Antigravity / WorkBuddy 等客户端里对 AI 说 **「更新数据」** 或 **「同步数据库」**，Agent 会自动帮你在本机执行更新。
- **手动一行命令**（全量知识库 + 每日物价热补丁，自动 SHA256 校验，更新后重载 MCP 生效）：

| 你的安装方式 | 更新全量库 + 每日物价（推荐） | 仅更新今日物价 |
| :--- | :--- | :--- |
| **`npx` 零配置** | `npx -y sc-search-mcp update --all` | `npx -y sc-search-mcp update` |
| **插件 / 全局安装** | `sc-search update --all` | `sc-search update` |
| **Release 解压包（macOS / Linux）** | `./go/sc-search update --all` | `./go/sc-search update` |
| **Release 解压包（Windows）** | `.\go\sc-search.exe update --all` | `.\go\sc-search.exe update` |

> 只需更新主库、不拉每日物价时可将 `--all` 换为 `--db`；所有更新均**不会覆盖** `~/.config/sc-search/` 下的个人黑话、`TIPS.md` 与私有网站。

### 2. 本机安装与五项体检

```bash
./go/sc-search install           # 写全局配置 ~/.config/sc-search/config.json 与用户级入口
./go/sc-search doctor            # 检查二进制、知识库、数据新鲜度、私有记忆、宿主重名冲突
./go/sc-search version           # 查看当前版本
```

### 3. 私有记忆（热加载，升级不覆盖）

```bash
./go/sc-search remember alias 大北极星 "Anvil Carrack" --kind ship
./go/sc-search remember tip "18 区卖黄金" "TDD 收购价通常高于 Checkmate"
./go/sc-search remember source "Erkul" "https://www.erkul.games" --domain loadout --note "配装与 DPS 模拟"
```

私有记忆保存在本机 `~/.config/sc-search/`（`user_aliases.json`、`TIPS.md`、`SOURCES.md`），修改即时生效，优先级高于公共库，**不会被 `update --db` 覆盖，也不会打入 Release 包**。

---

## 开发者：源码构建与自建库

需要 Go 1.22+（纯 Go，免 CGO）：

```bash
cd go && go build -o sc-search ./cmd/sc-search && cd ..
cp config/.env.example config/.env   # 可选：填入 UEX_API_TOKEN 以同步实时物价
chmod +x scripts/*.sh
./scripts/sync_all.sh                # Windows: .\scripts\sync_all.ps1
./scripts/setup_mcp.sh
```

`sync_all` 会依次拉取 `scmdb`、`sccraft`（优先主蓝图源，失败自动回退 `scw-blueprints`）、`scw`（含挂载点）、`scw-items`（21 类全量组件）、`uex`（商品/买船/租船/组件商店价/精炼加成）、`wiki`（舰船与 4.x 词条）、`patch-notes`、`localization`、`aliases`、`sources`，并执行 `ingest consolidate --report` 物化所有宽表。大版本刚上线时也可单独跑 `./go/sc-search ingest sync fast` 秒级热更最新蓝图与物价。

### 关键文档与测试

- Agent 入口与工具契约：[`AGENTS.md`](AGENTS.md)
- v1.0 架构与设计文档索引：[`docs/README.md`](docs/README.md)
- Go 运行时与命令参考：[`go/README.md`](go/README.md)
- 公共外部站点清单：[`SOURCES.md`](SOURCES.md)
- 离线向量/拼音增强工厂：[`tools/offline/README.md`](tools/offline/README.md)
- 跑全量测试：
  ```bash
  cd go && gofmt -l . && go vet ./... && go test -race -count=1 ./...
  SIZE_RATCHET=1 ./scripts/size_report.sh
  PYTHONPATH=tools/offline python3 -m unittest discover -s tools/offline/tests
  ```

---

## 常见问题

- **一定要装 Go 吗？** 不需要，下载 Release zip 或使用 `npx -y sc-search-mcp` 即可。
- **没有 UEX Token 能用吗？** 能。Release 包与 `sc-search update --all` 均内置完整快照与每日物价热补丁，只有自己跑 `sync uex` 时才需要 Token。
- **客户端里看不到工具？** 运行 `./go/sc-search doctor` 检查二进制路径、数据库路径与重名配置，修复后**重载 MCP 或重启客户端**。

---

## 许可证

本仓库**代码与自有文档**以 [MIT License](LICENSE) 发布。

| 数据来源 | 用途 | 许可要点 |
| :--- | :--- | :--- |
| [汉化组 global.ini](https://citizenwiki.cn/Localization) | `sync localization` 标准中文译名 | **CC BY-NC-SA 4.0**，仅个人非商用 |
| UEX / SCMDB / Star Citizen Wiki 等 | 物价、任务、舰船/组件参数、Patch Notes | 以各站点条款为准 |

本项目与 Cloud Imperium Games / RSI 无官方关联；数据来自社区站点，仅供个人学习与游戏辅助。
