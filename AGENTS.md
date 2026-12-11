# SC Search — Agent 入口

本工作区默认在 **《星际公民》（Star Citizen / SC）** 语境下工作。

## 事实问答（MCP 已可用时）

事实题默认先调 `sc_ask(question=用户原话)`。**优先用双轨参数把宿主已理解的结构直接传给服务端**，避免服务端二次猜意图：

| 参数 | 用法 |
| :--- | :--- |
| `entities` | 已识别实体/俗称 1~4 个；2~4 个同类型实体自动进入横向对比算子 |
| `intent` | `lookup` / `filter` / `compare` / `trade_plan` / `blueprint_chain` / `mission_lookup` / `guide` |
| `constraints` | `min_cargo_scu`、`max_budget`、`system`、`manufacturer`、`exclude_manufacturer`、`career`、`buyable_only`、`exclude_illegal`、`round_trip` |
| `format` | 默认 `markdown`（紧凑 Fact-Sheet）；需要完整 JSON 时传 `json` |

`question` 仍必填；不传结构化参数时服务端回退本地分类器。非事实题（问候、感谢、闲聊、主观感受）不调用 `sc_ask`，直接自然对话；误调返回 `status=not_fact` 同样直接对话，不引用本地库、不提 sync。

### 返回后必做（4 步）

1. **取证**：`sc_ask` 的 Markdown Fact-Sheet 是主视图；`format="json"` 时 `answer_draft` 只是草稿，不是事实源。
2. **看告警**：服务端已内吞词典补查、过滤放宽与地点上下级扩展，`next_calls` 只保留真实实体歧义。**仅在出现 `⚠️ AUDIT_ALERTS` 时**按告警处理；`verification_ok=true` 时整块告警不输出，零审计开销。
   - `ambiguous_entity`：先向用户确认候选，别硬答。
   - `filter_relaxed`：回答必须明说被放宽/丢弃的条件，不能把放宽结果说成原条件命中。
   - `claim_gap`：缺字段/未收录项，禁止补数字。
   - `stale_price` / `verify_source`：需要外校时按 URL + 英文 `search_term` 定向核对。
3. **按需补查 / 外校**：仅 `stale=true` 且本地证据完整时，先 1 轮按快照作答并标注版本；有 `claim_gap`、`loadout`/`mining` 或用户要「最新/实时」时再外校（BrowserGate：`wait_confirm=true` 先征得确认）。
4. **分层标注**：`已核实` / `快照滞后`（注明版本）/ `待 Live 确认` 可并存；硬事实（数值、价格、店名、材料、版本）只能来自本地证据，未收录就直说，绝不编造。

### 三源仲裁与工具面

- **Layer 1 本地结构化库**：`data/sc_knowledge.sqlite`，硬事实与英文标准名锚点；`stale` 时降级为「快照」。
- **Layer 2 导航 + 私有经验**：`SOURCES.md` / `community_guides.json` 只决定去哪核对；本机 `TIPS.md` 只补打法/避坑，不覆盖库内数值。
- **Layer 3 外部实时源**：Erkul / UEX / RSI 等，仅补缺/校验，须标来源与时间。

默认 MCP 只暴露 **5 个正交工具**：`sc_ask`（端到端）、`sc_entity_facts`（点查）、`sc_filter_entities`（按货舱/厂家/预算筛船，或按 query/location_type 查地点、按 faction/rank_keyword 查任务）、`sc_best_prices`（按货物或 terminal 查价）、`sc_query_relations`（关系边/反查）。旧细粒度工具仅在 `SC_MCP_TOOLS=full` 调试模式可用，不要建议用户手拼 DAG。

- 跨领域问题可补调关联工具（如 `sc_best_prices`）并查阅 [TIPS.md](TIPS.md)，拼齐证据再成文。
- 以本地证据为事实锚点，结合 SC 机制与用户上下文展开成可执行方案（勿机械复读草稿）；7 类场景模板见 [`docs/answer_templates.md`](docs/answer_templates.md)。
- 实体名一律用 Layer 1 的 `canonical_name`；外校搜索词优先取告警里的英文 `search_term`，外搜 query 必须含 `星际公民` / `Star Citizen` / `SC`。
- 用户分享的站点立即追加到 [SOURCES.md](SOURCES.md)；`leave_open` 交互站摘要后把页面留给用户。
- **改装**：社区优先 [Erkul Browse](https://erkul.games/browse)，Reddit 只采最新帖；先基于本地船参 + 通用配装思路成文，再问是否打开。
- 公共资产（`SOURCES.md`、`community_guides.json`、`data/sc_knowledge.sqlite`）可随 Release 分发；`TIPS.md` 与 `user_aliases.json`（个人俗称）仅本机（`.gitignore`），不写入公共库，运行时按 `mtime` 热加载。有终端能力时用 `sc-search remember alias|tip` 写入，纯对话宿主可开 `SC_MCP_ENABLE_REMEMBER=1` 或 `SC_MCP_TOOLS=memory` 启用 `sc_remember`。
- `SC_MCP_TOOLS=full`（或 `--tools=full`）启动调试 17 工具；默认保持 5 工具正交面，不要建议用户手拼 DAG。
- 开发说明（非运行时真相源）：[ORCHESTRATION.md](ORCHESTRATION.md)、[`docs/state_machine_orchestration_design.md`](docs/state_machine_orchestration_design.md)。机器可读剧本：[`go/internal/router/intent_tools.json`](go/internal/router/intent_tools.json)。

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
5. 收尾：请用户 **重载 MCP / 新开对话**；刷新数据再说「同步数据」（包内二进制跑 `sync_all`，不必装 Go）。

### B. 源码开发树（完整路径）

1. **检查 Go**：`go version`；若无 Go，优先引导去 [GitHub Releases](https://github.com/NGU-forever/archangel-mcp/releases) 下对应平台 zip；仅开发才需 Go 1.22+。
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

### MCP 运行时（Go）

```bash
cd go && go build -o sc-search ./cmd/sc-search   # 开发
./scripts/setup_mcp.sh && ./scripts/run_mcp.sh   # Release / 已有二进制
```

运行时只需 `command` + `args=mcp` + `SC_SEARCH_DB`（绝对路径）。打包：`./scripts/package_release.sh`；`v*` tag 触发 [`.github/workflows/release.yml`](.github/workflows/release.yml)。Ingest：`./scripts/sync_all.sh`。详见 [`go/README.md`](go/README.md)。
