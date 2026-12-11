/**
 * Release downloader, SHA256 verifier, unzip cache and runtime bootstrap.
 * Zero third-party runtime dependencies; all progress goes to stderr.
 */

import { createHash } from "node:crypto";
import fs from "node:fs";
import fsp from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { Readable, Transform } from "node:stream";
import { pipeline } from "node:stream/promises";
import { inflateRawSync } from "node:zlib";

import {
  fileExists,
  isExecutable,
  packageVersion,
  readUserConfig,
  resolveDBFromBin,
  stderrLog,
  updateUserConfig,
} from "./config.js";
import { assetName, detectPlatform, type PlatformInfo } from "./platform.js";

export interface Runtime {
  binPath: string;
  dbPath: string;
  version: string;
  source: "env" | "config" | "cache" | "download";
}

export interface EnsureOptions {
  version?: string;
  platform?: PlatformInfo;
  releaseBase?: string;
  cacheDir?: string;
}

interface ReadyMarker {
  version: string;
  binPath: string;
  dbPath: string;
}

const defaultReleaseRepo = "https://github.com/NGU-forever/archangel-mcp/releases/download";

/** ensureRuntime resolves an executable + DB without ever writing stdout. */
export async function ensureRuntime(options: EnsureOptions = {}): Promise<Runtime> {
  const version = (options.version ?? packageVersion()).trim();
  const explicitDB = (process.env.SC_SEARCH_DB ?? "").trim();
  const envBin = (process.env.SC_SEARCH_BIN ?? "").trim();
  if (envBin) {
    const resolved = path.resolve(expandHome(envBin));
    if (!isExecutable(resolved)) {
      throw new Error(`SC_SEARCH_BIN is not executable: ${resolved}`);
    }
    const db = explicitDB || resolveDBFromBin(resolved);
    if (!db) throw new Error(`SC_SEARCH_BIN set but no database found; set SC_SEARCH_DB`);
    return finish({ binPath: resolved, dbPath: path.resolve(db), version, source: "env" }, explicitDB);
  }

  const cfg = readUserConfig();
  if (cfg?.bin_path && cfg.db_path && isExecutable(cfg.bin_path) && fileExists(cfg.db_path)) {
    return finish(
      { binPath: cfg.bin_path, dbPath: cfg.db_path, version, source: "config" },
      explicitDB,
    );
  }
  if (cfg?.bin_path && isExecutable(cfg.bin_path)) {
    const db = resolveDBFromBin(cfg.bin_path);
    if (db) return finish({ binPath: cfg.bin_path, dbPath: db, version, source: "config" }, explicitDB);
  }

  const platform = options.platform ?? detectPlatform();
  const dir = versionDirectory(version, options.cacheDir);
  const cached = readReady(dir, version);
  if (cached) return finish({ ...cached, source: "cache" }, explicitDB);

  fs.mkdirSync(dir, { recursive: true, mode: 0o755 });
  return withFileLock(path.join(dir, ".install.lock"), async () => {
    const again = readReady(dir, version);
    if (again) return finish({ ...again, source: "cache" }, explicitDB);
    const runtime = await downloadAndInstall(dir, version, platform, options.releaseBase);
    return finish(runtime, explicitDB);
  });
}

async function downloadAndInstall(
  dir: string,
  version: string,
  platform: PlatformInfo,
  releaseBase?: string,
): Promise<Runtime> {
  const base = resolveReleaseBase(releaseBase, version, platform.tag);
  const asset = assetName(version, platform.tag);
  const work = fs.mkdtempSync(path.join(dir, ".download-"));
  try {
    const sumsURL = `${base}/SHA256SUMS.txt`;
    stderrLog(`sc-search-mcp: fetching ${sumsURL}`);
    const sums = parseSums(await fetchText(sumsURL));
    const expected = sums.get(asset);
    if (!expected) throw new Error(`SHA256SUMS.txt has no entry for ${asset}`);
    const archivePath = path.join(work, asset);
    await downloadFile(`${base}/${asset}`, archivePath);
    const actual = await sha256File(archivePath);
    if (actual.toLowerCase() !== expected.toLowerCase()) {
      throw new Error(`SHA256 mismatch for ${asset}: expected ${expected}, got ${actual}`);
    }
    stderrLog(`sc-search-mcp: SHA256 verified ${asset}`);
    const extractDir = path.join(work, "extract");
    fs.mkdirSync(extractDir, { recursive: true });
    extractZip(await fsp.readFile(archivePath), extractDir);
    const bin = findFile(extractDir, platform.binaryName);
    const db = findFile(extractDir, "sc_knowledge.sqlite");
    if (!bin) throw new Error(`archive ${asset} does not contain ${platform.binaryName}`);
    if (!db) throw new Error(`archive ${asset} does not contain data/sc_knowledge.sqlite`);
    const runtimeDir = path.join(dir, "runtime");
    await fsp.rm(runtimeDir, { recursive: true, force: true });
    await fsp.rename(extractDir, runtimeDir);
    const binPath = path.join(runtimeDir, path.relative(extractDir, bin));
    const dbPath = path.join(runtimeDir, path.relative(extractDir, db));
    if (process.platform !== "win32") fs.chmodSync(binPath, 0o755);
    writeReady(dir, { version, binPath, dbPath });
    updateUserConfig({ bin_path: binPath, db_path: dbPath });
    stderrLog(`sc-search-mcp: runtime ready at ${binPath}`);
    return { binPath, dbPath, version, source: "download" };
  } finally {
    await fsp.rm(work, { recursive: true, force: true });
  }
}

function finish(runtime: Omit<Runtime, "source"> & { source: Runtime["source"] }, explicitDB: string): Runtime {
  if (!explicitDB) return runtime;
  const dbPath = path.resolve(expandHome(explicitDB));
  if (!fileExists(dbPath)) throw new Error(`SC_SEARCH_DB does not exist: ${dbPath}`);
  return { ...runtime, dbPath };
}

/** versionDirectory returns <cache>/sc-search/v<version>/. */
export function versionDirectory(version: string, cacheOverride?: string): string {
  const root = cacheOverride ? expandHome(cacheOverride) : defaultCacheRoot();
  return path.join(root, "sc-search", `v${version}`);
}

export function defaultCacheRoot(): string {
  const override = (process.env.SC_SEARCH_CACHE_DIR ?? "").trim();
  if (override) return expandHome(override);
  if (process.platform === "win32") {
    const local = (process.env.LOCALAPPDATA ?? "").trim();
    return local || path.join(os.homedir(), "AppData", "Local");
  }
  if (process.platform === "darwin") return path.join(os.homedir(), "Library", "Caches");
  const xdg = (process.env.XDG_CACHE_HOME ?? "").trim();
  return xdg || path.join(os.homedir(), ".cache");
}

export function resolveReleaseBase(override: string | undefined, version: string, tag: string): string {
  const base =
    (override ?? process.env.SC_SEARCH_RELEASE_BASE ?? `${defaultReleaseRepo}/v${version}`).trim() ||
    `${defaultReleaseRepo}/v${version}`;
  return base
    .replaceAll("{version}", version)
    .replaceAll("{label}", tag)
    .replace(/\/+$/, "");
}

export function parseSums(text: string): Map<string, string> {
  const out = new Map<string, string>();
  for (const line of text.split(/\r?\n/)) {
    const match = /^([0-9a-fA-F]{64})\s+\*?(.+?)\s*$/.exec(line.trim());
    if (match?.[1] && match[2]) out.set(path.basename(match[2]), match[1].toLowerCase());
  }
  return out;
}

export async function sha256File(pathname: string): Promise<string> {
  const hash = createHash("sha256");
  for await (const chunk of fs.createReadStream(pathname)) hash.update(chunk as Buffer);
  return hash.digest("hex");
}

export async function fetchText(url: string): Promise<string> {
  const response = await fetch(url, { signal: AbortSignal.timeout(120_000), redirect: "follow" });
  if (!response.ok) throw new Error(`GET ${url} -> HTTP ${response.status}`);
  return await response.text();
}

export async function downloadFile(url: string, destination: string): Promise<void> {
  stderrLog(`sc-search-mcp: downloading ${url}`);
  const response = await fetch(url, { signal: AbortSignal.timeout(180_000), redirect: "follow" });
  if (!response.ok) throw new Error(`GET ${url} -> HTTP ${response.status}`);
  if (!response.body) throw new Error(`GET ${url} returned an empty body`);
  const total = Number(response.headers.get("content-length") ?? 0);
  let received = 0;
  let nextMark = 25;
  const meter = new Transform({
    transform(chunk: Buffer, _encoding, callback) {
      received += chunk.length;
      const percent = total > 0 ? Math.floor((received / total) * 100) : 0;
      if (percent >= nextMark && nextMark <= 100) {
        stderrLog(`sc-search-mcp: download ${percent}% (${received}/${total} bytes)`);
        nextMark += 25;
      }
      callback(null, chunk);
    },
  });
  await pipeline(
    Readable.fromWeb(response.body as import("node:stream/web").ReadableStream),
    meter,
    fs.createWriteStream(destination),
  );
  stderrLog(`sc-search-mcp: downloaded ${received} bytes`);
}

async function withFileLock<T>(lockPath: string, work: () => Promise<T>): Promise<T> {
  await acquireLock(lockPath);
  try {
    return await work();
  } finally {
    try {
      fs.unlinkSync(lockPath);
    } catch {
      // already released
    }
  }
}

async function acquireLock(lockPath: string): Promise<void> {
  const deadline = Date.now() + 120_000;
  for (;;) {
    try {
      const fd = fs.openSync(lockPath, "wx");
      fs.writeFileSync(fd, `${process.pid}\n${new Date().toISOString()}\n`);
      fs.closeSync(fd);
      return;
    } catch (error) {
      if ((error as NodeJS.ErrnoException).code !== "EEXIST") throw error;
      if (lockIsStale(lockPath)) {
        try {
          fs.unlinkSync(lockPath);
        } catch {
          // another process won the race
        }
        continue;
      }
      if (Date.now() > deadline) {
        throw new Error(`timeout waiting for download lock ${lockPath}`);
      }
      await sleep(120);
    }
  }
}

function lockIsStale(lockPath: string): boolean {
  try {
    const stat = fs.statSync(lockPath);
    if (Date.now() - stat.mtimeMs > 10 * 60_000) return true;
    const pid = Number.parseInt(fs.readFileSync(lockPath, "utf8").split(/\r?\n/)[0] ?? "", 10);
    if (!Number.isFinite(pid) || pid <= 0) return false;
    try {
      process.kill(pid, 0);
      return false;
    } catch (error) {
      return (error as NodeJS.ErrnoException).code === "ESRCH";
    }
  } catch {
    return false;
  }
}

function readReady(dir: string, version: string): Runtime | null {
  try {
    const marker = JSON.parse(fs.readFileSync(path.join(dir, "ready.json"), "utf8")) as ReadyMarker;
    if (marker.version !== version) return null;
    if (!isExecutable(marker.binPath) || !fileExists(marker.dbPath)) return null;
    return { binPath: marker.binPath, dbPath: marker.dbPath, version, source: "cache" };
  } catch {
    return null;
  }
}

function writeReady(dir: string, marker: ReadyMarker): void {
  const target = path.join(dir, "ready.json");
  const tmp = path.join(dir, `.ready-${process.pid}.tmp`);
  fs.writeFileSync(tmp, `${JSON.stringify(marker, null, 2)}\n`, { mode: 0o644 });
  fs.renameSync(tmp, target);
}

function findFile(root: string, basename: string): string | null {
  const direct = path.join(root, "go", basename);
  if (fileExists(direct)) return direct;
  const stack = [root];
  while (stack.length > 0) {
    const current = stack.pop() as string;
    let entries: fs.Dirent[];
    try {
      entries = fs.readdirSync(current, { withFileTypes: true });
    } catch {
      continue;
    }
    for (const entry of entries) {
      const full = path.join(current, entry.name);
      if (entry.isDirectory()) stack.push(full);
      else if (entry.name === basename) return full;
    }
  }
  return null;
}

/** extractZip is a minimal ZIP reader for store/deflate entries (no deps). */
export function extractZip(buffer: Buffer, destination: string): void {
  const eocd = findEndOfCentralDirectory(buffer);
  const count = buffer.readUInt16LE(eocd + 10);
  const centralOffset = buffer.readUInt32LE(eocd + 16);
  if (count === 0xffff || centralOffset === 0xffffffff) throw new Error("ZIP64 archives are not supported");
  let cursor = centralOffset;
  for (let index = 0; index < count; index += 1) {
    if (buffer.readUInt32LE(cursor) !== 0x02014b50) throw new Error("invalid ZIP central directory");
    const method = buffer.readUInt16LE(cursor + 10);
    const compressedSize = buffer.readUInt32LE(cursor + 20);
    const uncompressedSize = buffer.readUInt32LE(cursor + 24);
    const nameLength = buffer.readUInt16LE(cursor + 28);
    const extraLength = buffer.readUInt16LE(cursor + 30);
    const commentLength = buffer.readUInt16LE(cursor + 32);
    const localOffset = buffer.readUInt32LE(cursor + 42);
    const name = buffer.subarray(cursor + 46, cursor + 46 + nameLength).toString("utf8");
    cursor += 46 + nameLength + extraLength + commentLength;
    if (compressedSize === 0xffffffff || uncompressedSize === 0xffffffff) {
      throw new Error("ZIP64 entries are not supported");
    }
    const target = safeJoin(destination, name);
    if (name.endsWith("/")) {
      fs.mkdirSync(target, { recursive: true });
      continue;
    }
    if (buffer.readUInt32LE(localOffset) !== 0x04034b50) throw new Error("invalid ZIP local header");
    const localName = buffer.readUInt16LE(localOffset + 26);
    const localExtra = buffer.readUInt16LE(localOffset + 28);
    const dataStart = localOffset + 30 + localName + localExtra;
    const data = buffer.subarray(dataStart, dataStart + compressedSize);
    const content = method === 0 ? data : method === 8 ? inflateRawSync(data) : null;
    if (!content) throw new Error(`unsupported ZIP compression method ${method}`);
    if (uncompressedSize > 0 && content.length !== uncompressedSize) {
      throw new Error(`ZIP entry size mismatch for ${name}`);
    }
    fs.mkdirSync(path.dirname(target), { recursive: true });
    fs.writeFileSync(target, content, { mode: path.basename(target).startsWith("sc-search") ? 0o755 : 0o644 });
  }
}

function findEndOfCentralDirectory(buffer: Buffer): number {
  const minimum = Math.max(0, buffer.length - 65_557);
  for (let index = buffer.length - 22; index >= minimum; index -= 1) {
    if (buffer.readUInt32LE(index) === 0x06054b50) return index;
  }
  throw new Error("not a ZIP archive (end of central directory not found)");
}

function safeJoin(root: string, name: string): string {
  const normalized = name.replaceAll("\\", "/");
  if (normalized.startsWith("/") || /^[A-Za-z]:/.test(normalized)) throw new Error(`unsafe ZIP path: ${name}`);
  const parts = normalized.split("/").filter(Boolean);
  if (parts.some((part) => part === ".." || part === ".")) throw new Error(`unsafe ZIP path: ${name}`);
  const target = path.resolve(root, ...parts);
  const rootWithSeparator = path.resolve(root) + path.sep;
  if (target !== path.resolve(root) && !target.startsWith(rootWithSeparator)) {
    throw new Error(`ZIP entry escapes destination: ${name}`);
  }
  return target;
}

function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

export function expandHome(value: string): string {
  if (value === "~") return os.homedir();
  if (value.startsWith("~/") || value.startsWith("~\\")) return path.join(os.homedir(), value.slice(2));
  return value;
}
