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

解压到任意目录，例如 `~/Apps/sc-search-0.1.6-mac64/`。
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

1. 用客户端 **打开解压后的整个文件夹**（不要只开某个子文件）。例如：在客户端中的项目/分组/工作空间等，新建项目/分组/工作空间，并选择 `~/Apps/sc-search-0.1.6-mac64/`。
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

### 4. 本机自检与群机器人网关（可选）

拿到可执行文件后（Release 解压或源码构建均可）：

```bash
# 写全局配置 ~/.config/sc-search/config.json（Windows 为 %APPDATA%\sc-search\config.json）
./go/sc-search install

# 五项体检：二进制/配置、知识库、数据新鲜度与 overlay、私有记忆、宿主同名冲突
./go/sc-search doctor
./go/sc-search doctor --json

# 只读 HTTP 网关：本机回环默认免 Token，供 Koishi / NoneBot / AstrBot 调用
./go/sc-search serve --addr 127.0.0.1:8787

# 非回环地址必须设置 Token，否则拒绝启动
SC_SEARCH_HTTP_TOKEN="your-org-secret" ./go/sc-search serve --addr 0.0.0.0:8787
```

接口（全部只读，无写库/写文件入口）：

| 方法 | 路径 | 说明 |
| :--- | :--- | :--- |
| `POST` | `/v1/ask` | 契约 A 结构化提问，支持 `session_id` 多群友焦点隔离（LRU 512 / TTL 15m） |
| `GET` | `/v1/meta` | 知识库版本、来源同步时间、Overlay、实体计数 |
| `GET` | `/v1/health` | `SELECT 1` 探活 |

```bash
curl -s http://127.0.0.1:8787/v1/ask \
  -H 'Content-Type: application/json' \
  -d '{"question":"200万本金开金牛座在斯坦顿跑什么货最赚？","intent":"trade_plan",
       "constraints":{"max_budget":2000000,"system":"stanton"},
       "format":"markdown","session_id":"kook_channel_8812_user_42"}'
```

安全边界：非回环无 Token 拒绝启动、`Authorization: Bearer` 鉴权、单请求 5s 超时、
请求体 `64KB` 上限、只读 SQLite。**不要把网关直接暴露到公网而省掉反向代理与 TLS。**

### 5. 可以怎么问

直接用自然语言即可，例如：

- 「黄金在哪卖贵？」
- 「大白鲨是哪艘船？」
- 「Carrack 载货量和厂家？」
- 「红风 Junior 能接什么任务？」
- 「本地数据是什么时候同步的？」

Agent / MCP 默认入口是 **`sc_ask`**（见 [AGENTS.md](AGENTS.md)）。开发说明：[ORCHESTRATION.md](ORCHESTRATION.md)。默认只暴露 **5 个正交工具**，常见对应关系：

| 你想问的 | 大致会用到的工具 |
| :--- | :--- |
| 默认事实问答 | `sc_ask` |
| 点查实体（参数 / 别名 / 关系摘要） | `sc_entity_facts` |
| 多条件筛船 / 任务 / 蓝图 / 地点 | `sc_filter_entities` |
| 最高卖价 / 最低买价 / 终端货架 / 货物×终端比价 | `sc_best_prices` |
| 关系反查（配方原料 / 任务地点 / 敌舰） | `sc_query_relations` |
| 调试：简单事实旁路 / 路由 DAG / 意图 | `sc_answer` / `sc_route` / `sc_worker_run` / `sc_query_plan` / `sc_intents` |
| 调试：俗称解析 / 任务列表 / 地点名录 / 蓝图全链 / 数据新鲜度 | `sc_resolve_name` / `sc_list_missions` / `sc_locations` / `sc_blueprint_chain` / `sc_data_freshness` |

> 调试工具默认不暴露；需要手调时用 `./go/sc-search mcp --tools=full` 或 `SC_MCP_TOOLS=full` 启动 17 个调试工具（另含可选 `sc_remember`）。`sc_filter_entities` 已吸收地点/任务筛选，`sc_best_prices` 已吸收终端查价。

### 6. 游戏大版本更新后（可选）

Release 包里的库是发布时的快照。要刷新到最新：

```bash
# 可选：查实时物价时配置 Token
cp config/.env.example config/.env
# 编辑 config/.env，填入 UEX_API_TOKEN（https://uexcorp.space/api/apps）

./scripts/sync_all.sh
# Windows: .\scripts\sync_all.ps1
```

用的是包内已有二进制，**仍然不必安装 Go**。MCP 不会自动改库。

`sync_all` 末尾会自动执行一次本地整合（`sc-search ingest consolidate --report`）：

1. 六个来源的每次同步都直接写入 `src_*` 原始保留层（保留原始 ID、版本、拉取时间，冲突落败的字段也保留）；
2. 整合器只读暂存层，做确定性清洗（占位符 / 本地化描述伪实体 / 英美拼写 / 厂家前缀）与跨源对齐；
3. 重建唯一规范实体，并物化 `ship_profiles` / `mission_profiles` / `blueprint_profiles` / `location_directory` 宽表；
4. 生成 `data/consolidate_report.json`，列出未合并飞船、模块豁免、无报价商品与别名碰撞。

可单独执行：`./go/sc-search ingest consolidate --report`。

### 6. 免 Token 物价热更新与私有记忆（可选）

```bash
./go/sc-search update                 # 拉取 24 小时物价 overlay；无需 UEX Token
./go/sc-search remember alias 大北极星 "Anvil Carrack" --kind ship
./go/sc-search remember tip "18 区卖黄金" "TDD 比 Checkmate 收购价高"
```

- `update` 会校验 `manifest.json` 的 SHA256 与 Gzip 完整性，再原子替换 `data/market_overlay.json.gz`；删除该文件即回退基础库物价。
- `remember` 只写本机私有层（`TIPS.md` / `user_aliases.json`），不写公共 SQLite，也**不会**进入 Release zip。
- 纯对话宿主需要写回时，用 `SC_MCP_TOOLS=memory`（或 `SC_MCP_ENABLE_REMEMBER=1`）开启可选 `sc_remember` 工具，默认 5 工具面不变。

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