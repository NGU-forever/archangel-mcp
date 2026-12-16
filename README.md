# SC Search — 星际公民本地问答助手

在 [豆包](https://www.doubao.com/)（豆包工作）/[WorkBuddy](https://www.workbuddy.cn/)或 Cursor 等支持 MCP 的 AI 客户端里，用**本地数据库**查《星际公民》物价、任务/蓝图、飞船参数和中英俗称。

普通用户：**下载 Release zip 即可，不必安装 Go。** 包内已含可执行文件和知识库。
若本机已有 Node.js ≥ 18，也可以完全跳过下载与解压，直接用 `npx -y sc-search-mcp`。

---

## 使用教程（推荐）

### 1. 下载对应系统的包

打开 [Releases](https://github.com/NGU-forever/archangel-mcp/releases)，按电脑选择 zip：

| 你的系统 | 下载文件名大致为 |
| :--- | :--- |
| Windows 64 位（主流） | `sc-search-*-win64.zip` |
| Apple Silicon Mac（M 系列） | `sc-search-*-mac64.zip` |
| Intel Mac | `sc-search-*-mac-intel.zip` |
| Windows ARM64 | `sc-search-*-win-arm64.zip` |
| Linux x86_64 | `sc-search-*-linux-x64.zip` |
| Linux ARM64 | `sc-search-*-linux-arm64.zip` |

不确定 Mac 芯片：左上角苹果菜单 →「关于本机」；芯片含 “Apple” 选 `mac64`，否则选 `mac-intel`。

### 2. 解压

解压到任意目录，例如 `~/Apps/sc-search-0.1.7-mac64/`。
解压后应能看到：

```text
go/sc-search          # Windows 为 go/sc-search.exe
data/sc_knowledge.sqlite
scripts/setup_mcp.sh  # Windows 为 setup_mcp.ps1
AGENTS.md
README.md
```

**不要删 `data/sc_knowledge.sqlite`**——问答数据都在这里。

### 3. 接到 AI 客户端

#### 方式 A：有 Cursor / Claude Code 等 Agent（最省事）

1. 用客户端 **打开解压后的整个文件夹**（不要只开某个子文件）。例如：在客户端中的项目/分组/工作空间等，新建项目/分组/工作空间，并选择 `~/Apps/sc-search-0.1.7-mac64/`。
2. 对新对话发送：

```text
初始化
```

3. Agent 运行 `setup_mcp`，生成 [`config/mcp_config.json`](config/mcp_config.example.json)（本机绝对路径 + 各客户端 hints），并按**当前** AI 客户端自行写入/展示 MCP；**不会编译、不会重写数据库**。
4. 按提示 **重载 MCP** 或新开对话，即可提问。

#### 方式 B：手动脚本（无 Agent 时）

macOS / Linux：

```bash
cd /解压后的目录
chmod +x scripts/*.sh
./scripts/setup_mcp.sh
```

Windows PowerShell：

```powershell
cd X:\解压后的目录
.\scripts\setup_mcp.ps1
```

然后在客户端重载 MCP。

#### 方式 C：豆包工作（自定义连接器）

1. 先完成上面的脚本，或自己记下两个绝对路径：
   - 命令：`…/go/sc-search`（Windows：`…\go\sc-search.exe`）
   - 数据库：`…/data/sc_knowledge.sqlite`
2. 豆包 → **技能 · 连接器 · 伙伴** → **新建自定义连接器**（选**本地电脑**，不要选云电脑）：

| 字段 | 填写 |
| :--- | :--- |
| 服务器名称 | `sc-search` |
| 传输类型 | **STDIO** |
| 命令 | `go/sc-search` 的**绝对路径** |
| 参数 | `mcp` |
| 环境变量 | `SC_SEARCH_DB` = `data/sc_knowledge.sqlite` 的**绝对路径** |

3. 检查并启用 `sc-search` 连接器
4. 在分组中新开对话，开始提问。

#### 方式 D：WorkBuddy（插件市场，推荐）

WorkBuddy 不用手填 MCP 配置，装插件即可。但插件只负责「接线」，**二进制和数据库仍用上面解压出来的那套**，不随插件分发。

1. **备好运行时**：把 `go/sc-search` 放进 `PATH`（Windows 为 `go\sc-search.exe`）；`data/sc_knowledge.sqlite` 留在解压目录里。插件的启动命令固定为 `sc-search`，不支持用环境变量指定二进制路径，所以必须能通过 `PATH` 找到。
2. WorkBuddy → 左侧 **插件** → 点 **+** → 填市场地址：

   ```
   https://ngu-forever.github.io/archangel-mcp/workbuddy/
   ```

3. 在列表里找到 **星际公民资料检索**，点击安装。
4. 首次连接会弹出表单，`知识库快照路径` 填：

   ```
   …/data/sc_knowledge.sqlite 的绝对路径
   ```

   留空则由 `sc-search` 按自身目录自动探测——Release 布局（`go/sc-search` + `data/sc_knowledge.sqlite`）可直接识别。
5. **重载 MCP / 新开对话**，即可提问。

> **注意**：本机若已用 `.mcp.json` 或 `~/.workbuddy/mcp.json` 手动配过 `sc-search`，先移除那些条目；同名服务会让插件加载失败。

#### 方式 E：DeepSeek Harness（插件市场，推荐）

DeepSeek Harness（DSH）也只装插件即可。插件同样只负责「接线」，**二进制和数据库仍用上面解压出来的那套**。

1. **备好运行时**：把 `go/sc-search` 放进 `PATH`（例如在 `~/.local/bin` 放一个软链或包装脚本），`data/sc_knowledge.sqlite` 留在解压目录——二进制会按自身目录自动探测，Release 布局可直接识别。也支持用环境变量覆盖：`SC_SEARCH_BIN`（二进制绝对路径）、`SC_SEARCH_DB`（快照绝对路径）。
2. **打开插件市场**：DSH → 左侧 **Plugins（插件）** → 在实验插件里启用 **Custom plugin indexes（自定义插件索引）**，Plugins 页会出现 **Discover（发现）** 标签。
3. **添加插件源**：**Discover（发现）** → **Add index source（添加插件源）**，粘贴：

   ```
   https://ngu-forever.github.io/archangel-mcp/index.json
   ```

4. **安装**：在列表里找到 **星际公民资料检索** → **Install（安装）**。确认框里的来源应为 Git 仓库 `NGU-forever/archangel-mcp`、目录 `dsh-bundle/sc-search-mcp`。
5. **重载 / 新开对话**，工具以 `mcp__sc-search__<tool>` 出现。

> 从源码使用的可以直接装本地目录，不必经市场：**Plugins → Add plugin（添加插件）** 选仓库里的 `dsh-bundle/sc-search-mcp`。

> **注意**：同上，本机若已用 `.mcp.json` 手动配过 `sc-search`，先移除那条——同名服务会让插件加载失败。

#### 方式 F：npx 零配置（Node.js ≥ 18）

不用下载 zip、不用配 `PATH`、不用填 SQLite 路径。首次启动会自动拉取当前平台运行时并校验 SHA256，
之后直接复用缓存：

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

- 国内镜像：设 `SC_SEARCH_RELEASE_BASE=https://你的镜像/releases/v{version}`（目录需含 `SHA256SUMS.txt` 与平台 zip）。
- 已解压过 Release：在其目录执行一次 `./go/sc-search install`，写好的全局配置会被 npx 直接复用。
- 细节与排错：[`packages/sc-search-mcp/README.md`](packages/sc-search-mcp/README.md)。

### 4. 本机自检（可选）

拿到可执行文件后（Release 解压或源码构建均可）：

```bash
# 写全局配置 ~/.config/sc-search/config.json（Windows 为 %APPDATA%\sc-search\config.json）
./go/sc-search install

# 五项体检：二进制/配置、知识库、数据新鲜度与 overlay、私有记忆、宿主同名冲突
./go/sc-search doctor
./go/sc-search doctor --json
```

### 5. 可以怎么问（MCP 三能力：Tools + Resources + Prompts）

直接用自然语言即可，例如：

- 「黄金在哪卖贵？」
- 「弯刀黑配一套 PvE 护盾和武器，在哪买、大概花多少钱？」
- 「我现在想挖高质量的矿，在哪挖、去哪精炼加成高？」
- 「300 万预算买什么船合适，或者先租什么过渡？」
- 「最新这版本改了什么？」

MCP 默认暴露 **6 个正交只读工具**（详见 [AGENTS.md](AGENTS.md)）+ **MCP 原生 Resources 与 Prompts**：

| 能力 | 名称 | 用途 |
| :--- | :--- | :--- |
| **Tools（6 个默认只读）** | `sc_mechanics` | 检索 8 张游戏机制因果图卡片（含问题扩写与 RS 信号速查）+ 命中私有 `TIPS.md` + 外站导航 |
| | `sc_entity_facts` | 单实体点查（参数 / 舰船挂载点 `hardpoints_json` / 买卖与日租价 / 精炼站加成 / 英文标准名） |
| | `sc_filter_entities` | 多条件筛船 / 组件与装备（3,600+）/ 任务 / 蓝图 / 地点 |
| | `sc_best_prices` | 最高卖价 / 最低买价 / 终端货架 / 利润测算（自动叠加热补丁） |
| | `sc_query_relations` | 关系图谱正反查（蓝图原料 / 任务掉落 / 精炼站加成 / 地点层级树） |
| | `sc_operator` | 确定性重计算（`compare` 多实体对比 / `trade_plan` 跑商 / `blueprint_chain` 蓝图全链） |
| **Resources（只读挂载）** | `sc://meta/status`、`sc://mechanics/{topic}`、`sc://patch-notes/latest`、`sc://memory/tips`、`sc://memory/sources` | 在支持 `@` 资源挂载的客户端中零轮次挂入机制卡片、最新 Patch Notes、库状态与私有笔记 |
| **Prompts（快捷工作流）** | `ship_loadout`、`mining_plan`、`ship_buy_advisor`、`trade_route`、`patch_brief` | 客户端原生斜杠入口，内嵌因果卡一步触发完整配装/挖矿/买船/跑商/版本速览 |

> 需要让对话宿主直接写回个人黑话/笔记/宝藏网站时，可用 `--tools=memory` 或 `SC_MCP_TOOLS=memory`（或 `SC_MCP_ENABLE_REMEMBER=1`）额外开启 `sc_remember(kind="alias|tip|source")`。

### 6. 云端一键更新与大版本同步（含 5.0 自动适配）

**推荐（免 Token、免重跑同步）**：直接从 GitHub Releases 拉取预打包的全量数据库快照与每日物价热补丁：

```bash
./go/sc-search update            # 拉取 24 小时 UEX 物价热补丁（overlay）
./go/sc-search update --db       # 从 GitHub Releases (data-latest) 原子更新全量知识库
./go/sc-search update --all      # 同时更新全量知识库与物价热补丁
```

- `update` 会校验 `SHA256` 与 Gzip 完整性后原子替换，**绝不覆盖**本机私有记忆（`~/.config/sc-search/`）。
- **手动全量同步（开发者/自建库）**：如需自行拉取全部上游源（`scmdb` / `scw` 含舰船挂载点 / `scw-items` 全量组件 / `scw-blueprints` / `uex` 含租船、组件店铺价与精炼加成 / `wiki` 含 4.x 玩法词条 / `patch-notes` 近期更新摘要 / `localization` / `aliases`），运行：

```bash
cp config/.env.example config/.env   # 可选：填入 UEX_API_TOKEN 以同步实时物价
./scripts/sync_all.sh                # Windows: .\scripts\sync_all.ps1
```

### 7. 私有记忆（黑话 / 笔记 / 宝藏网站）

```bash
./go/sc-search remember alias 大北极星 "Anvil Carrack" --kind ship
./go/sc-search remember tip "18 区卖黄金" "TDD 比 Checkmate 收购价高"
./go/sc-search remember source "Erkul" "https://www.erkul.games" --domain loadout --note "配装与 DPS 模拟"
```

- 所有私有记忆存于本机 `~/.config/sc-search/`（`user_aliases.json` / `TIPS.md` / `SOURCES.md`），`mtime` 热加载、优先级高于公共库，**不会**进入 Release zip，也**不会被** `update --db` 覆盖。

---

## 你需要准备什么

| 项目 | 说明 |
| :--- | :--- |
| 电脑 | macOS / Windows / Linux |
| Go | **普通用户不需要**；仅从源码开发时要 1.22+ |
| AI 客户端 | WorkBuddy（**装插件**，见方式 D）/ DeepSeek Harness（**装插件**，见方式 E）/ 豆包 / Cursor / Claude / ChatGPT·Codex / Kimi / ZCode / Antigravity 等支持本地 STDIO MCP 的客户端（见 `config/mcp_config.example.json` 的 `client_hints`） |
| UEX（可选） | 包内已有物价快照；要自己刷实时价再配 Token |

---

## 开发者：从源码构建

克隆本仓库后，在项目根目录：

```bash
cd go && go build -o sc-search ./cmd/sc-search && cd ..
cp config/.env.example config/.env   # 可选：填 UEX_API_TOKEN
chmod +x scripts/*.sh
./scripts/sync_all.sh
./scripts/setup_mcp.sh
```

对 Agent 说「初始化」亦可（开发树会走构建 + 同步）。

---

## 现在能查什么 / 还不能指望什么

**本地库比较擅长：** 跑商价、飞船 aUEC 购点（UEX）、任务/蓝图（SCMDB）、飞船参数（SCW）、Wiki 摘要、汉化组译名、民间俗称。

**仍建议开网页确认：** Erkul 配装/DPS、采矿计算、Spectrum、需登录官方内容。

---

## 常见问题

**Q：一定要装 Go 吗？**  
不要。下 Release → 解压 → `setup_mcp` / 「初始化」即可。

**Q：zip 里有数据库吗？**  
有。`data/sc_knowledge.sqlite` 已打进包，解压就能查。

**Q：MCP 里看不到 sc-search？**

- **WorkBuddy 插件用户**：确认 `go/sc-search` 在 `PATH`（插件启动命令固定为 `sc-search`，不能用 `SC_SEARCH_BIN` 改）、连接表单里填了 `SC_SEARCH_DB`，并且本机没有残留的手动 `sc-search` 配置；然后重载 MCP / 新开对话。
- **DSH 插件用户**：确认 `sc-search` 在 `PATH`（或设了 `SC_SEARCH_BIN`）、`data/sc_knowledge.sqlite` 存在；插件行显示已启用但工具没出现，一般是二进制没找到——补齐后新开对话即可。
- **其他客户端**：确认命令是 `go/sc-search` 的绝对路径、参数为 `mcp`，并重载连接器。自检：`./scripts/run_mcp.sh`。

**Q：没有 UEX Token 能用吗？**  
能。Release 快照已可用；刷新实时价时再配 Token。

**Q：查询结果是空的？**  
`./go/sc-search ingest status` 看库是否正常。开发树空库需先 `sync_all`。

**Q：我想加俗称？**  
编辑 `data/seed_aliases.json`，再 `./go/sc-search ingest sync aliases`。或直接告诉 Agent「添加俗称」。

---

## 给开发者 / Agent

- Agent 入口：[`AGENTS.md`](AGENTS.md)
- 问答编排：[`ORCHESTRATION.md`](ORCHESTRATION.md)
- Go 状态机编排设计：[`docs/state_machine_orchestration_design.md`](docs/state_machine_orchestration_design.md)
- Go 说明：[`go/README.md`](go/README.md)
- 站点清单：[`SOURCES.md`](SOURCES.md)
- 测试：`cd go && go test -race -count=1 ./...` / `cd packages/sc-search-mcp && npm test`

---

## 许可证

本仓库**代码与自有文档**以 [MIT License](LICENSE) 发布。

| 来源 | 用途 | 许可要点 |
| :--- | :--- | :--- |
| [汉化组 global.ini](https://citizenwiki.cn/Localization) | `sync localization` 标准中文译名 | **CC BY-NC-SA 4.0**，仅个人非商用 |
| UEX / SCMDB / Star Citizen Wiki 等 | 物价、任务、飞船参数、摘要 | 以各站点条款为准 |

本项目与 Cloud Imperium Games / RSI 无官方关联；数据来自社区站点，仅供个人学习与游戏辅助。