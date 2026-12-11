# 发布 SC Search 插件源

面向维护者。玩家侧只需要「Plugins → Discover → Add index source」。

**已上线**：索引源 `https://ngu-forever.github.io/archangel-mcp/index.json`，
由 `gh-pages` 分支提供；仓库规范地址为 `https://github.com/NGU-forever/archangel-mcp`
（旧名 `SC_Search` 会 301 到新地址，`origin` 已改指新仓库）。

## 为什么是 git 源

插件市场的一条版本记录只有两种来源：npm 包，或 **Git 仓库 + 40 位 commit + 目录**。
本仓库选后者：不用发 npm，数据与二进制的更新也不用跟着改包名。

索引本身是一个静态 JSON（[index.json](index.json)），跟 `icons/` 放在一起托管即可。

## 版本号策略

插件版本**跟着主项目的 release tag 走**：`make-index.sh` 用 `git describe --tags --abbrev=0`
取最近标签（去掉 `v`），所以 `v0.1.3` 发布后索引里的版本就是 `0.1.3`；
`package.json` 的 `version` 需要同步手改，两者不一致时脚本会打警告。
这样发新 release 只需要重跑一次生成脚本，Discover 里就能看到更高版本。

## 发布步骤

日常发版用一条命令（[scripts/release_dsh_bundle.sh](../scripts/release_dsh_bundle.sh)）：

```sh
git tag v0.1.4 && git push origin v0.1.4   # 先切 release（触发构建）
./scripts/release_dsh_bundle.sh            # 同步版本 → 生成索引 → 推送 → 验证线上
```

它按固定顺序做事：改 `package.json` 版本并提交 → 生成索引（pin 这次提交）→
提交索引 → `push main` → `subtree split` 推到 `gh-pages` → 轮询线上索引直到版本号对得上。
可选参数：`--version X.Y.Z`、`--dry-run`、`--no-push`、`--skip-verify`、`--pages-url`。

手工流程如下（`index.json` 的 `commit` 必须指向**已经包含 `dsh-bundle/` 的那次提交**，
否则安装时找不到目录）：

```sh
git add .gitignore dsh-bundle/sc-search-mcp dsh-bundle/make-index.sh dsh-bundle/icons
git commit -m "feat(dsh): add sc-search MCP bundle and market index generator"

./dsh-bundle/make-index.sh

git add dsh-bundle/index.json
git commit -m "chore(dsh): publish plugin market index"

git push origin main
```

`make-index.sh` 会读取 `package.json` 的 `name`/`version`、`origin` 的远程地址、当前 HEAD，
并同步 `icons/`。

## 托管

把 `index.json` 和 `icons/` 放到同一个可访问前缀下，二选一：

- **GitHub Pages（gh-pages 分支）**：`git subtree push --prefix dsh-bundle origin gh-pages`，
  索引地址即 `https://<user>.github.io/<repo>/index.json`。本仓库已在用：
  每次改完 `dsh-bundle/` 后重跑一次这条命令即可更新线上索引。
- **任意静态托管**：把 `dsh-bundle/` 整目录传上去，注意保持 `index.json` 与 `icons/` 相对关系。

要求：`https://`（`http://` 任何人都能在链路上改索引）、返回 2xx、**不能有重定向**。
图标也可以内联成 `data:` URL（≤32 KiB），但外链更省体积。

## 自测

1. DSH → Plugins → 实验插件 → 打开 **Custom plugin indexes**，此时出现 **Discover** 标签。
2. Discover → **Add index source** → 填索引 URL。
3. 应能看到卡片（标题/图标/分类），点开有版本与安装确认。
4. 装完在 Plugins → Installed 里出现一行，重启会话后 `mcp__sc-search__*` 工具可用。

## 常见失败

| 现象 | 原因 |
|---|---|
| 卡片能看、安装后没有工具 | 目标机器没装 `sc-search`，或快照不存在；见 bundle 的 [README](sc-search-mcp/README.md) |
| 报 `unknown-plugin` / 安装找不到目录 | `commit` 早于 bundle 提交，或 `path` 写错 |
| 报引擎不兼容 | `engines.dsh` 与当前 DSH 版本不符（当前实测 `0.2.2-rc.5`） |
| 索引整个被拒 | JSON 结构不合法，错误里带 JSON 路径 |
| 同名 server 冲突 | 用户同时用 `.mcp.json` 配了 `sc-search`，二者只能留一个 |

## 与 npx 分发的关系

本 bundle 仍是「接线层」，运行时由用户本机提供。v0.2 新增了独立的
[`packages/sc-search-mcp`](../packages/sc-search-mcp/README.md) npm 引导包
（`npx -y sc-search-mcp`）：它自己下载/校验/缓存 Go 二进制与知识库，再以 stdio 托管。
两者定位不同，可并存；同一宿主里不要同时注册两个名为 `sc-search` 的 MCP 服务。
