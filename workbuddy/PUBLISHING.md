# 发布 SC Search 到 WorkBuddy 插件市场

面向维护者。玩家侧：Plugins → **+** → 输入本市场地址 → 安装 `星际公民资料检索`。

## 与 DSH bundle 的关系

同仓库、同 `gh-pages` 分支托管，但**格式不通用**：

| 客户端 | 索引文件 | 插件格式 |
|---|---|---|
| DSH | `dsh-bundle/index.json` | npm 包 + `cordis.patch.yml` |
| WorkBuddy | `dsh-bundle/workbuddy/{,.codebuddy-plugin/}marketplace.json` | `plugin.json` + `mcp.json` |

两者都随 `git subtree push --prefix dsh-bundle origin gh-pages` 一起上线，无需单独推送。

## 安装前提（重要）

WorkBuddy 插件只负责「接线」，不携带运行时。用户机器必须已有：

1. `sc-search` 命令在 `PATH`（从 [Releases](https://github.com/NGU-forever/archangel-mcp/releases) 下载，或 `cd go && go build -o sc-search ./cmd/sc-search`）；
2. `data/sc_knowledge.sqlite` 快照（`./scripts/sync_all.sh`，release 包内已预置）。

安装后在连接表单填 `SC_SEARCH_DB` 绝对路径。留空时二进制按契约 D 自动探测
（Release 相邻目录 → `~/.config/sc-search/config.json`）。建议先在解压目录执行
`./go/sc-search install` 写好全局配置与用户级入口，再运行 `./go/sc-search doctor` 体检。
本机若已用 `.mcp.json` / `~/.workbuddy/mcp.json` 配过 `sc-search`，先移除，避免服务名冲突。

## 两类安装入口

- **本机已注册**（当前状态）：插件在 `~/.workbuddy/plugins/marketplaces/workbuddy-plugins-local/sc-search`，
  已在本地市场清单中，可在 Plugins 页直接看到。
- **第三方市场**：把本目录托管到 HTTPS 地址后，对方在 Plugins → **+** 填市场地址。
  这是社区分发路径；官方内置市场需要另行申请上架审核。

## 托管要求

- `https://`，返回 2xx，**无重定向**；
- 保留 `marketplace.json`、`.codebuddy-plugin/marketplace.json`、`plugins/sc-search/` 的相对关系；
- 推送：`git subtree push --prefix dsh-bundle origin gh-pages`，线上地址为
  `https://ngu-forever.github.io/archangel-mcp/workbuddy/`。

## 迭代

改 `dsh-bundle/workbuddy/plugins/sc-search/` 下的内容后，同步更新两处 `version`（marketplace.json 与插件的 plugin.json），
再推送 gh-pages。WorkBuddy 按版本号判断更新；只改内容不升版本不会触发更新。

## 待实测

WorkBuddy 文档只写「输入插件市场的地址」，未明确是填市场根 URL 还是 `marketplace.json` 直链。
本目录两种清单位置都放了，首次在非本机环境验证时，两种地址各试一次，确定后删掉另一种。
