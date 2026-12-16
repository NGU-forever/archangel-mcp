# 星际公民资料检索 · Star Citizen Knowledge Search

WorkBuddy 插件：通过 stdio MCP 接入本机《星际公民》资料库，默认暴露 6 个正交只读工具：

- `sc_mechanics`：游戏机制因果卡片 + 私有笔记 + 外部专站导航（复杂长链规划先查它）
- `sc_entity_facts`：单实体点查（参数 / 买价 / 店铺 / 英文标准名 / 覆盖度回执）
- `sc_filter_entities`：按属性筛船 / 组件 / 任务 / 蓝图 / 地点
- `sc_best_prices`：商品或终端报价（自动叠加热补丁 + 可选利润测算）
- `sc_query_relations`：关系图谱正反查（蓝图原料 / 任务掉落 / 地点层级树）
- `sc_operator`：确定性重计算（多实体对比 / 跑商路线 `trade_plan` / 蓝图全链 `blueprint_chain`）

**只读本机 SQLite，不联网，不附带任何数据。**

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
- **覆盖度回执（防幻觉）**：工具返回 `meta.coverage`（`complete` / `snapshot_stale` / `partial` / `missing` / `ambiguous_candidates`）；本地查不到的数值会给出英文标准名与外部站点导航，绝不编造。
- **数据更新不是插件更新**：重跑同步脚本后需重连或重启会话；回答会带快照对应的游戏版本。
- **同名冲突**：本机若已用 `.mcp.json` 或 `~/.workbuddy/mcp.json` 配过 `sc-search`，先移除那些条目，否则服务名冲突会导致加载失败。
- **快照时效**：数据不是实时 Live 值，价格/版本类问题以游戏内当前版本为准。
- 源码与许可：<https://github.com/NGU-forever/archangel-mcp>
