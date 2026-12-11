import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { createHash } from "node:crypto";
import fs from "node:fs";
import http from "node:http";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { deflateRawSync } from "node:zlib";

import { configPath, packageVersion, writeUserConfig } from "../config.js";
import { ensureRuntime, extractZip, parseSums, resolveReleaseBase } from "../downloader.js";
import { assetName, detectPlatform } from "../platform.js";

interface MockFile {
  status?: number;
  body: Buffer | string;
}

interface MockServer {
  url: string;
  requests: string[];
  files: Map<string, MockFile>;
  close: () => Promise<void>;
}

async function startMock(files: Map<string, MockFile>): Promise<MockServer> {
  const requests: string[] = [];
  const server = http.createServer((request, response) => {
    const url = request.url ?? "/";
    requests.push(url);
    const file = files.get(url);
    if (!file) {
      response.writeHead(404).end("not found");
      return;
    }
    response.writeHead(file.status ?? 200, { "content-length": Buffer.byteLength(file.body) });
    response.end(file.body);
  });
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  const address = server.address();
  if (!address || typeof address === "string") throw new Error("mock server address unavailable");
  return {
    url: `http://127.0.0.1:${address.port}`,
    requests,
    files,
    close: () => new Promise<void>((resolve) => server.close(() => resolve())),
  };
}

function sha256(value: Buffer): string {
  return createHash("sha256").update(value).digest("hex");
}

const crcTable = (() => {
  const table = new Uint32Array(256);
  for (let index = 0; index < 256; index += 1) {
    let value = index;
    for (let bit = 0; bit < 8; bit += 1) value = value & 1 ? 0xedb88320 ^ (value >>> 1) : value >>> 1;
    table[index] = value >>> 0;
  }
  return table;
})();

function crc32(buffer: Buffer): number {
  let crc = 0xffffffff;
  for (const byte of buffer) crc = (crcTable[(crc ^ byte) & 0xff] as number) ^ (crc >>> 8);
  return (crc ^ 0xffffffff) >>> 0;
}

interface ZipEntry {
  name: string;
  data: Buffer | string;
  deflate?: boolean;
}

function makeZip(entries: ZipEntry[]): Buffer {
  const locals: Buffer[] = [];
  const centrals: Buffer[] = [];
  let offset = 0;
  for (const entry of entries) {
    const name = Buffer.from(entry.name, "utf8");
    const raw = Buffer.isBuffer(entry.data) ? entry.data : Buffer.from(entry.data);
    const method = entry.deflate ? 8 : 0;
    const data = entry.deflate ? deflateRawSync(raw) : raw;
    const local = Buffer.alloc(30);
    local.writeUInt32LE(0x04034b50, 0);
    local.writeUInt16LE(20, 4);
    local.writeUInt16LE(0x0800, 6);
    local.writeUInt16LE(method, 8);
    local.writeUInt16LE(0, 10);
    local.writeUInt16LE(0x21, 12);
    local.writeUInt32LE(crc32(raw), 14);
    local.writeUInt32LE(data.length, 18);
    local.writeUInt32LE(raw.length, 22);
    local.writeUInt16LE(name.length, 26);
    local.writeUInt16LE(0, 28);
    locals.push(local, name, data);
    const central = Buffer.alloc(46);
    central.writeUInt32LE(0x02014b50, 0);
    central.writeUInt16LE(20, 4);
    central.writeUInt16LE(20, 6);
    central.writeUInt16LE(0x0800, 8);
    central.writeUInt16LE(method, 10);
    central.writeUInt16LE(0, 12);
    central.writeUInt16LE(0x21, 14);
    central.writeUInt32LE(crc32(raw), 16);
    central.writeUInt32LE(data.length, 20);
    central.writeUInt32LE(raw.length, 24);
    central.writeUInt16LE(name.length, 28);
    central.writeUInt32LE(offset, 42);
    centrals.push(central, name);
    offset += local.length + name.length + data.length;
  }
  const centralBuffer = Buffer.concat(centrals);
  const eocd = Buffer.alloc(22);
  eocd.writeUInt32LE(0x06054b50, 0);
  eocd.writeUInt16LE(entries.length, 8);
  eocd.writeUInt16LE(entries.length, 10);
  eocd.writeUInt32LE(centralBuffer.length, 12);
  eocd.writeUInt32LE(offset, 16);
  return Buffer.concat([...locals, centralBuffer, eocd]);
}

function setEnv(values: Record<string, string | undefined>): () => void {
  const saved = new Map<string, string | undefined>();
  for (const [key, value] of Object.entries(values)) {
    saved.set(key, process.env[key]);
    if (value === undefined) delete process.env[key];
    else process.env[key] = value;
  }
  return () => {
    for (const [key, value] of saved) {
      if (value === undefined) delete process.env[key];
      else process.env[key] = value;
    }
  };
}

function runtimeZip(version: string, tag: string, script: string): Buffer {
  return makeZip([
    { name: `sc-search-${version}-${tag}/go/sc-search`, data: script, deflate: false },
    { name: `sc-search-${version}-${tag}/data/sc_knowledge.sqlite`, data: "sqlite-fixture", deflate: true },
  ]);
}

interface ProcessResult {
  status: number | null;
  stdout: string;
  stderr: string;
}

function runProcess(command: string, args: string[], cwd: string): Promise<ProcessResult> {
  return new Promise((resolve, reject) => {
    const child = spawn(command, args, { cwd, env: { ...process.env } });
    let stdout = "";
    let stderr = "";
    child.stdout?.on("data", (chunk: Buffer) => {
      stdout += chunk.toString("utf8");
    });
    child.stderr?.on("data", (chunk: Buffer) => {
      stderr += chunk.toString("utf8");
    });
    const timer = setTimeout(() => {
      child.kill("SIGKILL");
      reject(new Error(`process timed out; stdout=${stdout}; stderr=${stderr}`));
    }, 60_000);
    child.on("error", (error) => {
      clearTimeout(timer);
      reject(error);
    });
    child.on("close", (status) => {
      clearTimeout(timer);
      resolve({ status, stdout, stderr });
    });
  });
}

function baseEnv(root: string, extra: Record<string, string | undefined>): () => void {
  return setEnv({
    SC_SEARCH_CONFIG: path.join(root, "config.json"),
    SC_SEARCH_BIN: "",
    SC_SEARCH_DB: "",
    SC_SEARCH_CACHE_DIR: path.join(root, "cache"),
    SC_SEARCH_RELEASE_BASE: undefined,
    ...extra,
  });
}

test("downloads, verifies SHA256, extracts and then serves from cache/config", async () => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "sc-search-ts-"));
  const platform = detectPlatform("linux", "x64");
  const version = "9.9.9-test";
  const asset = assetName(version, platform.tag);
  const script = "#!/bin/sh\nprintf '%s\\n' '{\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"ok\":true}}'\n";
  const archive = runtimeZip(version, platform.tag, script);
  const files = new Map<string, MockFile>([
    ["/SHA256SUMS.txt", { body: `${sha256(archive)}  ${asset}\n` }],
    [`/${asset}`, { body: archive }],
  ]);
  const server = await startMock(files);
  const restore = baseEnv(root, { SC_SEARCH_RELEASE_BASE: server.url });
  try {
    const runtime = await ensureRuntime({ version, platform });
    assert.equal(runtime.source, "download");
    assert.ok(fs.existsSync(runtime.binPath));
    assert.ok(fs.existsSync(runtime.dbPath));
    assert.equal(server.requests.filter((url) => url === `/${asset}`).length, 1);
    const ready = JSON.parse(fs.readFileSync(path.join(root, "cache", "sc-search", `v${version}`, "ready.json"), "utf8"));
    assert.equal(ready.version, version);

    const second = await ensureRuntime({ version, platform });
    assert.equal(server.requests.filter((url) => url === `/${asset}`).length, 1);
    assert.equal(second.binPath, runtime.binPath);
    assert.ok(second.source === "config" || second.source === "cache");

    fs.rmSync(configPath(), { force: true });
    const third = await ensureRuntime({ version, platform });
    assert.equal(third.source, "cache");
    assert.equal(server.requests.filter((url) => url === `/${asset}`).length, 1);
  } finally {
    restore();
    await server.close();
    fs.rmSync(root, { recursive: true, force: true });
  }
});

test("SHA256 mismatch blocks installation and can be retried", async () => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "sc-search-ts-"));
  const platform = detectPlatform("linux", "x64");
  const version = "9.9.9-bad";
  const asset = assetName(version, platform.tag);
  const archive = runtimeZip(version, platform.tag, "#!/bin/sh\nexit 0\n");
  const files = new Map<string, MockFile>([
    ["/SHA256SUMS.txt", { body: `${"0".repeat(64)}  ${asset}\n` }],
    [`/${asset}`, { body: archive }],
  ]);
  const server = await startMock(files);
  const restore = baseEnv(root, { SC_SEARCH_RELEASE_BASE: server.url });
  try {
    await assert.rejects(ensureRuntime({ version, platform }), /SHA256 mismatch/);
    const readyPath = path.join(root, "cache", "sc-search", `v${version}`, "ready.json");
    assert.equal(fs.existsSync(readyPath), false);

    files.set("/SHA256SUMS.txt", { body: `${sha256(archive)}  ${asset}\n` });
    const runtime = await ensureRuntime({ version, platform });
    assert.equal(runtime.source, "download");
    assert.ok(fs.existsSync(runtime.binPath));
  } finally {
    restore();
    await server.close();
    fs.rmSync(root, { recursive: true, force: true });
  }
});

test("concurrent launchers share one download via the file lock", async () => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "sc-search-ts-"));
  const platform = detectPlatform("linux", "x64");
  const version = "9.9.9-lock";
  const asset = assetName(version, platform.tag);
  const archive = runtimeZip(version, platform.tag, "#!/bin/sh\nexit 0\n");
  const files = new Map<string, MockFile>([
    ["/SHA256SUMS.txt", { body: `${sha256(archive)}  ${asset}\n` }],
    [`/${asset}`, { body: archive }],
  ]);
  const server = await startMock(files);
  const restore = baseEnv(root, { SC_SEARCH_RELEASE_BASE: server.url });
  try {
    const [first, second] = await Promise.all([
      ensureRuntime({ version, platform }),
      ensureRuntime({ version, platform }),
    ]);
    assert.equal(server.requests.filter((url) => url === `/${asset}`).length, 1);
    assert.equal(first.binPath, second.binPath);
  } finally {
    restore();
    await server.close();
    fs.rmSync(root, { recursive: true, force: true });
  }
});

test("explicit SC_SEARCH_BIN wins and config reuse avoids downloads", async () => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "sc-search-ts-"));
  const bin = path.join(root, "bin", "sc-search");
  const db = path.join(root, "data", "sc_knowledge.sqlite");
  fs.mkdirSync(path.dirname(bin), { recursive: true });
  fs.mkdirSync(path.dirname(db), { recursive: true });
  fs.writeFileSync(bin, "#!/bin/sh\n", { mode: 0o755 });
  fs.writeFileSync(db, "sqlite");
  const restore = baseEnv(root, { SC_SEARCH_BIN: bin, SC_SEARCH_DB: db });
  try {
    const runtime = await ensureRuntime({ version: "9.9.9-config" });
    assert.equal(runtime.source, "env");
    assert.equal(runtime.binPath, path.resolve(bin));
    assert.equal(runtime.dbPath, path.resolve(db));

    writeUserConfig({ bin_path: bin, db_path: db });
    delete process.env.SC_SEARCH_BIN;
    delete process.env.SC_SEARCH_DB;
    const fromConfig = await ensureRuntime({ version: "9.9.9-config" });
    assert.equal(fromConfig.source, "config");
    assert.equal(fromConfig.binPath, bin);
    assert.equal(fromConfig.dbPath, db);
  } finally {
    restore();
    fs.rmSync(root, { recursive: true, force: true });
  }
});

test("stdout remains byte-for-byte clean while bootstrapping and spawning", async (t) => {
  if (process.platform === "win32") {
    t.skip("POSIX shell fixture");
    return;
  }
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "sc-search-ts-"));
  const version = packageVersion();
  const platform = detectPlatform();
  const asset = assetName(version, platform.tag);
  const expected = '{"jsonrpc":"2.0","id":1,"result":{"ok":true}}';
  const archive = runtimeZip(version, platform.tag, `#!/bin/sh\nprintf '%s\\n' '${expected}'\n`);
  const files = new Map<string, MockFile>([
    ["/SHA256SUMS.txt", { body: `${sha256(archive)}  ${asset}\n` }],
    [`/${asset}`, { body: archive }],
  ]);
  const server = await startMock(files);
  const restore = baseEnv(root, { SC_SEARCH_RELEASE_BASE: server.url });
  try {
    const cli = fileURLToPath(new URL("../cli.js", import.meta.url));
    const result = await runProcess(process.execPath, [cli], root);
    assert.equal(result.status, 0, `stderr=${result.stderr}\nstdout=${result.stdout}`);
    assert.equal(result.stdout, `${expected}\n`);
    assert.match(result.stderr, /SHA256 verified|downloading/);
    assert.match(result.stderr, /runtime ready/);
  } finally {
    restore();
    await server.close();
    fs.rmSync(root, { recursive: true, force: true });
  }
});

test("extractZip handles deflate and rejects traversal", () => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "sc-search-ts-zip-"));
  try {
    const archive = makeZip([{ name: "a/b.txt", data: "hello zip", deflate: true }]);
    extractZip(archive, root);
    assert.equal(fs.readFileSync(path.join(root, "a", "b.txt"), "utf8"), "hello zip");
    const evil = makeZip([{ name: "../escape.txt", data: "nope" }]);
    assert.throws(() => extractZip(evil, root), /unsafe ZIP path/);
  } finally {
    fs.rmSync(root, { recursive: true, force: true });
  }
});

test("parseSums and release base helpers", () => {
  const sums = parseSums(`${"a".repeat(64)}  sc-search-0.2.0-mac64.zip\n${"b".repeat(64)} *other.zip\nbad line\n`);
  assert.equal(sums.get("sc-search-0.2.0-mac64.zip"), "a".repeat(64));
  assert.equal(sums.get("other.zip"), "b".repeat(64));
  assert.equal(
    resolveReleaseBase("https://mirror.example/v{version}/{label}", "0.2.0", "linux-x64"),
    "https://mirror.example/v0.2.0/linux-x64",
  );
});
