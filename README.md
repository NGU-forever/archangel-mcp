<div align="center">
  <img src="dsh-bundle/icons/sc-search.svg" width="76" height="76" alt="SC Search Logo" />
  <h1>SC Search</h1>
  <p><strong>《星际公民》（Star Citizen）本地 AI 资料助手</strong></p>
  <p>把全量船参、配装组件、每日物价、精炼加成、任务声望与蓝图掉落接入你的 AI 客户端，快、准、不瞎编。</p>

  <p>
    <a href="https://github.com/NGU-forever/archangel-mcp/releases/latest">
      <img src="https://img.shields.io/github/v/release/NGU-forever/archangel-mcp?style=flat-square&logo=github&label=Release&color=247bbf" alt="Latest Release" />
    </a>
    <a href="https://modelcontextprotocol.io/">
      <img src="https://img.shields.io/badge/MCP-Local%20STDIO-1f6feb?style=flat-square&logo=modelcontextprotocol&logoColor=white" alt="MCP Protocol" />
    </a>
    <a href="LICENSE">
      <img src="https://img.shields.io/badge/License-MIT-059669?style=flat-square" alt="MIT License" />
    </a>
    <img src="https://img.shields.io/badge/Platform-Windows%20%7C%20macOS%20%7C%20Linux-334155?style=flat-square" alt="Platforms" />
    <a href="https://robertsspaceindustries.com/community">
      <img src="https://img.shields.io/badge/Star%20Citizen-Made%20by%20the%20Community-e2a33c?style=flat-square" alt="Made by the Community" />
    </a>
  </p>

  <p>
    <img src="https://img.shields.io/badge/Cursor-000000?style=flat-square&logo=cursor&logoColor=white" alt="Cursor" />
    <img src="https://img.shields.io/badge/Claude-191919?style=flat-square&logo=anthropic&logoColor=white" alt="Claude" />
    <img src="https://img.shields.io/badge/Antigravity-2563EB?style=flat-square" alt="Antigravity" />
    <img src="https://img.shields.io/badge/WorkBuddy-0EA5E9?style=flat-square" alt="WorkBuddy" />
    <img src="https://img.shields.io/badge/DeepSeek%20Harness-4F46E5?style=flat-square" alt="DeepSeek Harness" />
    <img src="https://img.shields.io/badge/豆包%20%2F%20Codex-475569?style=flat-square" alt="Doubao and Codex" />
  </p>

  <p>
    <a href="#-能帮你查什么">能查什么</a> ·
    <a href="#-3-分钟快速上手">快速上手</a> ·
    <a href="#-一键更新数据">一键更新</a> ·
    <a href="#-个人专属记忆">个人记忆</a> ·
    <a href="#-数据来源致谢与免责声明">数据致谢与声明</a>
  </p>
</div>

---

## ⚡ 为什么要用它？（裸模型 vs 接入 SC Search）

<p align="center">
  <img src="assets/comparison.svg" width="100%" alt="未接入 SC Search 裸大模型与接入 SC Search MCP v2 实测对比" />
</p>

---

## ✨ 能帮你查什么？

接入后，直接用日常中文或英文向 AI 提问即可——不用背英文原名，也听得懂「弯刀黑」「大白鲨」「卡拉克」「毛虫」等常用黑话：

<table>
  <tr>
    <td width="50%" valign="top">
      <h3>🚀 选船 · 买船 · 租船对比</h3>
      查舰船参数、游戏内买价与日租价，多船同屏横向对比。<br /><br />
      <em>「300 万预算独狼买什么船，还是先租什么过渡？」</em><br />
      <em>「卡拉克和毛虫对比一下」</em>
    </td>
    <td width="50%" valign="top">
      <h3>🔧 舰船配装 · 组件采购</h3>
      按挂点尺寸、级别与类型筛选 3,600+ 护盾、量子引擎、武器、护甲与店铺价格。<br /><br />
      <em>「弯刀黑怎么配一套 PvE 装备，总共多少钱？」</em><br />
      <em>「S2 A 级军用护盾有哪些，FR-76 在哪买？」</em>
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <h3>💰 跑商物价 · 利润估算</h3>
      每日自动刷新 UEX 物价快照，按货舱与本金直接算最优路线。<br /><br />
      <em>「黄金现在在哪卖最贵？」</em><br />
      <em>「开 C2、本金 150 万，在斯坦顿跑什么最赚？」</em>
    </td>
    <td width="50%" valign="top">
      <h3>⛏️ 挖矿配置 · 精炼加成</h3>
      查采矿头/模组配置、RS 信号速查、各精炼站矿石产率加成与出货参考价。<br /><br />
      <em>「Prospector 配什么采矿头和模组？」</em><br />
      <em>「量化矿去哪家精炼站加成最高？」</em>
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <h3>📜 蓝图全链 · 任务声望</h3>
      从蓝图制作耗时、材料买价，一路追查掉落合约、解锁阵营声望门槛与刷新地点。<br /><br />
      <em>「某蓝图怎么刷？要哪个阵营多少声望、在哪接？」</em><br />
      <em>「红风 Junior 能接什么任务？」</em>
    </td>
    <td width="50%" valign="top">
      <h3>📰 版本速览 · 玩法指南</h3>
      内置最新 Alpha Patch Notes 与 Pyro、消罪、打捞、医疗等核心机制指南。<br /><br />
      <em>「最新这版本改了什么，对赚钱有啥影响？」</em><br />
      <em>「Pyro 争夺区怎么进？有罪怎么消？」</em>
    </td>
  </tr>
</table>

> [!TIP]
> **内置 5 个快捷工作流 + 严守事实边界**
> - 支持快捷指令客户端可直接触发 **配装（`ship_loadout`）**、**挖矿（`mining_plan`）**、**买船顾问（`ship_buy_advisor`）**、**跑商规划（`trade_route`）**、**版本速览（`patch_brief`）**。
> - 本地查不到的实时 DPS 模拟、实时矿脉热图或最新官方公告，助手会**如实标明缺口**并给出英文标准名与对口专站链接，绝不编造数值。

---

## 🚀 3 分钟快速上手

选一种最顺手的方式接入即可，**普通玩家不需要安装 Go 或 Python**：

| 接入方式 | 适合人群 | 是否需要前置环境 |
| :--- | :--- | :--- |
| **方式 1：下载压缩包**（最稳） | 所有玩家，不想折腾命令行或环境 | **零依赖**，解压即用 |
| **方式 2：`npx` 一行配置** | 平时用 Cursor / Claude 等客户端、电脑已有 Node.js | 仅需 Node.js ≥ 18 |
| **方式 3：插件市场一键装** | WorkBuddy / DeepSeek Harness 用户 | 先解压一次压缩包 |

### 方式 1：下载 Release 压缩包（零依赖，推荐）

1. **下载对应系统的安装包**：前往 [GitHub Releases (`v1.0.3`)](https://github.com/NGU-forever/archangel-mcp/releases/latest)
   - ![Windows](https://img.shields.io/badge/Windows-win64.zip%20%2F%20win--arm64.zip-0078D4?style=flat-square)
   - ![macOS](https://img.shields.io/badge/macOS-Apple%20Silicon%20选%20mac64.zip%20%7C%20Intel%20选%20mac--intel.zip-111827?style=flat-square&logo=apple&logoColor=white)
   - ![Linux](https://img.shields.io/badge/Linux-linux--x64.zip%20%2F%20linux--arm64.zip-334155?style=flat-square&logo=linux&logoColor=white)
2. **解压到固定目录**：例如 `~/Apps/sc-search-1.0.3-mac64/` 或 `D:\Tools\sc-search\`。
3. **接入你的 AI 客户端**（三选一）：
   - **AI 自动配置（最简单）**：用 Cursor / Claude Code / Antigravity 等打开解压后的文件夹，直接给 AI 发两个字 **`初始化`**，它会自动帮你配好本机路径。
   - **手动运行脚本**：macOS / Linux 运行 `./scripts/setup_mcp.sh`；Windows 运行 `.\scripts\setup_mcp.ps1`。
   - **豆包工作（本地自定义连接器）**：传输类型选 **STDIO**，命令填 `go/sc-search`（Windows 为 `go\sc-search.exe`）绝对路径，参数填 `mcp`，环境变量填 `SC_SEARCH_DB` = `data/sc_knowledge.sqlite` 绝对路径。
4. **重载 MCP 或新开对话**，直接开始提问！

> [!TIP]
> 压缩包里已经内置了编译好的程序和完整知识库，发送 **`初始化`** 时只会写入本机配置，**不会编译代码，也不会重新爬库**，几秒钟就能完成。

---

### 方式 2：`npx` 一行零配置（![Node.js](https://img.shields.io/badge/Node.js-%E2%89%A5%2018-339933?style=flat-square&logo=nodedotjs&logoColor=white)）

不用手动下载 zip、不用解压、不用填本机路径。在客户端的 MCP 配置里贴入这几行，首次启动会自动识别系统、拉取对应 Release 包并校验完整性后运行：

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

<details>
<summary>🌐 国内网络镜像与排错说明（点击展开）</summary>

- 如果首次下载 GitHub Release 较慢，可配置镜像环境变量：`SC_SEARCH_RELEASE_BASE=https://你的镜像地址/releases/v{version}`。
- 详细参数与排错见 [`packages/sc-search-mcp/README.md`](packages/sc-search-mcp/README.md)。

</details>

---

### 方式 3：插件市场一键接入（WorkBuddy / DeepSeek Harness）

插件负责自动完成客户端接线，请先按方式 1 解压并运行一次 `./go/sc-search install` 注册本机命令：

- **WorkBuddy**：左侧 **插件 → +**，添加市场地址 `https://ngu-forever.github.io/archangel-mcp/workbuddy/`，安装 **星际公民资料检索**。
- **DeepSeek Harness（DSH）**：启用自定义插件索引后，在 **Discover → Add index source** 填入 `https://ngu-forever.github.io/archangel-mcp/index.json`，安装 **星际公民资料检索**（详见 [`dsh-bundle/sc-search-mcp/README.md`](dsh-bundle/sc-search-mcp/README.md)）。

> [!NOTE]
> 如果你之前手动在 `.mcp.json` 里配置过同名的 `sc-search`，通过插件市场安装前请先删掉旧的手动配置，避免重名冲突。

---

## 🔄 一键更新数据

云端每 12 小时自动检测游戏版本并维护最新知识库快照与每日物价热补丁，**普通玩家不需要 UEX Token，也不用重新下载插件**：

> [!TIP]
> **最省事的方法**：直接在 Cursor / Claude Code / Antigravity / WorkBuddy 等客户端里对 AI 说一句 **「更新数据」** 或 **「同步数据库」**，Agent 会自动帮你在本机更新完毕；运行中的 MCP 服务端会自动检测新库并**无缝热切换，无需重启客户端**。

也可以手动执行一行命令（所有更新带 SHA256 校验，**绝不覆盖**你的个人黑话与笔记）：

| 你的安装方式 | 更新全量知识库 + 今日物价（推荐） | 仅刷新今日物价 |
| :--- | :--- | :--- |
| **`npx` 零配置** | `npx -y sc-search-mcp update --all` | `npx -y sc-search-mcp update` |
| **插件 / 全局安装** | `sc-search update --all` | `sc-search update` |
| **Release 解压包（macOS / Linux）** | `./go/sc-search update --all` | `./go/sc-search update` |
| **Release 解压包（Windows）** | `.\go\sc-search.exe update --all` | `.\go\sc-search.exe update` |

---

## 🧠 个人专属记忆

你可以把自己的叫法习惯、踩坑笔记和最信任的查数网站保存在本机 `~/.config/sc-search/` 中，修改立即生效、优先级高于默认设置，且**升级数据库时不会被覆盖**：

```bash
sc-search remember alias 大北极星 "Anvil Carrack" --kind ship
sc-search remember tip "18 区卖黄金" "TDD 收购价通常高于 Checkmate"
sc-search remember source "Erkul" "https://www.erkul.games" --domain loadout --note "配装与 DPS 模拟"
```

> 如希望 AI 在聊天中直接帮你记住这些内容，可在 MCP 环境变量中添加 `SC_MCP_ENABLE_REMEMBER=1`。

---

## ❓ 常见问题与排查

<details>
<summary><b>1. 一定要装 Go 或 Python 吗？没有 UEX Token 能用吗？</b></summary>

- **都不需要**。下载 Release 压缩包或使用 `npx -y sc-search-mcp` 即可开箱使用。
- **没有 UEX Token 也能查物价**：Release 包与 `update --all` 均内置云端维护好的每日物价快照，只有开发者想自己从上游重爬物价时才需要 Token。

</details>

<details>
<summary><b>2. 客户端里看不到工具，或者数据没刷新怎么办？</b></summary>

在终端运行一键体检命令排查路径、数据库与重名配置，修复后**重载 MCP 或重启客户端**：

```bash
sc-search doctor    # 检查程序、知识库、新鲜度、个人记忆与配置冲突
sc-search version   # 查看当前版本号
```

</details>

<details>
<summary><b>3. 开发者入口：源码构建、自建知识库与设计文档</b></summary>

需要 Go 1.26+（纯 Go，无 CGO 依赖，与 `go/go.mod` 一致）：

```bash
cd go && go build -o sc-search ./cmd/sc-search && cd ..
cp config/.env.example config/.env   # 可选：填入 UEX_API_TOKEN 以自行拉取物价
./scripts/sync_all.sh                # Windows: .\scripts\sync_all.ps1
./scripts/setup_mcp.sh
```

- Agent 接入约定：[`AGENTS.md`](AGENTS.md)
- 设计与架构文档索引：[`docs/README.md`](docs/README.md)
- Go 运行时命令说明：[`go/README.md`](go/README.md)
- 外部社区站点导航：[`SOURCES.md`](SOURCES.md)
- v2 MCP 契约与多跳评测：`PYTHONPATH=tools/offline python3 -m sc_offline.v2_eval --bin ./go/sc-search --db data/sc_knowledge.sqlite`

</details>

---

## 🙏 数据来源致谢与免责声明

本项目知识库中的全部游戏数据均整理自**《星际公民》社区公开数据源**。衷心感谢以下长期为社区无私维护公开数据、只读 API、攻略工具与中文译名的网站与团队，没有他们的持续付出，就没有这个项目：

<div align="center">
  <p>
    <a href="https://uexcorp.space/"><img src="https://img.shields.io/badge/UEX%20Corp-物价%20%7C%20买租船%20%7C%20精炼加成-0F172A?style=for-the-badge" alt="UEX Corp" /></a>
    <a href="https://scmdb.net/"><img src="https://img.shields.io/badge/SCMDB-任务合约%20%7C%20蓝图掉落池-1E293B?style=for-the-badge" alt="SCMDB" /></a>
    <a href="https://sc-craft.tools/"><img src="https://img.shields.io/badge/SC%20Craft%20Tools-5.0%20蓝图配方与品质-1E3A5F?style=for-the-badge" alt="SC Craft Tools" /></a>
    <a href="https://starcitizen.tools/"><img src="https://img.shields.io/badge/Star%20Citizen%20Wiki-船参%20%7C%20组件%20%7C%20Patch%20Notes-2563EB?style=for-the-badge" alt="Star Citizen Wiki" /></a>
    <a href="https://citizenwiki.cn/Localization"><img src="https://img.shields.io/badge/星际公民中文汉化组-CC%20BY--NC--SA%204.0-059669?style=for-the-badge&logo=creativecommons&logoColor=white" alt="CitizenWiki Localization" /></a>
  </p>
</div>

| 公开数据源 / 社区项目 | 感谢与数据贡献 | 许可说明 |
| :--- | :--- | :--- |
| **[UEX Corp](https://uexcorp.space/)** | 提供大宗商品报价、买卖终端、买船/租船价、组件商店价与精炼站产率加成 | 社区公开经济数据，遵循 UEX 条款 |
| **[SCMDB](https://scmdb.net/)** | 提供任务合约、阵营声望、刷船/货物明细与蓝图掉落池数据 | 社区公开数据库，遵循站点条款 |
| **[SC Craft Tools](https://sc-craft.tools/)** | 提供最新制造蓝图配方、材料品质加成与掉落任务只读 API | 社区公开只读 API，遵循站点条款 |
| **[Star Citizen Wiki & API](https://starcitizen.tools/)** | 提供舰船参数、挂载点、组件库、4.x 玩法词条与 Alpha Patch Notes（`api.star-citizen.wiki`） | 社区维基公开数据，遵循站点许可 |
| **[星际公民中文汉化组（CitizenWiki Localization）](https://citizenwiki.cn/Localization)** | 提供高质量 `global.ini` 标准中文译名，让中文玩家可以用母语精准检索 | **CC BY-NC-SA 4.0**，仅限个人非商用 |

同时诚挚感谢 **[Erkul Games](https://www.erkul.games/)**、**[SC Trade Tools](https://sc-trade.tools/)**、**[SCMINER](https://scminer.rocks/)**、**[Cryon Rocks](https://cryon.rocks/)**、**[RedMonster Gaming](https://redmonstergaming.com/)**、**[CStone Item Finder](https://finder.cstone.space/)**、**[CitizenWiki](https://citizenwiki.cn/)** 等优秀社区工具与攻略站（完整导航见 [`SOURCES.md`](SOURCES.md)），共同构成了《星际公民》出色的玩家社区生态。

> [!IMPORTANT]
> **非官方 & 非商用免责声明（Made by the Community）**
> 本项目为非官方开源爱好者工具，与 **Cloud Imperium Games (CIG) / Roberts Space Industries (RSI)** 无任何官方关联，**仅供个人学习、资料检索与游戏辅助使用，严禁用于任何商业用途**。
>
> *This is an unofficial Star Citizen community tool, not affiliated with or endorsed by the Cloud Imperium group of companies. All game content and materials are copyright Cloud Imperium Rights LLC and Cloud Imperium Rights Ltd.*

> [!NOTE]
> **开源许可与数据源权益**
> 本仓库**源代码与自有文档**以 [MIT License](LICENSE) 开源；聚合的社区数据版权与许可归各自原始站点及贡献者所有。如上述任何公开数据源对数据引用方式有调整或移除需求，欢迎随时提 Issue 告知，我们会第一时间响应处理。
