# sc-search-mcp

`npx -y sc-search-mcp` 零配置启动器：自动识别平台、从 GitHub Release（或国内镜像）下载
`sc-search` 运行时与知识库、校验 `SHA256SUMS.txt`、缓存解压后通过 **stdio** 托管 Go MCP Server。

玩家不再需要手动下载 zip、配置系统 `PATH` 或填写 SQLite 绝对路径。客户端里只需要：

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

## 更新本地知识库与体检

无需寻找缓存目录，直接透传 `sc-search` 子命令即可操作当前缓存的知识库：

```bash
npx -y sc-search-mcp update --all   # 拉取云端最新全量知识库 (data-latest) + 每日物价热补丁
npx -y sc-search-mcp update         # 仅更新每日 UEX 物价热补丁
npx -y sc-search-mcp doctor         # 五项环境与数据新鲜度体检
```

更新完成后在客户端重载 MCP 即可生效，绝不覆盖 `~/.config/sc-search/` 下的个人黑话与笔记。

## 要求

- Node.js ≥ 18（自带 `fetch`；不需要 Go / Python）。
- 首次启动需要能访问 GitHub Releases；国内网络可配置镜像（见下）。

## 行为

1. **显式环境变量**：`SC_SEARCH_BIN` 指向可执行文件时直接复用；`SC_SEARCH_DB` 可覆盖数据库。
2. **全局配置**：读取 `~/.config/sc-search/config.json`（Windows `%APPDATA%\sc-search\config.json`），
   若 `bin_path` 与 `db_path` 都存在则零下载启动。
3. **缓存**：按版本缓存在 `<cache>/sc-search/v<version>/runtime/`，并发客户端用文件锁防止重复下载。
4. **下载**：拉取 `sc-search-<version>-<platform>.zip` 与 `SHA256SUMS.txt`，
   `node:crypto` 校验失败立即中止，不会安装损坏的运行时。
5. **托管**：`spawn(bin, ["mcp"], {stdio:"inherit"})`，`SIGINT` / `SIGTERM` 透传，
   子进程退出码原样返回。

> **STDIO 零污染**：本包所有下载进度、校验信息、错误诊断只写 `stderr`；
> `stdout` 全部留给 Go MCP Server 的 JSON-RPC 帧。

## 环境变量

| 变量 | 默认值 | 作用 |
| :--- | :--- | :--- |
| `SC_SEARCH_BIN` | 空 | 直接指定已有的 `sc-search` 可执行文件 |
| `SC_SEARCH_DB` | 空 | 覆盖知识库路径（必须存在） |
| `SC_SEARCH_CONFIG` | 平台默认 | 覆盖全局 `config.json` 路径 |
| `SC_SEARCH_CACHE_DIR` | 平台缓存目录 | 下载缓存根目录（仍会追加 `sc-search/v<version>/`） |
| `SC_SEARCH_RELEASE_BASE` | GitHub Releases | 镜像基址，支持 `{version}` / `{label}` 占位符 |

镜像示例：

```bash
export SC_SEARCH_RELEASE_BASE="https://mirror.example.com/sc-search/releases/v{version}"
```

该目录下需同时提供 `SHA256SUMS.txt` 与对应平台 zip。

## 平台标签

| Node `platform/arch` | Release 标签 |
| :--- | :--- |
| `darwin/arm64` | `mac64` |
| `darwin/x64` | `mac-intel` |
| `win32/x64` | `win64` |
| `win32/arm64` | `win-arm64` |
| `linux/x64` | `linux-x64` |
| `linux/arm64` | `linux-arm64` |

## 本地开发

```bash
cd packages/sc-search-mcp
npm install
npm test          # tsc + node:test（本地 Mock HTTP Release Server）
npm run build
node dist/cli.js --help
```

测试覆盖：Mock Release 下载、SHA256 失败阻断、缓存/配置命中跳过下载、
ZIP 解压路径穿越防护，以及 CLI 全流程 `stdout` 零额外字节。

## 排错

- `unsupported platform`：当前 OS/CPU 暂无 Release 包，请改用源码构建或 `SC_SEARCH_BIN`。
- `SHA256 mismatch`：镜像包损坏或被篡改；删除对应缓存版本后重试。
- 下载卡住：删除 `<cache>/sc-search/v<version>/.install.lock`（进程已退出时）后重试。
- 连上后没有任何工具：确认 `stderr` 中的运行时路径可执行，且 `data/sc_knowledge.sqlite` 存在。
