# 星际公民资料检索 · Star Citizen Knowledge Search

WorkBuddy 插件：通过 stdio MCP 接入本机《星际公民》资料库。`sc_ask` 一句话问答，另有飞船、商品、任务、蓝图、地点、价格、关系反查（`sc_query_relations`）、多条件筛选（`sc_filter_entities`）与蓝图全链（`sc_blueprint_chain`）等查询工具。**只读本机 SQLite，不联网，不附带任何数据。**

## 组件

- **连接器** `sc-search`：本地进程（`sc-search mcp`），无网络请求。
- **技能** `sc-search-guide`：事实题先查库、严事实宽方案的回答口径。

## 前置条件

插件只负责「接线」，被接的 MCP 服务和数据库要先在机器上存在：

1. **`sc-search` 可执行文件**：从 [GitHub Releases](https://github.com/NGU-forever/archangel-mcp/releases) 下载对应平台包，或从源码构建（`cd go && go build -o sc-search ./cmd/sc-search`）。并放到 `PATH`（插件启动命令固定为 `sc-search`，不支持用环境变量指定二进制路径）。
2. **知识库快照** `data/sc_knowledge.sqlite`：由仓库的同步脚本生成（`./scripts/sync_all.sh`），release 包内已预置一份。

## 连接配置

安装插件后在连接表单填写：

| 字段 | 值 |
|---|---|
| 知识库快照路径 | 本机 `sc_knowledge.sqlite` 的绝对路径 |

留空时 `sc-search` 会按自身目录自动探测（release 布局 `go/sc-search` + `data/sc_knowledge.sqlite` 可直接工作）。

## 行为与限制

- **只读**：所有工具只打开 SQLite 文件，不写入，也不发起网络请求。
- **双轨入参 + 紧凑载荷**：`sc_ask` 支持 `entities` / `intent` / `constraints`，默认返回 Markdown Fact-Sheet；`format="json"` 保留旧结构，`verification_ok=true` 时不输出审计告警。
- **数据更新不是插件更新**：重跑同步脚本后需重连或重启会话；回答会带快照对应的游戏版本。
- **同名冲突**：本机若已用 `.mcp.json` 或 `~/.workbuddy/mcp.json` 配过 `sc-search`，先移除那些条目，否则服务名冲突会导致加载失败。
- **快照时效**：数据不是实时 Live 值，价格/版本类问题以游戏内当前版本为准。
- 源码与许可：<https://github.com/NGU-forever/archangel-mcp>
