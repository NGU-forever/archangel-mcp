# sc-search · DeepSeek Harness 插件

配置型 bundle：插入一行 `@deepseek-ai/dsh-mcp-client`，用 stdio 启动本机的 `sc-search`，
把工具注册为 `mcp__sc-search__<tool>`。自身不含任何 JavaScript，也不含二进制。

> 版本号跟随主项目的 release tag（当前 **v0.1.5**），不单独排版本。

## 前置条件

bundle 只是「接线」，被接的 MCP 服务要先在机器上存在：

1. **`sc-search` 可执行文件**。从仓库构建（`cd go && go build -o sc-search ./cmd/sc-search`）、
   解压 release 包，或用 `SC_SEARCH_BIN` 指向它。
2. **知识库快照** `<root>/data/sc_knowledge.sqlite`，由仓库的同步脚本生成
   （`./scripts/sync_all.sh`，或单源 `./go/sc-search ingest sync <source>`）。

二进制会按契约 D 找快照：`SC_SEARCH_DB` → Release 相邻目录 → 全局
`~/.config/sc-search/config.json` 的 `db_path`。所以 release 布局

```
SC_Search/
├── go/sc-search
└── data/sc_knowledge.sqlite
```

不需要任何配置。在解压目录执行一次 `./go/sc-search install`，会写全局配置并在
`~/.local/bin/sc-search` 注册用户级入口；把该目录放进 `PATH` 后，默认的
`command: sc-search` 就能解析到。`./go/sc-search doctor` 可自检五项环境。

> 不想管理二进制/`PATH` 的客户端也可改用 `npx -y sc-search-mcp`，
> 见 [`packages/sc-search-mcp`](../../packages/sc-search-mcp/README.md)。

## 配置

两个环境变量都可选，从 Harness 进程环境读取：

| 变量 | 默认值 | 作用 |
|---|---|---|
| `SC_SEARCH_BIN` | `sc-search` | 二进制的绝对路径，优先于 `PATH` 查找 |
| `SC_SEARCH_DB` | 依次回退到 config/Release 目录 | 快照的绝对路径 |

MCP 客户端启动子进程前会清掉 `DSH_*` 以及匹配 `/KEY|PASSWORD|SECRET|TOKEN/i` 的环境变量，
这两个变量会原样传递。

`failOnStartupError` 为 `false`：二进制或快照缺失时插件仍会启用，只是不出现工具；
补齐前置条件后重启会话即可。

## 行为与限制

- **只读**：所有工具只打开 SQLite 文件，不写入，也不发起任何网络请求。
- **默认紧凑 Markdown**：`sc_ask` 默认返回 Markdown Fact-Sheet（`format="json"` 可切回旧结构），并支持 `entities` / `intent` / `constraints` 双轨入参；`verification_ok=true` 时不输出审计告警。
- **数据更新不是插件版本更新**：跑完同步脚本要重连或重启会话，回答里会带快照对应的游戏版本。
- **卸载不回收**：移除插件不会删除二进制和快照，它们都在插件之外。
- **服务名固定为 `sc-search`**：另一个 MCP 条目用同一个名字会加载失败，
  启用本插件前先去掉 `.mcp.json` 里重复的 `sc-search` 条目。
