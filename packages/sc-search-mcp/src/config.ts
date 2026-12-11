/** Cross-platform global config anchor (contract D), read/write with no deps. */

import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

export interface UserConfig {
  bin_path?: string;
  db_path?: string;
  tips_path?: string;
  user_aliases_path?: string;
  updated_at?: string;
}

/** Every launcher diagnostic goes to stderr; stdout belongs to MCP frames. */
export function stderrLog(message: string): void {
  process.stderr.write(`${message}\n`);
}

export function configPath(): string {
  const override = (process.env.SC_SEARCH_CONFIG ?? "").trim();
  if (override) return expandHome(override);
  if (process.platform === "win32") {
    const appData = (process.env.APPDATA ?? "").trim();
    if (appData) return path.join(appData, "sc-search", "config.json");
    return path.join(os.homedir(), "AppData", "Roaming", "sc-search", "config.json");
  }
  const xdg = (process.env.XDG_CONFIG_HOME ?? "").trim();
  if (xdg) return path.join(xdg, "sc-search", "config.json");
  return path.join(os.homedir(), ".config", "sc-search", "config.json");
}

export function readUserConfig(): UserConfig | null {
  const pathname = configPath();
  try {
    const raw = fs.readFileSync(pathname, "utf8");
    const parsed = JSON.parse(raw) as unknown;
    if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
      stderrLog(`sc-search-mcp: ignoring malformed config (not an object): ${pathname}`);
      return null;
    }
    const cfg = parsed as UserConfig;
    return {
      ...cfg,
      bin_path: expandOptional(cfg.bin_path),
      db_path: expandOptional(cfg.db_path),
      tips_path: expandOptional(cfg.tips_path),
      user_aliases_path: expandOptional(cfg.user_aliases_path),
    };
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code !== "ENOENT") {
      stderrLog(`sc-search-mcp: cannot read config ${pathname}: ${(error as Error).message}`);
    }
    return null;
  }
}

export function writeUserConfig(cfg: UserConfig): void {
  const pathname = configPath();
  fs.mkdirSync(path.dirname(pathname), { recursive: true, mode: 0o755 });
  const payload: UserConfig = { ...cfg, updated_at: new Date().toISOString() };
  const tmp = path.join(path.dirname(pathname), `.config-${process.pid}.tmp`);
  fs.writeFileSync(tmp, `${JSON.stringify(payload, null, 2)}\n`, { mode: 0o644 });
  fs.renameSync(tmp, pathname);
}

/** updateUserConfig merges a successful bootstrap into the global anchor. */
export function updateUserConfig(patch: UserConfig): void {
  const current = readUserConfig() ?? {};
  try {
    writeUserConfig({ ...current, ...patch });
  } catch (error) {
    stderrLog(`sc-search-mcp: warning: cannot update ${configPath()}: ${(error as Error).message}`);
  }
}

/** resolveDBFromBin follows the Release layout <root>/go/sc-search + <root>/data/*.sqlite. */
export function resolveDBFromBin(binPath: string): string | null {
  const binDir = path.dirname(binPath);
  const candidates = [
    path.join(binDir, "data", "sc_knowledge.sqlite"),
    path.join(binDir, "..", "data", "sc_knowledge.sqlite"),
    path.join(binDir, "sc_knowledge.sqlite"),
  ];
  for (const candidate of candidates) {
    if (fileExists(candidate)) return path.resolve(candidate);
  }
  return null;
}

export function fileExists(pathname: string): boolean {
  try {
    return fs.statSync(pathname).isFile();
  } catch {
    return false;
  }
}

export function isExecutable(pathname: string): boolean {
  if (!fileExists(pathname)) return false;
  if (process.platform === "win32") return true;
  try {
    fs.accessSync(pathname, fs.constants.X_OK);
    return true;
  } catch {
    return false;
  }
}

export function packageVersion(): string {
  const here = path.dirname(fileURLToPath(import.meta.url));
  for (const candidate of [path.join(here, "..", "package.json"), path.join(here, "..", "..", "package.json")]) {
    try {
      const pkg = JSON.parse(fs.readFileSync(candidate, "utf8")) as { version?: unknown };
      if (typeof pkg.version === "string" && pkg.version.trim()) return pkg.version.trim();
    } catch {
      // keep looking
    }
  }
  return "0.1.6";
}

export function expandHome(value: string): string {
  if (value === "~") return os.homedir();
  if (value.startsWith("~/") || value.startsWith("~\\")) return path.join(os.homedir(), value.slice(2));
  return value;
}

function expandOptional(value: unknown): string | undefined {
  if (typeof value !== "string" || !value.trim()) return undefined;
  return expandHome(value.trim());
}
