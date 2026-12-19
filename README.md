# SC Search — 《星际公民》AI 资料助手（MCP）

让你在 **Cursor / Claude / Antigravity / WorkBuddy / DeepSeek Harness / 豆包 / Codex** 等支持 MCP 的 AI 客户端中，直接查询《星际公民》（Star Citizen）全量游戏资料。

- **快且不瞎编**：高频游戏数据全部缓存在本机，毫秒级响应；本地查不到的实时信息会如实说明，并直接指路对应社区专站，绝不编造数值。
- **开箱即用**：普通玩家无需安装 Go / Python——下载 [Releases (`v1.0.3`)](https://github.com/NGU-forever/archangel-mcp/releases/latest) 解压即用；电脑已有 Node.js（≥ 18）时，甚至可以一行 `npx` 自动拉取运行。
- **数据一键追新**：云端定时同步最新游戏数据与每日物价，对 AI 说一句 **「更新数据」**（或跑一行命令）几秒钟就能更新完毕，且不会覆盖你的个人笔记与习惯称呼。

---

## 能帮你查什么？

| 常见场景 | 你可直接这样问 AI |
| :--- | :--- |
| **选船 / 买船 / 租船 / 对比** | 「300 万预算独狼买什么船，或者先租什么过渡？」「卡拉克和毛虫对比一下」 |
| **舰船配装与组件采购** | 「弯刀黑怎么配 PvE 装备，总共多少钱？」「S2 A 级军用护盾有哪些，FR-76 在哪买？」 |
| **跑商物价与利润估算** | 「黄金现在在哪卖最贵？」「我开 C2、本金 150 万，在斯坦顿跑什么最赚？」 |
| **挖矿与精炼规划** | 「Prospector 配什么采矿头和模组？」「量化矿去哪家精炼站加成最高？」 |
| **任务、声望与蓝图全链** | 「某蓝图怎么刷？需要哪个阵营多少声望、在哪些地点接？」「红风 Junior 能接什么单？」 |
| **版本变化与黑话识别** | 「最新 Alpha 版本改了什么？」「大白鲨是哪艘船？」「Pyro 争夺区怎么进？」 |

> **支持客户端快捷指令与资源挂载**：除日常对话外，还内置了 **配装（`ship_loadout`）、挖矿（`mining_plan`）、买船（`ship_buy_advisor`）、跑商（`trade_route`）、版本速览（`patch_brief`）** 5 个一键工作流，并支持挂载最新 Patch Notes、机制指南与个人笔记。

---

## 快速安装与接入

按你的习惯三选一即可：

### 方式 1：下载压缩包（最稳，免装 Node / Go）

1. 前往 [Releases (`v1.0.3`)](https://github.com/NGU-forever/archangel-mcp/releases/latest)，按系统下载对应 zip：
   - Windows 64 位：`sc-search-*-win64.zip`（ARM64 选 `win-arm64.zip`）
   - Apple Silicon Mac（M 系列）：`sc-search-*-mac64.zip`（Intel Mac 选 `mac-intel.zip`）
   - Linux：`sc-search-*-linux-x64.zip` / `sc-search-*-linux-arm64.zip`
2. 解压到任意目录（例如 `~/Apps/sc-search-1.0.3-mac64/`）。
3. 接入 AI 客户端（任选一种）：
   - **Cursor / Claude Code / Antigravity 等 Agent**：用客户端打开解压目录，直接发送 **`初始化`**，AI 会自动帮你写好本机配置。
   - **手动脚本**：macOS / Linux 运行 `./scripts/setup_mcp.sh`；Windows 运行 `.\scripts\setup_mcp.ps1`，然后在客户端重载 MCP。
   - **豆包工作（本地自定义连接器）**：传输类型选 **STDIO**，命令填 `go/sc-search` 绝对路径，参数填 `mcp`，环境变量填 `SC_SEARCH_DB` = `data/sc_knowledge.sqlite` 绝对路径。

### 方式 2：`npx` 一行零配置（需 Node.js ≥ 18）

不用手动下载 zip、不用解压、不用填路径。在客户端的 MCP 配置里粘上这几行，首次启动时会自动识别系统并从 GitHub Release 拉取对应安装包、校验后启动：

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

- 国内网络可通过环境变量 `SC_SEARCH_RELEASE_BASE=https://你的镜像/releases/v{version}` 指定镜像；更多说明见 [`packages/sc-search-mcp/README.md`](packages/sc-search-mcp/README.md)。

### 方式 3：插件市场一键接入（WorkBuddy / DeepSeek Harness）

插件负责在客户端里自动接线，请先按方式 1 解压并运行一次 `./go/sc-search install`（把命令注册到本机）：

- **WorkBuddy**：左侧 **插件 → +**，添加市场地址 `https://ngu-forever.github.io/archangel-mcp/workbuddy/`，安装 **星际公民资料检索**。
- **DeepSeek Harness（DSH）**：启用自定义插件索引后，在 **Discover → Add index source** 填入 `https://ngu-forever.github.io/archangel-mcp/index.json`，安装 **星际公民资料检索**（详见 [`dsh-bundle/sc-search-mcp/README.md`](dsh-bundle/sc-search-mcp/README.md)）。

> 若本机曾手动配过同名 `sc-search` MCP 条目，装插件前请先移除手动条目，避免重名冲突。

---

## 日常使用：更新数据与个人记忆

### 1. 一键更新数据（几秒完成，无需任何 Token）

云端每 12 小时自动探测游戏版本并维护最新知识库快照与每日物价补丁：

- **最省事**：直接在客户端里对 AI 说 **「更新数据」** 或 **「同步数据库」**，Agent 会自动帮你在本机完成更新。
- **手动一行命令**（更新后重载 MCP 生效）：

| 你的安装方式 | 更新全量知识库 + 今日物价（推荐） | 仅刷新今日物价 |
| :--- | :--- | :--- |
| **`npx` 零配置** | `npx -y sc-search-mcp update --all` | `npx -y sc-search-mcp update` |
| **插件 / 全局安装** | `sc-search update --all` | `sc-search update` |
| **Release 解压包（macOS / Linux）** | `./go/sc-search update --all` | `./go/sc-search update` |
| **Release 解压包（Windows）** | `.\go\sc-search.exe update --all` | `.\go\sc-search.exe update` |

### 2. 记录个人黑话、笔记与常用网站

你可以把自己的称呼习惯、避坑笔记和最信任的查数网站存到本机（位于 `~/.config/sc-search/`），即时生效、优先级高于默认设置，且**更新数据库时绝不会被覆盖**：

```bash
sc-search remember alias 大北极星 "Anvil Carrack" --kind ship
sc-search remember tip "18 区卖黄金" "TDD 收购价通常高于 Checkmate"
sc-search remember source "Erkul" "https://www.erkul.games" --domain loadout --note "配装与 DPS 模拟"
```

> 如需让 AI 在对话里直接帮你写入这些个人记忆，可给 MCP 启动配置加上环境变量 `SC_MCP_ENABLE_REMEMBER=1`。

### 3. 常用排查命令

```bash
sc-search doctor    # 一键检查环境、数据库、数据新鲜度、个人记忆与配置冲突
sc-search version   # 查看当前版本
```

---

## 常见问题

- **一定要装 Go 或 Python 吗？** 不需要，直接下 Release 压缩包或用 `npx -y sc-search-mcp` 即可。
- **没有 UEX API Token 能查物价吗？** 可以。Release 包和 `update --all` 都自带云端维护好的每日物价快照，只有开发者想自己从上游重爬物价时才需要 Token。
- **客户端里看不到工具怎么办？** 运行 `sc-search doctor` 检查路径或重名配置，修复后**重载 MCP 或重启客户端**。

---

## 开发者入口

如果你想从源码构建、自己同步上游数据或参与开发，需要 Go 1.22+：

```bash
cd go && go build -o sc-search ./cmd/sc-search && cd ..
cp config/.env.example config/.env   # 可选：填入 UEX_API_TOKEN 以自行拉取物价
./scripts/sync_all.sh                # Windows: .\scripts\sync_all.ps1
./scripts/setup_mcp.sh
```

更多技术细节、工具契约与设计文档请移步：
- Agent 接入约定：[`AGENTS.md`](AGENTS.md)
- 设计与架构文档索引：[`docs/README.md`](docs/README.md)
- Go 运行时命令说明：[`go/README.md`](go/README.md)
- 外部社区站点导航清单：[`SOURCES.md`](SOURCES.md)

---

## 数据来源致谢与免责声明

本项目知识库中的全部游戏数据均采集与整理自**《星际公民》社区公开数据源**。衷心感谢以下长期为社区维护公开数据、API 与工具的网站和汉化团队，没有他们的开源共享与持续更新，就没有本项目：

| 数据源 / 社区项目 | 感谢与数据贡献 | 许可 / 说明 |
| :--- | :--- | :--- |
| **[UEX Corp](https://uexcorp.space/)** | 提供大宗商品报价、买卖终端、买船/租船价、组件商店价格与精炼站产率加成 | 公开社区经济数据，遵循 UEX 使用条款 |
| **[SCMDB](https://scmdb.net/)** | 提供任务合约、阵营声望、刷船/货物明细与蓝图掉落池数据 | 公开社区数据库，遵循站点条款 |
| **[SC Craft Tools](https://sc-craft.tools/)** | 提供最新制造蓝图配方、材料品质加成与掉落任务只读 API | 公开只读 API，遵循站点条款 |
| **[Star Citizen Wiki & API](https://starcitizen.tools/)** | 提供舰船参数、挂载点、组件装备数据、4.x 玩法词条与 Alpha Patch Notes（`api.star-citizen.wiki`） | 社区维基公开数据，遵循站点许可 |
| **[星际公民中文汉化组（CitizenWiki Localization）](https://citizenwiki.cn/Localization)** | 提供高质量中文 `global.ini` 标准译名，让中文玩家可以用母语精准检索 | **CC BY-NC-SA 4.0**，仅限个人非商用 |

同时也要感谢 **[Erkul Games](https://www.erkul.games/)**、**[SC Trade Tools](https://sc-trade.tools/)**、**[SCMINER](https://scminer.rocks/)**、**[Cryon Rocks](https://cryon.rocks/)**、**[RedMonster Gaming](https://redmonstergaming.com/)**、**[CStone Item Finder](https://finder.cstone.space/)**、**[CitizenWiki](https://citizenwiki.cn/)** 等众多优秀社区站点（完整列表见 [`SOURCES.md`](SOURCES.md)），为本地查询之外的实时数据核对与玩法攻略提供了极佳的参考生态。

### 许可证与声明
- 本仓库**源代码与自有文档**基于 [MIT License](LICENSE) 开源；聚合的社区数据版权与许可归各自原始站点及贡献者所有。
- 本项目为非官方开源爱好者工具，与 **Cloud Imperium Games (CIG) / Roberts Space Industries (RSI)** 无任何官方关联，**仅供个人学习、资料检索与游戏辅助使用，严禁用于任何商业用途**。
- 若上述任何数据源站点对数据引用方式有调整或移除需求，欢迎提 Issue 告知，我们会第一时间响应处理。
