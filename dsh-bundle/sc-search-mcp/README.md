# sc-search · DeepSeek Harness 插件

配置型 bundle：插入一行 `@deepseek-ai/dsh-mcp-client`，用 stdio 启动本机的 `sc-search`，
向 Agent 开放完整的 **MCP 三能力**（6 个正交只读工具 `mcp__sc-search__<tool>` + 只读 Resources + 5 个玩家工作流 Prompts）。自身不含任何 JavaScript，也不含二进制。

> 版本号跟随主项目的 release tag（当前 **v1.1.0**），不单独排版本。

## 前置条件

bundle 只是「接线」，被接的 MCP 服务要先在机器上存在：

1. **`sc-search` 可执行文件**：从 [Releases](https://github.com/NGU-forever/archangel-mcp/releases/latest) 解压、从仓库构建（`cd go && go build -o sc-search ./cmd/sc-search`），或用 `SC_SEARCH_BIN` 指向它。
2. **知识库快照** `<root>/data/sc_knowledge.sqlite`：Release 包已自带全量快照，后续可用 `sc-search update --all` 一键从 GitHub Releases 拉取更新（免 Token）。

二进制按以下顺序自动定位快照：`SC_SEARCH_DB` → Release 相邻目录 → 全局 `~/.config/sc-search/config.json` 的 `db_path`。标准 Release 布局：

```text
SC_Search/
├── go/sc-search
└── data/sc_knowledge.sqlite
```

无需手配路径。在解压目录执行一次 `./go/sc-search install`，会写全局配置并在 `~/.local/bin/sc-search` 注册用户级入口；把该目录放进 `PATH` 后，默认的 `command: sc-search` 即可解析。`./go/sc-search doctor` 可自检五项环境。

> 不想管理二进制/`PATH` 的客户端也可改用 `npx -y sc-search-mcp`，见 [`packages/sc-search-mcp`](../../packages/sc-search-mcp/README.md)。

## 配置

两个环境变量均可选，从 Harness 进程环境读取：

| 变量 | 默认值 | 作用 |
| :--- | :--- | :--- |
| `SC_SEARCH_BIN` | `sc-search` | 二进制的绝对路径，优先于 `PATH` 查找 |
| `SC_SEARCH_DB` | 依次回退到 config / Release 目录 | 快照的绝对路径 |

MCP 客户端启动子进程前会清掉 `DSH_*` 以及匹配 `/KEY|PASSWORD|SECRET|TOKEN/i` 的环境变量，这两个变量会原样传递。

`failOnStartupError` 为 `false`：二进制或快照缺失时插件仍会启用，只是不出现工具；补齐前置条件后重启会话即可。

## 行为与限制

- **纯本地只读**：默认暴露 6 个正交只读工具（`sc_mechanics` / `sc_entity_facts` / `sc_filter_entities` / `sc_best_prices` / `sc_query_relations` / `sc_operator`）+ 原生 Resources（`sc://meta/status`、`sc://mechanics/{topic}`、`sc://patch-notes/latest`、`sc://memory/*`）+ 5 个 Prompts（配装/挖矿/买船/跑商/版本速览），查询不发起任何网络请求。
- **数据更新与插件解耦**：执行 `sc-search update --all` 或同步脚本后运行中的 MCP 服务端会自动无缝热切换新库（无需重装插件或重启客户端），也不会覆盖本机 `~/.config/sc-search/` 私有记忆。
- **卸载不回收**：移除插件不会删除二进制和快照，它们都在插件之外。
- **服务名固定为 `sc-search`**：另一个 MCP 条目用同一个名字会加载失败，启用本插件前请先去掉 `.mcp.json` 里重复的 `sc-search` 条目。
